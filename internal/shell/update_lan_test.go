package shell_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	vivaupdate "github.com/vivaui/viva/update"

	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/shell"
)

type lanFlowBackend struct {
	release  *updatecore.Release
	download func(ctx context.Context, release *updatecore.Release, dir string, progress func(float32)) (string, error)
	mu       sync.Mutex
	calls    int
}

func (b *lanFlowBackend) Check(context.Context) (*updatecore.Release, error) { return b.release, nil }

func (b *lanFlowBackend) Download(ctx context.Context, release *updatecore.Release, dir string, progress func(float32)) (string, error) {
	b.mu.Lock()
	b.calls++
	b.mu.Unlock()
	if b.download != nil {
		return b.download(ctx, release, dir, progress)
	}
	return "", errors.New("不应走到 HTTP 下载")
}

func (b *lanFlowBackend) downloadCalls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

type fakeLanFetcher struct {
	mu      sync.Mutex
	calls   int
	reqs    []updatecore.PeerFetchRequest
	source  string
	gate    chan struct{}
	prepare func(req updatecore.PeerFetchRequest) (string, error)
	err     error
	report  float32
}

func (f *fakeLanFetcher) FetchUpdate(ctx context.Context, req updatecore.PeerFetchRequest, onSource func(string), progress func(done, total int64)) (updatecore.FetchResult, error) {
	f.mu.Lock()
	f.calls++
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	if f.source != "" && onSource != nil {
		onSource(f.source)
	}
	if f.report > 0 && progress != nil {
		progress(int64(float32(req.Size)*f.report), req.Size)
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return updatecore.FetchResult{}, ctx.Err()
		}
	}
	if f.err != nil {
		return updatecore.FetchResult{}, f.err
	}
	path := ""
	if f.prepare != nil {
		var err error
		path, err = f.prepare(req)
		if err != nil {
			return updatecore.FetchResult{}, err
		}
	}
	return updatecore.FetchResult{Path: path, PeerName: f.source}, nil
}

func (f *fakeLanFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeLanFetcher) requests() []updatecore.PeerFetchRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]updatecore.PeerFetchRequest(nil), f.reqs...)
}

func writeReleaseFile(t *testing.T, dir, name string, body []byte) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func lanTestRelease(body []byte) *updatecore.Release {
	sum := sha256.Sum256(body)
	name := "DevBox-9.9.9-windows-amd64-setup.exe"
	return &updatecore.Release{
		Version: "9.9.9",
		Date:    time.Now(),
		Asset: vivaupdate.Asset{
			OS: "windows", Arch: "amd64", Format: "nsis",
			URL:  "https://github.com/xucux/DevBox/releases/download/v9.9.9/" + name,
			Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]),
		},
	}
}

// waitInstalled 等待安装回调拿到 artifact 路径，并泵几帧让界面状态落地。
func waitInstalled(t *testing.T, driver interface{ Pump() error }, ch <-chan string) string {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case path := <-ch:
			return path
		case <-deadline:
			t.Fatal("等待安装回调超时")
			return ""
		default:
			_ = driver.Pump()
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// 局域网拉取成功：不调用 HTTP 后端，进度显示局域网节点昵称，落盘后登记共享索引。
func TestUpdateDownloadsFromLANPeer(t *testing.T) {
	body := []byte("LAN installer bytes 123456")
	release := lanTestRelease(body)
	dir := t.TempDir()
	store := updatecore.OpenShareStore(dir, nil)
	gate := make(chan struct{})
	fetcher := &fakeLanFetcher{
		source: "小林",
		gate:   gate,
		report: 0.5,
		prepare: func(req updatecore.PeerFetchRequest) (string, error) {
			return writeReleaseFile(t, req.Dir, req.FileName, body), nil
		},
	}
	backend := &lanFlowBackend{release: release}
	installed := make(chan string, 1)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.UpdateDir = dir
		deps.UpdateShare = store
		deps.LANShare = true
		deps.LanFetch = fetcher
		deps.InstallUpdate = func(_ *updatecore.Release, artifact string, _ func()) error {
			installed <- artifact
			return nil
		}
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) { return backend, nil }
	})
	sh.CheckUpdate(false)
	waitShows(t, driver, "跳过此版本")
	click(t, driver, "安装并重启")

	// 拉取在闸门处停住：此时界面应显示来源节点与进度。
	waitShows(t, driver, "局域网节点「小林」")
	waitShows(t, driver, "50%")
	if fetcher.callCount() != 1 {
		t.Fatalf("LanFetch 调用 %d 次，期望 1", fetcher.callCount())
	}
	// gate 期间文件尚未就绪，放行后 prepare 才写入。
	close(gate)
	path := waitInstalled(t, driver, installed)
	if backend.downloadCalls() != 0 {
		t.Fatalf("局域网成功后不应再走 HTTP，Download 调用 %d 次", backend.downloadCalls())
	}
	wantPath := filepath.Join(dir, updatecore.AssetFileName(release.Asset))
	if path != wantPath {
		t.Fatalf("安装包路径 = %q, want %q", path, wantPath)
	}
	if a, ok := store.Lookup(updatecore.NormalizeSHA256(release.Asset.SHA256)); !ok || a.Version != "9.9.9" {
		t.Fatalf("成功后应登记共享索引: %+v ok=%v", a, ok)
	}
	if store.Count() != 1 {
		t.Fatalf("共享索引数量 = %d, want 1", store.Count())
	}
	reqs := fetcher.requests()
	if len(reqs) != 1 || reqs[0].SHA256 != updatecore.NormalizeSHA256(release.Asset.SHA256) ||
		reqs[0].Size != release.Asset.Size || reqs[0].Dir != dir {
		t.Fatalf("拉取请求 = %+v", reqs)
	}
}

// 本地已有校验通过的缓存：直接复用，不走局域网也不走 HTTP。
func TestUpdateUsesVerifiedLocalCacheFirst(t *testing.T) {
	body := []byte("cached installer bytes")
	release := lanTestRelease(body)
	dir := t.TempDir()
	store := updatecore.OpenShareStore(dir, nil)
	name := updatecore.AssetFileName(release.Asset)
	cached := writeReleaseFile(t, dir, name, body)
	fetcher := &fakeLanFetcher{source: "小林"}
	backend := &lanFlowBackend{release: release}
	installed := make(chan string, 1)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.UpdateDir = dir
		deps.UpdateShare = store
		deps.LANShare = true
		deps.LanFetch = fetcher
		deps.InstallUpdate = func(_ *updatecore.Release, artifact string, _ func()) error {
			installed <- artifact
			return nil
		}
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) { return backend, nil }
	})
	sh.CheckUpdate(false)
	waitShows(t, driver, "跳过此版本")
	click(t, driver, "安装并重启")
	if path := waitInstalled(t, driver, installed); path != cached {
		t.Fatalf("缓存命中应直接复用 %q，得到 %q", cached, path)
	}
	if fetcher.callCount() != 0 {
		t.Fatalf("缓存命中不应查询局域网，调用 %d 次", fetcher.callCount())
	}
	if backend.downloadCalls() != 0 {
		t.Fatalf("缓存命中不应走 HTTP，调用 %d 次", backend.downloadCalls())
	}
	if _, ok := store.Lookup(updatecore.NormalizeSHA256(release.Asset.SHA256)); !ok {
		t.Fatal("缓存命中复用后也应登记/保留共享索引")
	}
}

// 局域网失败：静默回退 HTTP；成功后再登记共享。
func TestUpdateFallsBackToHTTPAfterLANFailure(t *testing.T) {
	body := []byte("http fallback installer")
	release := lanTestRelease(body)
	dir := t.TempDir()
	store := updatecore.OpenShareStore(dir, nil)
	fetcher := &fakeLanFetcher{err: updatecore.ErrNoPeer}
	backend := &lanFlowBackend{
		release: release,
		download: func(_ context.Context, rel *updatecore.Release, dir string, progress func(float32)) (string, error) {
			if progress != nil {
				progress(0.4)
			}
			return writeReleaseFile(t, dir, updatecore.AssetFileName(rel.Asset), body), nil
		},
	}
	installed := make(chan string, 1)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.UpdateDir = dir
		deps.UpdateShare = store
		deps.LANShare = true
		deps.LanFetch = fetcher
		deps.InstallUpdate = func(_ *updatecore.Release, artifact string, _ func()) error {
			installed <- artifact
			return nil
		}
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) { return backend, nil }
	})
	sh.CheckUpdate(false)
	waitShows(t, driver, "跳过此版本")
	click(t, driver, "安装并重启")
	path := waitInstalled(t, driver, installed)
	if fetcher.callCount() != 1 || backend.downloadCalls() != 1 {
		t.Fatalf("应先试局域网再回退 HTTP: lan=%d http=%d", fetcher.callCount(), backend.downloadCalls())
	}
	if path != filepath.Join(dir, updatecore.AssetFileName(release.Asset)) {
		t.Fatalf("安装路径 = %q", path)
	}
	if _, ok := store.Lookup(updatecore.NormalizeSHA256(release.Asset.SHA256)); !ok {
		t.Fatal("HTTP 成功后也应登记共享索引")
	}
}

// 开关关闭：不调用局域网拉取，直接走 HTTP。
func TestUpdateLANShareOffSkipsPeer(t *testing.T) {
	body := []byte("offline installer")
	release := lanTestRelease(body)
	dir := t.TempDir()
	store := updatecore.OpenShareStore(dir, nil)
	fetcher := &fakeLanFetcher{source: "小林"}
	backend := &lanFlowBackend{
		release: release,
		download: func(_ context.Context, rel *updatecore.Release, dir string, _ func(float32)) (string, error) {
			return writeReleaseFile(t, dir, updatecore.AssetFileName(rel.Asset), body), nil
		},
	}
	installed := make(chan string, 1)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.UpdateDir = dir
		deps.UpdateShare = store
		deps.LANShare = false
		deps.LanFetch = fetcher
		deps.InstallUpdate = func(_ *updatecore.Release, artifact string, _ func()) error {
			installed <- artifact
			return nil
		}
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) { return backend, nil }
	})
	sh.CheckUpdate(false)
	waitShows(t, driver, "跳过此版本")
	click(t, driver, "安装并重启")
	waitInstalled(t, driver, installed)
	if fetcher.callCount() != 0 {
		t.Fatalf("关闭开关时不应调用局域网拉取，调用 %d 次", fetcher.callCount())
	}
	if backend.downloadCalls() != 1 {
		t.Fatalf("关闭开关应直接 HTTP 下载，调用 %d 次", backend.downloadCalls())
	}
}

// 设置页「局域网共享更新包」开关：显示计数并可切换回调。
func TestSettingsLANShareSwitch(t *testing.T) {
	dir := t.TempDir()
	store := updatecore.OpenShareStore(dir, nil)
	body := []byte("visible artifact")
	artifact := updatecore.Artifact{
		SHA256: sha256Hex(body), FileName: "DevBox-0.2.6-windows-amd64-setup.exe",
		Size: int64(len(body)), Version: "0.2.6",
	}
	writeReleaseFile(t, dir, artifact.FileName, body)
	if err := store.Register(artifact); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var toggles []bool
	_, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.UpdateShare = store
		deps.LANShare = true
		deps.OnLANShare = func(enabled bool) {
			mu.Lock()
			toggles = append(toggles, enabled)
			mu.Unlock()
		}
	})
	click(t, driver, "设置")
	click(t, driver, "更新")
	for _, want := range []string{"局域网共享更新包", "可供局域网共享：1 个"} {
		if !shows(driver, want) {
			t.Fatalf("设置页缺少 %q", want)
		}
	}
	click(t, driver, "局域网共享更新包")
	mu.Lock()
	defer mu.Unlock()
	if len(toggles) != 1 || toggles[0] != false {
		t.Fatalf("切换回调 = %v，期望 [false]", toggles)
	}
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
