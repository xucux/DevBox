package lanchat

import (
	"testing"
	"time"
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

// Enter 在 TextArea 里表现为「文本多了一个换行」：识别它并返回去掉换行的文本。
func TestEnterSendText(t *testing.T) {
	cases := []struct {
		before, now string
		want        string
		ok          bool
	}{
		{"在吗", "在吗\n", "在吗", true},       // 末尾回车
		{"", "\n", "", true},             // 空框回车（sendChat 会忽略）
		{"ab", "a\nb", "ab", true},       // 光标在中间回车
		{"a\nb", "a\nb\n", "a\nb", true}, // 多行文本末回车
		{"", "a\nb", "", false},          // 粘贴多行，不发送
		{"ab", "ab", "", false},          // 没有变化
		{"ab", "abc", "", false},         // 普通输入
	}
	for _, tc := range cases {
		got, ok := enterSendText(tc.before, tc.now)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("enterSendText(%q, %q) = %q/%v, want %q/%v", tc.before, tc.now, got, ok, tc.want, tc.ok)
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
