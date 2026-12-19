package lanchat

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
)

func TestChatHeaderHeightMatchesNavTab(t *testing.T) {
	if chatHeaderHeight != 50 {
		t.Fatalf("chatHeaderHeight = %v, want 50 (与顶部标签栏同高)", chatHeaderHeight)
	}
}

func TestChatStoreHideAndClearConversations(t *testing.T) {
	store := openTestStore(t, "self")
	now := time.Now()
	convA := DirectConvID("self", "peer-a")
	convB := DirectConvID("self", "peer-b")
	for _, msg := range []Message{
		{ID: "a1", ConvID: convA, From: "peer-a", To: "self", Kind: MsgKindText, Text: "a1", TS: now, State: MsgStateReceive},
		{ID: "a2", ConvID: convA, From: "peer-a", To: "self", Kind: MsgKindText, Text: "a2", TS: now.Add(time.Second), State: MsgStateReceive},
		{ID: "b1", ConvID: convB, From: "peer-b", To: "self", Kind: MsgKindText, Text: "b1", TS: now.Add(2 * time.Second), State: MsgStateReceive},
	} {
		if _, err := store.SaveMessage(msg, true); err != nil {
			t.Fatal(err)
		}
	}
	group := Group{ID: "g1", Name: "保留群", Owner: "self", Members: []string{"self", "peer-a"}}
	if err := store.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	findConv := func(id string) (Conversation, bool) {
		t.Helper()
		convs, err := store.Conversations()
		if err != nil {
			t.Fatal(err)
		}
		for _, conv := range convs {
			if conv.ID == id {
				return conv, true
			}
		}
		return Conversation{}, false
	}

	// 隐藏会话：打 Hidden 标记并清未读，消息与 msgids 索引必须保留。
	if err := store.HideConversation(convA); err != nil {
		t.Fatal(err)
	}
	conv, ok := findConv(convA)
	if !ok {
		t.Fatal("隐藏后会话项被误删")
	}
	if !conv.Hidden || conv.Unread != 0 || conv.Mentions != 0 {
		t.Fatalf("隐藏后的会话项 = %+v，想要 Hidden=true 且未读归零", conv)
	}
	if msgs, err := store.Messages(convA, 10); err != nil || len(msgs) != 2 {
		t.Fatalf("隐藏会话后历史消息丢失: %+v, %v", msgs, err)
	}
	if _, ok, err := store.MessageByID("a1"); err != nil || !ok {
		t.Fatalf("隐藏会话后 msgids 索引丢失: ok=%v err=%v", ok, err)
	}
	if convB, ok := findConv(convB); !ok || convB.Hidden {
		t.Fatalf("误隐藏了其它会话: %+v ok=%v", convB, ok)
	}
	if msgs, _ := store.Messages(convB, 10); len(msgs) != 1 {
		t.Fatalf("误删了其它会话的消息: %+v", msgs)
	}
	if _, ok, err := store.Group("g1"); err != nil || !ok {
		t.Fatalf("隐藏会话误删了群资料: ok=%v err=%v", ok, err)
	}

	// 从联系人/群聊入口重新打开：清除隐藏，旧历史还在。
	if err := store.UnhideConversation(convA); err != nil {
		t.Fatal(err)
	}
	if conv, _ = findConv(convA); conv.Hidden {
		t.Fatal("重新打开后仍带隐藏标记")
	}
	if msgs, _ := store.Messages(convA, 10); len(msgs) != 2 {
		t.Fatalf("重新打开后历史不完整: %+v", msgs)
	}

	// 隐藏后收到新消息：会话自动回到列表，旧历史与新消息都在，未读从 0 起算。
	if err := store.HideConversation(convA); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveMessage(Message{
		ID: "a3", ConvID: convA, From: "peer-a", To: "self", Kind: MsgKindText, Text: "回来了",
		TS: now.Add(3 * time.Second), State: MsgStateReceive,
	}, true); err != nil {
		t.Fatal(err)
	}
	conv, _ = findConv(convA)
	if conv.Hidden || conv.Unread != 1 {
		t.Fatalf("新消息未恢复会话: %+v", conv)
	}
	if msgs, _ := store.Messages(convA, 10); len(msgs) != 3 {
		t.Fatalf("新消息到来后旧历史丢失: %+v", msgs)
	}

	if err := store.ClearConversations(); err != nil {
		t.Fatal(err)
	}
	if convs, err := store.Conversations(); err != nil || len(convs) != 0 {
		t.Fatalf("清空后仍有会话: %+v, %v", convs, err)
	}
	if msgs, _ := store.Messages(convB, 10); len(msgs) != 0 {
		t.Fatalf("清空后仍有消息: %+v", msgs)
	}
	if _, ok, err := store.MessageByID("b1"); err != nil || ok {
		t.Fatalf("清空后 msgids 索引未清: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.Group("g1"); err != nil || !ok {
		t.Fatalf("清空会话误删了群资料: ok=%v err=%v", ok, err)
	}
}

// 隐藏的会话不出现在 H5 的最近会话列表；重新打开后恢复。
func TestH5ConversationsSkipHidden(t *testing.T) {
	i18n := mustI18n(t)
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	f.loaded = true
	f.ident = Identity{NodeID: "self"}
	f.cfg = DefaultConfig()
	f.chat = NewChatStore(db, "self")

	convID := DirectConvID("self", "peer")
	if _, err := f.chat.SaveMessage(Message{
		ID: "h1", ConvID: convID, From: "peer", FromNick: "小林", To: "self",
		Kind: MsgKindText, Text: "手机端", TS: time.Now(), State: MsgStateReceive,
	}, true); err != nil {
		t.Fatal(err)
	}
	if err := f.chat.HideConversation(convID); err != nil {
		t.Fatal(err)
	}
	has := func() bool {
		list, err := f.h5Conversations()
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range list {
			if item.ID == convID {
				return true
			}
		}
		return false
	}
	if has() {
		t.Fatal("隐藏会话仍出现在 H5 最近会话列表")
	}
	if err := f.chat.UnhideConversation(convID); err != nil {
		t.Fatal(err)
	}
	if !has() {
		t.Fatal("重新打开后 H5 列表未恢复会话")
	}
}

func TestMuteConfigRoundTrip(t *testing.T) {
	root := t.TempDir()
	cfg := DefaultConfig()
	cfg.MuteAll = true
	cfg.MutePeers = []string{" p1 ", "p1", "", "p2"}
	cfg.MuteGroups = []string{"g1", "g1", " "}
	if err := SaveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.MuteAll {
		t.Fatal("全局免打扰未保存")
	}
	if len(loaded.MutePeers) != 2 || loaded.MutePeers[0] != "p1" || loaded.MutePeers[1] != "p2" {
		t.Fatalf("免打扰人名单 = %#v", loaded.MutePeers)
	}
	if len(loaded.MuteGroups) != 1 || loaded.MuteGroups[0] != "g1" {
		t.Fatalf("免打扰群名单 = %#v", loaded.MuteGroups)
	}
}

// rightClickConversationTitle 右键左侧会话行标题（取最靠左的那份文字，避开消息区同名的发送人）。
func rightClickConversationTitle(t *testing.T, session *headless.Session, title string) {
	t.Helper()
	var target gfx.Text
	found := false
	for _, text := range session.Snapshot().Texts {
		if text.Value != title {
			continue
		}
		if !found || text.Bounds.X < target.Bounds.X {
			target, found = text, true
		}
	}
	if !found {
		t.Skipf("快照里找不到会话标题 %q", title)
	}
	if err := session.RightClick(target.Bounds.X+target.Bounds.Width/2, target.Bounds.Y+target.Bounds.Height/2); err != nil {
		t.Fatalf("右键会话行: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConversationContextMenuDeletesConversation(t *testing.T) {
	f, session := openChatPage(t, "待删除会话")
	if !session.HasText("小林") {
		t.Skip("无头渲染不可用")
	}
	convID := f.activeConv
	rightClickConversationTitle(t, session, "小林")
	if !session.HasText("删除会话") || !session.HasText("清空最近聊天记录") {
		t.Fatal("会话右键菜单缺少 删除会话 / 清空最近聊天记录")
	}
	if err := session.ClickLabel("删除会话"); err != nil {
		t.Fatalf("点击删除会话: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.conversations) != 0 || f.activeConv != "" {
		t.Fatalf("删除后仍有会话: %+v active=%q", f.conversations, f.activeConv)
	}
	// 删除会话只是从最近列表移除（隐藏）：历史消息仍保留，可从联系人重新打开。
	if msgs, err := f.chat.Messages(convID, 10); err != nil || len(msgs) != 1 {
		t.Fatalf("删除会话后历史消息丢失: %+v, %v", msgs, err)
	}
	if !session.HasText(f.deps.I18n.T("lanchat.conv.deletedKept")) {
		t.Fatal("删除会话后缺少聊天记录保留提示")
	}
	if len(f.allConversations) != 1 || !f.allConversations[0].Hidden {
		t.Fatalf("隐藏标记未落到会话项: %+v", f.allConversations)
	}
	if !session.HasText(f.deps.I18n.T("lanchat.chat.emptyConversations")) {
		t.Fatal("删除后列表未显示空态")
	}
	// 重新从联系人进入：会话恢复显示，旧历史可见。
	f.startConversation("peer-node")
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if f.activeConv != convID || len(f.conversations) != 1 {
		t.Fatalf("重新打开后会话未恢复: active=%q convs=%+v", f.activeConv, f.conversations)
	}
	if !session.HasText("待删除会话") {
		t.Fatal("重新打开后历史消息未显示")
	}
}

func TestConversationContextMenuClearAllNeedsConfirm(t *testing.T) {
	f, session := openChatPage(t, "会话一")
	if !session.HasText("小林") {
		t.Skip("无头渲染不可用")
	}
	conv2 := DirectConvID("self-node", "peer-two")
	if _, err := f.chat.SaveMessage(Message{
		ID: "m2", ConvID: conv2, From: "peer-two", FromNick: "阿二", To: "self-node",
		Kind: MsgKindText, Text: "会话二", TS: time.Now().Add(time.Minute), State: MsgStateReceive,
	}, true); err != nil {
		t.Fatal(err)
	}
	group := Group{ID: "g1", Name: "保留群", Owner: "self-node", Members: []string{"self-node", "peer-node"}}
	if err := f.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	f.reloadChat()
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	rightClickConversationTitle(t, session, "小林")
	if err := session.ClickLabel("清空最近聊天记录"); err != nil {
		t.Fatalf("点击清空最近聊天记录: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !f.clearConvOpen {
		t.Fatal("清空操作应弹出确认框")
	}
	if err := session.ClickLabel("确认清空"); err != nil {
		t.Fatalf("点击确认清空: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if f.clearConvOpen || len(f.conversations) != 0 || f.activeConv != "" {
		t.Fatalf("清空后状态残留: open=%v convs=%+v active=%q", f.clearConvOpen, f.conversations, f.activeConv)
	}
	if msgs, _ := f.chat.Messages(conv2, 10); len(msgs) != 0 {
		t.Fatalf("清空后仍有消息: %+v", msgs)
	}
	if _, ok, err := f.chat.Group("g1"); err != nil || !ok {
		t.Fatalf("清空误删群资料: ok=%v err=%v", ok, err)
	}
}

func TestMuteSuppressesNotificationsButKeepsUnread(t *testing.T) {
	i18n := mustI18n(t)
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	f.loaded = true
	f.ident = Identity{NodeID: "self"}
	f.cfg = DefaultConfig()
	f.cfg.Nickname = "本机"
	f.chat = NewChatStore(db, "self")
	var notified []string
	f.SetNotifier(func(_, _, convID string) { notified = append(notified, convID) })
	f.systemNotify.Store(true)
	f.windowFocused = func() bool { return false }
	attention := 0
	f.requestAttention = func() { attention++ }

	directPeer := DirectConvID("self", "peer")
	directOther := DirectConvID("self", "other")
	groupConv := GroupConvID("group1")
	directMsg := Message{ID: "d1", ConvID: directPeer, From: "peer", FromNick: "小林", To: "self", Kind: MsgKindText, Text: "hi"}
	otherMsg := Message{ID: "d2", ConvID: directOther, From: "other", FromNick: "老王", To: "self", Kind: MsgKindText, Text: "hi"}
	groupMsg := Message{ID: "g1", ConvID: groupConv, From: "other", FromNick: "老王", Kind: MsgKindText, Text: "群里"}
	peerInGroup := Message{ID: "g2", ConvID: groupConv, From: "peer", FromNick: "小林", Kind: MsgKindText, Text: "我也在群里"}

	check := func(name string, msg Message, wantNotify bool) {
		t.Helper()
		notified = nil
		attention = 0
		f.notifyIncoming(msg)
		if got := len(notified) > 0; got != wantNotify {
			t.Fatalf("%s: 通知=%v, 期望 %v", name, got, wantNotify)
		}
		if got := attention > 0; got != wantNotify {
			t.Fatalf("%s: 任务栏闪烁=%v, 期望 %v", name, got, wantNotify)
		}
	}

	f.publishMute()
	check("默认放行私聊", directMsg, true)
	check("默认放行群聊", groupMsg, true)

	f.cfg.MutePeers = []string{"peer"}
	f.publishMute()
	check("指定人私聊", directMsg, false)
	check("指定人在群里发言", peerInGroup, false)
	check("其他人私聊", otherMsg, true)

	f.cfg.MutePeers = nil
	f.cfg.MuteGroups = []string{"group1"}
	f.publishMute()
	check("指定群", groupMsg, false)
	check("指定群不误伤私聊", otherMsg, true)

	f.cfg.MuteAll = true
	f.publishMute()
	check("全局免打扰私聊", directMsg, false)
	check("全局免打扰群聊", groupMsg, false)

	// 免打扰只静音提醒：消息照常落库，未读照常累计。
	if _, err := f.chat.SaveMessage(directMsg, true); err != nil {
		t.Fatal(err)
	}
	f.notifyIncoming(directMsg)
	if len(notified) != 0 {
		t.Fatal("全局免打扰下仍然弹了通知")
	}
	convs, err := f.chat.Conversations()
	if err != nil || len(convs) != 1 || convs[0].Unread != 1 {
		t.Fatalf("免打扰消息的未读 = %+v, %v", convs, err)
	}
}

func TestMuteSettingsSectionRendersAndPersists(t *testing.T) {
	f, session := openChatPage(t, "你好")
	if !session.HasText("小林") {
		t.Skip("无头渲染不可用")
	}
	group := Group{ID: "g1", Name: "测试群", Owner: "self-node", Members: []string{"self-node", "peer-node"}}
	if err := f.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	f.reloadChat()
	f.tab = tabSettings
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// 设置页只展示摘要与「配置」入口，具体开关收进弹窗。
	for _, label := range []string{"消息免打扰", "配置", "全局免打扰", "指定人免打扰", "指定群免打扰", "未配置"} {
		if !session.HasText(label) {
			t.Fatalf("设置页缺少文案: %s", label)
		}
	}
	if session.HasText("测试群") {
		t.Fatal("未配置时设置页不应铺出群列表开关")
	}
	if err := session.ClickLabel("配置"); err != nil {
		t.Fatalf("点击配置: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !f.muteOpen {
		t.Fatal("点击配置后未打开免打扰弹窗")
	}
	for _, label := range []string{"消息免打扰设置", "小林", "测试群", "保存", "取消"} {
		if !session.HasText(label) {
			t.Fatalf("免打扰弹窗缺少文案: %s", label)
		}
	}

	// 弹窗草稿：改草稿不立刻落盘，保存后一次写回并刷新摘要与运行时快照。
	f.muteDraftAll = true
	f.muteDraftPeers["peer-node"] = true
	f.muteDraftGroups["g1"] = true
	if f.muteHasPeer("peer-node") || f.muteHasGroup("g1") || f.cfg.MuteAll {
		t.Fatal("保存前草稿不应写进已保存配置")
	}
	f.saveMuteDialog()
	if f.muteOpen {
		t.Fatal("保存成功后弹窗应关闭")
	}
	if !f.muteHasPeer("peer-node") || !f.muteHasGroup("g1") || !f.cfg.MuteAll {
		t.Fatalf("免打扰名单未更新: peers=%v groups=%v all=%v", f.cfg.MutePeers, f.cfg.MuteGroups, f.cfg.MuteAll)
	}
	snap := f.muteSnapshot()
	if !snap.all || !snap.peers["peer-node"] || !snap.groups["g1"] {
		t.Fatalf("运行时免打扰快照未刷新: %+v", snap)
	}
	loaded, err := LoadConfig(f.deps.Paths.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.MuteAll || len(loaded.MutePeers) != 1 || loaded.MutePeers[0] != "peer-node" {
		t.Fatalf("落盘的免打扰人名单 = %#v all=%v", loaded.MutePeers, loaded.MuteAll)
	}
	if len(loaded.MuteGroups) != 1 || loaded.MuteGroups[0] != "g1" {
		t.Fatalf("落盘的免打扰群名单 = %#v", loaded.MuteGroups)
	}
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	for _, label := range []string{"已开启", "已配置 1 人：小林", "已配置 1 个群：测试群"} {
		if !session.HasText(label) {
			t.Fatalf("保存后摘要缺少结果: %s", label)
		}
	}

	// 取消只关闭弹窗，不改已保存配置。
	f.openMuteDialog()
	f.muteDraftAll = false
	f.muteOpen = false
	if !f.cfg.MuteAll {
		t.Fatal("取消弹窗不应改动已保存配置")
	}

	f.setMutePeer("peer-node", false)
	f.setMuteGroup("g1", false)
	if len(f.cfg.MutePeers) != 0 || len(f.cfg.MuteGroups) != 0 || f.muteHasPeer("peer-node") || f.muteHasGroup("g1") {
		t.Fatalf("取消免打扰失败: peers=%v groups=%v", f.cfg.MutePeers, f.cfg.MuteGroups)
	}
}

// 回归：右键删除一个非当前会话时，列表仍按帧初行数继续声明，不能因切片变短越界 panic。
func TestConversationContextMenuDeleteNonActiveNoPanic(t *testing.T) {
	f, session := openChatPage(t, "你好")
	if !session.HasText("小林") {
		t.Skip("无头渲染不可用")
	}
	now := time.Now()
	for i := 0; i < 8; i++ {
		peer := fmt.Sprintf("peer-%02d", i)
		conv := DirectConvID("self-node", peer)
		if _, err := f.chat.SaveMessage(Message{
			ID: fmt.Sprintf("mx%d", i), ConvID: conv, From: peer, FromNick: fmt.Sprintf("用户%02d", i),
			To: "self-node", Kind: MsgKindText, Text: "hi",
			TS: now.Add(time.Duration(i+1) * time.Minute), State: MsgStateReceive,
		}, true); err != nil {
			t.Fatal(err)
		}
	}
	f.reloadChat()
	f.activeConv = f.conversations[3].ID
	f.reloadChat()
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	rightClickConversationTitle(t, session, "用户04")
	if err := session.ClickLabel("删除会话"); err != nil {
		t.Fatalf("点击删除会话: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	for _, conv := range f.conversations {
		if conv.Title == "用户04" {
			t.Fatal("非当前会话没有被删除")
		}
	}
	if len(f.conversations) != 8 {
		t.Fatalf("删除后会话数 = %d，想要 8", len(f.conversations))
	}
}

// 回归：文件传输取消/拒绝走自动消失的 toast，不再挂常驻顶部错误条。
func TestFileTransferCancelUsesToastNotErrorBar(t *testing.T) {
	f, session := openChatPage(t, "你好")
	if !session.HasText("小林") {
		t.Skip("无头渲染不可用")
	}
	msg := Message{
		ID: "file-cancel-1", ConvID: f.activeConv, From: "peer-node", FromNick: "小林", To: "self-node",
		Kind: MsgKindFile, TS: time.Now(), State: MsgStateReceive,
		File: &FileMeta{Name: "a.txt", Size: 3, State: FileStateOffered},
	}
	if _, err := f.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	f.reloadChat()
	f.markFileState(msg.ID, FileStateFailed, "canceled")
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("对方取消了文件传输") {
		t.Fatal("缺少自动消失的取消 toast 文案")
	}
	if text, kind, ok := f.fileTransferToast(FileStateRejected, "rejected"); !ok || kind != ui.ToastWarning || text != "对方拒绝了文件传输" {
		t.Fatalf("rejected 映射 = %q %v %v", text, kind, ok)
	}
	if text, _, ok := f.fileTransferToast(FileStateFailed, "disk full"); !ok || text != "disk full" {
		t.Fatalf("未知失败原因应原样保留: %q %v", text, ok)
	}
}

// 回归：接收文件时对方已离线，应弹自动消失的 toast，而不是在页面顶部挂红色错误条。
func TestFileAcceptOfflineUsesToastNotErrorBar(t *testing.T) {
	f, session := openChatPage(t, "你好")
	if !session.HasText("小林") {
		t.Skip("无头渲染不可用")
	}
	// 未连接任何节点的引擎：SendFileAccept 找不到 peer 连接，模拟「对方不在线」。
	f.setEngine(NewEngine(EngineDeps{Identity: f.ident, Config: f.cfg}))
	msg := Message{
		ID: "file-offline-1", ConvID: f.activeConv, From: "peer-node", FromNick: "小林", To: "self-node",
		Kind: MsgKindFile, TS: time.Now(), State: MsgStateReceive,
		File: &FileMeta{Name: "report.pdf", Size: 8, State: FileStateOffered},
	}
	if _, err := f.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	if f.startReceiving(msg) {
		t.Fatal("对方离线时不应开始接收")
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("对方不在线，无法接收文件") {
		t.Fatal("缺少「对方不在线，无法接收文件」toast")
	}
}

// 回归：对端取消传输走真实入口 HandleFileCancel，同样只出 toast 不写顶部错误条。
func TestHandleFileCancelUsesToastNotErrorBar(t *testing.T) {
	f, session := openChatPage(t, "你好")
	if !session.HasText("小林") {
		t.Skip("无头渲染不可用")
	}
	msg := Message{
		ID: "file-cancel-2", ConvID: f.activeConv, From: "peer-node", FromNick: "小林", To: "self-node",
		Kind: MsgKindFile, TS: time.Now(), State: MsgStateReceive,
		File: &FileMeta{Name: "a.txt", Size: 3, State: FileStateReceiving},
	}
	if _, err := f.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	f.reloadChat()
	f.HandleFileCancel("peer-node", msg.ID, "canceled")
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("对方取消了文件传输") {
		t.Fatal("缺少取消传输 toast")
	}
}
