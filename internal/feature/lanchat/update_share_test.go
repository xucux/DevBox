package lanchat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/kit"
)

type updateNode struct {
	feature *Feature
	engine  *Engine
	store   *updatecore.ShareStore
	dir     string
	port    int
}

func newUpdateNode(t *testing.T, nodeID, nick, version string, lanShare bool) *updateNode {
	t.Helper()
	dir := t.TempDir()
	store := updatecore.OpenShareStore(dir, nil)
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	port := freeTCPPort(t)
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Nickname = nick
	cfg.TCPPort = port
	cfg.UDPPort = -1 // 关掉 UDP 发现，避免连到本机真实 DevBox
	feature := New(Deps{
		I18n:        i18n,
		Paths:       core.Paths{Root: dir},
		UpdateShare: store,
		LANShare:    lanShare,
		Invalidate:  func() {},
	})
	engine := NewEngine(EngineDeps{
		Identity:   Identity{NodeID: nodeID, MachineID: nodeID},
		Config:     cfg,
		Handler:    feature,
		AppVersion: version,
	})
	feature.setEngine(engine)
	return &updateNode{feature: feature, engine: engine, store: store, dir: dir, port: port}
}

func (n *updateNode) start(t *testing.T) {
	t.Helper()
	if err := n.engine.Start(); err != nil {
		t.Fatalf("启动 %s 失败: %v", n.engine.ident.NodeID, err)
	}
	t.Cleanup(n.engine.Stop)
}

func (n *updateNode) connectTo(t *testing.T, other *updateNode) {
	t.Helper()
	n.engine.mu.Lock()
	n.engine.cfg.ManualPeers = []string{fmt.Sprintf("127.0.0.1:%d", other.port)}
	n.engine.seeds = parseSeeds(n.engine.cfg.ManualPeers, n.engine.cfg.UDPPort)
	n.engine.mu.Unlock()
}

func makeUpdateArtifact(t *testing.T, dir, version string, body []byte) updatecore.Artifact {
	t.Helper()
	name := fmt.Sprintf("DevBox-%s-windows-amd64-setup.exe", version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	return updatecore.Artifact{
		SHA256: hex.EncodeToString(sum[:]), FileName: name, Size: int64(len(body)),
		Version: version, Channel: "stable", OS: "windows", Arch: "amd64", Format: "nsis",
	}
}

func testUpdateBody() []byte {
	return []byte(strings.Repeat("DevBox-update-payload-0123456789\n", 8000)) // ~264KB，跨 4 个分块
}

func waitConnected(t *testing.T, nodes ...*updateNode) {
	t.Helper()
	ok := waitFor(t, 8*time.Second, func() bool {
		for _, n := range nodes {
			if connectedPeers(n.engine.Snapshot()) == 0 {
				return false
			}
		}
		return true
	})
	if !ok {
		t.Fatalf("节点未连通: %s", describe(enginesOf(nodes)))
	}
}

func enginesOf(nodes []*updateNode) []*Engine {
	out := make([]*Engine, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.engine)
	}
	return out
}

// 双节点局域网拉取：B 的未清除已校验包可被 A 分块获取并校验落盘。
func TestLANUpdateFetchFromPeer(t *testing.T) {
	skipInCI(t, "依赖真实 TCP 连接与引擎调度时序")
	body := testUpdateBody()
	b := newUpdateNode(t, "NODE-B-000000000", "小林", lanUpdateMinVersion, true)
	artifact := makeUpdateArtifact(t, b.dir, "0.2.6", body)
	if err := b.store.Register(artifact); err != nil {
		t.Fatal(err)
	}
	a := newUpdateNode(t, "NODE-A-000000000", "本机", lanUpdateMinVersion, true)
	b.start(t)
	a.start(t)
	a.connectTo(t, b)
	waitConnected(t, a, b)

	var sources []string
	var lastDone, lastTotal int64
	res, err := a.feature.FetchUpdate(context.Background(), updatecore.PeerFetchRequest{
		SHA256: artifact.SHA256, FileName: artifact.FileName, Size: artifact.Size, Dir: a.dir,
	}, func(peer string) { sources = append(sources, peer) }, func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("FetchUpdate 失败: %v", err)
	}
	if res.PeerName != "小林" {
		t.Fatalf("来源昵称 = %q, want 小林", res.PeerName)
	}
	if len(sources) == 0 || sources[0] != "小林" {
		t.Fatalf("来源回调 = %v", sources)
	}
	if lastDone != artifact.Size || lastTotal != artifact.Size {
		t.Fatalf("进度 = %d/%d, want %d", lastDone, lastTotal, artifact.Size)
	}
	got, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatalf("读取落盘文件失败: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("落盘内容不一致: len=%d want=%d", len(got), len(body))
	}
	if info, err := os.Stat(res.Path); err != nil || info.Size() != artifact.Size {
		t.Fatalf("落盘大小不对: info=%v err=%v", info, err)
	}
}

// 已有 .lanpart 临时文件时带 offset 续传，成功后临时文件消失。
func TestLANUpdateResumesPartial(t *testing.T) {
	skipInCI(t, "依赖真实 TCP 连接与引擎调度时序")
	body := testUpdateBody()
	b := newUpdateNode(t, "NODE-B-000000001", "小林", lanUpdateMinVersion, true)
	artifact := makeUpdateArtifact(t, b.dir, "0.2.6", body)
	if err := b.store.Register(artifact); err != nil {
		t.Fatal(err)
	}
	a := newUpdateNode(t, "NODE-A-000000001", "本机", lanUpdateMinVersion, true)
	partial := filepath.Join(a.dir, updatecore.PartialFileName(artifact.FileName, artifact.SHA256))
	const keep = updateChunkSize + 12345 // 非整块边界，确保按字节偏移续传
	if err := os.WriteFile(partial, body[:keep], 0o644); err != nil {
		t.Fatal(err)
	}
	b.start(t)
	a.start(t)
	a.connectTo(t, b)
	waitConnected(t, a, b)

	var firstProgress int64
	res, err := a.feature.FetchUpdate(context.Background(), updatecore.PeerFetchRequest{
		SHA256: artifact.SHA256, FileName: artifact.FileName, Size: artifact.Size, Dir: a.dir,
	}, nil, func(done, total int64) {
		if firstProgress == 0 {
			firstProgress = done
		}
	})
	if err != nil {
		t.Fatalf("续传拉取失败: %v", err)
	}
	if firstProgress != keep {
		t.Fatalf("进度应从已有偏移 %d 开始，得到 %d", keep, firstProgress)
	}
	got, err := os.ReadFile(res.Path)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("续传后内容不一致: err=%v", err)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("续传成功后临时文件应消失: %v", err)
	}
}

// 邻居提供的字节哈希不符：必须失败、不留下完整文件，也不能当成可安装包。
func TestLANUpdateRejectsCorruptPeer(t *testing.T) {
	skipInCI(t, "依赖真实 TCP 连接与引擎调度时序")
	good := testUpdateBody()
	wrong := append([]byte(nil), good...)
	wrong[len(wrong)/2] ^= 0xff // 同长度、内容被篡改
	b := newUpdateNode(t, "NODE-B-000000002", "坏邻居", lanUpdateMinVersion, true)
	sum := sha256.Sum256(good)
	artifact := updatecore.Artifact{
		SHA256: hex.EncodeToString(sum[:]), FileName: "DevBox-0.2.6-windows-amd64-setup.exe",
		Size: int64(len(wrong)), Version: "0.2.6",
	}
	if err := os.WriteFile(filepath.Join(b.dir, artifact.FileName), wrong, 0o644); err != nil {
		t.Fatal(err)
	}
	// 直接登记（模拟坏邻居索引被投毒）：服务端只按摘要提供，接收方必须靠全量校验拦住。
	if err := b.store.Register(artifact); err != nil {
		t.Fatal(err)
	}
	a := newUpdateNode(t, "NODE-A-000000002", "本机", lanUpdateMinVersion, true)
	b.start(t)
	a.start(t)
	a.connectTo(t, b)
	waitConnected(t, a, b)

	_, err := a.feature.FetchUpdate(context.Background(), updatecore.PeerFetchRequest{
		SHA256: artifact.SHA256, FileName: artifact.FileName, Size: artifact.Size, Dir: a.dir,
	}, nil, nil)
	if err == nil {
		t.Fatal("哈希不符应返回错误")
	}
	if _, statErr := os.Stat(filepath.Join(a.dir, artifact.FileName)); !os.IsNotExist(statErr) {
		t.Fatalf("校验失败不应留下完整文件: %v", statErr)
	}
	partial := filepath.Join(a.dir, updatecore.PartialFileName(artifact.FileName, artifact.SHA256))
	if _, statErr := os.Stat(partial); !os.IsNotExist(statErr) {
		t.Fatalf("校验失败应清理临时文件: %v", statErr)
	}
}

// 旧版本节点不认识共享帧：不向它查询，直接返回 ErrNoPeer 走 HTTP 回退。
func TestLANUpdateSkipsOldPeer(t *testing.T) {
	skipInCI(t, "依赖真实 TCP 连接与引擎调度时序")
	b := newUpdateNode(t, "NODE-B-000000003", "旧版", "0.2.5", true)
	a := newUpdateNode(t, "NODE-A-000000003", "本机", lanUpdateMinVersion, true)
	b.start(t)
	a.start(t)
	a.connectTo(t, b)
	waitConnected(t, a, b)
	_, err := a.feature.FetchUpdate(context.Background(), updatecore.PeerFetchRequest{
		SHA256: strings.Repeat("a", 64), FileName: "DevBox-0.2.6-windows-amd64-setup.exe", Size: 10, Dir: a.dir,
	}, nil, nil)
	if !errors.Is(err, updatecore.ErrNoPeer) {
		t.Fatalf("旧版本节点不应被查询，得到 err=%v", err)
	}
}

// 共享开关关闭：本机不查询；邻居关闭时不响应查询（等待窗口后回退 ErrNoPeer）。
func TestLANUpdateSwitchOff(t *testing.T) {
	skipInCI(t, "依赖真实 TCP 连接与引擎调度时序")
	oldWait := updateQueryWait
	updateQueryWait = 60 * time.Millisecond
	t.Cleanup(func() { updateQueryWait = oldWait })

	body := testUpdateBody()
	b := newUpdateNode(t, "NODE-B-000000004", "小林", lanUpdateMinVersion, true)
	artifact := makeUpdateArtifact(t, b.dir, "0.2.6", body)
	if err := b.store.Register(artifact); err != nil {
		t.Fatal(err)
	}
	a := newUpdateNode(t, "NODE-A-000000004", "本机", lanUpdateMinVersion, true)
	b.start(t)
	a.start(t)
	a.connectTo(t, b)
	waitConnected(t, a, b)

	// 本机关闭：不查询。
	a.feature.SetLANShare(false)
	req := updatecore.PeerFetchRequest{SHA256: artifact.SHA256, FileName: artifact.FileName, Size: artifact.Size, Dir: a.dir}
	if _, err := a.feature.FetchUpdate(context.Background(), req, nil, nil); !errors.Is(err, updatecore.ErrNoPeer) {
		t.Fatalf("本机关闭共享后不应发起拉取: err=%v", err)
	}
	// 邻居关闭：查询被忽略，窗口后 ErrNoPeer。
	a.feature.SetLANShare(true)
	b.feature.SetLANShare(false)
	if _, err := a.feature.FetchUpdate(context.Background(), req, nil, nil); !errors.Is(err, updatecore.ErrNoPeer) {
		t.Fatalf("邻居关闭共享后不应拿到 offer: err=%v", err)
	}
}
