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
