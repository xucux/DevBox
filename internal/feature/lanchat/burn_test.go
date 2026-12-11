package lanchat

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

func newBurnFeature(t *testing.T) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.ident = Identity{NodeID: "self"}
	feature.chat = openTestStore(t, "self")
	t.Cleanup(feature.stopBurnTimers)
	return feature
}

func TestBurnSecsNormalize(t *testing.T) {
	cases := map[int]int{0: 0, -1: 0, 3: 3, 5: 5, 10: 10, 7: 5, 99: 5}
	for input, want := range cases {
		if got := burnSecs(input); got != want {
			t.Fatalf("burnSecs(%d) = %d, want %d", input, got, want)
		}
	}
}

func TestBurnRemainCountsDown(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	file := &FileMeta{Burn: true, BurnSecs: 5, OpenedAt: now.Add(-2 * time.Second).Unix()}
	if got := burnRemain(file, now); got != 3 {
		t.Fatalf("剩余 = %d, want 3", got)
	}
	if got := burnRemain(file, now.Add(10*time.Second)); got != 0 {
		t.Fatalf("超时后应归零，得到 %d", got)
	}
	// 还没点开时状态行不显示倒计时，burnRemain 仍给出完整时长。
	fresh := &FileMeta{Burn: true, BurnSecs: 10}
	if got := burnRemain(fresh, now); got != 10 {
		t.Fatalf("未读时长 = %d, want 10", got)
	}
}

// 阅后即焚的 Thumb 必须在上网络前清掉，否则接收方未点开就看见了图。
func TestBurnWireStripsThumbAndLocalState(t *testing.T) {
	burn := Message{ID: "m1", Kind: MsgKindImage, File: &FileMeta{
		Name: "a.png", Thumb: []byte{1, 2, 3}, LocalPath: "D:/photos/a.png",
		Temp: true, Burn: true, BurnSecs: 5, OpenedAt: 123,
		BurnReadPeers: []string{"peer"}, State: FileStateDone,
	}}
	wire := fileWireMessage(burn)
	if wire.File.Thumb != nil {
		t.Fatal("阅后即焚缩略图不应上网络")
	}
	if wire.File.LocalPath != "" || wire.File.Temp || wire.File.OpenedAt != 0 || wire.File.BurnReadPeers != nil {
		t.Fatalf("本地字段未清空: %+v", wire.File)
	}
	if !wire.File.Burn || wire.File.BurnSecs != 5 {
		t.Fatalf("阅后即焚标记应保留: %+v", wire.File)
	}

	plain := Message{ID: "m2", Kind: MsgKindImage, File: &FileMeta{Name: "b.png", Thumb: []byte{9}, State: FileStateDone}}
	if got := fileWireMessage(plain); got.File.Thumb == nil {
		t.Fatal("普通图片的缩略图应保留")
	}
}

// 销毁只删「本机压缩副本」与「我们自己命名的下载文件」，用户原文件永不删。
func TestRemoveBurnPayloadOnlyOwnedFiles(t *testing.T) {
	feature := newBurnFeature(t)
	dir := t.TempDir()

	original := filepath.Join(dir, "my-photo.png") // 用户选的原文件
	tempCopy := filepath.Join(dir, "send-abc.jpg")  // tmp 压缩副本
	download := filepath.Join(dir, "m1-send.jpg")   // 我们按 <id>-<name> 落盘的文件
	for _, path := range []string{original, tempCopy, download} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	feature.removeBurnPayload(Message{ID: "m1", File: &FileMeta{LocalPath: original}})
	if _, err := os.Stat(original); err != nil {
		t.Fatal("用户原文件被删了")
	}
	feature.removeBurnPayload(Message{ID: "m1", File: &FileMeta{LocalPath: tempCopy, Temp: true}})
	if _, err := os.Stat(tempCopy); !os.IsNotExist(err) {
		t.Fatal("压缩副本应被删除")
	}
	feature.removeBurnPayload(Message{ID: "m1", File: &FileMeta{LocalPath: download}})
	if _, err := os.Stat(download); !os.IsNotExist(err) {
		t.Fatal("下载副本应被删除")
	}
}

func TestBurnDestroyClearsMessageAndIsIdempotent(t *testing.T) {
	feature := newBurnFeature(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "m1-a.png")
	if err := os.WriteFile(path, []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg := Message{
		ID: "m1", ConvID: "d:peer:self", From: "self", Kind: MsgKindImage,
		TS: time.Now(), State: MsgStateSent,
		File: &FileMeta{
			Name: "a.png", Thumb: []byte{1}, LocalPath: path, State: FileStateDone,
			Burn: true, BurnSecs: 3, OpenedAt: time.Now().Unix(),
		},
	}
	if _, err := feature.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}

	feature.burnDestroy("m1")
	stored, ok, err := feature.chat.MessageByID("m1")
	if err != nil || !ok {
		t.Fatalf("message = %v/%v", ok, err)
	}
	if !stored.File.Burnt || stored.File.Thumb != nil || stored.File.LocalPath != "" || stored.File.OpenedAt != 0 {
		t.Fatalf("销毁后字段未清空: %+v", stored.File)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("落盘文件应被删除")
	}

	// 幂等：第二次调用不得改动任何东西，也不 panic。
	feature.burnDestroy("m1")
	again, _, _ := feature.chat.MessageByID("m1")
	if !again.File.Burnt {
		t.Fatal("重复销毁把状态改坏了")
	}
}

// 群聊里同一节点只算一次「已查看」；首个回执启动发送方侧倒计时。
func TestHandleBurnReadDedup(t *testing.T) {
	feature := newBurnFeature(t)
	msg := Message{
		ID: "m2", ConvID: "g:room1", From: "self", Kind: MsgKindImage,
		TS: time.Now(), State: MsgStateSent,
		File: &FileMeta{Name: "a.png", State: FileStateDone, Burn: true, BurnSecs: 10},
	}
	if _, err := feature.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}

	feature.HandleBurnRead("peer-a", "m2", "peer-a")
	feature.HandleBurnRead("peer-a", "m2", "peer-a")
	feature.HandleBurnRead("peer-b", "m2", "peer-b")

	stored, _, _ := feature.chat.MessageByID("m2")
	if len(stored.File.BurnReadPeers) != 2 {
		t.Fatalf("已查看节点 = %v", stored.File.BurnReadPeers)
	}

	// 对方发来的消息即使被冒充回执，也不该改动（作者不是自己）。
	feature.HandleBurnRead("peer-a", "m2", "peer-a")
	feature.burnMu.Lock()
	_, running := feature.burnTimers["m2"]
	feature.burnMu.Unlock()
	if !running {
		t.Fatal("首个回执应启动发送方侧倒计时")
	}
}
