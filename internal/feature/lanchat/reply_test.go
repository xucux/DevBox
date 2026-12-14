package lanchat

import (
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

func TestReplyPreviewAndMeta(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n})
	f.ident.NodeID = "self"

	long := Message{ID: "m1", From: "peer", FromNick: "小林", Kind: MsgKindText,
		Text: strings.Repeat("很", 150)}
	f.startReply(long)
	if f.replyTo == nil {
		t.Fatal("replyTo was not set")
	}
	id, nick, text := f.replyMeta()
	if id != "m1" || nick != "小林" {
		t.Fatalf("reply meta = %q/%q", id, nick)
	}
	if got := len([]rune(text)); got != 121 {
		t.Fatalf("preview length = %d, want 120 + ellipsis", got)
	}

	image := Message{ID: "m2", Kind: MsgKindImage, File: &FileMeta{Name: "a.png"}}
	if got := f.replyPreview(image); got != "图片" {
		t.Fatalf("image preview = %q", got)
	}
	file := Message{ID: "m3", Kind: MsgKindFile, File: &FileMeta{Name: "报告.pdf"}}
	if got := f.replyPreview(file); got != "报告.pdf" {
		t.Fatalf("file preview = %q", got)
	}
	empty := Message{ID: "m4", Kind: MsgKindText}
	if got := f.replyPreview(empty); got != "（空消息）" {
		t.Fatalf("empty preview = %q", got)
	}
}

// 引用块的发送人名绝不能带本机备注：备注随消息上网络就是泄露通讯录。
func TestReplyMetaOmitsLocalAlias(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n})
	f.ident.NodeID = "self"
	f.cfg.Nickname = "本机主人"
	f.cfg.Aliases = map[string]string{"peer": "阿林"}

	f.startReply(Message{ID: "m1", From: "peer", FromNick: "小林", Kind: MsgKindText, Text: "hi"})
	if _, nick, _ := f.replyMeta(); nick != "小林" {
		t.Fatalf("reply wire nick = %q, want 对方公开昵称 小林", nick)
	}
	if !f.focusComposer {
		t.Fatal("引用后应请求把焦点送进输入框")
	}

	// 引用自己的消息时，网络上应该是自己的公开昵称，而不是「我」。
	f.startReply(Message{ID: "m2", From: "self", Kind: MsgKindText, Text: "mine"})
	if _, nick, _ := f.replyMeta(); nick != "本机主人" {
		t.Fatalf("self reply wire nick = %q, want 本机主人", nick)
	}
}

// 本机显示引用块时仍要还原备注：备注只在本机生效。
func TestReplyQuoteNameUsesLocalAlias(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n})
	f.ident.NodeID = "self"
	f.cfg.Aliases = map[string]string{"peer": "阿林"}
	f.messages = []Message{{ID: "m1", From: "peer", FromNick: "小林", Kind: MsgKindText, Text: "hi"}}

	reply := Message{ReplyToID: "m1", ReplyToNick: "小林", ReplyToText: "hi"}
	if got := f.replyQuoteName(reply); got != "阿林" {
		t.Fatalf("replyQuoteName = %q, want 阿林", got)
	}
	// 原消息不在内存时退回随消息携带的昵称。
	reply.ReplyToID = "gone"
	if got := f.replyQuoteName(reply); got != "小林" {
		t.Fatalf("replyQuoteName fallback = %q, want 小林", got)
	}
}

func TestMessageReplyFieldsPersist(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	msg := incoming(convID, "m1")
	msg.ReplyToID = "root"
	msg.ReplyToNick = "小林"
	msg.ReplyToText = "原消息"
	if _, err := store.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}
	messages, err := store.Messages(convID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 {
		t.Fatalf("messages = %d", len(messages))
	}
	got := messages[0]
	if got.ReplyToID != "root" || got.ReplyToNick != "小林" || got.ReplyToText != "原消息" {
		t.Fatalf("reply fields = %+v", got)
	}
}
