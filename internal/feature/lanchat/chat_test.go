package lanchat

import (
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// 点击系统通知必须直接打开对应会话、清未读并滚到最新，而不是停在旧页面/旧位置。
func TestOpenConversationSelectsAndMarksRead(t *testing.T) {
	const self = "SELF0000000000AA"
	const peer = "PEER0000000000BB"
	store := openTestStore(t, self)
	convID := DirectConvID(self, peer)
	if _, err := store.SaveMessage(Message{
		ID: "m1", ConvID: convID,
		From: peer, FromNick: "小林", To: self,
		Kind: MsgKindText, Text: "在吗",
		TS: time.Now(), State: MsgStateReceive,
	}, true); err != nil {
		t.Fatal(err)
	}
	f := &Feature{ident: Identity{NodeID: self}, chat: store}
	f.tab = tabSettings

	f.OpenConversation(convID)

	if f.tab != tabChat {
		t.Fatalf("tab = %d, want tabChat", f.tab)
	}
	if f.activeConv != convID {
		t.Fatalf("activeConv = %q, want %q", f.activeConv, convID)
	}
	convs, err := store.Conversations()
	if err != nil || len(convs) != 1 {
		t.Fatalf("conversations = %+v / %v", convs, err)
	}
	if convs[0].Unread != 0 {
		t.Fatalf("unread = %d, want 0", convs[0].Unread)
	}
}

// 回归：Enter 发送。输入框绑 ui.Field 后，平台在帧一开始就把 Enter 的换行写进
// 编辑器，声明 TextArea 前后各读一次文本是同一份，比不出差异——表现就是
// 「Enter 只换行、不发送」。这里走真实绘制：往编辑器里插一个换行（与平台一致），
// 下一帧必须把消息发出去并把输入框清空。
//
// 设备会话（文件传输助手）不过网络，不需要引擎：消息只落本地库。
func TestEnterSendsFromPaintedFrame(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	feature := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node", MachineID: "machine"}
	feature.cfg = DefaultConfig()
	feature.cfg.H5.Enabled = true // 设备会话只在 H5 开启时出现在列表里
	feature.chat = NewChatStore(db, "self-node")
	feature.ensureDeviceConversation()
	feature.activeConv = feature.assistantConvID()
	feature.tab = tabChat
	feature.reloadChat()
	if feature.activeConv != feature.assistantConvID() {
		t.Fatalf("activeConv = %q，设备会话被 reloadChat 清掉了", feature.activeConv)
	}

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat-enter", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头会话不可用: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	feature.setInputText("你好")
	ed := feature.input.GetEditor()
	if ed == nil {
		t.Fatal("输入框没有编辑器")
	}
	ed.MoveTo(utf8.RuneCountInString("你好"), false)
	// 这一帧记下「上一帧文本」快照。
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	// 平台的 Enter：换行直接写进编辑器，发生在下一帧绘制之前。
	ed.Insert("\n")
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	msgs, err := feature.chat.Messages(feature.assistantConvID(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Text != "你好" {
		t.Fatalf("Enter 没有发送消息，库里是 %+v", msgs)
	}
	if got := feature.inputText(); got != "" {
		t.Fatalf("发送后输入框没清空，剩 %q", got)
	}

	// Ctrl+Enter 是「真换行」：不发送，输入框里只多一个换行。
	//
	// 这段只在 Primary == Control 的平台有意义：macOS 的 ui.Primary 是 Command，
	// 应用注册的快捷键是 Cmd+Enter，无头会话送 Ctrl+Enter 既匹配不上快捷键、
	// 平台文本系统也不会补换行，断言必然失败（macos-15 门禁挂在这里）。
	// macOS 上要用 Cmd+Enter 才有对应行为，彻底做成平台感知后再恢复——
	// fixdoc/2026-12-11-macOS下CtrlEnter换行断言失败.md。
	if runtime.GOOS == "darwin" {
		t.Skip("macOS 的 Primary 修饰键是 Command，Ctrl+Enter 无对应行为")
	}
	feature.setInputText("第二行")
	ed.MoveTo(utf8.RuneCountInString("第二行"), false)
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Keys("ctrl+enter"); err != nil {
		t.Fatalf("Ctrl+Enter: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if got := feature.inputText(); got != "第二行\n" {
		t.Fatalf("Ctrl+Enter 后输入框 = %q，want %q", got, "第二行\n")
	}
	if msgs, err := feature.chat.Messages(feature.assistantConvID(), 10); err != nil {
		t.Fatal(err)
	} else if len(msgs) != 1 {
		t.Fatalf("Ctrl+Enter 不该发送消息，库里变成 %d 条", len(msgs))
	}
}

// Enter 在 TextArea 里表现为「文本多了一个换行」：识别它并返回换行所在下标。
func TestEnterSendAt(t *testing.T) {
	cases := []struct {
		before, now string
		point       int
		ok          bool
	}{
		{"在吗", "在吗\n", 6, true},       // 末尾回车
		{"", "\n", 0, true},            // 空框回车（sendChat 会忽略）
		{"ab", "a\nb", 1, true},        // 光标在中间回车
		{"a\nb", "a\nb\n", 3, true},    // 多行文本末回车
		{"", "a\nb", 0, false},         // 粘贴多行，不发送
		{"ab", "ab", 0, false},         // 没有变化
		{"ab", "abc", 0, false},        // 普通输入
	}
	for _, tc := range cases {
		point, ok := enterSendAt(tc.before, tc.now)
		if ok != tc.ok || point != tc.point {
			t.Fatalf("enterSendAt(%q, %q) = %d/%v, want %d/%v", tc.before, tc.now, point, ok, tc.point, tc.ok)
		}
	}
}

// 点联系人必须落到「消息」页并真的有一条会话：会话列表只从库里读，
// 不先落空会话的话 reloadChat 会把 activeConv 清掉（历史 bug）。
func TestStartConversationCreatesEmptyConversation(t *testing.T) {
	const self = "SELF0000000000AA"
	const peer = "PEER0000000000BB"
	store := openTestStore(t, self)
	f := &Feature{ident: Identity{NodeID: self}, chat: store}

	f.startConversation(peer)

	if f.tab != tabChat {
		t.Fatalf("tab = %d, want tabChat", f.tab)
	}
	want := DirectConvID(self, peer)
	if f.activeConv != want {
		t.Fatalf("activeConv = %q, want %q", f.activeConv, want)
	}
	convs, err := store.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	if len(convs) != 1 || convs[0].ID != want {
		t.Fatalf("conversations = %+v, want one %q", convs, want)
	}
	if convs[0].Kind != ConvKindDirect {
		t.Fatalf("kind = %q, want %q", convs[0].Kind, ConvKindDirect)
	}
	if convs[0].Title == "" {
		t.Fatal("empty conversation should carry a title")
	}
	// activeConv 不能被 reloadChat 清掉，否则界面又回到「选择左侧会话」。
	if f.activeConv == "" {
		t.Fatal("reloadChat cleared activeConv")
	}

	// 再点一次不能重复建会话，也不能改掉已有标题。
	f.startConversation(peer)
	convs, err = store.Conversations()
	if err != nil || len(convs) != 1 {
		t.Fatalf("second click = %+v / %v", convs, err)
	}
}

// 自己点自己（或空 ID）不应建会话。
func TestStartConversationIgnoresSelf(t *testing.T) {
	const self = "SELF0000000000AA"
	store := openTestStore(t, self)
	f := &Feature{ident: Identity{NodeID: self}, chat: store}

	f.startConversation(self)
	f.startConversation("")

	if f.activeConv != "" {
		t.Fatalf("activeConv = %q, want empty", f.activeConv)
	}
	if convs, err := store.Conversations(); err != nil || len(convs) != 0 {
		t.Fatalf("conversations = %+v / %v", convs, err)
	}
}
