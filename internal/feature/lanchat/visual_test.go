//go:build visual

// 局域网聊天页面目检截图：消息/联系人/斗地主/设置四个 tab。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRender -v
package lanchat

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderLanchatPages(t *testing.T) {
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
	feature.cfg.Nickname = "本机"
	feature.chat = NewChatStore(db, "self-node")

	convID := DirectConvID("self-node", "peer-node")
	now := time.Now()
	seed := []Message{
		{ID: "m1", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindText, Text: "帮忙看下这个报错，日志我发你了", TS: now.Add(-3 * time.Minute), State: MsgStateReceive},
		{ID: "m2", ConvID: convID, From: "self-node", FromNick: "本机", To: "peer-node",
			Kind: MsgKindText, Text: "收到，我看下", TS: now.Add(-2 * time.Minute), State: MsgStateSent,
			ReplyToID: "m1", ReplyToNick: "小林", ReplyToText: "帮忙看下这个报错，日志我发你了"},
		{ID: "m3", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindFile, Text: "", TS: now.Add(-time.Minute), State: MsgStateReceive,
			File: &FileMeta{Name: "crash.log", Size: 2 << 20, MIME: "text/plain", State: FileStateOffered}},
		// 骰子与阅后即焚三态：本轮迭代新增的气泡内容。
		{ID: "m6", ConvID: convID, From: "self-node", FromNick: "本机", To: "peer-node",
			Kind: MsgKindDice, Text: "4", TS: now.Add(-10 * time.Second), State: MsgStateSent},
		{ID: "m7", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindImage, TS: now.Add(-40 * time.Second), State: MsgStateReceive,
			File: &FileMeta{Name: "family.jpg", Size: 880 << 10, MIME: "image/jpeg", State: FileStateOffered, Burn: true, BurnSecs: 5}},
		{ID: "m9", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindImage, TS: now.Add(-30 * time.Second), State: MsgStateReceive,
			File: &FileMeta{Name: "secret.png", Size: 640 << 10, MIME: "image/png", State: FileStateDone,
				Burn: true, BurnSecs: 3, Burnt: true, LocalPath: filepath.Join(root, "secret.png")}},
	}
	for i, msg := range seed {
		if _, err := feature.chat.SaveMessage(msg, i != 1); err != nil {
			t.Fatal(err)
		}
	}
	feature.activeConv = convID
	feature.tab = tabChat
	feature.reloadChat()
	feature.msgList.ScrollToEnd()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  feature.View,
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "lanchat", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// 列表行的扫描高度依赖上一帧的测量结果，多画一帧让行高落定。
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("小林") {
		t.Error("消息页没有渲染出会话与消息")
	}
	if _, err := session.Locate("聊天文件"); err != nil {
		t.Error("消息页没有渲染聊天文件入口")
	}
	if !session.HasText("回复 小林") {
		t.Error("引用回复块没有渲染")
	}
	shot(t, session, "lanchat-chat.png")

	// 气泡三点菜单：点击第一条消息的「更多」。
	if err := session.ClickLabel("更多"); err != nil {
		t.Fatalf("点击消息菜单按钮: %v", err)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("引用回复") || !session.HasText("复制") {
		t.Error("消息菜单没有渲染")
	}
	shot(t, session, "lanchat-message-menu.png")

	// 点「引用回复」后，输入区上方应出现正在回复条。
	if err := session.ClickLabel("引用回复"); err != nil {
		t.Fatalf("点击引用回复: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("正在回复") {
		t.Error("引用回复条没有渲染")
	}
	// 点完「引用回复」光标应已在输入框：直接打字能进到正文里。
	if err := session.Type("继续补一句"); err != nil {
		t.Fatalf("引用后输入: %v", err)
	}
	if got := feature.inputText(); !strings.Contains(got, "继续补一句") {
		t.Errorf("引用后光标没有进入输入框: input=%q", got)
	}
	feature.setInputText("")
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "lanchat-reply.png")
	feature.replyTo = nil
	feature.menuOpen = false
	feature.menuMsgID = ""

	feature.openChatFiles(convID)
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("共 3 个文件") {
		t.Error("聊天文件弹窗没有渲染文件")
	}
	// 图片行要能直接复制图片内容，而不只是路径。
	if _, err := session.Locate("复制图片"); err != nil {
		t.Error("聊天文件弹窗没有复制图片入口")
	}
	// 弹窗有入场动画：等它显形再截，否则截图里看不到弹窗。
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "lanchat-files.png")

	// 文件消息的三点菜单应多出「打开文件」：点击后回到聊天文件弹窗并定位该条。
	fileMsg := feature.convFiles[0]
	feature.filesOpen = false
	feature.filesConv = ""
	feature.convFiles = nil
	feature.menuMsg = fileMsg
	feature.menuMsgID = fileMsg.ID
	feature.menuOpen = true
	// 浮层有淡入动画：等动画结束再截，否则画面里看不到菜单。
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("打开文件") {
		t.Error("文件消息菜单没有「打开文件」")
	}
	shot(t, session, "lanchat-file-menu.png")
	if err := session.ClickLabel("打开文件"); err != nil {
		t.Fatalf("点击打开文件: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !feature.filesOpen || feature.filesFocus != fileMsg.ID {
		t.Fatalf("打开文件后未定位到该消息: open=%t focus=%q", feature.filesOpen, feature.filesFocus)
	}
	// 菜单淡出、弹窗淡入：等动画走完再截图。
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "lanchat-files-focused.png")

	feature.menuOpen = false
	feature.menuMsgID = ""
	feature.filesOpen = false
	feature.filesConv = ""
	feature.filesFocus = ""
	feature.convFiles = nil

	// 撤销 + 待发送附件：双方各撤回一条（显示提示语），输入区挂一个粘贴进来的文件。
	revokeAt := now.Add(-20 * time.Second)
	for _, msg := range []Message{
		{ID: "m4", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindText, Text: "手滑发错了", TS: revokeAt, State: MsgStateReceive, Revoked: true},
		{ID: "m5", ConvID: convID, From: "self-node", FromNick: "本机", To: "peer-node",
			Kind: MsgKindText, Text: "这条也会撤回", TS: revokeAt.Add(time.Second), State: MsgStateSent, Revoked: true},
	} {
		if _, err := feature.chat.SaveMessage(msg, false); err != nil {
			t.Fatal(err)
		}
	}
	feature.pending = []pendingAttachment{{item: preparedFile{Name: "截图.png", Size: 428 << 10}, image: true}}
	feature.reloadChat()
	feature.msgList.ScrollToEnd()
	// 弹窗有关闭动画：先等它退场，再多画一帧，否则截图里还挂着聊天文件弹窗。
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("对方撤回了一条消息") || !session.HasText("你撤回了一条消息") {
		t.Error("撤销提示没有渲染")
	}
	if !session.HasText("待发送 1 个附件") {
		t.Error("待发送附件条没有渲染")
	}
	// 粘贴进来的图片要能另存为普通文件。
	if _, err := session.Locate("另存为"); err != nil {
		t.Error("待发送图片条没有另存为入口")
	}
	shot(t, session, "lanchat-revoked-pending.png")
	feature.clearPending()

	// 联系人页注入一个已连接节点与本地备注，验证备注优先与在线状态。
	engine := NewEngine(EngineDeps{Identity: feature.ident, Config: feature.cfg})
	engine.running = true
	engine.nodes["peer-node"] = &peer{
		info: PeerView{
			NodeID: "peer-node", Nick: "小林", IP: "192.168.1.23",
			TCPPort: DefaultTCPPort, Role: RoleStandby, Connected: true,
		},
		udpSeen: time.Now(),
	}
	feature.setEngine(engine)
	feature.cfg.Aliases = map[string]string{"peer-node": "阿林"}

	feature.tab = tabContacts
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("联系人") {
		t.Error("联系人页没有渲染")
	}
	if !session.HasText("阿林") {
		t.Error("好友备注没有显示")
	}
	if !session.HasText("文件传输助手") {
		t.Error("联系人页没有固定文件传输助手入口")
	}
	if !session.HasText("好友") || !session.HasText("群聊") {
		t.Error("联系人页没有好友/群聊子 tab")
	}
	shot(t, session, "lanchat-contacts.png")

	// 扫描弹窗：网段与 UDP 发送/应答日志。
	engine.recordScan(scanEventListen, ":38471", "")
	engine.recordScan(scanEventProbeSend, "255.255.255.255:38471", "")
	engine.recordScan(scanEventProbeSend, "192.168.1.255:38471", "")
	engine.recordScan(scanEventSweep, "192.168.1.0/24", "759")
	engine.recordScan(scanEventAnnounceRecv, "192.168.1.23", "小林 (192.168.1.23)")
	feature.scanOpen = true
	// 弹层有入场动画：等一拍再截图，否则画面停在动画起点。
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("扫描范围") || !session.HasText("发送探测") {
		t.Error("扫描弹窗没有渲染范围或日志")
	}
	shot(t, session, "lanchat-scan.png")
	feature.scanOpen = false

	groupNow := time.Now()
	if err := feature.chat.SaveGroup(Group{
		ID: "g-demo", Name: "测试群", Owner: "self-node",
		Announcement: "周五晚八点复盘",
		Members:      []string{"self-node", "peer-node"}, CreatedAt: groupNow, UpdatedAt: groupNow, Rev: groupNow.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	feature.reloadChat()
	feature.contactsTab = contactsTabGroups
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("测试群") {
		t.Error("群聊子 tab 没有列出群")
	}
	shot(t, session, "lanchat-contacts-groups.png")

	// 群成员弹窗：群主徽标、移出按钮与邀请区。
	feature.openGroupDialog(GroupConvID("g-demo"), true)
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("群成员") || !session.HasText("邀请新成员") {
		t.Error("群成员弹窗没有渲染")
	}
	shot(t, session, "lanchat-group-members.png")
	feature.membersOpen = false
	// 弹窗关闭有动画：等动画走完再开下一个，否则新弹窗会被旧的关闭过程挡住。
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	// 群设置弹窗：名称/公告/解散入口。
	feature.openGroupDialog(GroupConvID("g-demo"), false)
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("群设置") || !session.HasText("群公告") {
		t.Error("群设置弹窗没有渲染")
	}
	shot(t, session, "lanchat-group-settings.png")
	feature.settingsOpen = false
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	// 群聊头部：群主徽标、群成员/群设置按钮与公告条。
	feature.tab = tabChat
	feature.activeConv = GroupConvID("g-demo")
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("群公告") || !session.HasText("周五晚八点复盘") {
		t.Error("群公告没有渲染")
	}
	shot(t, session, "lanchat-group-chat.png")
	// 收起公告后，右侧功能按钮必须仍靠右。
	feature.annCollapsed["g-demo"] = true
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "lanchat-group-chat-collapsed.png")
	feature.annCollapsed["g-demo"] = false

	feature.tab = tabGame
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("实时对战") || !session.HasText("创建房间") {
		t.Error("实时对战大厅没有渲染")
	}
	shot(t, session, "lanchat-game.png")

	// 大厅里有别人的房间：类型、人数与加入按钮。
	feature.gameMu.Lock()
	feature.rooms["room-remote"] = GameRoom{
		ID: "room-remote", Host: "peer-node", HostNick: "小林", Name: "小林的斗地主房间",
		Type: roomTypeDDZ, Capacity: 3, Phase: roomPhaseWaiting,
		Members: []RoomMember{{NodeID: "peer-node", Nick: "小林", Ready: true}},
	}
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("小林的斗地主房间") || !session.HasText("加入房间") {
		t.Error("房间列表没有渲染房间与加入按钮")
	}
	shot(t, session, "lanchat-game-rooms.png")
	feature.gameMu.Lock()
	delete(feature.rooms, "room-remote")
	feature.gameMu.Unlock()

	// 已进入房间：座位、房主/准备状态与开战按钮。
	feature.gameMu.Lock()
	feature.hostRoom = &GameRoom{
		ID: "room-demo", Host: "self-node", HostNick: "本机", Name: "本机的斗地主房间",
		Type: roomTypeDDZ, Capacity: 3, Phase: roomPhaseWaiting,
		Members: []RoomMember{
			{NodeID: "self-node", Nick: "本机", Ready: true},
			{NodeID: "peer-node", Nick: "小林"},
		},
	}
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("房主") || !session.HasText("未准备") {
		t.Error("房间页没有渲染房主/准备状态")
	}
	shot(t, session, "lanchat-game-room.png")
	feature.gameMu.Lock()
	feature.hostRoom = nil
	feature.gameMu.Unlock()

	// 牌局进行中：右侧应出现 LoL 式游戏聊天面板，手牌用 ASCII 牌面展示。
	feature.gameMu.Lock()
	game := newDDZGame("self-node", "本机",
		[3]string{"self-node", "peer-node", "peer-2"},
		[3]string{"本机", "小林", "小张"})
	_ = game.apply("self-node", "bid", true, nil) // 本机当地主：20 张手牌
	if len(game.Hands[0]) > 0 {
		game.LastPlay = []int{game.Hands[0][0]}
		game.LastActor = 0
		game.Message = "本机 出牌"
	}
	feature.hostGame = &hostGame{Kind: roomTypeDDZ, DDZ: game}
	// 选一张牌，验证选中态：双线 "=" 边框 + 主色 + 强调底色。
	if len(game.Hands[0]) > 3 {
		feature.gameSelected = map[int]bool{game.Hands[0][3]: true}
	}
	feature.appendGameChatLocked(game.ID, gameChatLine{
		From: "peer-node", Nick: "小林", Text: "快点出牌", TS: time.Now().Unix(),
	})
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("游戏聊天") || !session.HasText("快点出牌") {
		t.Error("牌局进行中没有渲染游戏聊天面板")
	}
	shot(t, session, "lanchat-game-chat.png")
	feature.gameMu.Lock()
	feature.hostGame = nil
	feature.gameChatLog = nil
	feature.gameChatGameID = ""
	feature.gameMu.Unlock()

	// 五子棋与麻将牌桌：确认新增游戏类型能正常渲染。
	feature.gameMu.Lock()
	feature.hostGame = &hostGame{Kind: roomTypeGomoku, Gomoku: newGomokuGame("self-node", "本机",
		[2]string{"self-node", "peer-node"}, [2]string{"本机", "小林"})}
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "lanchat-game-gomoku.png")

	feature.gameMu.Lock()
	feature.hostGame = &hostGame{Kind: roomTypeMahjong, Mahjong: newMahjongGame("self-node", "本机",
		[4]string{"self-node", "peer-node", "peer-2", "peer-3"},
		[4]string{"本机", "小林", "小张", "小王"})}
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "lanchat-game-mahjong.png")
	feature.gameMu.Lock()
	feature.hostGame = nil
	feature.gameMu.Unlock()

	feature.tab = tabSettings
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("设备互联") {
		t.Error("设置页没有渲染设备互联")
	}
	if !session.HasText("消息声音提醒") {
		t.Error("设置页没有渲染消息声音提醒开关")
	}
	shot(t, session, "lanchat-settings.png")
}

// TestRenderLightBubbles 目检浅色主题下的双方气泡：对方气泡必须有可见底色。
func TestRenderLightBubbles(t *testing.T) {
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
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.chat = NewChatStore(db, "self-node")
	convID := DirectConvID("self-node", "peer-node")
	now := time.Now()
	for _, msg := range []Message{
		{ID: "l1", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindText, Text: "对方的消息也要有气泡", TS: now.Add(-time.Minute), State: MsgStateReceive},
		{ID: "l2", ConvID: convID, From: "self-node", FromNick: "本机", To: "peer-node",
			Kind: MsgKindText, Text: "自己的消息在右侧", TS: now, State: MsgStateSent},
	} {
		if _, err := feature.chat.SaveMessage(msg, false); err != nil {
			t.Fatal(err)
		}
	}
	feature.activeConv = convID
	feature.reloadChat()

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat-light", Width: 900, Height: 600})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("浅色主题气泡布局不干净: %v", err)
	}
	shot(t, session, "lanchat-chat-light.png")
}

// TestRenderRichMessages 目检富文本气泡与表情面板：长文本、emoji、表情包混排都不许溢出。
func TestRenderRichMessages(t *testing.T) {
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
	feature.cfg.Nickname = "本机"
	feature.chat = NewChatStore(db, "self-node")

	convID := DirectConvID("self-node", "peer-node")
	now := time.Now()
	long := "这是一段很长的文字，用来验证气泡里的文本会在最大宽度处自动换行而不是把气泡撑宽，" +
		"https://example.com/a/very/long/path?query=1&more=2 也应该正常折行。"
	seed := []Message{
		{ID: "r1", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindText, Text: long, TS: now.Add(-5 * time.Minute), State: MsgStateReceive},
		{ID: "r2", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindText, Text: "你好[微笑]收到[呲牙][呲牙]", TS: now.Add(-4 * time.Minute), State: MsgStateReceive},
		{ID: "r3", ConvID: convID, From: "self-node", FromNick: "本机", To: "peer-node",
			Kind: MsgKindText, Text: "看这个[贴图:p01-01]哈哈", TS: now.Add(-3 * time.Minute), State: MsgStateSent},
		{ID: "r4", ConvID: convID, From: "self-node", FromNick: "本机", To: "peer-node",
			Kind: MsgKindText, Text: "[贴图:p02-05]", TS: now.Add(-2 * time.Minute), State: MsgStateSent},
		{ID: "r5", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindText, Text: "这个标记 [并不存在] 保持原文", TS: now.Add(-time.Minute), State: MsgStateReceive},
		{ID: "r6", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
			Kind: MsgKindImage, TS: now, State: MsgStateReceive,
			File: &FileMeta{Name: "shot.png", LocalPath: wideImage(t, root), Size: 4096, MIME: "image/png",
				Width: 900, Height: 600, State: FileStateDone}},
	}
	for i, msg := range seed {
		if _, err := feature.chat.SaveMessage(msg, i != 2); err != nil {
			t.Fatal(err)
		}
	}
	feature.activeConv = convID
	feature.tab = tabChat
	feature.reloadChat()
	feature.msgList.ScrollToEnd()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat-rich", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("富文本气泡布局不干净: %v", err)
	}
	shot(t, session, "lanchat-rich.png")

	// 表情面板：弹层内容在无头模式下不绘制（布局树里有、截图里没有），
	// 所以这里只确认它进了布局树；面板本身的布局用下面脱离弹层的页面来验。
	feature.emojiOpen = true
	feature.emojiTab = emojiTabSticker
	feature.emojiSub = "p01"
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("最近") {
		t.Error("表情面板没有进入布局树")
	}
	feature.emojiOpen = false

	// 面板内容脱离弹层单独渲染：分类、网格都要布局干净。
	panelPage := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().Pad(12).Children(func() { feature.emojiPanelBody(c) })
		},
		Theme: &theme,
	})
	panelCfg := ui.Configure(panelPage, app.Config{Title: "lanchat-panel", Width: 420, Height: 460})
	panel, err := headless.Open(panelCfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("面板会话打开失败: %v", err)
	}
	t.Cleanup(panel.Close)
	if err := panel.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tab string
		sub string
		png string
	}{
		{emojiTabSticker, "p01", "lanchat-panel-sticker.png"},
		{emojiTabEmoji, "face", "lanchat-panel-emoji.png"},
		{emojiTabChar, "freq", "lanchat-panel-char.png"},
		{emojiTabChar, "happy", "lanchat-panel-char-happy.png"},
	} {
		feature.emojiTab = tc.tab
		feature.emojiSub = tc.sub
		if err := panel.Frame(); err != nil {
			t.Fatal(err)
		}
		if err := panel.Expect("layout", "clean"); err != nil {
			t.Errorf("%s 面板布局不干净: %v", tc.tab, err)
		}
		shot(t, panel, tc.png)
	}

	// 签名 emoji 选择器同理：弹层不绘制，单独渲染内容区。
	sigPage := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().Pad(12).Children(func() { feature.signatureEmojiBody(c) })
		},
		Theme: &theme,
	})
	sigCfg := ui.Configure(sigPage, app.Config{Title: "lanchat-signature", Width: 400, Height: 400})
	sig, err := headless.Open(sigCfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("签名选择器会话打开失败: %v", err)
	}
	t.Cleanup(sig.Close)
	if err := sig.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := sig.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := sig.Expect("layout", "clean"); err != nil {
		t.Errorf("签名 emoji 选择器布局不干净: %v", err)
	}
	shot(t, sig, "lanchat-signature-emoji.png")
}

// wideImage 写一张 900×600 的测试图，用来验证图片消息在气泡里被限制最大宽度。
func wideImage(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "shot.png")
	src := image.NewRGBA(image.Rect(0, 0, 900, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 900; x++ {
			src.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 160, A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, src); err != nil {
		t.Fatal(err)
	}
	return path
}

func shot(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	image, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, image); err != nil {
		t.Fatal(err)
	}
	t.Logf("截图已写入 %s", filepath.Join(dir, name))
}

// TestRenderRevokeMenu 验证气泡菜单里的「撤销」：3 分钟内的自己消息才有，点了立刻变撤回态。
func TestRenderRevokeMenu(t *testing.T) {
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
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.chat = NewChatStore(db, "self-node")

	convID := DirectConvID("self-node", "peer-node")
	if err := feature.chat.EnsureConversation(Conversation{ID: convID, Kind: ConvKindDirect, Title: "小林"}); err != nil {
		t.Fatal(err)
	}
	if _, err := feature.chat.SaveMessage(Message{
		ID: "m1", ConvID: convID, From: "self-node", FromNick: "本机", To: "peer-node",
		Kind: MsgKindText, Text: "手滑发错了", TS: time.Now().Add(-10 * time.Second), State: MsgStateSent,
	}, false); err != nil {
		t.Fatal(err)
	}
	feature.tab = tabChat
	feature.activeConv = convID
	feature.reloadChat()
	feature.msgList.ScrollToEnd()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat", Width: 900, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}

	if err := session.ClickLabel("更多"); err != nil {
		t.Fatalf("点击消息菜单按钮: %v", err)
	}
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("撤销") {
		t.Fatal("3 分钟内的自己消息，菜单里应有「撤销」")
	}
	shot(t, session, "lanchat-revoke-menu.png")

	if err := session.ClickLabel("撤销"); err != nil {
		t.Fatalf("点击撤销: %v", err)
	}
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("你撤回了一条消息") {
		t.Fatal("撤销后消息没有变成撤回态")
	}
	shot(t, session, "lanchat-revoked.png")

	// 已撤销的消息不该再给撤销入口。
	if err := session.ClickLabel("更多"); err == nil {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if session.HasText("撤销") {
			t.Fatal("已撤销的消息菜单里还留着「撤销」")
		}
	}
}
