package lanchat

import (
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// 只有附件、没有文本时点发送：网络不可用就保留附件并提示，不能「点一下图就没了」。
func TestSendChatKeepsPendingWhenEngineMissing(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	const self = "SELF0000000000AA"
	const peer = "PEER0000000000BB"
	store := openTestStore(t, self)
	convID := DirectConvID(self, peer)
	if err := store.EnsureConversation(Conversation{ID: convID, Kind: ConvKindDirect}); err != nil {
		t.Fatal(err)
	}
	f := &Feature{ident: Identity{NodeID: self}, chat: store, deps: Deps{I18n: i18n}}
	f.activeConv = convID
	f.pending = []pendingAttachment{{item: preparedFile{Name: "截图.png", Size: 1024}}}

	f.sendChat()

	if len(f.pending) != 1 {
		t.Fatalf("网络不可用时不该丢掉待发送附件，pending = %d", len(f.pending))
	}
	if f.toaster.Len() == 0 {
		t.Fatal("应弹出 toast 提示先在设置里开启局域网聊天")
	}
}

// 没有文本也没有附件时回车：什么都不该发生。
func TestSendChatIgnoresEmptyInput(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	const self = "SELF0000000000AA"
	store := openTestStore(t, self)
	convID := DirectConvID(self, "PEER0000000000BB")
	if err := store.EnsureConversation(Conversation{ID: convID, Kind: ConvKindDirect}); err != nil {
		t.Fatal(err)
	}
	f := &Feature{ident: Identity{NodeID: self}, chat: store, deps: Deps{I18n: i18n}}
	f.activeConv = convID

	f.sendChat()

	if f.toaster.Len() != 0 {
		t.Fatal("空输入不该弹出错误 toast")
	}
	messages, err := store.Messages(convID, 10)
	if err != nil || len(messages) != 0 {
		t.Fatalf("空输入不该产生消息：%+v / %v", messages, err)
	}
}
