package lanchat

import (
	"path/filepath"
	"testing"
	"time"

	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestNotifyIncomingWhenUnfocused(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	flashes := 0
	f := New(Deps{
		I18n:         i18n,
		WindowHidden: func() bool { return false },
		WindowFocused: func() bool {
			return false
		},
		RequestAttention: func() { flashes++ },
	})
	f.ident.NodeID = "self"
	f.systemNotify.Store(true)
	var title, body, convID string
	f.SetNotifier(func(t, b, c string) { title, body, convID = t, b, c })

	f.notifyIncoming(Message{
		ID: "m1", ConvID: "d:self:peer", From: "peer", FromNick: "小林",
		Kind: MsgKindText, Text: "在吗", TS: time.Now(),
	})
	if title == "" || body != "在吗" {
		t.Fatalf("notification = %q / %q", title, body)
	}
	if convID != "d:self:peer" {
		t.Fatalf("notification convID = %q", convID)
	}
	if flashes != 1 {
		t.Fatalf("taskbar flashes = %d, want 1", flashes)
	}
}

// 系统弹窗通知默认关闭：窗口不在前台时只闪任务栏，不调用系统通知回调。
func TestNotifyIncomingSystemNotifyOffByDefault(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	notified, flashes := false, 0
	f := New(Deps{
		I18n:             i18n,
		WindowHidden:     func() bool { return false },
		WindowFocused:    func() bool { return false },
		RequestAttention: func() { flashes++ },
	})
	f.ident.NodeID = "self"
	f.SetNotifier(func(string, string, string) { notified = true })

	f.notifyIncoming(Message{
		ID: "m1", ConvID: "d:self:peer", From: "peer", FromNick: "小林",
		Kind: MsgKindText, Text: "在吗", TS: time.Now(),
	})
	if notified {
		t.Fatal("system notification must be off by default")
	}
	if flashes != 1 {
		t.Fatalf("taskbar flashes = %d, want 1", flashes)
	}
}

func TestNotifyIncomingSkipsWhenFocused(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	notified, flashes := false, 0
	f := New(Deps{
		I18n:             i18n,
		WindowHidden:     func() bool { return false },
		WindowFocused:    func() bool { return true },
		RequestAttention: func() { flashes++ },
	})
	f.ident.NodeID = "self"
	f.SetNotifier(func(string, string, string) { notified = true })

	f.notifyIncoming(Message{ID: "m1", From: "peer", Kind: MsgKindText, Text: "在吗"})
	if notified || flashes != 0 {
		t.Fatalf("focused window should not notify (notified=%v, flashes=%d)", notified, flashes)
	}
}

// incoming 构造一条发给本机的文本消息。
func incoming(convID, id string) Message {
	return Message{
		ID: id, ConvID: convID,
		From: "peer", FromNick: "peer-nick",
		To: "self", Kind: MsgKindText, Text: "hello",
		TS: time.Now(), State: MsgStateReceive,
	}
}

func TestReloadChatFiresUnreadChangedOnlyOnChange(t *testing.T) {
	db, err := corestore.Open(filepath.Join(t.TempDir(), "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	f := New(Deps{})
	f.chat = NewChatStore(db, "self")
	var got []int
	f.SetUnreadChanged(func(n int) { got = append(got, n) })

	convID := DirectConvID("self", "peer")
	if _, err := f.chat.SaveMessage(incoming(convID, "m1"), true); err != nil {
		t.Fatal(err)
	}

	f.reloadChat()
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf("callbacks = %v, want [1]", got)
	}
	// 未读数没有变化时不应重复触发。
	f.reloadChat()
	if len(got) != 1 {
		t.Fatalf("callbacks after no-op reload = %v", got)
	}

	if err := f.chat.MarkRead(convID); err != nil {
		t.Fatal(err)
	}
	f.reloadChat()
	if len(got) != 2 || got[1] != 0 {
		t.Fatalf("callbacks after read = %v, want [1 0]", got)
	}
}

func TestViewingConversationRequiresVisibleChatTab(t *testing.T) {
	f := New(Deps{})
	f.activeConv = "c1"
	f.tab = tabChat
	f.visible = true
	if !f.viewingConversation("c1") {
		t.Fatal("visible chat tab with the same conversation should count as viewing")
	}
	if f.viewingConversation("c2") {
		t.Fatal("another conversation must not count as viewing")
	}

	f.visible = false
	if f.viewingConversation("c1") {
		t.Fatal("hidden page must not count as viewing")
	}

	f.visible = true
	f.tab = tabSettings
	if f.viewingConversation("c1") {
		t.Fatal("settings tab must not count as viewing")
	}

	f.tab = tabChat
	f.windowHidden = func() bool { return true }
	if f.viewingConversation("c1") {
		t.Fatal("hidden window must not count as viewing")
	}

	f.windowHidden = nil
	f.windowFocused = func() bool { return false }
	if f.viewingConversation("c1") {
		t.Fatal("unfocused window must not count as viewing")
	}
}

func TestHandleMessageDoesNotMarkReadWhenPageHidden(t *testing.T) {
	store := openTestStore(t, "self")
	f := New(Deps{})
	f.chat = store
	f.ident.NodeID = "self"
	convID := DirectConvID("self", "peer")
	f.tab = tabChat
	f.activeConv = convID
	f.visible = false // 用户已切到别的功能页

	f.HandleMessage(incoming(convID, "m1"))

	convs, err := store.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	if len(convs) != 1 || convs[0].Unread != 1 {
		t.Fatalf("conversations = %+v, want unread 1", convs)
	}
}

func TestHandleMessageMarksReadWhenViewing(t *testing.T) {
	store := openTestStore(t, "self")
	f := New(Deps{})
	f.chat = store
	f.ident.NodeID = "self"
	convID := DirectConvID("self", "peer")
	f.tab = tabChat
	f.activeConv = convID
	f.visible = true

	f.HandleMessage(incoming(convID, "m1"))

	convs, err := store.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	if len(convs) != 1 || convs[0].Unread != 0 {
		t.Fatalf("conversations = %+v, want unread 0", convs)
	}
}

func TestAcknowledgeVisibleConversationClearsUnread(t *testing.T) {
	store := openTestStore(t, "self")
	f := New(Deps{})
	f.chat = store
	convID := DirectConvID("self", "peer")
	if _, err := store.SaveMessage(incoming(convID, "m1"), true); err != nil {
		t.Fatal(err)
	}
	f.reloadChat()
	if f.convUnread(convID) != 1 {
		t.Fatalf("unread before acknowledge = %d", f.convUnread(convID))
	}

	f.tab = tabChat
	f.activeConv = convID
	f.visible = true
	// 失焦时即使停在会话里也不清未读，否则提醒会被吞掉。
	f.windowFocused = func() bool { return false }
	f.acknowledgeVisibleConversation()
	if got := f.convUnread(convID); got != 1 {
		t.Fatalf("unread while unfocused = %d, want 1", got)
	}

	f.windowFocused = func() bool { return true }
	f.acknowledgeVisibleConversation()

	if got := f.convUnread(convID); got != 0 {
		t.Fatalf("unread after acknowledge = %d", got)
	}
	convs, err := store.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	if len(convs) != 1 || convs[0].Unread != 0 {
		t.Fatalf("conversations = %+v, want unread 0", convs)
	}
}
