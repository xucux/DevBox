package lanchat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

// 撤销只改标记：消息还在、正文不丢（界面负责不渲染），会话预览换成撤回提示。
func TestChatStoreRevokeMessage(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	now := time.Now()
	msgs := []Message{
		{ID: "m1", ConvID: convID, From: "self", To: "peer", Kind: MsgKindText, Text: "第一条", TS: now.Add(-2 * time.Minute), State: MsgStateSent},
		{ID: "m2", ConvID: convID, From: "self", To: "peer", Kind: MsgKindText, Text: "最后一条", TS: now.Add(-time.Minute), State: MsgStateSent},
	}
	for _, msg := range msgs {
		if _, err := store.SaveMessage(msg, false); err != nil {
			t.Fatal(err)
		}
	}

	// 撤的不是最后一条：预览必须保持最新那条。
	revoked, changed, err := store.RevokeMessage("m1")
	if err != nil || !changed {
		t.Fatalf("revoke m1 = %v/%v", changed, err)
	}
	if !revoked.Revoked || revoked.Text != "第一条" {
		t.Fatalf("revoked message = %+v", revoked)
	}
	convs, err := store.Conversations()
	if err != nil || len(convs) != 1 {
		t.Fatalf("conversations = %+v, %v", convs, err)
	}
	if convs[0].LastText != "最后一条" {
		t.Fatalf("lastText = %q, want 最后一条", convs[0].LastText)
	}

	// 撤最后一条：预览改成撤回提示。
	if _, changed, err := store.RevokeMessage("m2"); err != nil || !changed {
		t.Fatalf("revoke m2 = %v/%v", changed, err)
	}
	convs, _ = store.Conversations()
	if convs[0].LastText != previewRevoked {
		t.Fatalf("lastText = %q, want %q", convs[0].LastText, previewRevoked)
	}

	// 重复撤销：幂等，不报错也不再报告变化。
	if _, changed, err := store.RevokeMessage("m2"); err != nil || changed {
		t.Fatalf("revoke again = %v/%v", changed, err)
	}
	// 不存在的消息：静默忽略。
	if _, changed, err := store.RevokeMessage("nope"); err != nil || changed {
		t.Fatalf("revoke missing = %v/%v", changed, err)
	}

	stored, err := store.Messages(convID, 10)
	if err != nil || len(stored) != 2 {
		t.Fatalf("messages = %+v, %v", stored, err)
	}
	for _, msg := range stored {
		if !msg.Revoked {
			t.Fatalf("message %s 未标记撤销", msg.ID)
		}
	}
}

// 离线同步里的撤销：控制消息经 dm 记录到达，只改标记，不新增消息。
func TestApplySyncRevokeDirect(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	msg := Message{
		ID: "m1", ConvID: convID, From: "peer", To: "self",
		Kind: MsgKindText, Text: "会被撤回", TS: time.Now().Add(-time.Minute), State: MsgStateReceive,
	}
	if _, err := store.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}

	ctrl := Message{
		ID: "c1", ConvID: convID, From: "peer", To: "self",
		Kind: MsgKindRevoked, Text: "m1", TS: time.Now(), State: MsgStateReceive,
	}
	payload, err := json.Marshal(ctrl)
	if err != nil {
		t.Fatal(err)
	}
	records := []SyncRecord{{
		Seq: 1, Kind: "dm", Entity: ctrl.ID, Scope: "private:self",
		TS: ctrl.TS.UnixMilli(), Node: ctrl.From, Payload: payload,
	}}
	if _, err := store.ApplySync(records, 1, "self"); err != nil {
		t.Fatal(err)
	}

	stored, err := store.Messages(convID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 {
		t.Fatalf("控制消息被写进了消息表：%+v", stored)
	}
	if !stored[0].Revoked {
		t.Fatal("同步的撤销没有生效")
	}
	convs, _ := store.Conversations()
	if convs[0].LastText != previewRevoked {
		t.Fatalf("lastText = %q", convs[0].LastText)
	}
	if convs[0].Unread != 1 {
		t.Fatalf("撤销不应改未读，unread = %d", convs[0].Unread)
	}
}

// 群同步里的撤销：自己是成员才应用。
func TestApplySyncRevokeGroup(t *testing.T) {
	store := openTestStore(t, "self")
	group := Group{ID: "g1", Name: "测试群", Owner: "self", Members: []string{"self", "peer"}}
	if err := store.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	convID := GroupConvID(group.ID)
	msg := Message{
		ID: "m1", ConvID: convID, From: "peer", Kind: MsgKindText, Text: "群里的话",
		TS: time.Now().Add(-time.Minute), State: MsgStateReceive,
	}
	if _, err := store.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}
	ctrl := Message{ID: "c1", ConvID: convID, From: "peer", Kind: MsgKindRevoked, Text: "m1", TS: time.Now()}
	payload, _ := json.Marshal(ctrl)
	records := []SyncRecord{{Seq: 1, Kind: "gmsg", Entity: ctrl.ID, Scope: "public", Payload: payload}}
	if _, err := store.ApplySync(records, 1, "self"); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Messages(convID, 10)
	if err != nil || len(stored) != 1 || !stored[0].Revoked {
		t.Fatalf("messages = %+v, %v", stored, err)
	}
}

// 只有自己发的、3 分钟内、未撤销的消息才允许撤销。
func TestCanRevoke(t *testing.T) {
	f := &Feature{ident: Identity{NodeID: "self"}}
	now := time.Now()
	cases := []struct {
		name string
		msg  Message
		want bool
	}{
		{"刚发出", Message{From: "self", Kind: MsgKindText, TS: now.Add(-30 * time.Second)}, true},
		{"窗口内", Message{From: "self", Kind: MsgKindText, TS: now.Add(-150 * time.Second)}, true},
		{"超过窗口", Message{From: "self", Kind: MsgKindText, TS: now.Add(-181 * time.Second)}, false},
		{"别人的消息", Message{From: "peer", Kind: MsgKindText, TS: now}, false},
		{"已撤销", Message{From: "self", Kind: MsgKindText, TS: now, Revoked: true}, false},
		{"控制消息", Message{From: "self", Kind: MsgKindRevoked, TS: now}, false},
	}
	for _, c := range cases {
		if got := f.canRevoke(c.msg); got != c.want {
			t.Fatalf("%s: canRevoke = %v, want %v", c.name, got, c.want)
		}
	}
}

// 撤销只能作用于「控制消息声明的发送方」自己发的消息，防止任意节点改别人的记录。
func TestRevokeIgnoresForeignControl(t *testing.T) {
	store := openTestStore(t, "self")
	convID := GroupConvID("g1")
	if err := store.SaveGroup(Group{ID: "g1", Name: "群", Owner: "peerA", Members: []string{"self", "peerA", "peerB"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveMessage(Message{
		ID: "m1", ConvID: convID, From: "peerA", Kind: MsgKindText, Text: "别人的话",
		TS: time.Now(), State: MsgStateReceive,
	}, true); err != nil {
		t.Fatal(err)
	}

	if _, changed, err := store.RevokeMessageBy("m1", "peerB"); err != nil || changed {
		t.Fatalf("peerB 不该撤掉 peerA 的消息：%v/%v", changed, err)
	}
	if _, changed, err := store.RevokeMessage("m1"); err != nil || changed {
		t.Fatalf("本机不该撤掉别人的消息：%v/%v", changed, err)
	}
	if _, changed, err := store.RevokeMessageBy("m1", "peerA"); err != nil || !changed {
		t.Fatalf("本人撤销应生效：%v/%v", changed, err)
	}
}

// 本机撤销：设备会话不经过网络，撤销后消息立刻是撤回态；超时的消息拒绝撤销。
func TestRevokeMessageLocally(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	store := openTestStore(t, "self")
	f := &Feature{ident: Identity{NodeID: "self"}, chat: store, deps: Deps{I18n: i18n}}
	convID := "m:self"
	if err := store.EnsureConversation(Conversation{ID: convID, Kind: ConvKindDevice}); err != nil {
		t.Fatal(err)
	}
	f.activeConv = convID

	fresh := Message{ID: "m1", ConvID: convID, From: "self", Kind: MsgKindText, Text: "手滑", TS: time.Now(), State: MsgStateSent}
	stale := Message{ID: "m2", ConvID: convID, From: "self", Kind: MsgKindText, Text: "四分钟前", TS: time.Now().Add(-4 * time.Minute), State: MsgStateSent}
	for _, msg := range []Message{fresh, stale} {
		if _, err := store.SaveMessage(msg, false); err != nil {
			t.Fatal(err)
		}
	}

	f.revokeMessage(fresh)
	f.revokeMessage(stale)

	stored, err := store.Messages(convID, 10)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Message{}
	for _, msg := range stored {
		byID[msg.ID] = msg
	}
	if !byID["m1"].Revoked {
		t.Fatal("3 分钟内的消息没有被撤销")
	}
	if byID["m2"].Revoked {
		t.Fatal("超过窗口的消息不该被撤销")
	}
}

// 对端收到撤销控制消息：改标记、不增加未读、不插新消息。
func TestHandleMessageAppliesRevoke(t *testing.T) {
	const self = "SELF0000000000AA"
	const peer = "PEER0000000000BB"
	store := openTestStore(t, self)
	f := &Feature{ident: Identity{NodeID: self}, chat: store}
	convID := DirectConvID(self, peer)
	msg := Message{
		ID: "m1", ConvID: convID, From: peer, To: self,
		Kind: MsgKindText, Text: "发错了", TS: time.Now().Add(-time.Minute), State: MsgStateReceive,
	}
	if _, err := store.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}

	f.HandleMessage(Message{
		ID: "c1", ConvID: convID, From: peer, To: self,
		Kind: MsgKindRevoked, Text: "m1", TS: time.Now(), State: MsgStateReceive,
	})

	stored, err := store.Messages(convID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 || !stored[0].Revoked {
		t.Fatalf("messages = %+v", stored)
	}
	convs, _ := store.Conversations()
	if convs[0].Unread != 1 {
		t.Fatalf("撤销不该增加未读，unread = %d", convs[0].Unread)
	}
}

// 待发送附件：移除/清空要顺手删掉粘贴时生成的临时文件。
func TestPendingAttachmentCleanup(t *testing.T) {
	dir := t.TempDir()
	writeTemp := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	temp1 := writeTemp("paste-1.png")
	keep := writeTemp("user-file.txt")
	temp2 := writeTemp("paste-2.png")

	f := &Feature{}
	f.addPending(preparedFile{Path: temp1, Name: "paste-1.png"}, true, true)
	f.addPending(preparedFile{Path: keep, Name: "user-file.txt"}, false, false)
	if len(f.pending) != 2 {
		t.Fatalf("pending = %d, want 2", len(f.pending))
	}

	f.removePending(0)
	if _, err := os.Stat(temp1); !os.IsNotExist(err) {
		t.Fatalf("临时文件没有被删除: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("用户原文件被误删: %v", err)
	}

	f.addPending(preparedFile{Path: temp2, Name: "paste-2.png"}, true, true)
	f.clearPending()
	if len(f.pending) != 0 {
		t.Fatalf("pending = %d, want 0", len(f.pending))
	}
	if _, err := os.Stat(temp2); !os.IsNotExist(err) {
		t.Fatal("clearPending 没有删掉临时文件")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("用户原文件被误删: %v", err)
	}
}
