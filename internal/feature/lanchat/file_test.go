package lanchat

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestLocalImageDisplayAndPreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "photo.png")
	source := image.NewRGBA(image.Rect(0, 0, 80, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 80; x++ {
			source.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, source); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.ident = Identity{NodeID: "self-node"}
	msg := Message{
		ID: "img-1", ConvID: "d:self:peer",
		From: "peer", Kind: MsgKindImage, TS: time.Now(),
		File: &FileMeta{Name: "photo.png", LocalPath: path, Size: 1, State: FileStateDone},
	}
	bitmap := feature.displayImageBitmap(msg)
	if bitmap == nil || bitmap.Width != 80 || bitmap.Height != 60 {
		t.Fatalf("local image bitmap = %+v", bitmap)
	}
	feature.openImagePreview(msg)
	if feature.previewBMP == nil || !feature.imagePreview.IsOpen() {
		t.Fatal("image preview did not open")
	}
}

func TestPrepareImageCompressAndThumb(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	rng := rand.New(rand.NewSource(42))
	for y := 0; y < 1200; y++ {
		for x := 0; x < 1600; x++ {
			source.Set(x, y, color.RGBA{R: uint8(rng.Intn(256)), G: uint8(rng.Intn(256)), B: uint8(rng.Intn(256)), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, source); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(sourcePath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareOutgoingFile(sourcePath, filepath.Join(dir, "tmp"), true)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.SHA256 == "" || prepared.Size <= 0 {
		t.Fatalf("prepared = %+v", prepared)
	}
	if prepared.Size >= int64(len(buf.Bytes())) {
		t.Fatalf("image was not compressed: %d -> %d", len(buf.Bytes()), prepared.Size)
	}
	if len(prepared.Thumb) == 0 || len(prepared.Thumb) > thumbMaxBytes {
		t.Fatalf("thumb size = %d", len(prepared.Thumb))
	}
	if prepared.Width != 1600 || prepared.Height != 1200 {
		t.Fatalf("dimensions = %dx%d", prepared.Width, prepared.Height)
	}
	if !prepared.Temp {
		t.Fatal("large image should be written to a temp file")
	}
	bitmap := decodeThumbBitmap(prepared.Thumb, 200)
	if bitmap == nil || bitmap.Width <= 0 || bitmap.Height <= 0 {
		t.Fatalf("thumb bitmap = %+v", bitmap)
	}
}

func TestSanitizeFileName(t *testing.T) {
	cases := map[string]string{
		"x*y?z.txt": "x_y_z.txt",
		"":          "file",
		"..":        "file",
		"正常.txt":    "正常.txt",
	}
	for input, want := range cases {
		if got := sanitizeFileName(input); got != want {
			t.Fatalf("sanitize(%q) = %q, want %q", input, got, want)
		}
	}
}

// peerConnected 报告快照里某个节点是否已建立 TCP 连接。
// 测试环境可能混入局域网里的真实 DevBox，不能用「连接数 == 1」判断。
func peerConnected(snapshot Snapshot, nodeID string) bool {
	for _, peer := range snapshot.Peers {
		if peer.NodeID == nodeID && peer.Connected {
			return true
		}
	}
	return false
}

func newFileTestFeature(t *testing.T, machine string, cfg Config) (*Feature, *Engine, string) {
	t.Helper()
	root := t.TempDir()
	identity, err := ensureIdentity(t.TempDir(), machine)
	if err != nil {
		t.Fatal(err)
	}
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	feature.ident = identity
	feature.cfg = cfg
	feature.chat = NewChatStore(db, identity.NodeID)
	feature.loaded = true
	feature.applyTransferSettings()

	engine := NewEngine(EngineDeps{Identity: identity, Config: cfg, Handler: feature})
	feature.setEngine(engine)
	if err := engine.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		feature.Close()
		_ = db.Close()
	})
	return feature, engine, root
}

func TestFileTransferManualAndAutoAccept(t *testing.T) {
	for _, autoAccept := range []bool{false, true} {
		autoAccept := autoAccept
		t.Run(fmt.Sprintf("auto=%v", autoAccept), func(t *testing.T) {
			tcpA := freeTCPPort(t)
			tcpB := freeTCPPort(t)

			cfgA := DefaultConfig()
			cfgA.Enabled = true
			cfgA.TCPPort = tcpA
			// 关闭 UDP 发现：本机可能开着真实 DevBox、局域网里也有其他节点，
			// 广播会把它们拉进来干扰点对点文件传输。本测试只用 ManualPeers。
			cfgA.UDPPort = -1
			cfgA.ManualPeers = []string{fmt.Sprintf("127.0.0.1:%d", tcpB)}

			cfgB := DefaultConfig()
			cfgB.Enabled = true
			cfgB.TCPPort = tcpB
			cfgB.UDPPort = -1
			cfgB.ManualPeers = []string{fmt.Sprintf("127.0.0.1:%d", tcpA)}
			if autoAccept {
				cfgB.AutoAcceptMB = 4
			}

			featureA, engineA, rootA := newFileTestFeature(t, "file-machine-a", cfgA)
			featureB, engineB, rootB := newFileTestFeature(t, "file-machine-b", cfgB)
			_ = rootB

			if ok := waitFor(t, 10*time.Second, func() bool {
				return peerConnected(engineA.Snapshot(), featureB.ident.NodeID) &&
					peerConnected(engineB.Snapshot(), featureA.ident.NodeID)
			}); !ok {
				t.Fatalf("engines did not connect: %s / %s", describe([]*Engine{engineA}), describe([]*Engine{engineB}))
			}

			content := bytes.Repeat([]byte("devbox-file-"), 200000) // ~2.6MB
			sourcePath := filepath.Join(rootA, "source.bin")
			if err := os.WriteFile(sourcePath, content, 0o644); err != nil {
				t.Fatal(err)
			}
			prepared, err := prepareOutgoingFile(sourcePath, featureA.tmpDir(), false)
			if err != nil {
				t.Fatal(err)
			}

			featureA.activeConv = DirectConvID(featureA.ident.NodeID, featureB.ident.NodeID)
			featureA.sendPreparedFile(prepared, false)

			convID := featureA.activeConv
			if !autoAccept {
				if ok := waitFor(t, 10*time.Second, func() bool {
					messages, _ := featureB.chat.Messages(convID, 10)
					return len(messages) == 1 && messages[0].File != nil && messages[0].File.State == FileStateOffered
				}); !ok {
					t.Fatal("offer did not arrive")
				}
				messages, _ := featureB.chat.Messages(convID, 10)
				featureB.acceptFile(messages[0])
			}

			var received Message
			if ok := waitFor(t, 20*time.Second, func() bool {
				messages, _ := featureB.chat.Messages(convID, 10)
				if len(messages) != 1 || messages[0].File == nil || messages[0].File.State != FileStateDone {
					return false
				}
				received = messages[0]
				return true
			}); !ok {
				messages, _ := featureB.chat.Messages(convID, 10)
				if len(messages) > 0 && messages[0].File != nil {
					t.Logf("B file name=%q size=%d sha=%s state=%s received=%d", messages[0].File.Name, messages[0].File.Size, messages[0].File.SHA256, messages[0].File.State, messages[0].File.Received)
					if info, statErr := os.Stat(featureB.partPath(messages[0].ID)); statErr == nil {
						t.Logf("part size=%d", info.Size())
					} else {
						t.Logf("part stat err=%v", statErr)
					}
				}
				t.Fatalf("file not received: %+v", messages)
			}
			if received.File.SHA256 != prepared.SHA256 || received.File.Size != prepared.Size {
				t.Fatalf("metadata mismatch: %+v", received.File)
			}
			data, err := os.ReadFile(received.File.LocalPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, content) {
				t.Fatal("received file content differs")
			}
			if hash, _, err := hashFile(received.File.LocalPath); err != nil || hash != prepared.SHA256 {
				t.Fatalf("hash mismatch: %s vs %s (%v)", hash, prepared.SHA256, err)
			}
			// 接收方落盘后会回执，发送方应显示「对方已接收」。
			if ok := waitFor(t, 5*time.Second, func() bool {
				sent, found, err := featureA.chat.MessageByID(received.ID)
				return err == nil && found && sent.File != nil &&
					len(sent.File.ReceiptPeers) == 1 && sent.File.ReceiptPeers[0] == featureB.ident.NodeID
			}); !ok {
				sent, _, _ := featureA.chat.MessageByID(received.ID)
				t.Fatalf("sender did not get receipt: %+v", sent.File)
			}
		})
	}
}

func TestFileWireMessageClearsLocalReceipt(t *testing.T) {
	msg := Message{ID: "m1", File: &FileMeta{
		Name: "a.bin", State: FileStateDone, LocalPath: "C:/x",
		ReceiptPeers: []string{"peer"}, ReceiptFailedPeers: []string{"bad"},
	}}
	wire := fileWireMessage(msg)
	if wire.File.LocalPath != "" || wire.File.State != FileStateOffered {
		t.Fatalf("wire file = %+v", wire.File)
	}
	if len(wire.File.ReceiptPeers) != 0 || len(wire.File.ReceiptFailedPeers) != 0 {
		t.Fatalf("receipt leaked to wire: %+v", wire.File)
	}
	if len(msg.File.ReceiptPeers) != 1 || len(msg.File.ReceiptFailedPeers) != 1 {
		t.Fatal("original message was mutated")
	}
}

// TestHandleFileReceiptPersists 验证发送方把回执落库、按节点去重。
// 不启动引擎：回执处理只依赖聊天存储。
func TestHandleFileReceiptPersists(t *testing.T) {
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	feature.ident = Identity{NodeID: "self"}
	feature.chat = NewChatStore(db, "self")
	msg := Message{
		ID: "m1", ConvID: "d:peer:self", From: "self", Kind: MsgKindFile,
		TS: time.Now(), State: MsgStateSent,
		File: &FileMeta{Name: "a.bin", Size: 10, State: FileStateDone},
	}
	if _, err := feature.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	feature.HandleFileReceipt("peer", "m1", true, "")
	feature.HandleFileReceipt("peer", "m1", true, "") // 重复回执只记一次
	got, found, err := feature.chat.MessageByID("m1")
	if err != nil || !found || got.File == nil {
		t.Fatalf("message = %+v, found=%v, err=%v", got, found, err)
	}
	if len(got.File.ReceiptPeers) != 1 || got.File.ReceiptPeers[0] != "peer" {
		t.Fatalf("receipt peers = %v", got.File.ReceiptPeers)
	}
	feature.HandleFileReceipt("peer2", "m1", false, "hash mismatch")
	got, _, _ = feature.chat.MessageByID("m1")
	if len(got.File.ReceiptFailedPeers) != 1 || got.File.ReceiptFailedPeers[0] != "peer2" {
		t.Fatalf("receipt failed peers = %v", got.File.ReceiptFailedPeers)
	}
	if status, failed := feature.ownFileStatus(got); !failed || status == "" {
		t.Fatalf("ownFileStatus = %q, failed=%v", status, failed)
	}
}
