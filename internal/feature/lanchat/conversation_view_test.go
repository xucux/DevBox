package lanchat

import (
	"fmt"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

func TestConversationTimeUsesCalendarDays(t *testing.T) {
	i18n := mustI18n(t)
	now := time.Date(2026, 1, 1, 0, 3, 0, 0, time.FixedZone("UTC+8", 8*3600))
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{time.Time{}, ""},
		{now.Add(-time.Minute).UTC(), "00:02"},
		{now.Add(-4 * time.Minute), "昨天"},
		{now.AddDate(0, 0, -2), "2025/12/30"},
		{now.AddDate(0, 1, 0), "02/01"},
	} {
		if got := conversationTime(tc.at, now, i18n); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.at, got, tc.want)
		}
	}
	en, err := kit.NewI18n(kit.LangEN)
	if err != nil {
		t.Fatal(err)
	}
	if got := conversationTime(now.Add(-4*time.Minute), now, en); got != "Yesterday" {
		t.Fatalf("yesterday = %q", got)
	}
}

func TestConversationNavigationKeepsSelectedPeer(t *testing.T) {
	f, session := openChatPage(t, "第一段对话")
	first := f.activeConv
	now := time.Now()
	peerID := func(i int) string { return fmt.Sprintf("peer-%02d", i) }
	convID := func(i int) string { return DirectConvID(f.ident.NodeID, peerID(i)) }
	save := func(i, minute int) {
		t.Helper()
		m := Message{
			ID: fmt.Sprintf("extra-%d", minute), ConvID: convID(i), From: peerID(i), To: f.ident.NodeID,
			FromNick: fmt.Sprintf("伙伴%02d", i), Kind: MsgKindText, Text: fmt.Sprintf("第%d条记录", minute),
			TS: now.Add(time.Duration(minute) * time.Minute), State: MsgStateReceive,
		}
		if _, err := f.chat.SaveMessage(m, true); err != nil {
			t.Fatal(err)
		}
	}
	render := func() {
		t.Helper()
		for i := 0; i < 4; i++ {
			if err := session.Frame(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 1; i <= 25; i++ {
		save(i, i)
	}
	f.reloadChat()
	render()
	if f.activeConv != first || f.convList.Selected() != 25 {
		t.Fatalf("列表重排后跳到了其他会话: %q / %d", f.activeConv, f.convList.Selected())
	}
	if err := session.ClickLabel("伙伴01"); err != nil {
		t.Fatal(err)
	}
	render()
	if f.activeConv != convID(1) || !session.HasText("第1条记录") {
		t.Fatalf("未能打开伙伴01: %q", f.activeConv)
	}
	if err := session.Keys("home"); err != nil {
		t.Fatal(err)
	}
	render()
	if f.activeConv != convID(25) || f.conversations[0].Unread != 0 {
		t.Fatalf("键盘导航没有选中首个会话: %q", f.activeConv)
	}
	save(2, 26)
	f.reloadChat()
	render()
	if f.activeConv != convID(25) || f.convList.Selected() != 1 || f.conversations[0].Unread != 2 {
		t.Fatal("新消息改变了当前会话或误清了未读")
	}
	if err := session.ClickLabel("发起聊天"); err != nil {
		t.Fatal(err)
	}
	render()
	if f.tab != tabContacts || f.contactsTab != contactsTabFriends {
		t.Fatal("发起聊天未进入好友页")
	}
}

func TestGroupHeaderAndAnnouncement(t *testing.T) {
	f, session := openGroupChatPage(t)
	group, ok := f.groupForConv(f.activeConv)
	if !ok {
		t.Fatal("测试群不存在")
	}
	group.Announcement = "周五下午三点一起看设计稿"
	group.Rev++
	if err := f.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	f.reloadChat()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if session.HasText(f.deps.I18n.T("lanchat.chat.unknownPeer")) || !session.HasText(group.Announcement) {
		t.Fatal("群聊中应展示群公告，不能显示私聊离线提示")
	}
	for _, key := range []string{"lanchat.group.announcementCollapse", "lanchat.group.announcementExpand"} {
		if err := session.ClickLabel(f.deps.I18n.T(key)); err != nil {
			t.Fatal(err)
		}
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		collapsed := key == "lanchat.group.announcementCollapse"
		if f.annCollapsed[group.ID] != collapsed || session.HasText(group.Announcement) == collapsed {
			t.Fatalf("公告切换失败: %s", key)
		}
	}
}

// 粘贴多个文件后删除首行附件，不能打断后面几行的绘制。
func TestPendingAttachmentRemoveWhileDrawing(t *testing.T) {
	f, s := openChatPage(t, "附件预览")
	for i := 0; i < maxChatPickFiles; i++ {
		f.addPending(preparedFile{Name: fmt.Sprintf("第%02d个文件-界面验收用例和录屏.zip", i), Size: 10000}, false, false)
	}
	for range 3 {
		if err := s.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	label := f.deps.I18n.T("lanchat.pending.remove")
	for _, hit := range s.Snapshot().Hits {
		if hit.Label != label {
			continue
		}
		b := hit.Bounds
		if err := s.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
			t.Fatal(err)
		}
		if err := s.Frame(); err != nil {
			t.Fatal(err)
		}
		if len(f.pending) != maxChatPickFiles-1 || f.pending[0].item.Name != "第01个文件-界面验收用例和录屏.zip" {
			t.Fatal("待发送附件移除错位")
		}
		if _, ok := s.Hit(f.deps.I18n.T("lanchat.chat.send")); !ok {
			t.Fatal("待发送栏遮挡了发送按钮")
		}
		return
	}
	t.Fatal("未找到移除附件按钮")
}
