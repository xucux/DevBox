package update

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	vivaupdate "github.com/vivaui/viva/update"

	"github.com/xucux/devbox/internal/core"
)

func writeCacheFile(t *testing.T, dir, name, body string) (string, int64) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, int64(len(body))
}

func shaOf(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func TestShareStoreRegisterLookupAndInvalidation(t *testing.T) {
	dir := t.TempDir()
	store := OpenShareStore(dir, nil)
	changes := 0
	store.onChange = func() { changes++ }

	body := "installer-v1"
	name := "DevBox-0.2.5-windows-amd64-setup.exe"
	path, size := writeCacheFile(t, dir, name, body)
	sha := shaOf(body)
	if err := store.Register(Artifact{
		SHA256: sha, FileName: name, Size: size, Version: "0.2.5",
		OS: "windows", Arch: "amd64", Format: "nsis",
	}); err != nil {
		t.Fatal(err)
	}
	if store.Count() != 1 {
		t.Fatalf("Count = %d, want 1", store.Count())
	}
	a, ok := store.Lookup(strings.ToUpper(sha))
	if !ok || a.FileName != name || a.Size != size || a.Version != "0.2.5" {
		t.Fatalf("Lookup = %+v ok=%v", a, ok)
	}
	if changes == 0 {
		t.Fatal("登记后应通知界面")
	}

	// 文件大小变了（被外部重写）→ Lookup 剔除并返回 miss。
	if err := os.WriteFile(path, []byte("tampered-and-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Lookup(sha); ok {
		t.Fatal("文件被改写后应失效")
	}
	if store.Count() != 0 {
		t.Fatalf("失效后 Count = %d, want 0", store.Count())
	}
}

func TestShareStoreRejectsUnsafeArtifacts(t *testing.T) {
	dir := t.TempDir()
	store := OpenShareStore(dir, nil)
	_, size := writeCacheFile(t, dir, "DevBox-0.2.5-windows-amd64-setup.exe", "x")
	bad := []Artifact{
		{SHA256: "short", FileName: "DevBox-0.2.5-windows-amd64-setup.exe", Size: size},
		{SHA256: shaOf("x"), FileName: "../evil.exe", Size: size},
		{SHA256: shaOf("x"), FileName: "sub/dir.exe", Size: size},
		{SHA256: shaOf("x"), FileName: "DevBox-0.2.5-windows-amd64-setup.exe", Size: size + 1},
		{SHA256: shaOf("x"), FileName: "missing.exe", Size: size},
	}
	for i, a := range bad {
		if err := store.Register(a); err == nil {
			t.Fatalf("第 %d 个非法登记应失败: %+v", i, a)
		}
	}
	// 文件名无法解析版本且未提供 Version 的也不纳入索引/共享。
	_, oddSize := writeCacheFile(t, dir, "installer-unknown.exe", "odd")
	if err := store.Register(Artifact{SHA256: shaOf("odd"), FileName: "installer-unknown.exe", Size: oddSize}); err == nil {
		t.Fatal("无法解析版本的安装包不应入库")
	}
	if store.Count() != 0 {
		t.Fatalf("非法输入不应入库: %+v", store.Count())
	}
}

// 仅保留最近 3 个版本：更旧版本的文件与索引都被删除，同版本多平台包都保留。
func TestShareStorePruneKeepsLatestThreeVersions(t *testing.T) {
	dir := t.TempDir()
	store := OpenShareStore(dir, nil)
	artifacts := []Artifact{}
	for _, ver := range []string{"0.2.1", "0.2.2", "0.2.3", "0.2.4", "0.2.5"} {
		body := "body-" + ver
		name := fmt.Sprintf("DevBox-%s-windows-amd64-setup.exe", ver)
		_, size := writeCacheFile(t, dir, name, body)
		artifacts = append(artifacts, Artifact{SHA256: shaOf(body), FileName: name, Size: size, Version: ver})
	}
	// 0.2.5 同版本再放一个不同平台包：不应互相挤掉。
	bodyArm := "body-0.2.5-arm64"
	armName := "DevBox-0.2.5-windows-arm64.zip"
	_, armSize := writeCacheFile(t, dir, armName, bodyArm)
	arm := Artifact{SHA256: shaOf(bodyArm), FileName: armName, Size: armSize, Version: "0.2.5"}

	for _, a := range artifacts {
		if err := store.Register(a); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Register(arm); err != nil {
		t.Fatal(err)
	}

	// 保留 0.2.3 / 0.2.4 / 0.2.5（含 arm64）；0.2.1、0.2.2 应被删除。
	for _, gone := range []Artifact{artifacts[0], artifacts[1]} {
		if _, ok := store.Lookup(gone.SHA256); ok {
			t.Fatalf("旧版本 %s 不应再在索引里", gone.Version)
		}
		if _, err := os.Stat(filepath.Join(dir, gone.FileName)); !os.IsNotExist(err) {
			t.Fatalf("旧版本 %s 的缓存文件应被删除: err=%v", gone.Version, err)
		}
	}
	for _, kept := range []Artifact{artifacts[2], artifacts[3], artifacts[4], arm} {
		if _, ok := store.Lookup(kept.SHA256); !ok {
			t.Fatalf("应保留 %s (%s)", kept.Version, kept.FileName)
		}
	}
	if store.Count() != 4 {
		t.Fatalf("清理后应剩 4 个包（3 版本 + 同版本 arm64），得到 %d", store.Count())
	}
	// 索引文件不应被误删。
	if _, err := os.Stat(filepath.Join(dir, shareIndexName)); err != nil {
		t.Fatalf("索引文件丢失: %v", err)
	}
}

// 正在发送（Acquire 占位）的旧版本本轮跳过清理，释放后再 Prune 才删除。
func TestShareStorePruneSkipsAcquiredThenDeletesAfterRelease(t *testing.T) {
	dir := t.TempDir()
	store := OpenShareStore(dir, nil)
	oldBody := "old-body"
	oldName := "DevBox-0.2.0-windows-amd64-setup.exe"
	oldPath, oldSize := writeCacheFile(t, dir, oldName, oldBody)
	old := Artifact{SHA256: shaOf(oldBody), FileName: oldName, Size: oldSize, Version: "0.2.0"}
	if err := store.Register(old); err != nil {
		t.Fatal(err)
	}
	_, release, ok := store.Acquire(old.SHA256)
	if !ok {
		t.Fatal("Acquire 失败")
	}
	for _, ver := range []string{"0.2.1", "0.2.2", "0.2.3"} {
		body := "body-" + ver
		name := fmt.Sprintf("DevBox-%s-windows-amd64-setup.exe", ver)
		_, size := writeCacheFile(t, dir, name, body)
		if err := store.Register(Artifact{SHA256: shaOf(body), FileName: name, Size: size, Version: ver}); err != nil {
			t.Fatal(err)
		}
	}
	if _, statErr := os.Stat(oldPath); statErr != nil {
		t.Fatalf("占位期间旧文件不应被删: %v", statErr)
	}
	release()
	store.Prune()
	if _, ok := store.Lookup(old.SHA256); ok {
		t.Fatal("释放后旧版本应被清理")
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("释放后旧文件应被删除: %v", err)
	}
}

// 旧缓存（无索引）后台扫描后接入共享；版本从文件名推断，并触发 3 版本清理。
func TestShareStoreScanLegacyAndPrune(t *testing.T) {
	dir := t.TempDir()
	store := OpenShareStore(dir, nil)
	bodies := map[string]string{}
	oldPath := ""
	for _, ver := range []string{"0.2.1", "0.2.2", "0.2.3", "0.2.4"} {
		body := "legacy-" + ver
		name := fmt.Sprintf("DevBox-%s-windows-amd64-setup.exe", ver)
		path, _ := writeCacheFile(t, dir, name, body)
		bodies[ver] = shaOf(body)
		if ver == "0.2.1" {
			oldPath = path
		}
	}
	// 无关文件与非标准命名不接入。
	writeCacheFile(t, dir, "notes.txt", "keep me")
	writeCacheFile(t, dir, "random.exe", "not a devbox asset")
	writeCacheFile(t, dir, "DevBox-0.2.4-windows-amd64-setup.exe.lanpart-abcdef12", "partial")

	store.ScanLegacy()
	if _, ok := store.Lookup(bodies["0.2.1"]); ok {
		t.Fatal("0.2.1 超出最近 3 个版本应被清理")
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("0.2.1 文件应被删除: %v", err)
	}
	for _, ver := range []string{"0.2.2", "0.2.3", "0.2.4"} {
		if _, ok := store.Lookup(bodies[ver]); !ok {
			t.Fatalf("旧缓存 %s 应被索引", ver)
		}
	}
	if store.Count() != 3 {
		t.Fatalf("Count = %d, want 3", store.Count())
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal("清理不应碰无关文件")
	}
	if _, err := os.Stat(filepath.Join(dir, "random.exe")); err != nil {
		t.Fatal("清理不应碰非标准命名文件")
	}
	if _, err := os.Stat(filepath.Join(dir, "DevBox-0.2.4-windows-amd64-setup.exe.lanpart-abcdef12")); err != nil {
		t.Fatal("清理不应碰下载临时文件")
	}
	// 重新打开索引仍在。
	reopened := OpenShareStore(dir, nil)
	if reopened.Count() != 3 {
		t.Fatalf("重开后 Count = %d, want 3", reopened.Count())
	}
}

func TestShareStoreIndexPersistsAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	store := OpenShareStore(dir, nil)
	body := "persist-me"
	name := "DevBox-0.2.5-windows-amd64-setup.exe"
	_, size := writeCacheFile(t, dir, name, body)
	if err := store.Register(Artifact{SHA256: shaOf(body), FileName: name, Size: size, Version: "0.2.5"}); err != nil {
		t.Fatal(err)
	}
	reopened := OpenShareStore(dir, nil)
	if _, ok := reopened.Lookup(shaOf(body)); !ok {
		t.Fatal("重开后索引应保留")
	}
}

// 旧包被同大小内容替换后，重扫应重新哈希并刷新索引（旧条目失效）。
func TestShareStoreScanLegacyRefreshesChangedFile(t *testing.T) {
	dir := t.TempDir()
	store := OpenShareStore(dir, nil)
	name := "DevBox-0.2.5-windows-amd64-setup.exe"
	path, size := writeCacheFile(t, dir, name, "body-aaaa")
	store.ScanLegacy()
	if _, ok := store.Lookup(shaOf("body-aaaa")); !ok {
		t.Fatal("首次扫描应建立索引")
	}
	// 同大小不同内容，且修改时间明显变化。
	if err := os.WriteFile(path, []byte("body-bbbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	store.ScanLegacy()
	if _, ok := store.Lookup(shaOf("body-aaaa")); ok {
		t.Fatal("旧摘要条目应失效")
	}
	if a, ok := store.Lookup(shaOf("body-bbbb")); !ok || a.Size != size || a.Version != "0.2.5" {
		t.Fatalf("重扫后应索引新摘要: %+v ok=%v", a, ok)
	}
}

func TestCachedArtifactAndAssetFileName(t *testing.T) {
	dir := t.TempDir()
	body := "artifact-body"
	name := "DevBox-0.2.5-windows-amd64-setup.exe"
	writeCacheFile(t, dir, name, body)
	asset := vivaupdate.Asset{
		OS: "windows", Arch: "amd64", Format: "nsis",
		URL:  "https://github.com/xucux/DevBox/releases/download/v0.2.5/" + name,
		Size: int64(len(body)), SHA256: shaOf(body),
	}
	if got := AssetFileName(asset); got != name {
		t.Fatalf("AssetFileName = %q, want %q", got, name)
	}
	path, ok := CachedArtifact(dir, asset)
	if !ok || filepath.Base(path) != name {
		t.Fatalf("CachedArtifact = %q ok=%v", path, ok)
	}
	// 摘要不符（文件被篡改）→ miss。
	asset.SHA256 = shaOf("other")
	if _, ok := CachedArtifact(dir, asset); ok {
		t.Fatal("摘要不符不应命中缓存")
	}
	asset.SHA256 = shaOf(body)
	asset.Size++
	if _, ok := CachedArtifact(dir, asset); ok {
		t.Fatal("大小不符不应命中缓存")
	}
}

func TestUpdateConfigLANShareDefaultsOn(t *testing.T) {
	cfg := core.Default()
	if !cfg.Update.LANShare {
		t.Fatal("出厂配置应默认开启局域网共享更新包")
	}
}
