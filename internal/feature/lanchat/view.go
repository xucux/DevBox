package lanchat

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/imagepreview"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 页面子 tab。
const (
	tabChat = iota
	tabContacts
	tabGame
	tabSettings
)

// 联系人页的子 tab。
const (
	contactsTabFriends = iota
	contactsTabGroups
)

// 气泡宽度随内容自适应，上限是列表宽度的 72% 且不超过 460；图片消息在气泡内另有上限（见 file.go）。
const (
	bubbleMaxWidthPercent = 72
	bubbleMaxWidth        = 460
)

// profileSaveDebounce 是资料自动保存的静默期：停手 800ms 才落盘，
// 避免每输入一个字符就写配置并向局域网广播一次昵称。
const profileSaveDebounce = 800 * time.Millisecond

// Deps 是局域网聊天页的依赖。
type Deps struct {
	I18n  *kit.I18n
	Paths core.Paths
	// DB 是 lanchat.db；由 app.Boot 打开并持有，feature 不自己 Open（单写者）。
	DB *corestore.DB
	// Log 可为 nil（测试）。
	Log *core.Logger
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
	// Post 把网络线程的结果投递到窗口线程；为空时直接执行（测试）。
	Post func(func()) bool
	// WindowHidden 返回主窗口是否隐藏，用于决定是否弹系统通知；可为 nil。
	WindowHidden func() bool
	// WindowFocused 返回主窗口是否在前台；失焦时即使停在会话里也要提醒；可为 nil。
	WindowFocused func() bool
	// RequestAttention 让任务栏按钮闪烁；可为 nil（测试或平台不支持）。
	RequestAttention func()
	// Notes 提供笔记列表与正文（只读）。为空时「发送笔记」入口不出现。
	// 写入走 handoff.Send("notes", ...)，不在 feature 之间直接调用。
	Notes NoteSource
}

// Feature 是局域网聊天页。界面字段只在窗口线程读写；引擎状态通过快照读取。
type Feature struct {
	deps Deps

	loaded  bool
	cfg     Config
	ident   Identity
	profile Profile

	engineMu sync.RWMutex
	engine   *Engine
	chat     *ChatStore

	tab            int
	visible        bool // 当前页是否处于壳层激活状态；由 OnShow/OnHide 维护
	manualInput    string
	autoAcceptText string
	imageAutoText  string
	errText        string
	noticeText     string
	notice         *alert.Alert
	toaster        ui.Toaster

	// 资料自动保存：记录已落盘的基准值，用于判断「已保存」提示是否还成立。
	// application 由 View 首次绘制时从 ui.Application(c) 取，无头测试下为 nil。
	application      *app.Application
	profileQueued    bool
	savedNickname    string
	savedVisibility  string
	savedDownloadDir string

	// 消息操作：三点菜单只允许一条消息打开；replyTo 是待引用的消息快照。
	menuOpen  bool
	menuMsgID string
	menuMsg   Message
	replyTo   *Message

	// 正文链接：点一下先弹确认框，确认后才交系统浏览器。
	linkOpen bool
	linkURL  string

	// 消息正文的文本选择：每个气泡一个 TextSelectionState（按消息 ID 缓存），
	// 因为 ui.List 的行在列表自己的 Draw 里声明，外层选择区收集不到行内文本。
	msgSelects map[string]*ui.TextSelectionState

	// 涂鸦画板：strokes 是已完成的笔画，active 是正在画的那一笔（撤销按整笔回退）。
	// doodleRect 是上一次绘制时的画板矩形，指针坐标要减掉它才落得到画板里。
	doodleOpen     bool
	doodleStrokes  []doodleStroke
	doodleActive   *doodleStroke
	doodleHandlers ui.Handlers
	doodleRect     gfx.Rect
	doodleColor    gfx.Color
	doodleWidth    float32
	doodleSending  bool

	// 祝福动画：pending 是刚到（或刚发出）的祝福 emoji 名，按出现次数排队；
	// bursts 是正在播的动画。时间基准一律 c.Canvas().Now()，不用 ticker。
	blessPending []string
	blessBursts  []blessBurst

	conversations []Conversation
	messages      []Message
	activeConv    string
	msgList       ui.ListState
	// input 用 ui.Field 而不是 string：只有拿到 Field 的 Editor 才能读到光标位置，
	// @ 候选要按光标前的内容判断、并且精确替换掉「@查询串」这一段。
	// 注意 Editor.Caret 是 rune 下标、字符串切片是字节下标，换算见 mention.go 的 byteIndex。
	input ui.Field
	// inputSeen 是上一帧绘制结束时输入框的文本，专门用来识别 TextArea 里的 Enter。
	// Field.Text() 读的是编辑器本身：平台在帧一开始就把按键（含换行）写进去了，
	// 声明 TextArea 前后各读一次拿到的是同一份文本，比不出「这次多了个换行」。
	inputSeen string
	// @ 提及的候选浮层：mentionRows 是本次绘制算出的候选，mentionStart/End 是
	// 「@查询串」要替换的字节区间（弹层锚点是绘制内的局部值，不进 model）。
	mentionOpen  bool
	mentionRows  []mentionCandidate
	mentionStart int
	mentionEnd   int
	// mentionDismissed 记住「用户点了浮层外面」时的正文：同样正文不再自动弹，
	// 否则每帧都会被重新打开，浮层就关不掉。正文一变就失效。
	mentionDismissed string
	// mentionCache 按会话缓存成员昵称表：每帧重算「几百个成员 × 二十行气泡」太浪费。
	mentionCache map[string]*mentionMatcher
	// mentionPicked 记录面板选过的人（昵称 → NodeID）：同名成员只有它分辨得出来。
	mentionPicked map[string]string
	// pending 是粘贴进来、等用户点「发送」的附件；切换会话时清空。
	pending []pendingAttachment

	// 聊天文件弹窗：按会话汇总文件/图片消息。
	filesOpen  bool
	filesConv  string
	filesFocus string // 从气泡「打开文件」进来时高亮定位的消息 ID
	convFiles  []Message
	fileList   ui.ListState

	// 聊天记录检索弹窗：会话内关键字 + 时间范围过滤，底部提供范围清除。
	// searchSeen 是上一帧的检索词，用来识别「这一帧文本变了，该重新查库」。
	searchOpen     bool
	searchConv     string
	searchQuery    string
	searchSeen     string
	searchRange    int // 0 全部、1 今天、2 近 7 天、3 近 30 天
	searchResults  []Message
	searchList     ui.ListState
	searchClearArm bool // 清除按钮两段确认：第一段只武装，第二段才真删
	searchNotice   string
	// 检索结果行的文本选择：按消息 ID 缓存。行里的文字能选中复制，
	// 「跳到主列表」改由行尾按钮承担（整行 Hit 会把行内文字排除在选择区外）。
	searchSelects map[string]*ui.TextSelectionState

	// 联系人页的子 tab：好友 / 群聊。
	contactsTab int
	// 好友延迟：进入好友列表时整体重测一次；friendsDrawn 用来识别「这一帧刚进入」。
	pings        map[string]pingResult
	friendsDrawn bool

	// 签名 emoji 选择器：面板开关与当前校验提示（合法时为空）。
	sigOpen bool
	sigErr  string

	// 笔记：选择弹窗 + 全文弹窗 + 每篇的 md 渲染缓存。
	note noteState
	groupCreating bool
	groupName     string
	groupPicks    map[string]bool
	invitePicks   map[string]bool
	leaveConfirm  bool
	// 建群草稿：是否隐藏群、群头像预设 ID。
	groupHidden bool
	groupAvatar string

	// 群成员 / 群设置弹窗；groupDialogConv 把弹窗钉在打开时的会话上，
	// 避免切换到别的会话后误改另一个群。
	membersOpen     bool
	settingsOpen    bool
	groupDialogConv string
	groupDraftName  string
	groupDraftAnn   string
	groupErr        string
	kickConfirm     string
	disbandConfirm  bool

	// 群公告：折叠状态按群记在内存，详情弹窗钉在打开时的会话上。
	annCollapsed map[string]bool
	annOpen      bool
	annConv      string

	// 个人头像选择：本地图片选择器之外，另开一个预设头像弹窗。
	avatarPickerOpen bool

	localAvatar      []byte
	avatarCache      map[string]avatarBitmapEntry
	groupAvatarCache map[string]*gfx.Bitmap

	// 好友备注与扫描日志弹窗。
	aliasOpen bool
	aliasPeer string
	aliasName string
	aliasText string
	scanOpen  bool

	imagePreview    *imagepreview.Preview
	previewBMP      *gfx.Bitmap
	localImageCache map[string]localImageEntry

	// 阅后即焚：burnPending 记录「用户已点开、等下载完成」，burnTimers 是每条消息的销毁计时。
	// 两个 map 都由 burnMu 保护（计时器回调在后台线程）。
	burnMu        sync.Mutex
	burnPending   map[string]bool
	burnTimers    map[string]*time.Timer
	burnTicking   bool
	imageMenuOpen bool

	// 表情与表情包：位图缓存（窗口线程读写）、面板开关与当前分类。
	emojiCache map[string]*gfx.Bitmap
	emojiOpen  bool
	emojiTab   string
	emojiSub   string

	// 骰子滚动动画：消息 ID → 动画起点（画布时钟）。只在窗口线程读写。
	diceRoll map[string]time.Duration

	transferMu      sync.Mutex
	incoming        map[string]*incomingTransfer
	outgoing        map[string]*outgoingTransfer
	fileProgress    map[string]int64
	thumbCache      map[string]thumbBitmapEntry
	autoAccept      atomic.Int64
	autoAcceptImage atomic.Int64
	imagesManual    atomic.Bool
	downloadDir     atomic.Value // string

	h5Mu       sync.RWMutex
	h5         *h5Server
	h5PortText string
	nick       atomic.Value // string
	visibility atomic.Value // string

	// 实时对战：hostRoom 是本机自建房间，rooms 缓存看到的远端房间。
	gameMu       sync.Mutex
	hostGame     *hostGame
	gameView     *gameStateView
	hostRoom     *GameRoom
	rooms        map[string]GameRoom
	pendingRoom  string
	roomName     string
	roomType     string // 创建房间时选择的游戏类型
	gameSelected map[int]bool
	gameNotice   string

	// 游戏内伴生聊天（LoL 式侧边栏）：内存日志，生命周期跟牌局走。
	gameChatGameID string
	gameChatLog    []gameChatLine
	gameChatList   ui.ListState
	gameChatInput  string

	unread           atomic.Int64
	soundAlert       atomic.Bool
	unreadMu         sync.RWMutex
	unreadChange     func(int)
	notifyMu         sync.RWMutex
	notifier         func(title, body, convID string)
	windowHidden     func() bool
	windowFocused    func() bool
	requestAttention func()
}

// New 构造局域网聊天页。
func New(d Deps) *Feature {
	return &Feature{
		deps:             d,
		notice:           alert.New(),
		incoming:         map[string]*incomingTransfer{},
		outgoing:         map[string]*outgoingTransfer{},
		fileProgress:     map[string]int64{},
		thumbCache:       map[string]thumbBitmapEntry{},
		rooms:            map[string]GameRoom{},
		gameSelected:     map[int]bool{},
		annCollapsed:     map[string]bool{},
		windowHidden:     d.WindowHidden,
		windowFocused:    d.WindowFocused,
		requestAttention: d.RequestAttention,

		imagePreview:    imagepreview.New(),
		localImageCache: map[string]localImageEntry{},
		burnPending:     map[string]bool{},
		burnTimers:      map[string]*time.Timer{},
		emojiCache:      map[string]*gfx.Bitmap{},
		diceRoll:        map[string]time.Duration{},
		emojiTab:        emojiTabRecent,
		emojiSub:        emojiTabRecent,
	}
}

// UnreadCount 返回全部会话未读总数，供侧栏与托盘使用。
func (f *Feature) UnreadCount() int {
	return int(f.unread.Load())
}

// SetUnreadChanged 注入未读总数变化回调；count 是变化后的总数。
//
// 回调可能在窗口线程触发，实现方需要自己切到目标线程。
func (f *Feature) SetUnreadChanged(fn func(int)) {
	f.unreadMu.Lock()
	f.unreadChange = fn
	f.unreadMu.Unlock()
}

func (f *Feature) fireUnreadChanged(count int) {
	f.unreadMu.RLock()
	fn := f.unreadChange
	f.unreadMu.RUnlock()
	if fn != nil {
		fn(count)
	}
}

// SetNotifier 注入系统通知回调；由 app.Boot 在应用就绪后调用。
// convID 是消息所属会话，点击通知时用它直接打开对应会话。
func (f *Feature) SetNotifier(notifier func(title, body, convID string)) {
	f.notifyMu.Lock()
	f.notifier = notifier
	f.notifyMu.Unlock()
}

func (f *Feature) notifyIncoming(msg Message) {
	if msg.From == f.ident.NodeID {
		return
	}
	// 群系统提示不打扰：没有发送人，弹通知只会显示一个怪异的名字。
	if msg.Kind == MsgKindSystem {
		return
	}
	if f.soundAlert.Load() {
		platform.PlayAlertSound()
	}
	// 只有真正聚焦在窗口上才算「看到了」：窗口被遮挡、最小化时也要提醒。
	if f.windowIsFocused() {
		return
	}
	if f.requestAttention != nil {
		f.requestAttention()
	}
	f.notifyMu.RLock()
	notifier := f.notifier
	f.notifyMu.RUnlock()
	if notifier == nil {
		return
	}
	sender := msg.FromNick
	if strings.TrimSpace(sender) == "" {
		sender = shortNode(msg.From)
	}
	body := previewText(msg)
	if body == "" {
		body = f.deps.I18n.T("lanchat.notifyBody")
	}
	// 群聊里被点名时把提示语顶到最前面：锁屏/托盘上只看得到第一行。
	if GroupIDFromConv(msg.ConvID) != "" && f.msgMentionsMe(msg) {
		body = f.deps.I18n.T("lanchat.notifyMentioned") + " · " + body
	}
	notifier(f.deps.I18n.T("lanchat.notifyTitle")+" · "+sender, body, msg.ConvID)
}

// viewingConversation 判断用户此刻是否真的在看着某个会话：
// 页面处于激活状态、停在消息 tab、窗口没有隐藏，且会话匹配。
func (f *Feature) viewingConversation(convID string) bool {
	if convID == "" || f.activeConv != convID || !f.visible || f.tab != tabChat {
		return false
	}
	if f.windowHidden != nil && f.windowHidden() {
		return false
	}
	return f.windowIsFocused()
}

// windowIsFocused 判断应用窗口是否真的在前台；测试未注入时按聚焦处理。
func (f *Feature) windowIsFocused() bool {
	if f.windowFocused == nil {
		return true
	}
	return f.windowFocused()
}

// acknowledgeVisibleConversation 在消息已经显示在眼前时清掉当前会话未读。
//
// 用于从别的功能页切回来、窗口重新显示等场景；页面不可见时不会走到这里。
func (f *Feature) acknowledgeVisibleConversation() {
	if f.chat == nil || f.tab != tabChat || f.activeConv == "" {
		return
	}
	if f.windowHidden != nil && f.windowHidden() {
		return
	}
	// 窗口失焦时不要清未读：等用户切回来再确认，避免错过提醒。
	if !f.windowIsFocused() {
		return
	}
	if f.convUnread(f.activeConv) == 0 {
		return
	}
	if err := f.chat.MarkRead(f.activeConv); err == nil {
		f.reloadChat()
	}
}

// convUnread 返回某个会话的未读数。
func (f *Feature) convUnread(convID string) int {
	for _, conv := range f.conversations {
		if conv.ID == convID {
			return conv.Unread
		}
	}
	return 0
}

// ID 返回稳定标识。
func (f *Feature) ID() string { return "lanchat" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.lanchat") }

// OpenChatSettings 切到设置子 tab；由外壳标题栏的「局域网聊天设置」图标调用。
func (f *Feature) OpenChatSettings() {
	f.tab = tabSettings
	f.invalidate()
}

// TopBar 在内容区顶部展示服务器状态与在线总人数。
func (f *Feature) TopBar() kit.TopBar {
	i18n := f.deps.I18n
	snapshot := f.snapshot()
	if !snapshot.Running {
		return kit.TopBar{
			Title: i18n.T("nav.lanchat"),
			Meta:  i18n.T("lanchat.header.offline"),
		}
	}
	online := 1 // 自己
	for _, peer := range snapshot.Peers {
		if peer.Connected {
			online++
		}
	}
	return kit.TopBar{
		Title: i18n.T("nav.lanchat"),
		Meta: i18n.Tf("lanchat.header.status",
			"role", f.roleLabel(snapshot.Role),
			"n", strconv.Itoa(online),
		),
	}
}

// OnShow / OnHide：网络引擎由开关驱动，页面切换不停服；
// 但要记录页面是否可见，避免切走后新消息被误判为「正在看」而自动已读。
func (f *Feature) OnShow() { f.visible = true }

// OnHide 切走页面时复位「好友列表已绘制」标记：再切回来就是一帧「刚进入」，
// 会重新测一遍延迟。
func (f *Feature) OnHide() {
	f.visible = false
	f.friendsDrawn = false
}

// Close 在应用退出时停掉网络、手机互联与未完成的传输。
func (f *Feature) Close() {
	f.stopH5()
	f.stopEngine()
	f.stopBurnTimers()
	f.closeTransfers()
}

// View 声明整页：消息 / 联系人 / 设置。
func (f *Feature) View(c ui.C) {
	if !f.loaded {
		f.bootstrap()
	}
	if f.application == nil {
		f.application = ui.Application(c)
	}
	f.errorBar(c)

	tabs := []int{tabChat, tabContacts, tabGame, tabSettings}
	ui.Tabs(c, &f.tab, tabs, func(v int) string {
		switch v {
		case tabContacts:
			return f.deps.I18n.T("lanchat.tab.contacts")
		case tabGame:
			return f.deps.I18n.T("lanchat.tab.game")
		case tabSettings:
			return f.deps.I18n.T("lanchat.tab.settings")
		}
		return f.deps.I18n.T("lanchat.tab.chat")
	}).Line()

	// 从别的功能页切回来、或窗口重新显示时，消息已经呈现在眼前，兜底清掉当前会话未读。
	f.acknowledgeVisibleConversation()

	switch f.tab {
	case tabContacts:
		f.contactsView(c)
	case tabGame:
		f.gameTabView(c)
	case tabSettings:
		f.settingsView(c)
	default:
		f.chatView(c)
	}
	f.imagePreviewModal(c)
	f.filesDialog(c)
	f.searchDialog(c)
	f.doodleDialog(c)
	f.notePickerDialog(c)
	f.noteViewDialog(c)
	f.linkConfirmDialog(c)
	f.groupMembersDialog(c)
	f.groupSettingsDialog(c)
	f.announcementDialog(c)
	f.avatarPickerDialog(c)
	f.aliasDialog(c)
	f.scanDialog(c)
	ui.Toasts(c, &f.toaster)
}

// Start 在应用启动时加载身份/配置/聊天库并在开关打开时启动网络引擎。
//
// 引擎不能等页面首次绘制才起：默认启用后，用户不打开本页也应该能收消息、
// 托盘也该显示未读（计划 §4.2「引擎独立于页面生命周期」）。页面随后绘制时
// bootstrap 会看到 loaded=true 直接跳过，状态就是这里准备好的那份。
// 必须在窗口线程调用（与 View 同一线程）：内部会读库并写页面状态。
func (f *Feature) Start() {
	if f.loaded {
		return
	}
	f.bootstrap()
}

// bootstrap 首次进入页面时加载身份、配置、资料、聊天库并启动引擎。
func (f *Feature) bootstrap() {
	f.loaded = true
	root := f.deps.Paths.Root

	cfg, cfgErr := LoadConfig(root)
	if cfgErr != nil {
		f.errText = cfgErr.Error()
	}

	ident, identErr := loadIdentity(root)
	if identErr != nil && f.errText == "" {
		f.errText = identErr.Error()
	}
	f.ident = ident

	if strings.TrimSpace(cfg.Nickname) == "" && ident.NodeID != "" {
		cfg.Nickname = defaultNickname(ident.NodeID)
	}
	f.cfg = cfg
	f.savedNickname = cfg.Nickname
	f.savedVisibility = cfg.Visibility
	f.savedDownloadDir = cfg.DownloadDir
	f.soundAlert.Store(cfg.SoundAlert)
	f.autoAcceptText = strconv.Itoa(cfg.AutoAcceptMB)
	f.imageAutoText = strconv.Itoa(cfg.AutoAcceptImageMB)
	f.h5PortText = strconv.Itoa(cfg.H5.Port)
	f.nick.Store(cfg.Nickname)
	f.visibility.Store(cfg.Visibility)
	f.applyTransferSettings()

	profile, profileErr := loadProfile(root)
	if profileErr != nil && f.errText == "" {
		f.errText = profileErr.Error()
	}
	f.profile = profile

	if ident.NodeID != "" {
		avatarPath := filepath.Join(Dir(root), "avatar", ident.NodeID+".png")
		if data, readErr := os.ReadFile(avatarPath); readErr == nil {
			f.localAvatar = data
			f.cfg.AvatarFile = avatarPath
			if f.profile.AvatarVer <= 0 {
				f.profile.AvatarVer = 1
				_ = saveProfile(root, f.profile)
			}
		}
	}

	if dbErr := f.ensureSchema(); dbErr != nil && f.errText == "" {
		f.errText = f.deps.I18n.Tf("lanchat.dbUnavailable", "err", dbErr.Error())
	}
	if f.deps.DB != nil {
		f.chat = NewChatStore(f.deps.DB, ident.NodeID)
		f.reloadChat()
	}

	if identErr == nil {
		if err := f.persist(); err != nil && f.errText == "" {
			f.errText = f.deps.I18n.Tf("lanchat.saveFailed", "err", err.Error())
		}
	}
	if f.cfg.Enabled && identErr == nil {
		f.startEngine()
	}
	f.startH5()
	f.warmEmoji()
}

// ensureSchema 建最小桶并写结构版本，顺便验证数据库真的可写。
func (f *Feature) ensureSchema() error {
	if f.deps.DB == nil {
		return errors.New("聊天数据库未打开")
	}
	return f.deps.DB.Update(func(tx *corestore.Tx) error {
		bucket, err := tx.CreateBucket(bucketMeta)
		if err != nil {
			return err
		}
		if bucket.Get("schemaVersion") == nil {
			return bucket.Put("schemaVersion", []byte("1"))
		}
		return nil
	})
}

// persist 落盘配置与资料；资料只在昵称/可见性真正变化时刷新时间戳。
func (f *Feature) persist() error {
	cfg := f.cfg.WithDefaults()
	if err := SaveConfig(f.deps.Paths.Root, cfg); err != nil {
		return err
	}
	f.cfg = cfg
	f.savedNickname = cfg.Nickname
	f.savedVisibility = cfg.Visibility
	f.savedDownloadDir = cfg.DownloadDir

	changed := f.profile.NodeID != f.ident.NodeID ||
		f.profile.Nick != cfg.Nickname ||
		f.profile.Visibility != cfg.Visibility
	if !changed {
		return nil
	}
	f.profile = Profile{
		NodeID:     f.ident.NodeID,
		Nick:       cfg.Nickname,
		Visibility: cfg.Visibility,
		AvatarVer:  f.profile.AvatarVer,
		UpdatedAt:  time.Now(),
	}
	return saveProfile(f.deps.Paths.Root, f.profile)
}

// profileDirty 报告资料区是否有尚未落盘的改动。
func (f *Feature) profileDirty() bool {
	return f.cfg.Nickname != f.savedNickname ||
		f.cfg.Visibility != f.savedVisibility ||
		f.cfg.DownloadDir != f.savedDownloadDir
}

// scheduleProfileSave 在用户停手后自动落盘资料。
//
// 昵称输入框改的是内存里的 cfg，只有点「保存资料」才写盘；用户以为输入即生效，
// 局域网里却还是旧名字。这里做 800ms 防抖自动保存，按钮仍保留（顺带校验自动接收阈值）。
func (f *Feature) scheduleProfileSave() {
	if f.profileQueued {
		return
	}
	f.profileQueued = true
	if f.application == nil {
		// 无头测试或页面未挂到应用：立即落盘，不依赖定时器。
		f.profileQueued = false
		f.applyAndSave(false)
		return
	}
	f.application.PostAfter(profileSaveDebounce, func() {
		f.profileQueued = false
		if !f.loaded || !f.profileDirty() {
			return
		}
		f.applyAndSave(false)
	})
}

// applyAndSave 把界面上的改动写盘；parseAuto 为真时先校验自动接收阈值。
func (f *Feature) applyAndSave(parseAuto bool) {
	// 签名必须「标准 emoji 开头」：不合法就整单不落盘（配置是一整份 JSON，
	// 没法只保存昵称而不保存签名）。提示直接指出怎么改。
	f.cfg.Signature = normalizeSignature(f.cfg.Signature)
	if issue := signatureIssue(f.cfg.Signature); issue != "" {
		f.sigErr = f.deps.I18n.T(issue)
		f.errText = f.sigErr
		f.invalidate()
		return
	}
	f.sigErr = ""
	if parseAuto {
		value, err := strconv.Atoi(strings.TrimSpace(f.autoAcceptText))
		if err != nil || value < 0 || value > 4096 {
			f.errText = f.deps.I18n.T("lanchat.autoAcceptInvalid")
			f.invalidate()
			return
		}
		f.cfg.AutoAcceptMB = value

		// 图片上限单独校验：界面上填的是 1–64 的整数，留空按默认 2MB。
		imageText := strings.TrimSpace(f.imageAutoText)
		if imageText == "" {
			f.cfg.AutoAcceptImageMB = DefaultAutoAcceptImageMB
		} else {
			imageValue, imageErr := strconv.Atoi(imageText)
			if imageErr != nil || imageValue < 1 || imageValue > 64 {
				f.errText = f.deps.I18n.T("lanchat.imageAutoInvalid")
				f.invalidate()
				return
			}
			f.cfg.AutoAcceptImageMB = imageValue
		}
		f.imageAutoText = strconv.Itoa(f.cfg.AutoAcceptImageMB)
	}
	if err := f.persist(); err != nil {
		f.errText = f.deps.I18n.Tf("lanchat.saveFailed", "err", err.Error())
	} else {
		f.errText = ""
		f.noticeText = f.deps.I18n.T("lanchat.saved")
		f.nick.Store(f.cfg.Nickname)
		f.visibility.Store(f.cfg.Visibility)
		f.soundAlert.Store(f.cfg.SoundAlert)
		f.h5PortText = strconv.Itoa(f.cfg.H5.Port)
		f.applyTransferSettings()
		f.syncEngine()
		f.restartH5IfNeeded()
	}
	f.invalidate()
}

// syncEngine 把资料与手动地址同步给正在运行的引擎。
func (f *Feature) syncEngine() {
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	engine.SetProfile(f.cfg)
	engine.SetManualPeers(f.cfg.ManualPeers)
}

func (f *Feature) currentEngine() *Engine {
	f.engineMu.RLock()
	defer f.engineMu.RUnlock()
	return f.engine
}

func (f *Feature) setEngine(engine *Engine) {
	f.engineMu.Lock()
	f.engine = engine
	f.engineMu.Unlock()
}

func (f *Feature) startEngine() {
	if f.currentEngine() != nil || f.ident.NodeID == "" {
		return
	}
	// 默认端口被占用时整组 +100 再启动（探测与 H5 都跟着实际端口走）。
	f.pickLanPortGroup()
	engine := NewEngine(EngineDeps{
		Identity:       f.ident,
		Config:         f.cfg,
		Notify:         f.invalidate,
		Log:            f.deps.Log,
		Handler:        f,
		InitialCursor:  f.SyncCursor(),
		LocalAvatar:    f.localAvatar,
		LocalAvatarVer: f.profile.AvatarVer,
	})
	f.setEngine(engine)
	if err := engine.Start(); err != nil {
		f.setEngine(nil)
		f.errText = f.deps.I18n.Tf("lanchat.startFailed", "err", err.Error())
	}
}

func (f *Feature) stopEngine() {
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	f.setEngine(nil)
	engine.Stop()
}

func (f *Feature) snapshot() Snapshot {
	engine := f.currentEngine()
	if engine == nil {
		return Snapshot{}
	}
	return engine.Snapshot()
}

// post 把结果投递到窗口线程；窗口已关闭时丢弃。
func (f *Feature) post(fn func()) {
	if f.deps.Post != nil {
		f.deps.Post(fn)
		return
	}
	fn()
}

// ---------- 消息 ----------

func (f *Feature) chatView(c ui.C) {
	f.syncDirectTitles()
	ui.Row(c).FillWidth().FillHeight().Children(func() {
		f.conversationList(c)
		ui.Divider(c)
		f.chatPane(c)
	})
}

func (f *Feature) conversationList(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).Width(240).FillHeight().Background(theme.Card).Pad(8).Gap(2).Children(func() {
		if len(f.conversations) == 0 {
			ui.Text(c, i18n.T("lanchat.chat.emptyConversations")).FontSize(11).Muted()
			return
		}
		for _, conv := range f.conversations {
			cc := c.Key("lanchat.conv." + conv.ID)
			selected := conv.ID == f.activeConv
			title := f.convDisplayTitle(conv)
			row := ui.Row(cc).FillWidth().PadX(8).PadY(7).Radius(6).Gap(6).
				Hit(ui.ID(cc), title).Hover(ui.Look{}.Background(theme.Hover))
			if selected {
				row = row.Background(theme.Secondary)
			}
			if row.Clicked() {
				f.selectConversation(conv.ID)
			}
			row.Children(func() {
				if strings.HasPrefix(conv.ID, "m:") {
					f.assistantBadge(cc, 24)
				} else {
					f.avatarBadge(cc, DirectPeerID(conv.ID, f.ident.NodeID), title, 24)
				}
				ui.Column(cc).Grow(1).Gap(2).Children(func() {
					ui.Row(cc).FillWidth().Children(func() {
						ui.Text(cc, title).FontSize(12).Bold().Grow(1).Ellipsis()
						// 有 @我 未读时角标换成 @：数字只说明「有新消息」，
						// 这个会话是真的在叫我，值得一个不同的记号。
						if conv.Mentions > 0 {
							ui.Badge(cc, "@").Destructive()
						} else if conv.Unread > 0 {
							ui.Badge(cc, unreadLabel(conv.Unread)).Destructive()
						}
					})
					if conv.LastText != "" {
						ui.Text(cc, conv.LastText).FontSize(10).Muted().Ellipsis()
					}
				})
			})
		}
	})
}

func (f *Feature) chatPane(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).Grow(1).FillHeight().Children(func() {
		if f.chat == nil {
			ui.Text(c, i18n.T("lanchat.chat.dbUnavailable")).FontSize(12).Muted().Pad(kit.PagePad)
			return
		}
		if f.activeConv == "" {
			ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("lanchat.chat.pick")).FontSize(13).Muted().Pad(24)
			})
			return
		}

		title, subtitle := f.chatHeader()
		if group, ok := f.groupForConv(f.activeConv); ok {
			f.groupHeader(c, group)
		} else {
			peerID := DirectPeerID(f.activeConv, f.ident.NodeID)
			ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
				if bitmap := f.avatarBitmap(peerID); bitmap != nil {
					ui.Image(c, *bitmap).Size(32, 32)
				}
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Text(c, title).FontSize(14).Bold()
					ui.Text(c, subtitle).FontSize(10).Muted()
				})
				if chatIconButton(c, kit.IconActionSearch, i18n.T("lanchat.search.entry")).Clicked() {
					f.openChatSearch(f.activeConv)
				}
				if chatIconButton(c, kit.IconActionFolder, i18n.T("lanchat.files.entry")).Clicked() {
					f.openChatFiles(f.activeConv)
				}
			})
		}
		ui.Divider(c)

		if len(f.messages) == 0 {
			ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("lanchat.chat.noMessages")).FontSize(12).Muted().Pad(24)
			})
		} else {
			// 弹层锚点只在本次绘制内有效：局部变量避开跨帧保存 Box 的限制。
			var menuAnchor ui.Box
			// Scrollbars 是悬停式滚动条：平时隐藏，指针浮上来或视图滚动时才出现。
			// Follow(true) 让新消息只在「本来就贴底」时自动跟随：手动翻历史时
			// 用户的位置优先，不被新消息拽回底部；滚回底部后恢复跟随。
			// 注意：TextSelectionArea 不能包在 ui.List 外面——列表的行是在列表自己的
			// Draw 回调里声明的（虚拟化），绘制时已经不在容器的选择区内，文本收集不到。
			// 所以选择区放在每个气泡里面，见 bubble()。
			list := ui.List(c, &f.msgList, len(f.messages), func(row ui.ListRow) {
				f.messageRow(row, &menuAnchor)
			}).Grow(1).FillWidth().Scrollbars().Follow(true)
			// 祝福动画画在消息区之上（不吃指针、不参与布局）：动画按消息列表的矩形
			// 取中心，而列表的矩形要等布局完成才量得到——DrawOver 拿到的 d.Rect
			// 正好是它。不要把列表的 ui.Box 存进 model 下一帧再量：Box 只属于声明
			// 它的那一次绘制，跨帧持有会被 viva vet 判为 kept-context。
			if f.blessAnimation(c) {
				list.DrawOver(func(d *ui.DrawContext) {
					if d.Canvas != nil {
						f.drawBlessings(d, d.Canvas.Now())
					}
				})
			}
			// 不在底部（正在翻历史）时给一键回到底部；固定高度的操作条避免按钮
			// 出现/消失时布局跳动。
			ui.Row(c).FillWidth().Justify(ui.End).Items(ui.Center).Height(30).Children(func() {
				if !f.msgList.AtEnd() {
					jump := i18n.T("lanchat.chat.jumpLatest")
					if ui.Button(c, jump).Icon(kit.IconActionDown).IconOnly().Tooltip(jump).Small().Clicked() {
						f.msgList.ScrollToEnd()
					}
				}
			})
			if f.menuMsgID != "" && menuAnchor.Valid() {
				ui.Popover(c, menuAnchor, &f.menuOpen, ui.PopoverSpec{Width: 150, Align: ui.End, Padding: 4}, func() {
					f.messageMenu(c, f.menuMsg)
				})
			}
		}

		ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(10).Gap(8).Background(c.Theme().Muted).Children(func() {
			f.replyBar(c)
			f.pendingBar(c)
			// Enter 在 TextArea 里被平台写成换行：识别到只多一个换行就当作 Enter。
			// before 取上一帧结束时的快照 f.inputSeen——Field 绑定下声明前后读到的是
			// 同一份编辑器文本，只有跨帧比对才能看出「这一帧多出来的换行」。
			// 候选框开着时它是「选人」，关着才是「发送」——顺序反了就会「选个人把消息发出去」。
			before := f.inputSeen
			area := ui.TextArea(c, &f.input, i18n.T("lanchat.chat.input"), i18n.T("lanchat.chat.placeholder")).
				FillWidth().Height(72).OnPaste(f.handlePaste)
			now := f.inputText()
			if point, ok := enterSendAt(before, now); ok {
				if f.mentionOpen {
					f.pickMentionAt(before, point)
				} else {
					f.setInputText(before)
					f.sendChat()
				}
			}
			f.mentionPanel(c, area)
			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(c, f.peerStatusText()).FontSize(10).Muted().Grow(1).Ellipsis()
				emojiButton := chatIconButton(c, kit.IconActionSmile, i18n.T("lanchat.emoji.button"))
				if f.emojiOpen {
					emojiButton = emojiButton.Outline()
				}
				if emojiButton.Clicked() {
					f.emojiOpen = !f.emojiOpen
				}
				f.emojiPanel(c, emojiButton)
				if chatIconButton(c, kit.IconActionDice, i18n.T("lanchat.dice.button")).Clicked() {
					f.sendDice()
				}
				if chatIconButton(c, kit.IconActionFile, i18n.T("lanchat.file.sendFile")).Clicked() {
					f.pickAndSendFile(c, false, 0)
				}
				if chatIconButton(c, kit.IconActionPencil, i18n.T("lanchat.doodle.button")).Clicked() {
					f.openDoodle()
				}
				if f.deps.Notes != nil {
					noteLabel := i18n.T("lanchat.note.entry")
					if chatIconButton(c, kit.IconNavNotes, noteLabel).Clicked() {
						f.openNotePicker()
					}
				}
				imageBtn := chatIconButton(c, kit.IconActionImage, i18n.T("lanchat.file.sendImage"))
				if f.imageMenuOpen {
					imageBtn = imageBtn.Outline()
				}
				if imageBtn.Clicked() {
					f.imageMenuOpen = !f.imageMenuOpen
				}
				if f.imageMenuOpen {
					ui.Popover(c, imageBtn, &f.imageMenuOpen, ui.PopoverSpec{Width: 176, Align: ui.End, Padding: 4}, func() {
						f.imageSendMenu(c)
					})
				}
				sendLabel := i18n.T("lanchat.chat.send")
				if ui.Button(c, sendLabel).Icon(kit.IconActionSend).IconOnly().Tooltip(sendLabel).Clicked() {
					f.sendChat()
				}
			})
			// 本帧所有会改输入框的操作（发送清空、表情/贴纸插入、选 @ 候选）都已经跑完，
			// 这时再记快照，下一帧的 Enter 比对才不会把「刚插入的表情」当成没发出去的换行。
			f.inputSeen = f.inputText()
		})
		if ui.Shortcut(c, ui.Primary, "enter") {
			// Ctrl+Enter 是真换行：框架把 Primary+Enter 先给快捷键、平台就不插换行了，
			// 这里自己补一个。快照跟着更新，下一帧别把它当成 Enter 发送。
			f.insertInputNewline()
			f.inputSeen = f.inputText()
		}
	})
}

// imageSendMenu 是图片按钮的菜单：普通图片，或阅后即焚 3/5/10 秒。
//
// 不做常驻开关：开关忘关时下一张图会静默变成阅后即焚，这个代价太大。
// 涂鸦有独立的工具栏按钮（铅笔），不在这里。
func (f *Feature) imageSendMenu(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	type option struct {
		id    string
		label string
		burn  int
	}
	options := []option{
		{"plain", i18n.T("lanchat.burn.plain"), 0},
		{"burn3", i18n.Tf("lanchat.burn.option", "n", strconv.Itoa(BurnSec3)), BurnSec3},
		{"burn5", i18n.Tf("lanchat.burn.option", "n", strconv.Itoa(BurnSec5)), BurnSec5},
		{"burn10", i18n.Tf("lanchat.burn.option", "n", strconv.Itoa(BurnSec10)), BurnSec10},
	}
	// 文件传输助手不过网络，阅后即焚没有意义。
	if strings.HasPrefix(f.activeConv, "m:") {
		options = options[:1]
	}
	for _, item := range options {
		cc := c.Key("lanchat.imageMenu." + item.id)
		row := ui.Row(cc).FillWidth().PadX(8).PadY(5).Radius(4).
			Hit(ui.ID(cc), item.label).Hover(ui.Look{}.Background(theme.Hover))
		clicked := row.Clicked()
		row.Children(func() { ui.Text(cc, item.label).FontSize(11) })
		if clicked {
			f.imageMenuOpen = false
			f.pickAndSendFile(c, true, item.burn)
		}
	}
}

func (f *Feature) chatHeader() (title, subtitle string) {
	peerID := DirectPeerID(f.activeConv, f.ident.NodeID)
	alias := f.aliasFor(peerID)
	if alias != "" {
		title = alias
	}
	if title == "" {
		for _, conv := range f.conversations {
			if conv.ID == f.activeConv && strings.TrimSpace(conv.Title) != "" {
				title = conv.Title
				break
			}
		}
	}
	if title == "" {
		title = shortNode(peerID)
	}
	if strings.HasPrefix(f.activeConv, "m:") {
		if strings.TrimSpace(title) == "" {
			title = f.deps.I18n.T("lanchat.h5.assistant")
		}
		subtitle = f.deps.I18n.T("lanchat.h5.assistantHint")
		if f.currentH5() == nil {
			subtitle = f.deps.I18n.T("lanchat.h5.notRunning")
		}
		return title, subtitle
	}
	peer, ok := f.peerByID(peerID)
	if !ok {
		return title, f.deps.I18n.T("lanchat.chat.unknownPeer")
	}
	if peer.Anonymous && peer.IP != "" && alias == "" {
		title = peer.IP
	}
	state := f.deps.I18n.T("lanchat.network.offline")
	if peer.Connected {
		state = f.deps.I18n.T("lanchat.network.connected")
	}
	return title, peer.IP + " · " + f.roleLabel(peer.Role) + " · " + state
}

func (f *Feature) peerStatusText() string {
	peerID := DirectPeerID(f.activeConv, f.ident.NodeID)
	peer, ok := f.peerByID(peerID)
	if !ok {
		return f.deps.I18n.T("lanchat.chat.unknownPeer")
	}
	if peer.Connected {
		return peer.IP
	}
	return f.deps.I18n.T("lanchat.chat.offlineHint")
}

func (f *Feature) peerLabel(peer PeerView) string {
	if alias := f.aliasFor(peer.NodeID); alias != "" {
		return alias
	}
	if peer.Anonymous || strings.TrimSpace(peer.Nick) == "" {
		return peer.IP
	}
	return peer.Nick
}

func (f *Feature) groupHeader(c ui.C, group Group) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
		if bitmap := f.groupAvatarBitmap(group, 32); bitmap != nil {
			ui.Image(c, *bitmap).Size(32, 32)
		}
		ui.Column(c).Gap(2).Children(func() {
			ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
				ui.Text(c, group.Name).FontSize(14).Bold()
				if group.IsOwner(f.ident.NodeID) {
					ui.Badge(c, i18n.T("lanchat.group.owner")).Secondary()
				}
				if group.Hidden {
					ui.Badge(c, i18n.T("lanchat.group.hidden")).Secondary()
				}
			})
			ui.Text(c, i18n.Tf("lanchat.group.members", "n", strconv.Itoa(len(group.Members)))).FontSize(10).Muted()
		})
		if announcement := strings.TrimSpace(group.Announcement); announcement != "" {
			f.groupAnnouncementBar(c, group, announcement)
		} else {
			ui.Text(c, "").Grow(1)
		}
		if chatIconButton(c, kit.IconActionSearch, i18n.T("lanchat.search.entry")).Clicked() {
			f.openChatSearch(f.activeConv)
		}
		if chatIconButton(c, kit.IconActionFolder, i18n.T("lanchat.files.entry")).Clicked() {
			f.openChatFiles(f.activeConv)
		}
		membersLabel := i18n.T("lanchat.group.membersTitle")
		members := ui.Button(c, membersLabel).Icon(kit.IconActionUsers).
			Ghost().IconOnly().Tooltip(membersLabel)
		if f.membersOpen {
			members = members.Outline()
		}
		if members.Clicked() {
			f.openGroupDialog(f.activeConv, true)
		}
		settingsLabel := i18n.T("lanchat.group.settingsTitle")
		settings := ui.Button(c, settingsLabel).Icon(kit.IconNavSettings).
			Ghost().IconOnly().Tooltip(settingsLabel)
		if f.settingsOpen {
			settings = settings.Outline()
		}
		if settings.Clicked() {
			f.openGroupDialog(f.activeConv, false)
		}
	})
}

// groupAnnouncementBar 是群头部红框位置的公告条：单行省略、可折叠、点击看详情。
func (f *Feature) groupAnnouncementBar(c ui.C, group Group, text string) {
	i18n := f.deps.I18n
	theme := c.Theme()
	if f.annCollapsed[group.ID] {
		// 收起态也要占满中间剩余宽度，否则右侧功能按钮会被带到左边。
		ui.Row(c.Key("lanchat.ann." + group.ID + ".collapsed")).Grow(1).Children(func() {
			label := i18n.T("lanchat.group.announcement")
			btn := ui.Button(c.Key("lanchat.ann."+group.ID+".expand"), label).
				Icon(kit.IconActionDown).Ghost().Small().Tooltip(i18n.T("lanchat.group.announcementExpand"))
			if btn.Clicked() {
				if f.annCollapsed == nil {
					f.annCollapsed = map[string]bool{}
				}
				f.annCollapsed[group.ID] = false
				f.invalidate()
			}
		})
		return
	}
	key := c.Key("lanchat.ann." + group.ID)
	box := ui.Row(key).Grow(1).PadX(8).PadY(4).Radius(6).Background(theme.Card).
		Hit(ui.ID(key), text).Hover(ui.Look{}.Background(theme.Hover))
	if box.Clicked() {
		f.annOpen = true
		f.annConv = GroupConvID(group.ID)
		f.invalidate()
	}
	box.Children(func() {
		ui.Text(key, i18n.T("lanchat.group.announcement")+"："+text).FontSize(10).Muted().Ellipsis()
	})
	if chatIconButton(key.Key("collapse"), kit.IconActionUp, i18n.T("lanchat.group.announcementCollapse")).Clicked() {
		if f.annCollapsed == nil {
			f.annCollapsed = map[string]bool{}
		}
		f.annCollapsed[group.ID] = true
		f.invalidate()
	}
}

// avatarPickerDialog 是个人预设头像选择弹窗。
func (f *Feature) avatarPickerDialog(c ui.C) {
	if !f.avatarPickerOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Modal(c, &f.avatarPickerOpen, i18n.T("lanchat.avatarPresetTitle"),
		ui.ModalSpec{Width: 560, Height: 434},
		func() {
			// 20 个预设分 5 列、自己滚动：固定高度弹窗里不能靠行数硬撑。
			ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for start := 0; start < len(avatarPresets); start += 5 {
						end := min(start+5, len(avatarPresets))
						rowKey := c.Key("lanchat.avatar.presets." + strconv.Itoa(start))
						ui.Row(rowKey).Gap(6).Children(func() {
							for _, preset := range avatarPresets[start:end] {
								key := rowKey.Key("lanchat.avatar.preset." + preset.ID)
								box := ui.Column(key).Pad(4).Radius(8).Items(ui.Center).Gap(4).
									Hit(ui.ID(key), i18n.T(preset.NameKey)).Hover(ui.Look{}.Background(theme.Hover))
								box.Children(func() {
									if bitmap := presetAvatarBitmap(preset.ID, 56); bitmap != nil {
										ui.Image(key, *bitmap).Size(56, 56)
									}
									ui.Text(key, i18n.T(preset.NameKey)).FontSize(9).Muted()
								})
								if box.Clicked() {
									f.choosePresetAvatar(preset.ID)
								}
							}
						})
					}
				})
			})
		},
		func() {
			if chatIconButton(c, kit.IconActionClose, i18n.T("common.cancel")).Clicked() {
				f.avatarPickerOpen = false
				f.invalidate()
			}
		})
}

// announcementDialog 展示群公告详情。
func (f *Feature) announcementDialog(c ui.C) {
	if !f.annOpen {
		return
	}
	i18n := f.deps.I18n
	group, ok := f.groupForConv(f.annConv)
	if !ok || strings.TrimSpace(group.Announcement) == "" {
		f.annOpen = false
		return
	}
	ui.Modal(c, &f.annOpen, i18n.Tf("lanchat.group.announcementDetail", "name", group.Name),
		ui.ModalSpec{Width: 460, Height: 320},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
					ui.Wrap(c, group.Announcement).FontSize(12).OverflowWrap(ui.OverflowWrapAnywhere)
				})
			})
		},
		func() {
			if chatIconButton(c, kit.IconActionClose, i18n.T("common.cancel")).Clicked() {
				f.annOpen = false
				f.invalidate()
			}
		})
}

// openGroupDialog 打开群成员或群设置弹窗，并同步草稿字段。
func (f *Feature) openGroupDialog(convID string, members bool) {
	group, ok := f.groupForConv(convID)
	if !ok {
		return
	}
	f.groupDialogConv = convID
	f.groupDraftName = group.Name
	f.groupDraftAnn = group.Announcement
	f.groupErr = ""
	f.kickConfirm = ""
	f.disbandConfirm = false
	f.invitePicks = map[string]bool{}
	if members {
		f.membersOpen = true
		f.settingsOpen = false
	} else {
		f.settingsOpen = true
		f.membersOpen = false
	}
	f.invalidate()
}

// memberLabel 返回群成员在弹窗里的显示名：自己用本机昵称，其余走备注/昵称。
func (f *Feature) memberLabel(nodeID string) string {
	if nodeID == f.ident.NodeID {
		if nick := strings.TrimSpace(f.displayNick()); nick != "" {
			return nick
		}
		return f.deps.I18n.T("lanchat.group.me")
	}
	if label := f.peerLabelByID(nodeID); label != "" {
		return label
	}
	return shortNode(nodeID)
}

// memberOnline 报告成员当前是否在线（自己恒为在线）。
func (f *Feature) memberOnline(nodeID string) bool {
	if nodeID == f.ident.NodeID {
		return true
	}
	peer, ok := f.peerByID(nodeID)
	return ok && peer.Online
}

// groupMembersDialog 是群成员弹窗：成员列表 + 群主移人 + 邀请新成员。
func (f *Feature) groupMembersDialog(c ui.C) {
	if !f.membersOpen {
		return
	}
	i18n := f.deps.I18n
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || group.Disbanded || !group.HasMember(f.ident.NodeID) {
		f.membersOpen = false
		return
	}
	owner := group.IsOwner(f.ident.NodeID)
	ui.Modal(c, &f.membersOpen, i18n.Tf("lanchat.group.membersTitle", "name", group.Name),
		ui.ModalSpec{Width: 540, Height: 520},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("lanchat.group.members", "n", strconv.Itoa(len(group.Members)))).FontSize(10).Muted()
				ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for _, member := range group.Members {
							f.groupMemberRow(c, group, member, owner)
						}
					})
				})
				ui.Divider(c)
				f.groupInviteSection(c, group)
				if f.groupErr != "" {
					ui.Text(c, f.groupErr).FontSize(10).Color(c.Theme().Danger)
				}
			})
		},
		func() {
			if chatIconButton(c, kit.IconActionClose, i18n.T("common.cancel")).Clicked() {
				f.membersOpen = false
				f.kickConfirm = ""
				f.invitePicks = nil
				f.invalidate()
			}
		})
}

func (f *Feature) groupMemberRow(c ui.C, group Group, member string, owner bool) {
	i18n := f.deps.I18n
	cc := c.Key("lanchat.group.member." + member)
	row := ui.Row(cc).FillWidth().PadX(4).PadY(6).Gap(8).Items(ui.Center)
	row.Children(func() {
		f.avatarBadge(cc, member, f.memberLabel(member), 26)
		ui.Column(cc).Grow(1).Gap(1).Children(func() {
			ui.Row(cc).Items(ui.Center).Gap(6).Children(func() {
				ui.Text(cc, f.memberLabel(member)).FontSize(12).Grow(1).Ellipsis()
				if group.IsOwner(member) {
					ui.Badge(cc, i18n.T("lanchat.group.owner")).Secondary()
				}
			})
			status := i18n.T("lanchat.group.offline")
			if f.memberOnline(member) {
				status = i18n.T("lanchat.group.online")
			}
			ui.Text(cc, status).FontSize(9).Muted()
		})
		if owner && member != f.ident.NodeID {
			if f.kickConfirm == member {
				if chatIconButton(cc, kit.IconActionCheck, i18n.T("lanchat.group.removeConfirm")).
					DestructiveOutline().Clicked() {
					f.kickGroupMember(member)
				}
				if chatIconButton(cc, kit.IconActionClose, i18n.T("common.cancel")).Clicked() {
					f.kickConfirm = ""
					f.invalidate()
				}
				return
			}
			removeLabel := i18n.T("lanchat.group.remove")
			if ui.Button(cc, removeLabel).Icon(kit.IconActionLogout).
				DestructiveOutline().IconOnly().Tooltip(removeLabel).Clicked() {
				f.kickConfirm = member
				f.invalidate()
			}
		}
	})
}

// groupInviteSection 是成员弹窗底部的邀请区：所有成员都能邀请，与微信一致。
func (f *Feature) groupInviteSection(c ui.C, group Group) {
	i18n := f.deps.I18n
	if f.invitePicks == nil {
		f.invitePicks = map[string]bool{}
	}
	ui.Text(c, i18n.T("lanchat.group.inviteSection")).FontSize(10).Muted()
	shown := 0
	ui.Row(c).FillWidth().Gap(6).Children(func() {
		for _, peer := range f.snapshot().Peers {
			if peer.Invisible || peer.NodeID == f.ident.NodeID || group.HasMember(peer.NodeID) {
				continue
			}
			shown++
			cc := c.Key("lanchat.group.invite." + peer.NodeID)
			btn := ui.Button(cc, f.peerLabel(peer)).Small()
			if f.invitePicks[peer.NodeID] {
				btn = btn.Outline()
			} else {
				btn = btn.Ghost()
			}
			if btn.Clicked() {
				f.invitePicks[peer.NodeID] = !f.invitePicks[peer.NodeID]
			}
		}
	})
	if shown == 0 {
		ui.Text(c, i18n.T("lanchat.group.noContacts")).FontSize(10).Muted()
	}
	selected := 0
	for _, picked := range f.invitePicks {
		if picked {
			selected++
		}
	}
	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		ui.Text(c, i18n.Tf("lanchat.group.inviteCount", "n", strconv.Itoa(selected))).FontSize(10).Muted().Grow(1)
		confirmLabel := i18n.T("lanchat.group.inviteConfirm")
		invite := ui.Button(c, confirmLabel).Outline().Disabled(selected == 0)
		if invite.Clicked() {
			f.inviteMembers()
		}
	})
}

// groupSettingsDialog 是群设置弹窗：名称/公告（群主可改）、群主信息、退出与解散。
func (f *Feature) groupSettingsDialog(c ui.C) {
	if !f.settingsOpen {
		return
	}
	i18n := f.deps.I18n
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || group.Disbanded || !group.HasMember(f.ident.NodeID) {
		f.settingsOpen = false
		return
	}
	owner := group.IsOwner(f.ident.NodeID)
	// 上半部分（名称/头像/类型/公告/保存）塞进滚动区：窗口最小 560 高，
	// 弹窗不能更高，内容多时滚动；解散/退出这类危险操作固定在底部，永远可见。
	// footer 传 nil：标题栏 ×、Esc、点遮罩已能关闭。
	ui.Modal(c, &f.settingsOpen, i18n.Tf("lanchat.group.settingsTitle", "name", group.Name),
		ui.ModalSpec{Width: 540, Height: 560},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
					ui.Column(c).FillWidth().Gap(8).Children(func() {
						ui.Text(c, i18n.T("lanchat.group.name")).FontSize(10).Muted()
						if owner {
							ui.TextField(c, &f.groupDraftName, "", i18n.T("lanchat.group.namePlaceholder")).FillWidth()
						} else {
							ui.Text(c, group.Name).FontSize(12)
						}

						f.groupAvatarSection(c, group, owner)
						f.groupVisibilitySection(c, group, owner)

						ui.Text(c, i18n.T("lanchat.group.announcement")).FontSize(10).Muted()
						if owner {
							ui.TextArea(c, &f.groupDraftAnn, "", i18n.T("lanchat.group.announcementPlaceholder")).
								FillWidth().Height(84)
						} else if strings.TrimSpace(group.Announcement) == "" {
							ui.Text(c, i18n.T("lanchat.group.announcementEmpty")).FontSize(11).Muted()
						} else {
							ui.Wrap(c, group.Announcement).FontSize(11).OverflowWrap(ui.OverflowWrapAnywhere)
						}

						ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
							ui.Text(c, i18n.T("lanchat.group.ownerLabel")).FontSize(10).Muted()
							ui.Text(c, f.memberLabel(group.Owner)).FontSize(11)
							ui.Badge(c, i18n.T("lanchat.group.owner")).Secondary()
							ui.Text(c, i18n.Tf("lanchat.group.members", "n", strconv.Itoa(len(group.Members)))).FontSize(10).Muted().Grow(1)
						})
						if f.groupErr != "" {
							ui.Text(c, f.groupErr).FontSize(10).Color(c.Theme().Danger)
						}
						if owner {
							ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
								if ui.Button(c, i18n.T("lanchat.group.saveSettings")).Outline().Clicked() {
									f.saveGroupSettings()
								}
								ui.Text(c, i18n.T("lanchat.group.ownerHint")).FontSize(9).Muted()
							})
						}
					})
				})
				ui.Divider(c)
				if owner {
					f.disbandSection(c)
				} else {
					f.leaveSection(c)
				}
			})
		}, nil)
	// 弹窗因任何方式关闭（×、Esc、遮罩）都复位两段确认：残留的话下次打开
	// 会停在「确认解散」态，一点就真解散。
	if !f.settingsOpen {
		f.leaveConfirm = false
		f.disbandConfirm = false
	}
}

// groupAvatarSection 是群头像选择：群主点预设即时生效。
func (f *Feature) groupAvatarSection(c ui.C, group Group, owner bool) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Text(c, i18n.T("lanchat.group.avatar")).FontSize(10).Muted()
	// 20 个预设横排会溢出，用自动换行的 Flow；每格 26px + 间隔，两行放得下。
	ui.Flow(c).Gap(6).LineGap(6).Children(func() {
		for _, preset := range avatarPresets {
			key := c.Key("lanchat.group.avatar." + preset.ID)
			box := ui.Column(key).Pad(2).Radius(6)
			if group.Avatar == preset.ID {
				box = box.Background(theme.Accent)
			}
			if owner {
				box = box.Hit(ui.ID(key), i18n.T(preset.NameKey)).Hover(ui.Look{}.Background(theme.Hover))
			}
			box.Children(func() {
				if bitmap := presetAvatarBitmap(preset.ID, 26); bitmap != nil {
					ui.Image(key, *bitmap).Size(26, 26)
				}
			})
			if owner && box.Clicked() {
				f.setGroupAvatar(preset.ID)
			}
		}
	})
	ui.Text(c, i18n.T("lanchat.group.avatarHint")).FontSize(9).Muted()
}

// groupVisibilitySection 是公开/隐藏切换：群主可改，成员只读。
func (f *Feature) groupVisibilitySection(c ui.C, group Group, owner bool) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.group.visibility")).FontSize(10).Muted()
	if owner {
		ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
			options := []struct {
				hidden bool
				key    string
			}{
				{false, "lanchat.group.visibilityPublic"},
				{true, "lanchat.group.visibilityHidden"},
			}
			for _, option := range options {
				cc := c.Key("lanchat.group.visibility." + strconv.FormatBool(option.hidden))
				btn := ui.Button(cc, i18n.T(option.key))
				if group.Hidden == option.hidden {
					btn = btn.Outline()
				} else {
					btn = btn.Ghost()
				}
				if btn.Clicked() && group.Hidden != option.hidden {
					f.setGroupVisibility(option.hidden)
				}
			}
		})
	} else {
		stateKey := "lanchat.group.visibilityPublic"
		if group.Hidden {
			stateKey = "lanchat.group.visibilityHidden"
		}
		ui.Text(c, i18n.T(stateKey)).FontSize(11)
	}
	ui.Text(c, i18n.T("lanchat.group.visibilityHint")).FontSize(9).Muted()
}

func (f *Feature) saveGroupSettings() {
	if strings.TrimSpace(f.groupDraftName) == "" {
		f.groupErr = f.deps.I18n.T("lanchat.group.nameRequired")
		f.invalidate()
		return
	}
	f.renameGroup(f.groupDraftName)
	if f.groupErr != "" {
		return
	}
	f.setGroupAnnouncement(f.groupDraftAnn)
}

// disbandSection 是群设置里的危险操作：群主解散群聊（两步确认）。
func (f *Feature) disbandSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.group.disbandHint")).FontSize(9).Muted()
	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		if f.disbandConfirm {
			if ui.Button(c, i18n.T("lanchat.group.disbandConfirm")).DestructiveOutline().Clicked() {
				f.disbandGroup()
			}
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.disbandConfirm = false
				f.invalidate()
			}
			return
		}
		if ui.Button(c, i18n.T("lanchat.group.disband")).DestructiveOutline().Clicked() {
			f.disbandConfirm = true
			f.invalidate()
		}
	})
}

// leaveSection 是普通成员的退出入口（两步确认）。
func (f *Feature) leaveSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.group.leaveHint")).FontSize(9).Muted()
	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		if f.leaveConfirm {
			if ui.Button(c, i18n.T("lanchat.group.leaveConfirm")).DestructiveOutline().Clicked() {
				f.leaveGroup()
			}
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.leaveConfirm = false
				f.invalidate()
			}
			return
		}
		if ui.Button(c, i18n.T("lanchat.group.leave")).DestructiveOutline().Clicked() {
			f.leaveConfirm = true
			f.invalidate()
		}
	})
}

func (f *Feature) messageRow(row ui.ListRow, menuAnchor *ui.Box) {
	if row.Index < 0 || row.Index >= len(f.messages) {
		return
	}
	msg := f.messages[row.Index]
	own := msg.From == f.ident.NodeID
	name := f.senderName(msg)
	// 群系统提示：整行居中，不带头像、昵称与三点菜单。
	if msg.Kind == MsgKindSystem {
		row.Element.PadX(kit.PagePad).PadY(6).FillWidth()
		row.Element.Children(func() { f.systemNotice(row.C, msg) })
		return
	}
	// 同一个人连续发言时收紧间距，换人才留一口气：长对话看起来是一组而不是散点。
	gap := float32(12)
	if row.Index > 0 && f.messages[row.Index-1].From == msg.From {
		gap = 2
	}
	row.Element.PadX(kit.PagePad).PadY(gap / 2).FillWidth()
	row.Element.Children(func() {
		ui.Row(row.C).FillWidth().Items(ui.Start).Gap(8).Children(func() {
			if own {
				ui.Spacer(row.C)
				f.bubble(row.C, msg, true, menuAnchor)
				f.messageAvatar(row.C, msg.From, name)
				return
			}
			f.messageAvatar(row.C, msg.From, name)
			f.bubble(row.C, msg, false, menuAnchor)
			ui.Spacer(row.C)
		})
	})
}

// messageAvatar 画消息行外侧头像。
//
// 群聊里点别人的头像直接开与他的私聊：群里一句话说到一半想单独聊，不必再回联系人页找人。
// 自己与系统消息的头像不可点（前者是私聊自己，后者没有对应节点）。
func (f *Feature) messageAvatar(c ui.C, nodeID, name string) {
	if nodeID != "" && nodeID != f.ident.NodeID && GroupIDFromConv(f.activeConv) != "" {
		cc := c.Key("lanchat.avatar." + nodeID)
		label := f.deps.I18n.Tf("lanchat.chat.directTo", "name", name)
		avatar := ui.Row(cc).Radius(15).Hit(ui.ID(cc), label).
			Hover(ui.Look{}.Background(c.Theme().Hover)).Tooltip(label)
		clicked := avatar.Clicked()
		avatar.Children(func() { f.avatarBadge(cc, nodeID, name, 30) })
		if clicked {
			f.startConversation(nodeID)
		}
		return
	}
	f.avatarBadge(c, nodeID, name, 30)
}

// systemNotice 画居中的群系统提示：小字 + 圆角胶囊底，不占整行宽度。
func (f *Feature) systemNotice(c ui.C, msg Message) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
		ui.Column(c).MaxWidthPercent(80).Items(ui.Center).PadX(10).PadY(4).Radius(12).
			Background(theme.Muted).Children(func() {
			ui.Text(c, msg.Text).FontSize(10).Muted()
		})
	})
}

// avatarBadge 画圆形头像：有自定义头像用图，否则用显示名首字占位。
// nodeID 为空（群聊）时直接走首字兜底。
func (f *Feature) avatarBadge(c ui.C, nodeID, name string, size float32) {
	if nodeID != "" {
		if bitmap := f.avatarBitmap(nodeID); bitmap != nil {
			ui.Image(c, *bitmap).Size(size, size)
			return
		}
	}
	theme := c.Theme()
	fontSize := float32(11)
	if size >= 32 {
		fontSize = 13
	}
	ui.Column(c).Width(size).Height(size).Radius(size / 2).Items(ui.Center).Justify(ui.Center).
		Background(theme.Accent).Children(func() {
		ui.Text(c, avatarInitial(name)).FontSize(fontSize).Bold().Color(theme.AccentForeground)
	})
}

// assistantBadge 画「文件传输助手」的固定图标头像。
func (f *Feature) assistantBadge(c ui.C, size float32) {
	theme := c.Theme()
	ui.Column(c).Width(size).Height(size).Radius(size / 2).Items(ui.Center).Justify(ui.Center).
		Background(theme.Accent).Children(func() {
		ui.Icon(c, kit.IconNavLanChat).Size(size*0.58, size*0.58).Color(theme.AccentForeground)
	})
}

// senderName 返回气泡与头像占位使用的发送人显示名。
func (f *Feature) senderName(msg Message) string {
	if msg.From == f.ident.NodeID {
		return f.deps.I18n.T("lanchat.chat.me")
	}
	if alias := f.aliasFor(msg.From); alias != "" {
		return alias
	}
	name := msg.FromNick
	if peer, ok := f.peerByID(msg.From); ok && peer.Anonymous && peer.IP != "" {
		name = peer.IP
	}
	if strings.TrimSpace(name) == "" {
		name = shortNode(msg.From)
	}
	return name
}

// avatarInitial 取显示名的首字符作为头像占位。
func avatarInitial(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "?"
	}
	runes := []rune(name)
	return string(runes[0])
}

// unreadLabel 生成未读角标文本，99+ 封顶。
func unreadLabel(count int) string {
	if count > 99 {
		return "99+"
	}
	return strconv.Itoa(count)
}

// chatIconButton 是聊天页的图标按钮：文字只作为无障碍名与悬浮提示。
func chatIconButton(c ui.C, icon gfx.Icon, label string) ui.Box {
	return ui.Button(c, label).Icon(icon).Ghost().IconOnly().Tooltip(label)
}

func (f *Feature) bubble(c ui.C, msg Message, own bool, menuAnchor *ui.Box) {
	theme := c.Theme()
	// 外层列不设底色：昵称/时间与三点按钮都在气泡外，正文拿满气泡宽度。
	ui.Column(c).MaxWidthPercent(bubbleMaxWidthPercent).MaxWidth(bubbleMaxWidth).Gap(3).Children(func() {
		f.bubbleMeta(c, msg, own, menuAnchor)

		// 已撤销：位置和头像保留，只留一行灰色提示，不再暴露正文与附件。
		// 提示文字用 Wrap 段落且不再声明 MaxWidth——内层再套一遍 MaxWidthPercent
		// 会被按外层宽度的百分比截住，布局收敛后正好等于元信息行的宽度，
		// 纯 Text 超宽直接打省略号（普通消息没事，因为正文是 Wrap 段落）。
		if msg.Revoked {
			text := f.deps.I18n.T("lanchat.message.revokedOther")
			if own {
				text = f.deps.I18n.T("lanchat.message.revokedSelf")
			}
			ui.Column(c).PadX(12).PadY(9).Radius(12).Background(theme.Muted).Children(func() {
				ui.Wrap(c, text).FontSize(11).Muted()
			})
			return
		}

		background := kit.BubbleSurface(*theme, own)
		ui.Column(c).PadX(12).PadY(9).Radius(12).Gap(4).Background(background).
			Shadow(kit.BubbleShadow(*theme)).Children(func() {
			// 正文套一层 TextSelectionArea：气泡里的文字可以拖选、双击选词、Ctrl+C 复制，
			// 右键出「复制 / 全选」。选择区只能放在气泡里——ui.List 的行在列表自己的
			// Draw 回调里声明，外层的选择区收集不到行内文本（实测为空）。
			ui.TextSelectionArea(c, f.selectArea(msg.ID)).FillWidth().Children(func() {
				if msg.ReplyToID != "" {
					f.replyQuote(c, msg)
				}
				if msg.File != nil {
					f.fileContent(c, msg, own)
					return
				}
				f.richContent(c, msg)
			})
		})
	})
}

// bubbleMeta 画气泡外的元信息行：对方显示昵称，双方都显示时间，右端是三点菜单。
//
// 放在气泡外是这次改版的核心：正文可用宽度从「气泡宽 - 元信息」变成整条气泡宽。
func (f *Feature) bubbleMeta(c ui.C, msg Message, own bool, menuAnchor *ui.Box) {
	i18n := f.deps.I18n
	name := f.senderName(msg)
	ui.Row(c).Items(ui.Center).Gap(6).PadX(4).Children(func() {
		if !own {
			ui.Text(c, name).FontSize(10).Muted()
		}
		ui.Text(c, msg.TS.Local().Format("15:04")).FontSize(9).Muted()

		moreLabel := i18n.T("lanchat.message.more")
		more := chatIconButton(c, kit.IconActionMore, moreLabel)
		// 菜单打开期间每帧把锚点交给本次绘制的局部变量。
		if menuAnchor != nil && f.menuMsgID == msg.ID {
			*menuAnchor = more
		}
		if more.Clicked() {
			if f.menuOpen && f.menuMsgID == msg.ID {
				f.menuOpen = false
			} else {
				f.menuOpen = true
				f.menuMsgID = msg.ID
				f.menuMsg = msg
				if menuAnchor != nil {
					*menuAnchor = more
				}
			}
		}
	})
}

// messageMenu 是气泡三点菜单：撤销（3 分钟内）/ 引用回复 / 复制 / 收藏。
func (f *Feature) messageMenu(c ui.C, msg Message) {
	i18n := f.deps.I18n
	theme := c.Theme()
	type menuItem struct {
		id    string
		label string
		run   func()
	}
	var items []menuItem
	if f.canRevoke(msg) {
		items = append(items, menuItem{"revoke", i18n.T("lanchat.message.revoke"), func() { f.revokeMessage(msg) }})
	}
	if msg.File != nil {
		items = append(items, menuItem{"openFile", i18n.T("lanchat.message.openFile"), func() {
			f.openChatFilesAt(msg.ConvID, msg.ID)
		}})
	}
	items = append(items,
		menuItem{"reply", i18n.T("lanchat.message.reply"), func() { f.startReply(msg) }},
		menuItem{"copy", i18n.T("lanchat.message.copy"), func() { f.copyMessage(msg) }},
		menuItem{"favorite", i18n.T("lanchat.favorite"), func() { f.favoriteMessage(msg) }},
	)
	for _, item := range items {
		cc := c.Key("lanchat.msgMenu." + msg.ID + "." + item.id)
		row := ui.Row(cc).FillWidth().PadX(8).PadY(5).Radius(4).
			Hit(ui.ID(cc), item.label).Hover(ui.Look{}.Background(theme.Hover))
		clicked := row.Clicked()
		row.Children(func() { ui.Text(cc, item.label).FontSize(11) })
		if clicked {
			f.menuOpen = false
			f.menuMsgID = ""
			item.run()
		}
	}
}

// replyQuote 画气泡顶部的引用块。
func (f *Feature) replyQuote(c ui.C, msg Message) {
	i18n := f.deps.I18n
	name := strings.TrimSpace(msg.ReplyToNick)
	if name == "" {
		name = i18n.T("lanchat.message.unknownSender")
	}
	text := strings.TrimSpace(msg.ReplyToText)
	if text == "" {
		text = i18n.T("lanchat.message.empty")
	}
	ui.Column(c).FillWidth().Pad(6).Radius(6).Gap(2).Background(c.Theme().Muted).Children(func() {
		ui.Text(c, i18n.Tf("lanchat.reply.quote", "name", name)).FontSize(9).Muted()
		ui.Text(c, text).FontSize(10).Muted().Ellipsis()
	})
}

// replyBar 是输入区上方的「正在回复」条。
func (f *Feature) replyBar(c ui.C) {
	if f.replyTo == nil {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Row(c).FillWidth().Pad(6).Radius(6).Gap(8).Items(ui.Center).
		Background(theme.Secondary).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, i18n.Tf("lanchat.reply.replying", "name", f.senderName(*f.replyTo))).
				FontSize(10).Muted()
			ui.Text(c, f.replyPreview(*f.replyTo)).FontSize(10).Ellipsis()
		})
		if chatIconButton(c, kit.IconActionClose, i18n.T("lanchat.reply.cancel")).Clicked() {
			f.replyTo = nil
		}
	})
}

// pendingBar 是输入框上方的待发送附件条：粘贴进来的图片/文件先在这里确认。
func (f *Feature) pendingBar(c ui.C) {
	if len(f.pending) == 0 {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
			ui.Text(c, i18n.Tf("lanchat.pending.title", "n", strconv.Itoa(len(f.pending)))).
				FontSize(10).Muted().Grow(1)
			ui.Text(c, humanFileSize(f.pendingBytes())).FontSize(10).Muted()
		})
		ui.Flow(c).Gap(6).LineGap(6).Children(func() {
			for i := range f.pending {
				f.pendingChip(c, i, f.pending[i], theme)
			}
		})
	})
}

// pendingChip 画一个待发送附件：图片给缩略图，文件给图标 + 名称 + 大小。
func (f *Feature) pendingChip(c ui.C, index int, att pendingAttachment, theme *gfx.Theme) {
	cc := c.KeyInt(index)
	ui.Row(cc).Pad(4).Radius(6).Gap(6).Items(ui.Center).MaxWidth(220).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		if att.thumb != nil {
			width, height := fitSize(att.thumb.Width, att.thumb.Height, 32, 32)
			ui.Image(cc, *att.thumb).Size(width, height)
		} else {
			ui.Icon(cc, kit.IconActionFile).Size(16, 16).Color(theme.MutedForeground)
		}
		ui.Column(cc).MaxWidth(140).Gap(1).Children(func() {
			ui.Text(cc, att.item.Name).FontSize(10).Ellipsis()
			ui.Text(cc, humanFileSize(att.item.Size)).FontSize(9).Muted()
		})
		removeLabel := f.deps.I18n.T("lanchat.pending.remove")
		if chatIconButton(cc, kit.IconActionClose, removeLabel).Clicked() {
			f.removePending(index)
		}
	})
}

// richContent 把消息正文按表情标记切段后混排：文本可换行，emoji 行内显示，表情包成卡片。
func (f *Feature) richContent(c ui.C, msg Message) {
	// 骰子不是文字：正文只存点数，界面画拟物骰子。
	if msg.Kind == MsgKindDice {
		f.diceContent(c, msg)
		return
	}
	// 笔记不是普通文本：标题 + md 预览 + 「查看全文」。
	if msg.Kind == MsgKindNote {
		f.noteContent(c, msg)
		return
	}
	segments := parseSegmentsWithMentions(msg.Text, f.mentionMatcherFor(msg.ConvID))
	if len(segments) == 0 {
		return
	}
	if len(segments) == 1 && segments[0].Kind == segText {
		f.richTextParts(c.Key("lanchat.text."+msg.ID), segments[0].Text)
		return
	}
	theme := c.Theme()
	ui.Flow(c).Gap(2).LineGap(2).Items(ui.Center).Children(func() {
		for i, seg := range segments {
			cc := c.Key("lanchat.seg." + msg.ID + "." + strconv.Itoa(i))
			switch seg.Kind {
			case segText:
				f.richTextParts(cc, seg.Text)
			case segMention:
				// 提及用着重色 + 半粗；点到自己的那一段（含 @所有人）再加底色，
				// 长列表里一眼能看到「这条是冲我来的」。提及标记本身不会被拆行。
				label := "@" + seg.Name
				if seg.All || f.isMyMentionName(seg.Name) {
					ui.Text(cc, label).FontSize(13).Color(theme.Primary).Bold().
						Background(theme.Secondary).Radius(4).PadX(2)
				} else {
					ui.Text(cc, label).FontSize(13).Color(theme.Primary).Bold()
				}
			case segEmoji:
				if bitmap := f.emojiBitmap(seg.Name, emojiDisplaySize); bitmap != nil {
					ui.Image(cc, *bitmap).Size(emojiDisplaySize, emojiDisplaySize)
					continue
				}
				ui.Text(cc, emojiToken(seg.Name)).FontSize(13)
			case segSticker:
				if bitmap := f.stickerBitmap(seg.ID, stickerDisplaySize); bitmap != nil {
					width, height := fitSize(bitmap.Width, bitmap.Height, stickerDisplaySize, stickerDisplaySize)
					ui.Column(cc).Radius(8).Border(1, theme.Border).Background(theme.Card).Children(func() {
						ui.Image(cc, *bitmap).Size(width, height)
					})
					continue
				}
				ui.Text(cc, stickerToken(seg.ID)).FontSize(13)
			}
		}
	})
}

// selectArea 返回某条消息正文的选择状态：一个气泡一个，跨帧缓存。
//
// 缓存键是消息 ID：气泡滚出视野再滚回来，选区还在（内容没变，偏移仍成立）。
func (f *Feature) selectArea(msgID string) *ui.TextSelectionState {
	return selectionFor(&f.msgSelects, msgID)
}

// searchSelectArea 是检索结果行的选择状态，按消息 ID 缓存（与气泡各存一份）。
func (f *Feature) searchSelectArea(msgID string) *ui.TextSelectionState {
	return selectionFor(&f.searchSelects, msgID)
}

// selectionFor 按 ID 取（没有就建）一个文本选择状态。
//
// 积累太多就整体清一次：选区只对正看着的内容有意义，旧的偏移也不会再用。
func selectionFor(states *map[string]*ui.TextSelectionState, id string) *ui.TextSelectionState {
	if *states == nil {
		*states = map[string]*ui.TextSelectionState{}
	}
	if state, ok := (*states)[id]; ok {
		return state
	}
	if len(*states) > 512 {
		*states = map[string]*ui.TextSelectionState{}
	}
	state := &ui.TextSelectionState{}
	(*states)[id] = state
	return state
}

// richText 声明一段可换行的正文文本。
//
// 必须用 ui.Wrap 而不是 ui.Text：Flow 只在子元素之间换行，Text 自身不会断行，
// 长文本会整段溢出气泡。
func richText(c ui.C, text string) {
	ui.Wrap(c, text).FontSize(13).LineHeight(20).OverflowWrap(ui.OverflowWrapAnywhere)
}

// richTextParts 画一段正文：普通文本走 Wrap，能识别的链接单独成段并可点击。
//
// 不做「整条消息都是链接」的特判：切开后每段各自成元素，Flow 负责换行，
// 链接不会被拆到两行中间（它是一段独立元素）。
func (f *Feature) richTextParts(c ui.C, text string) {
	parts := splitLinkParts(text)
	if len(parts) == 1 && !parts[0].Link {
		richText(c, parts[0].Text)
		return
	}
	for i, part := range parts {
		cc := c.KeyInt(i)
		if part.Link {
			f.linkPart(cc, part.Text)
			continue
		}
		richText(cc, part.Text)
	}
}

// linkPart 画一段链接文本：链接色 + 悬浮底色，点一下弹「是否打开」确认框。
//
// 直接打开浏览器不礼貌：群里一条伪造网址点一下就跳出去，还是先问一句更稳。
func (f *Feature) linkPart(c ui.C, text string) {
	theme := c.Theme()
	label := f.deps.I18n.Tf("lanchat.link.hint", "url", text)
	// 链接是整体元素、不会折行：超长网址会把气泡撑破，所以显示时中段省略，
	// 悬浮提示与确认框里仍是完整地址。
	display := shortenLink(text)
	box := ui.Row(c).PadX(1).Radius(3).Items(ui.Center).
		Hit(ui.ID(c), label).Hover(ui.Look{}.Background(theme.Hover)).Tooltip(text)
	clicked := box.Clicked()
	box.Children(func() {
		ui.Text(c, display).FontSize(13).Color(kit.LinkColor(*theme))
	})
	if clicked {
		f.askOpenLink(text)
	}
}

// shortenLink 把过长的链接折成「头 …… 尾」，只影响屏上显示。
func shortenLink(text string) string {
	const keepHead, keepTail = 46, 14
	runes := []rune(text)
	if len(runes) <= keepHead+keepTail+1 {
		return text
	}
	return string(runes[:keepHead]) + "…" + string(runes[len(runes)-keepTail:])
}

// askOpenLink 打开「是否在浏览器打开」确认框。
func (f *Feature) askOpenLink(text string) {
	url := linkURL(strings.TrimSpace(text))
	if url == "" {
		return
	}
	f.linkURL = url
	f.linkOpen = true
	f.invalidate()
}

// linkConfirmDialog 是链接确认弹窗：写清要去哪，再问一句。
func (f *Feature) linkConfirmDialog(c ui.C) {
	if !f.linkOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.linkOpen, i18n.T("lanchat.link.title"), ui.ModalSpec{Width: 460},
		func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, i18n.T("lanchat.link.body")).FontSize(11).Muted()
				ui.Wrap(c, f.linkURL).FontSize(12).OverflowWrap(ui.OverflowWrapAnywhere)
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.linkOpen = false
			}
			// 链接文字是控件、不参与文本选择，所以单独给一个「复制链接」：
			// 想收藏一个网址，不必为了复制它去开浏览器。
			if ui.Button(c, i18n.T("lanchat.link.copy")).Ghost().Clicked() {
				if err := app.SetClipboardText(f.linkURL); err != nil {
					f.errText = i18n.Tf("lanchat.copyFailed", "err", err.Error())
				}
				f.linkOpen = false
				f.toaster.Show(i18n.T("lanchat.message.copied"), "", ui.ToastSuccess)
			}
			if ui.Button(c, i18n.T("lanchat.link.open")).Clicked() {
				target := f.linkURL
				f.linkOpen = false
				if err := app.OpenURL(target); err != nil {
					f.errText = i18n.Tf("lanchat.link.failed", "err", err.Error())
				}
				f.invalidate()
			}
		})
}

// ---------- 聊天文件 ----------

// openChatFiles 打开当前会话的聊天文件弹窗，并从数据库加载文件消息。
func (f *Feature) openChatFiles(convID string) {
	if f.chat == nil || convID == "" {
		return
	}
	f.filesConv = convID
	f.filesFocus = ""
	f.filesOpen = true
	f.loadConvFiles()
	f.invalidate()
}

// openChatFilesAt 打开聊天文件弹窗并定位到指定文件消息（气泡三点菜单的「打开文件」）。
func (f *Feature) openChatFilesAt(convID, msgID string) {
	if convID == "" {
		convID = f.activeConv
	}
	f.openChatFiles(convID)
	f.filesFocus = msgID
	for idx, msg := range f.convFiles {
		if msg.ID == msgID {
			f.fileList.ScrollTo(idx, ui.ListCenter)
			break
		}
	}
}

func (f *Feature) loadConvFiles() {
	if f.chat == nil || f.filesConv == "" {
		f.convFiles = nil
		return
	}
	files, err := f.chat.Files(f.filesConv, 500)
	if err != nil {
		f.errText = err.Error()
		f.convFiles = nil
		return
	}
	f.convFiles = files
}

// filesDialog 是聊天文件弹窗：按会话列出全部文件与图片。
func (f *Feature) filesDialog(c ui.C) {
	if !f.filesOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.filesOpen, i18n.T("lanchat.files.title"), ui.ModalSpec{Width: 660, Height: 480},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("lanchat.files.count", "n", strconv.Itoa(len(f.convFiles)))).FontSize(11).Muted()
				if len(f.convFiles) == 0 {
					ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
						ui.Text(c, i18n.T("lanchat.files.empty")).FontSize(12).Muted().Pad(24)
					})
					return
				}
				ui.List(c, &f.fileList, len(f.convFiles), f.convFileRow).
					Grow(1).FillWidth().Label(i18n.T("lanchat.files.title"))
			})
		},
		func() {
			if chatIconButton(c, kit.IconActionClose, i18n.T("lanchat.files.close")).Clicked() {
				f.filesOpen = false
			}
		})
	if !f.filesOpen {
		f.filesConv = ""
		f.filesFocus = ""
		f.convFiles = nil
	}
}

func (f *Feature) convFileRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.convFiles) {
		return
	}
	i18n := f.deps.I18n
	msg := f.convFiles[row.Index]
	file := msg.File
	if file == nil {
		return
	}
	own := msg.From == f.ident.NodeID
	direction := i18n.T("lanchat.files.incoming")
	if own {
		direction = i18n.T("lanchat.files.outgoing")
	}
	row.Element.PadX(10).PadY(8).Gap(10).Items(ui.Center)
	if msg.ID == f.filesFocus {
		row.Element = row.Element.Background(row.C.Theme().Secondary).Radius(6)
	}
	row.Element.Children(func() {
		ui.Column(row.C).Grow(1).Gap(3).Children(func() {
			status := fileStateLabel(i18n, msg, own)
			ui.Row(row.C).FillWidth().Items(ui.Center).Gap(6).Children(func() {
				ui.Text(row.C, file.Name).FontSize(12).Bold().Grow(1).Ellipsis()
				if msg.State == MsgStateFailed || file.State == FileStateFailed || len(file.ReceiptFailedPeers) > 0 {
					ui.Badge(row.C, status).Destructive()
				} else {
					ui.Badge(row.C, status).Secondary()
				}
			})
			meta := humanFileSize(file.Size) + " · " + msg.TS.Local().Format("01-02 15:04") + " · " + direction
			if msg.Kind == MsgKindImage {
				meta = i18n.T("lanchat.files.image") + " · " + meta
			}
			ui.Text(row.C, meta).FontSize(10).Muted().Ellipsis()
		})
		if file.LocalPath != "" {
			if chatIconButton(row.C, kit.IconActionFolder, i18n.T("lanchat.files.openDir")).Clicked() {
				f.revealFile(file.LocalPath)
			}
			if chatIconButton(row.C, kit.IconActionCopy, i18n.T("lanchat.files.copyPath")).Clicked() {
				f.copyFilePath(file.LocalPath)
			}
		} else {
			ui.Text(row.C, i18n.T("lanchat.files.notLocal")).FontSize(10).Muted()
		}
	})
}

// fileStateLabel 返回文件在弹窗里的状态文案。
func fileStateLabel(i18n *kit.I18n, msg Message, own bool) string {
	if msg.File == nil {
		return ""
	}
	if own {
		if len(msg.File.ReceiptFailedPeers) > 0 {
			return i18n.T("lanchat.file.receiptFailed")
		}
		if len(msg.File.ReceiptPeers) > 0 {
			return i18n.T("lanchat.file.receiptReceived")
		}
	}
	switch msg.File.State {
	case FileStateDone:
		if own {
			return i18n.T("lanchat.file.sent")
		}
		return i18n.T("lanchat.file.saved")
	case FileStateReceiving:
		return i18n.T("lanchat.files.receiving")
	case FileStateRejected, FileStateCanceled:
		return i18n.T("lanchat.files.rejected")
	case FileStateFailed:
		return i18n.T("lanchat.file.failed")
	default:
		return i18n.T("lanchat.files.offered")
	}
}

// revealFile 在资源管理器里定位文件。
func (f *Feature) revealFile(path string) {
	if path == "" {
		return
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("explorer", "/select,"+path)
	} else {
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		f.errText = f.deps.I18n.T("lanchat.files.openFailed")
		f.invalidate()
	}
}

func (f *Feature) copyFilePath(path string) {
	if err := clip.SetClipboardText(path); err != nil {
		f.errText = f.deps.I18n.T("lanchat.files.copyFailed")
		f.invalidate()
		return
	}
	f.noticeText = f.deps.I18n.T("lanchat.files.copied")
	f.invalidate()
}

// ---------- 联系人 ----------

func (f *Feature) contactsView(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).FillWidth().FillHeight().Children(func() {
		ui.Tabs(c, &f.contactsTab, []int{contactsTabFriends, contactsTabGroups}, func(v int) string {
			if v == contactsTabGroups {
				return i18n.T("lanchat.contacts.tab.groups")
			}
			return i18n.T("lanchat.contacts.tab.friends")
		}).PadX(kit.PagePad)

		ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
			ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(8).Children(func() {
				if f.contactsTab == contactsTabGroups {
					// 切到群聊 tab 也算「离开好友列表」：再切回来要重测延迟。
					f.friendsDrawn = false
					f.groupsView(c)
					return
				}
				f.friendsView(c)
			})
		})
	})
}

// friendsView 是「好友」子 tab：固定的文件传输助手 + 扫描到的联系人。
func (f *Feature) friendsView(c ui.C) {
	i18n := f.deps.I18n
	// 每次进入好友列表（切页、切 tab）测一轮延迟：列表里的数字总是「刚量的」。
	if !f.friendsDrawn {
		f.friendsDrawn = true
		f.startPingAll()
	}
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
		ui.Text(c, i18n.T("lanchat.contacts.hint")).FontSize(10).Muted().Grow(1)
		label := i18n.T("lanchat.scan.open")
		btn := ui.Button(c, label).Icon(kit.IconActionRefresh).Ghost().Small().Tooltip(label)
		if f.currentEngine() == nil {
			btn = btn.Disabled(true).Tooltip(i18n.T("lanchat.chat.disabled"))
		}
		if btn.Clicked() {
			f.openScanDialog()
		}
	})
	f.assistantRow(c)

	snapshot := f.snapshot()
	shown := 0
	for _, peer := range snapshot.Peers {
		if peer.Invisible {
			continue
		}
		shown++
		f.contactRow(c, peer)
	}
	if shown == 0 {
		ui.Text(c, i18n.T("lanchat.contacts.empty")).FontSize(11).Muted()
	}
}

// groupsView 是「群聊」子 tab：新建群聊 + 已有群列表。
func (f *Feature) groupsView(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
		ui.Text(c, i18n.T("lanchat.contacts.groupsHint")).FontSize(10).Muted().Grow(1)
		if !f.groupCreating {
			newLabel := i18n.T("lanchat.group.new")
			if ui.Button(c, newLabel).Icon(kit.IconActionUserPlus).Outline().IconOnly().Tooltip(newLabel).Clicked() {
				f.groupCreating = true
				f.groupName = ""
				f.groupPicks = map[string]bool{}
				f.groupHidden = false
				f.groupAvatar = ""
				f.invalidate()
			}
		}
	})
	if f.groupCreating {
		f.groupCreateForm(c)
	}

	shown := 0
	for _, conv := range f.conversations {
		if conv.Kind != ConvKindGroup && GroupIDFromConv(conv.ID) == "" {
			continue
		}
		shown++
		f.groupConversationRow(c, conv)
	}
	if shown == 0 && !f.groupCreating {
		ui.Text(c, i18n.T("lanchat.contacts.groupsEmpty")).FontSize(11).Muted()
	}

	public := f.publicGroups()
	ui.Divider(c)
	ui.Text(c, i18n.T("lanchat.group.publicTitle")).FontSize(11).Bold()
	if len(public) == 0 {
		ui.Text(c, i18n.T("lanchat.group.publicEmpty")).FontSize(10).Muted()
		return
	}
	for _, group := range public {
		f.publicGroupRow(c, group)
	}
}

// publicGroupRow 是「可加入的公开群聊」一行。
func (f *Feature) publicGroupRow(c ui.C, group Group) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("lanchat.publicgroup." + group.ID)
	ui.Row(cc).FillWidth().Pad(10).Radius(6).Gap(8).Items(ui.Center).
		Background(theme.Card).Children(func() {
		if bitmap := f.groupAvatarBitmap(group, 24); bitmap != nil {
			ui.Image(cc, *bitmap).Size(24, 24)
		} else {
			f.avatarBadge(cc, "", group.Name, 24)
		}
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, group.Name).FontSize(12).Bold().Ellipsis()
			meta := i18n.Tf("lanchat.group.members", "n", strconv.Itoa(len(group.Members)))
			ui.Text(cc, meta).FontSize(10).Muted().Ellipsis()
		})
		joinLabel := i18n.T("lanchat.group.join")
		if ui.Button(cc, joinLabel).Outline().Small().Clicked() {
			f.joinPublicGroup(group)
		}
	})
}

// groupConversationRow 是群聊列表的一行。
func (f *Feature) groupConversationRow(c ui.C, conv Conversation) {
	theme := c.Theme()
	name := conv.Title
	if strings.TrimSpace(name) == "" {
		name = shortNode(GroupIDFromConv(conv.ID))
	}
	cc := c.Key("lanchat.groupconv." + conv.ID)
	row := ui.Row(cc).FillWidth().Pad(10).Radius(6).Gap(8).Items(ui.Center).
		Background(theme.Card).Hit(ui.ID(cc), name).Hover(ui.Look{}.Background(theme.Hover))
	if row.Clicked() {
		f.tab = tabChat
		f.selectConversation(conv.ID)
	}
	row.Children(func() {
		if group, ok := f.groupForConv(conv.ID); ok {
			if bitmap := f.groupAvatarBitmap(group, 24); bitmap != nil {
				ui.Image(cc, *bitmap).Size(24, 24)
			} else {
				f.avatarBadge(cc, "", name, 24)
			}
		} else {
			f.avatarBadge(cc, "", name, 24)
		}
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Row(cc).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(cc, name).FontSize(12).Bold().Grow(1).Ellipsis()
				if conv.Mentions > 0 {
					ui.Badge(cc, "@").Destructive()
				} else if conv.Unread > 0 {
					ui.Badge(cc, unreadLabel(conv.Unread)).Destructive()
				}
			})
			meta := f.deps.I18n.Tf("lanchat.group.members", "n", strconv.Itoa(len(conv.Members)))
			if strings.TrimSpace(conv.LastText) != "" {
				meta += " · " + conv.LastText
			}
			ui.Text(cc, meta).FontSize(10).Muted().Ellipsis()
		})
	})
}

func (f *Feature) groupCreateForm(c ui.C) {
	i18n := f.deps.I18n
	if f.groupPicks == nil {
		f.groupPicks = map[string]bool{}
	}
	ui.Column(c).FillWidth().Pad(10).Gap(6).Radius(8).Background(c.Theme().Card).Children(func() {
		ui.Text(c, i18n.T("lanchat.group.name")).FontSize(10).Muted()
		ui.TextField(c, &f.groupName, "", i18n.T("lanchat.group.namePlaceholder")).Width(260)
		ui.Text(c, i18n.T("lanchat.group.pickMembers")).FontSize(10).Muted()

		shown := 0
		for _, peer := range f.snapshot().Peers {
			if peer.Invisible || peer.NodeID == f.ident.NodeID {
				continue
			}
			shown++
			cc := c.Key("lanchat.group.pick." + peer.NodeID)
			btn := ui.Button(cc, f.peerLabel(peer)).Small()
			if f.groupPicks[peer.NodeID] {
				btn = btn.Outline()
			} else {
				btn = btn.Ghost()
			}
			if btn.Clicked() {
				f.groupPicks[peer.NodeID] = !f.groupPicks[peer.NodeID]
			}
		}
		if shown == 0 {
			ui.Text(c, i18n.T("lanchat.group.noContacts")).FontSize(10).Muted()
		}

		ui.Text(c, i18n.T("lanchat.group.visibility")).FontSize(10).Muted()
		ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
			for _, option := range []struct {
				hidden bool
				key    string
			}{
				{false, "lanchat.group.visibilityPublic"},
				{true, "lanchat.group.visibilityHidden"},
			} {
				cc := c.Key("lanchat.group.new.visibility." + strconv.FormatBool(option.hidden))
				btn := ui.Button(cc, i18n.T(option.key))
				if f.groupHidden == option.hidden {
					btn = btn.Outline()
				} else {
					btn = btn.Ghost()
				}
				if btn.Clicked() {
					f.groupHidden = option.hidden
					f.invalidate()
				}
			}
		})

		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			createLabel := i18n.T("lanchat.group.create")
			create := ui.Button(c, createLabel).Icon(kit.IconActionCheck).Outline().IconOnly().
				Tooltip(createLabel).Disabled(strings.TrimSpace(f.groupName) == "")
			if create.Clicked() {
				f.createGroup()
			}
			if chatIconButton(c, kit.IconActionClose, i18n.T("common.cancel")).Clicked() {
				f.groupCreating = false
				f.groupName = ""
				f.groupPicks = nil
				f.invalidate()
			}
		})
	})
}

// assistantRow 是联系人列表里固定的「文件传输助手」入口。
func (f *Feature) assistantRow(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	name := i18n.T("lanchat.h5.assistant")
	subtitle := i18n.T("lanchat.h5.assistantHint")
	if !f.cfg.H5.Enabled {
		subtitle = i18n.T("lanchat.h5.needEnable")
	}
	cc := c.Key("lanchat.contact.assistant")
	row := ui.Row(cc).FillWidth().Pad(10).Radius(6).Gap(8).Items(ui.Center).
		Background(theme.Card).Hit(ui.ID(cc), name).Hover(ui.Look{}.Background(theme.Hover))
	if row.Clicked() {
		f.openAssistant()
	}
	row.Children(func() {
		f.assistantBadge(cc, 24)
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, name).FontSize(12).Bold()
			ui.Text(cc, subtitle).FontSize(10).Muted().Ellipsis()
		})
		if unread := f.assistantUnread(); unread > 0 {
			ui.Badge(cc, unreadLabel(unread)).Destructive()
		}
		state := i18n.T("lanchat.h5.disabled")
		if f.cfg.H5.Enabled {
			state = i18n.T("lanchat.h5.enabled")
		}
		ui.Text(cc, state).FontSize(10).Muted()
	})
}

// assistantUnread 返回文件传输助手会话的未读数。
func (f *Feature) assistantUnread() int {
	id := f.assistantConvID()
	for _, conv := range f.conversations {
		if conv.ID == id {
			return conv.Unread
		}
	}
	return 0
}

// openAssistant 打开文件传输助手；设备互联未开启时只提示不进入。
func (f *Feature) openAssistant() {
	if !f.cfg.H5.Enabled {
		f.errText = f.deps.I18n.T("lanchat.h5.needEnable")
		f.invalidate()
		return
	}
	if f.chat == nil {
		return
	}
	f.ensureDeviceConversation()
	f.tab = tabChat
	f.selectConversation(f.assistantConvID())
}

func (f *Feature) contactRow(c ui.C, peer PeerView) {
	i18n := f.deps.I18n
	theme := c.Theme()
	alias := f.aliasFor(peer.NodeID)
	name := f.peerLabel(peer)
	subtitle := peer.IP + ":" + strconv.Itoa(peer.TCPPort)
	if peer.Anonymous && alias == "" {
		// 匿名只展示 IP，不显示昵称。
		subtitle = i18n.T("lanchat.network.anonymous")
	} else if alias != "" && strings.TrimSpace(peer.Nick) != "" {
		// 有备注时把对方昵称放到副标题，保留辨识信息。
		subtitle = peer.Nick + " · " + subtitle
	}

	cc := c.Key("lanchat.contact." + peer.NodeID)
	row := ui.Row(cc).FillWidth().Pad(10).Radius(6).Gap(8).Items(ui.Center).
		Background(theme.Card).Hover(ui.Look{}.Background(theme.Hover))
	open := false
	row.Children(func() {
		f.avatarBadge(cc, peer.NodeID, name, 24)
		info := ui.Column(cc).Grow(1).Gap(2)
		if info.Hit(ui.ID(cc), name).Clicked() {
			open = true
		}
		info.Children(func() {
			ui.Text(cc, name).FontSize(12).Bold()
			ui.Text(cc, subtitle).FontSize(10).Muted()
			// 对方签名：整条展示（emoji 是签名的一部分，去掉就没有「本人感」了）。
			if signature := strings.TrimSpace(peer.Signature); signature != "" {
				ui.Text(cc, signature).FontSize(10).Muted().Ellipsis()
			}
		})
		aliasLabel := i18n.T("lanchat.alias.button")
		if ui.Button(cc.Key("lanchat.alias."+peer.NodeID), aliasLabel).
			Ghost().Small().Tooltip(aliasLabel).Clicked() {
			f.openAliasDialog(peer)
		}
		ui.Text(cc, f.roleLabel(peer.Role)).FontSize(10).Muted()
		state := i18n.T("lanchat.network.offline")
		dot := theme.Muted
		if peer.Online {
			state = i18n.T("lanchat.network.online")
			dot = theme.Success
		}
		ui.Text(cc, "●").FontSize(8).Color(dot)
		ui.Text(cc, state).FontSize(10).Muted()
		// 延迟：只给在线节点看（离线已经有状态字，再挂一个破折号是噪音）。
		if peer.Online {
			if text, color, show := f.pingBadge(peer.NodeID, *theme); show {
				ui.Text(cc, text).FontSize(10).Color(color)
			}
		}
	})
	if open {
		f.startConversation(peer.NodeID)
	}
}

// ---------- 设置 ----------

func (f *Feature) settingsView(c ui.C) {
	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(12).Children(func() {
			f.statusSection(c)
			ui.Divider(c)
			f.profileSection(c)
			ui.Divider(c)
			f.manualSection(c)
			ui.Divider(c)
			f.h5Section(c)
			ui.Divider(c)
			f.storageSection(c)
			ui.Text(c, f.deps.I18n.T("lanchat.notInBackup")).FontSize(10).Muted()
		})
	})
}

func (f *Feature) statusSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.statusTitle")).FontSize(13).Bold()

	ui.Row(c).Items(ui.Center).Gap(10).Children(func() {
		before := f.cfg.Enabled
		// Checkbox 绑定的值要等 Clicked/Changed 被第一次读取时才写回（Viva CheckboxBase 文档），
		// 先读 Clicked 再比较，否则这一帧读到的永远是旧值：开关勾了既不起引擎也不落盘。
		// 顺序也要「先写盘、后启停」：applyAndSave 成功会清空 errText，反过来会把启动失败原因抹掉。
		if ui.Checkbox(c, &f.cfg.Enabled, i18n.T("lanchat.enable")).Clicked() && f.cfg.Enabled != before {
			f.applyAndSave(false)
			if f.cfg.Enabled {
				f.startEngine()
			} else {
				f.stopEngine()
			}
		}
		status := i18n.T("lanchat.status.off")
		if f.cfg.Enabled {
			status = i18n.T("lanchat.status.on")
		}
		ui.Text(c, status).FontSize(11).Muted()

		snapshot := f.snapshot()
		if snapshot.Running {
			ui.Text(c, i18n.Tf("lanchat.roleLine",
				"role", f.roleLabel(snapshot.Role),
				"epoch", strconv.FormatUint(snapshot.Epoch, 10),
			)).FontSize(11).Muted()
		}
	})
	ui.Text(c, i18n.T("lanchat.hint")).FontSize(10).Muted()

	ui.Row(c).Items(ui.Center).Gap(10).Children(func() {
		before := f.cfg.SoundAlert
		// 与「启用局域网聊天」同样的顺序：先读 Clicked 再比较，成功落盘后才更新运行时开关。
		if ui.Checkbox(c, &f.cfg.SoundAlert, i18n.T("lanchat.soundAlert")).Clicked() && f.cfg.SoundAlert != before {
			f.applyAndSave(false)
		}
	})
	ui.Text(c, i18n.T("lanchat.soundAlertHint")).FontSize(10).Muted()

	if snapshot := f.snapshot(); snapshot.Err != "" {
		ui.Text(c, snapshot.Err).FontSize(10).Muted()
	}
}

func (f *Feature) profileSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.profile")).FontSize(13).Bold()

	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, i18n.T("lanchat.nickname")).FontSize(11).Muted()
		if ui.TextField(c, &f.cfg.Nickname, "", "").Width(260).Changed() {
			f.scheduleProfileSave()
		}
	})

	// 签名：必须以标准 emoji 开头。选择器只给 Unicode emoji，
	// 与聊天的微信风格表情（[微笑] 标记 + PNG）是两套东西。
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, i18n.T("lanchat.signature")).FontSize(11).Muted()
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			// 开头那颗 emoji 单独放大显示：规则就是「签名以它为头」。
			ui.Text(c, signatureLead(f.cfg.Signature)).FontSize(18)
			before := f.cfg.Signature
			if ui.TextField(c, &f.cfg.Signature, "", i18n.T("lanchat.signature.placeholder")).
				Width(220).Changed() && f.cfg.Signature != before {
				f.checkSignature()
				f.scheduleProfileSave()
			}
			emojiLabel := i18n.T("lanchat.signature.pick")
			emojiBtn := ui.Button(c, emojiLabel).Icon(kit.IconActionSmile).Outline().Small().Tooltip(emojiLabel)
			if f.sigOpen {
				emojiBtn = emojiBtn.Ghost()
			}
			if emojiBtn.Clicked() {
				f.sigOpen = !f.sigOpen
			}
			f.signatureEmojiPanel(c, emojiBtn)
		})
		if f.sigErr != "" {
			ui.Text(c, f.sigErr).FontSize(10).Color(c.Theme().Danger)
		} else {
			ui.Text(c, i18n.T("lanchat.signature.hint")).FontSize(10).Muted()
		}
	})

	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		ui.Text(c, i18n.T("lanchat.avatar")).FontSize(11).Muted()
		if bitmap := f.avatarBitmap(f.ident.NodeID); bitmap != nil {
			ui.Image(c, *bitmap).Size(32, 32)
		}
		if ui.Button(c, i18n.T("lanchat.avatarPick")).Outline().Small().Clicked() {
			f.pickAvatar()
		}
		if ui.Button(c, i18n.T("lanchat.avatarPreset")).Outline().Small().Clicked() {
			f.avatarPickerOpen = true
			f.invalidate()
		}
	})
	ui.Text(c, i18n.T("lanchat.avatarHint")).FontSize(10).Muted()

	ui.Text(c, i18n.T("lanchat.visibility")).FontSize(11).Muted()
	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		for _, mode := range []string{VisibilityNormal, VisibilityAnonymous, VisibilityInvisible} {
			cc := c.Key("lanchat.visibility." + mode)
			btn := ui.Button(cc, i18n.T("lanchat.visibility."+mode))
			if f.cfg.Visibility == mode {
				btn = btn.Outline()
			} else {
				btn = btn.Ghost()
			}
			if btn.Clicked() && f.cfg.Visibility != mode {
				f.cfg.Visibility = mode
				f.scheduleProfileSave()
			}
		}
	})
	ui.Text(c, i18n.T("lanchat.visibilityHint")).FontSize(10).Muted()

	ui.Row(c).FillWidth().Gap(12).Children(func() {
		ui.Column(c).Width(150).Gap(4).Children(func() {
			ui.Text(c, i18n.T("lanchat.autoAccept")).FontSize(11).Muted()
			ui.TextField(c, &f.autoAcceptText, "", "0").Width(140)
		})
		ui.Column(c).Width(150).Gap(4).Children(func() {
			ui.Text(c, i18n.T("lanchat.imageAuto")).FontSize(11).Muted()
			ui.TextField(c, &f.imageAutoText, "", "2").Width(140)
		})
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, i18n.T("lanchat.downloadDir")).FontSize(11).Muted()
			if ui.TextField(c, &f.cfg.DownloadDir, "", "").FillWidth().Changed() {
				f.scheduleProfileSave()
			}
		})
	})
	// 图片自动接收开关：默认开（≤2MB 直接拉取），不想收图的用户在这里关掉。
	manualBefore := f.cfg.ImagesManual
	ccImage := c.Key("lanchat.imagesManual")
	ui.Row(ccImage).FillWidth().Items(ui.Center).Gap(12).PadTop(2).Children(func() {
		ui.Text(ccImage, i18n.T("lanchat.imagesManual")).FontSize(11).Muted().Grow(1)
		switchBox := ui.Switch(ccImage, &f.cfg.ImagesManual, "").
			Hit(ui.ID(ccImage), i18n.T("lanchat.imagesManual"))
		if switchBox.Clicked() && f.cfg.ImagesManual != manualBefore {
			f.applyAndSave(false)
		}
	})
	ui.Text(c, i18n.T("lanchat.autoAcceptHint")).FontSize(10).Muted()
	ui.Text(c, i18n.T("lanchat.imageAutoHint")).FontSize(10).Muted()

	ui.Row(c).Items(ui.Center).Gap(10).Children(func() {
		if ui.Button(c, i18n.T("lanchat.save")).Clicked() {
			f.applyAndSave(true)
		}
		// 「已保存」不能再常驻：有未落盘改动时明确显示未保存，避免用户以为改完就生效。
		switch {
		case f.profileDirty():
			ui.Text(c, i18n.T("lanchat.unsaved")).FontSize(11).Muted()
		case f.noticeText != "":
			ui.Text(c, f.noticeText).FontSize(11).Muted()
		}
	})
}

func (f *Feature) manualSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.manual")).FontSize(13).Bold()
	ui.Text(c, i18n.T("lanchat.manualHint")).FontSize(10).Muted()

	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		ui.TextField(c, &f.manualInput, "", i18n.T("lanchat.manualPlaceholder")).Width(300)
		if ui.Button(c, i18n.T("lanchat.manualAdd")).Outline().Clicked() {
			f.addManual()
		}
	})
	for _, addr := range f.cfg.ManualPeers {
		cc := c.Key("lanchat.manual.row." + addr)
		ui.Row(cc).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(cc, addr).FontSize(11)
			ui.Spacer(cc)
			if ui.Button(cc.Key("lanchat.manual.remove."+addr), i18n.T("lanchat.manualRemove")).Ghost().Small().Clicked() {
				f.removeManual(addr)
			}
		})
	}
}

func (f *Feature) addManual() {
	addr := strings.TrimSpace(f.manualInput)
	if addr == "" {
		return
	}
	if _, err := parseManualSeed(addr, f.cfg.UDPPort); err != nil {
		f.errText = f.deps.I18n.T("lanchat.manualInvalid")
		f.invalidate()
		return
	}
	for _, existing := range f.cfg.ManualPeers {
		if existing == addr {
			f.errText = f.deps.I18n.T("lanchat.manualDuplicate")
			f.invalidate()
			return
		}
	}
	f.cfg.ManualPeers = append(f.cfg.ManualPeers, addr)
	f.manualInput = ""
	f.applyAndSave(false)
}

func (f *Feature) removeManual(addr string) {
	next := make([]string, 0, len(f.cfg.ManualPeers))
	for _, existing := range f.cfg.ManualPeers {
		if existing != addr {
			next = append(next, existing)
		}
	}
	f.cfg.ManualPeers = next
	f.applyAndSave(false)
}

func (f *Feature) h5Section(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.h5.title")).FontSize(13).Bold()
	ui.Text(c, i18n.T("lanchat.h5.hint")).FontSize(10).Muted()

	before := f.cfg.H5.Enabled
	// 同 statusSection：先读 Clicked 让绑定值写回，否则设备互联开关同样勾了不生效。
	if ui.Checkbox(c, &f.cfg.H5.Enabled, i18n.T("lanchat.h5.enable")).Clicked() && f.cfg.H5.Enabled != before {
		f.applyAndSave(false)
	}

	ui.Text(c, i18n.T("lanchat.h5.ip")).FontSize(11).Muted()
	ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
		options := append([]string{""}, localIPv4s()...)
		for _, ip := range options {
			label := ip
			if label == "" {
				label = i18n.T("lanchat.h5.autoIP")
			}
			cc := c.Key("lanchat.h5.ip." + ip)
			btn := ui.Button(cc, label).Small()
			if f.cfg.H5.IP == ip {
				btn = btn.Outline()
			} else {
				btn = btn.Ghost()
			}
			if btn.Clicked() {
				f.cfg.H5.IP = ip
				f.invalidate()
			}
		}
	})

	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		ui.Text(c, i18n.T("lanchat.h5.port")).FontSize(11).Muted()
		ui.TextField(c, &f.h5PortText, "", "38473").Width(100)
		if ui.Button(c, i18n.T("lanchat.h5.save")).Outline().Clicked() {
			f.applyH5Settings()
		}
		if ui.Button(c, i18n.T("lanchat.h5.refresh")).Ghost().Clicked() {
			if server := f.currentH5(); server != nil {
				server.RefreshPair()
			}
		}
	})

	info := f.h5Info()
	if info.Running {
		ui.Row(c).FillWidth().Gap(12).Children(func() {
			if bitmap := f.h5QRBitmap(); bitmap != nil {
				ui.Column(c).Width(190).Gap(4).Children(func() {
					ui.Image(c, *bitmap).Size(180, 180)
					ui.Text(c, i18n.T("lanchat.h5.scan")).FontSize(10).Muted()
				})
			}
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, i18n.Tf("lanchat.h5.code", "code", info.Code)).FontSize(13).Bold()
				ui.Text(c, info.URL).FontSize(10).Muted()
				if !info.Expires.IsZero() {
					ui.Text(c, i18n.Tf("lanchat.h5.expires", "time", info.Expires.Local().Format("15:04:05"))).FontSize(10).Muted()
				}
			})
		})

		ui.Text(c, i18n.T("lanchat.h5.sessions")).FontSize(11).Muted()
		if len(info.Sessions) == 0 {
			ui.Text(c, i18n.T("lanchat.h5.noSessions")).FontSize(10).Muted()
		}
		for _, session := range info.Sessions {
			cc := c.Key("lanchat.h5.session." + session.Token)
			ui.Row(cc).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(cc, session.Name).FontSize(11)
				ui.Text(cc, session.Since.Local().Format("15:04")).FontSize(10).Muted()
				ui.Spacer(cc)
				if ui.Button(cc.Key("lanchat.h5.disconnect."+session.Token), i18n.T("lanchat.h5.disconnect")).Ghost().Small().Clicked() {
					if server := f.currentH5(); server != nil {
						server.DropSession(session.Token)
					}
				}
			})
		}
	} else if f.cfg.H5.Enabled {
		ui.Text(c, i18n.T("lanchat.h5.notRunning")).FontSize(10).Muted()
	}
	if info.Err != "" {
		ui.Text(c, info.Err).FontSize(10).Muted()
	}
}

func (f *Feature) applyH5Settings() {
	port, err := strconv.Atoi(strings.TrimSpace(f.h5PortText))
	if err != nil || port <= 0 || port > 65535 {
		f.errText = f.deps.I18n.T("lanchat.h5.portInvalid")
		f.invalidate()
		return
	}
	f.cfg.H5.Port = port
	f.applyAndSave(false)
}

// ---------- 实时对战 ----------

func (f *Feature) gameTabView(c ui.C) {
	i18n := f.deps.I18n
	f.pruneRooms()

	f.gameMu.Lock()
	view := gameStateView{}
	active := false
	isHost := false
	if f.hostGame != nil {
		active = true
		isHost = true
		view = f.hostGame.ViewFor(f.hostGame.PlayerIndex(f.ident.NodeID))
	} else if f.gameView != nil {
		active = true
		view = *f.gameView
	}
	room := GameRoom{}
	inRoom := false
	if f.hostRoom != nil {
		room = *f.hostRoom
		inRoom = true
	} else {
		for _, remote := range f.rooms {
			if remote.seated(f.ident.NodeID) {
				room = remote
				inRoom = true
				break
			}
		}
	}
	notice := f.gameNotice
	selected := make(map[int]bool, len(f.gameSelected))
	for card, picked := range f.gameSelected {
		selected[card] = picked
	}
	f.gameMu.Unlock()

	if active {
		// 牌局进行中：左边牌桌，右边 LoL 式侧边聊天面板。
		ui.Row(c).FillWidth().FillHeight().Children(func() {
			ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(10).Children(func() {
					title := i18n.T("lanchat.game.title")
					if inRoom && strings.TrimSpace(room.Name) != "" {
						title = room.Name
					}
					ui.Text(c, title).FontSize(13).Bold()
					if notice != "" {
						ui.Text(c, notice).FontSize(10).Muted()
					}
					f.gameTable(c, view, isHost, selected)
				})
			})
			ui.Divider(c)
			f.gameChatPanel(c, view)
		})
		return
	}

	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(10).Children(func() {
			if inRoom {
				f.roomPanel(c, room, notice)
				return
			}
			f.lobbyView(c, notice)
		})
	})
}

// lobbyView 是实时对战大厅：创建房间 + 可加入的房间列表。
func (f *Feature) lobbyView(c ui.C, notice string) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.game.title")).FontSize(13).Bold()
	ui.Text(c, i18n.T("lanchat.game.roomHint")).FontSize(10).Muted()

	ui.Column(c).FillWidth().Pad(10).Gap(8).Radius(8).Background(c.Theme().Card).Children(func() {
		ui.Text(c, i18n.T("lanchat.game.roomName")).FontSize(10).Muted()
		ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.TextField(c, &f.roomName, "", i18n.T("lanchat.game.roomNamePlaceholder")).Grow(1)
			roomType := f.selectedRoomType()
			ui.Badge(c, i18n.Tf("lanchat.game.roomBadge",
				"type", i18n.T(roomTypeLabelKey(roomType)), "n", strconv.Itoa(roomCapacity(roomType)))).Secondary()
		})
		ui.Text(c, i18n.T("lanchat.game.gameType")).FontSize(10).Muted()
		ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
			for _, gameType := range []string{roomTypeDDZ, roomTypeGomoku, roomTypeMahjong} {
				cc := c.Key("lanchat.game.type." + gameType)
				btn := ui.Button(cc, i18n.T(roomTypeLabelKey(gameType)))
				if f.selectedRoomType() == gameType {
					btn = btn.Outline()
				} else {
					btn = btn.Ghost()
				}
				if btn.Clicked() {
					f.roomType = gameType
					f.invalidate()
				}
			}
		})
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			createLabel := i18n.T("lanchat.game.create")
			create := ui.Button(c, createLabel).Icon(kit.IconActionUserPlus).Outline()
			if f.currentEngine() == nil {
				create = create.Disabled(true).Tooltip(i18n.T("lanchat.chat.disabled"))
			}
			if create.Clicked() {
				f.createRoom(f.roomName, f.selectedRoomType())
			}
			ui.Text(c, i18n.T("lanchat.game.createHint")).FontSize(9).Muted().Grow(1)
		})
	})

	ui.Divider(c)
	ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
		ui.Text(c, i18n.T("lanchat.game.rooms")).FontSize(11).Bold()
		ui.Text(c, i18n.T("lanchat.game.roomsVisible")).FontSize(9).Muted().Grow(1)
	})
	rooms := f.roomList()
	if len(rooms) == 0 {
		ui.Text(c, i18n.T("lanchat.game.roomsEmpty")).FontSize(11).Muted()
	}
	for _, room := range rooms {
		f.roomRow(c, room)
	}
	if notice != "" {
		ui.Text(c, notice).FontSize(10).Muted()
	}
}

// selectedRoomType 返回大厅当前选中的游戏类型。
func (f *Feature) selectedRoomType() string {
	if !isSupportedRoomType(f.roomType) {
		return roomTypeDDZ
	}
	return f.roomType
}

// roomRow 是大厅里的一行房间。
func (f *Feature) roomRow(c ui.C, room GameRoom) {
	i18n := f.deps.I18n
	cc := c.Key("lanchat.room." + room.ID)
	row := ui.Row(cc).FillWidth().Pad(10).Gap(8).Radius(6).Items(ui.Center).Background(c.Theme().Card)
	row.Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Row(cc).Items(ui.Center).Gap(6).Children(func() {
				ui.Text(cc, room.Name).FontSize(12).Bold().Grow(1).Ellipsis()
				ui.Badge(cc, i18n.Tf("lanchat.game.roomBadge",
					"type", i18n.T(roomTypeLabelKey(room.Type)), "n", strconv.Itoa(room.Capacity))).Secondary()
				ui.Badge(cc, roomPhaseLabel(i18n, room.Phase)).Secondary()
			})
			host := room.HostNick
			if strings.TrimSpace(host) == "" {
				host = shortNode(room.Host)
			}
			meta := i18n.Tf("lanchat.game.roomMeta", "name", host, "n", strconv.Itoa(len(room.Members)), "cap", strconv.Itoa(room.Capacity))
			ui.Text(cc, meta).FontSize(10).Muted().Ellipsis()
		})
		full := len(room.Members) >= room.Capacity
		waiting := room.Phase == roomPhaseWaiting
		joinLabel := i18n.T("lanchat.game.joinRoom")
		join := ui.Button(cc, joinLabel).Outline().Small().Disabled(!waiting || full)
		if !waiting {
			join = join.Tooltip(i18n.T("lanchat.game.roomPlaying"))
		} else if full {
			join = join.Tooltip(i18n.T("lanchat.game.roomFull"))
		}
		if join.Clicked() {
			f.joinRoom(room)
		}
	})
}

// roomPanel 是已进入房间后的等待界面：座位、准备状态、房主开战。
func (f *Feature) roomPanel(c ui.C, room GameRoom, notice string) {
	i18n := f.deps.I18n
	host := room.Host == f.ident.NodeID
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, room.Name).FontSize(13).Bold()
			hostName := room.HostNick
			if hostName == "" {
				hostName = shortNode(room.Host)
			}
			ui.Text(c, i18n.Tf("lanchat.game.roomMeta", "name", hostName,
				"n", strconv.Itoa(len(room.Members)), "cap", strconv.Itoa(room.Capacity))).
				FontSize(10).Muted()
		})
		ui.Badge(c, i18n.Tf("lanchat.game.roomBadge",
			"type", i18n.T(roomTypeLabelKey(room.Type)), "n", strconv.Itoa(room.Capacity))).Secondary()
		ui.Badge(c, roomPhaseLabel(i18n, room.Phase)).Secondary()
	})

	if room.Phase == roomPhasePlaying {
		ui.Text(c, i18n.T("lanchat.game.enteringTable")).FontSize(11).Muted()
	}

	ui.Column(c).FillWidth().Pad(10).Gap(6).Radius(8).Background(c.Theme().Card).Children(func() {
		for index, member := range room.Members {
			f.roomMemberRow(c, room, member, index)
		}
		for slot := len(room.Members); slot < room.Capacity; slot++ {
			ui.Text(c, i18n.Tf("lanchat.game.emptySeat", "n", strconv.Itoa(slot+1))).FontSize(11).Muted()
		}
	})

	if notice != "" {
		ui.Text(c, notice).FontSize(10).Muted()
	}

	ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
		if host {
			startLabel := i18n.T("lanchat.game.start")
			start := ui.Button(c, startLabel).Outline().Disabled(!room.allReady())
			if start.Clicked() {
				f.startRoomGame()
			}
			if !room.allReady() {
				hint := i18n.Tf("lanchat.game.startNeedReady", "n", strconv.Itoa(room.Capacity))
				if len(room.Members) < room.Capacity {
					hint = i18n.Tf("lanchat.game.startNeedPlayers", "n", strconv.Itoa(room.Capacity))
				}
				ui.Text(c, hint).FontSize(9).Muted()
			}
			ui.Text(c, "").Grow(1)
			dissolveLabel := i18n.T("lanchat.game.dissolveRoom")
			if ui.Button(c, dissolveLabel).DestructiveOutline().Small().Clicked() {
				f.closeRoom()
			}
			return
		}
		if room.Phase == roomPhaseWaiting {
			index := room.memberIndex(f.ident.NodeID)
			ready := index >= 0 && room.Members[index].Ready
			label := i18n.T("lanchat.game.ready")
			if ready {
				label = i18n.T("lanchat.game.unready")
			}
			if ui.Button(c, label).Outline().Clicked() {
				f.toggleReady()
			}
			ui.Text(c, "").Grow(1)
			if ui.Button(c, i18n.T("lanchat.game.leaveRoom")).Ghost().Clicked() {
				f.leaveRoom()
			}
			return
		}
		ui.Text(c, i18n.T("lanchat.game.waitHost")).FontSize(10).Muted()
	})
}

func (f *Feature) roomMemberRow(c ui.C, room GameRoom, member RoomMember, index int) {
	i18n := f.deps.I18n
	cc := c.Key("lanchat.room.seat." + member.NodeID)
	ui.Row(cc).FillWidth().PadY(4).Gap(8).Items(ui.Center).Children(func() {
		nick := member.Nick
		if member.NodeID == f.ident.NodeID {
			if n := strings.TrimSpace(f.displayNick()); n != "" {
				nick = n
			}
		} else if label := f.peerLabelByID(member.NodeID); label != "" {
			nick = label
		}
		if nick == "" {
			nick = shortNode(member.NodeID)
		}
		ui.Text(cc, strconv.Itoa(index+1)).FontSize(10).Muted()
		ui.Text(cc, nick).FontSize(12).Grow(1).Ellipsis()
		if room.Host == member.NodeID {
			ui.Badge(cc, i18n.T("lanchat.game.hostBadge")).Secondary()
			return
		}
		if member.Ready {
			ui.Badge(cc, i18n.T("lanchat.game.readyDone")).Secondary()
		} else {
			ui.Text(cc, i18n.T("lanchat.game.notReady")).FontSize(10).Muted()
		}
	})
}

func roomPhaseLabel(i18n *kit.I18n, phase string) string {
	switch phase {
	case roomPhasePlaying:
		return i18n.T("lanchat.game.phasePlaying")
	case roomPhaseClosed:
		return i18n.T("lanchat.game.roomClosed")
	default:
		return i18n.T("lanchat.game.phaseWaiting")
	}
}

// ddzTable 画斗地主牌桌：底牌居中在上，上家在左、下家在右（仿牌桌座位），
// 我的出牌与手牌压在最下面。手牌任何时候都展示，只在轮到自己时可点。
func (f *Feature) ddzTable(c ui.C, view ddzStateView, isHost bool, selected map[int]bool) {
	i18n := f.deps.I18n
	myIndex := -1
	for i, player := range view.Players {
		if player == f.ident.NodeID {
			myIndex = i
			break
		}
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		if view.Landlord >= 0 && len(view.Bottom) > 0 {
			ui.Row(c).FillWidth().Justify(ui.Center).Items(ui.Center).Gap(6).Children(func() {
				ui.Text(c, i18n.T("lanchat.game.bottom")).FontSize(10).Muted()
				f.gameCardsRow(c, view.Bottom, nil, false)
			})
		}

		if myIndex >= 0 {
			// 出牌顺序 0→1→2：上家是 (my+2)%3，下家是 (my+1)%3。
			left := (myIndex + 2) % 3
			right := (myIndex + 1) % 3
			ui.Row(c).FillWidth().Justify(ui.Between).Items(ui.Start).Gap(12).Children(func() {
				f.ddzSeatPanel(c, view, left, false)
				f.ddzSeatPanel(c, view, right, true)
			})
			f.ddzMySeat(c, view, myIndex)
		} else {
			// 观战兜底：不认座位就逐行列出。
			for i := range view.Nicks {
				f.ddzSeatPanel(c, view, i, false)
			}
		}

		ui.Text(c, view.Message).FontSize(12).Bold()

		if view.Phase == ddzPhaseFinished {
			if isHost {
				if ui.Button(c, i18n.T("lanchat.game.again")).Outline().Clicked() {
					f.resetHostRoom()
				}
			} else {
				ui.Text(c, i18n.T("lanchat.game.waitHostAgain")).FontSize(11).Muted()
			}
			return
		}

		// 我的手牌：不轮到自己也能看到，只是点不了。
		if len(view.Hand) > 0 {
			clickable := view.Turn == myIndex && view.Phase == ddzPhasePlaying
			for start := 0; start < len(view.Hand); start += 10 {
				end := min(start+10, len(view.Hand))
				ui.Row(c).FillWidth().Gap(2).Children(func() {
					for _, card := range view.Hand[start:end] {
						f.gameCard(c, card, selected[card], clickable)
					}
				})
			}
		}

		if myIndex >= 0 && view.Turn == myIndex {
			switch view.Phase {
			case ddzPhaseBidding:
				ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
					if ui.Button(c, i18n.T("lanchat.game.bidYes")).Outline().Clicked() {
						f.gameAct("bid", true, nil)
					}
					if ui.Button(c, i18n.T("lanchat.game.bidNo")).Ghost().Clicked() {
						f.gameAct("bid", false, nil)
					}
				})
			case ddzPhasePlaying:
				ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
					play := ui.Button(c, i18n.T("lanchat.game.play")).Outline().Disabled(len(selected) == 0)
					if play.Clicked() {
						cards := make([]int, 0, len(selected))
						for card, picked := range selected {
							if picked {
								cards = append(cards, card)
							}
						}
						sortCards(cards)
						f.gameAct("play", false, cards)
					}
					pass := ui.Button(c, i18n.T("lanchat.game.pass")).Ghost().Disabled(len(view.LastPlay) == 0)
					if pass.Clicked() {
						f.gameAct("pass", false, nil)
					}
				})
			}
		} else {
			turnName := ""
			if view.Turn >= 0 && view.Turn < len(view.Nicks) {
				turnName = view.Nicks[view.Turn]
			}
			ui.Text(c, i18n.Tf("lanchat.game.turn", "name", turnName)).FontSize(11).Muted()
		}
	})

	if isHost {
		if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
			f.closeRoom()
		}
	}
}

// ddzSeatPanel 画一位对手的座位：昵称 + 地主标记 + 剩牌数 + 回合指示，
// 下面是他最近一次出的牌（或「不要」）。alignEnd 为 true 时内容右对齐（下家）。
func (f *Feature) ddzSeatPanel(c ui.C, view ddzStateView, seat int, alignEnd bool) {
	cc := c.Key("lanchat.ddz.seat." + strconv.Itoa(seat))
	col := ui.Column(cc).Gap(3)
	if alignEnd {
		col = col.Items(ui.End)
	}
	col.Children(func() {
		f.ddzSeatName(c, view, seat)
		f.ddzSeatPlay(c, view, seat)
	})
}

// ddzMySeat 画自己的座位行：名字一行居中，最近动作（出的牌/不要）居中在其下。
func (f *Feature) ddzMySeat(c ui.C, view ddzStateView, seat int) {
	cc := c.Key("lanchat.ddz.my")
	ui.Column(cc).FillWidth().Items(ui.Center).Gap(3).Children(func() {
		f.ddzSeatName(c, view, seat)
		f.ddzSeatPlay(c, view, seat)
	})
}

// ddzSeatName 画座位名行：昵称、地主徽标、剩牌数与回合指示。
func (f *Feature) ddzSeatName(c ui.C, view ddzStateView, seat int) {
	i18n := f.deps.I18n
	if seat < 0 || seat >= len(view.Nicks) {
		return
	}
	cc := c.Key("lanchat.ddz.name." + strconv.Itoa(seat))
	ui.Row(cc).Items(ui.Center).Gap(6).Children(func() {
		ui.Text(cc, view.Nicks[seat]).FontSize(11).Bold()
		if view.Landlord == seat {
			ui.Badge(cc, i18n.T("lanchat.game.landlord")).Secondary()
		}
		count := ""
		if seat < len(view.Counts) {
			count = i18n.Tf("lanchat.game.cardsLeft", "n", strconv.Itoa(view.Counts[seat]))
		}
		ui.Text(cc, count).FontSize(10).Muted()
		if view.Turn == seat && view.Phase != ddzPhaseFinished {
			ui.Text(cc, "●").FontSize(10).Color(c.Theme().Primary)
		}
	})
}

// ddzSeatPlay 画座位的最近动作：不要（文字）或最近出的那手牌。
// Plays / Passed 是新增下发字段，旧版本主节点不带——nil 时退回只看 LastPlay。
func (f *Feature) ddzSeatPlay(c ui.C, view ddzStateView, seat int) {
	i18n := f.deps.I18n
	cc := c.Key("lanchat.ddz.play." + strconv.Itoa(seat))
	if view.Passed != nil && seat < len(view.Passed) && view.Passed[seat] {
		ui.Text(cc, i18n.T("lanchat.game.pass")).FontSize(10).Muted()
		return
	}
	if view.Plays != nil && seat < len(view.Plays) && len(view.Plays[seat]) > 0 {
		f.gameCardsRow(cc, view.Plays[seat], nil, false)
		return
	}
	if view.LastActor == seat && len(view.LastPlay) > 0 {
		f.gameCardsRow(cc, view.LastPlay, nil, false)
	}
}

// gameCardsRow 画一排不可点的 ASCII 牌（底牌、上一手牌）。
func (f *Feature) gameCardsRow(c ui.C, cards []int, selected map[int]bool, clickable bool) {
	ui.Row(c).Items(ui.Center).Gap(2).Children(func() {
		for _, card := range cards {
			f.gameCard(c, card, selected != nil && selected[card], clickable)
		}
	})
}

// gameCard 画一张 ASCII 牌：三行制表符边框 + 花色点数。
//
// 选中用双线框 + 主色 + 强调底色；红桃/方块/大王用危险色。
// 可点时空格键/点击都能选中，悬停给完整牌名（张三行里 小王/大王 完整显示）。
func (f *Feature) gameCard(c ui.C, card int, selected, clickable bool) {
	theme := c.Theme()
	cc := c.KeyInt(card)
	lines := cardArtLines(card, selected)

	box := ui.Column(cc).PadX(2).PadY(2).Radius(4).Background(theme.Card)
	if clickable {
		box = box.Hit(ui.ID(cc), cardLabel(card)).Tooltip(cardLabel(card)).
			Hover(ui.Look{}.Background(theme.Hover))
	}
	if selected {
		box = box.Background(theme.Accent)
	}

	color := theme.Foreground
	switch {
	case selected:
		color = theme.Primary
	case cardIsRed(card):
		color = theme.Danger
	}
	box.Children(func() {
		for _, line := range lines {
			ui.Text(cc, line).Mono().FontSize(12).LineHeight(14).Color(color)
		}
	})
	if clickable && box.Clicked() {
		f.toggleGameCard(card)
	}
}

// cardArtLines 生成三行 ASCII 牌面；标签按显示宽度右侧补空格，边框才能对齐。
//
// 边框只用 ASCII 的 "+ - |"：框架自带字体里制表符的横向线（─ ━ ═）是空白字形，
// 用它们画出来的框只有四个角、上下两条线看不见——`fixdoc/2026-12-07-牌面边框缺横向线.md`。
func cardArtLines(id int, selected bool) []string {
	const inner = 4
	label := cardLabel(id)
	label += strings.Repeat(" ", max(0, inner-displayCells(label)))

	edge := "-"
	if selected {
		edge = "="
	}
	line := strings.Repeat(edge, inner)
	return []string{"+" + line + "+", "|" + label + "|", "+" + line + "+"}
}

// displayCells 估算文本的显示宽度：CJK 与全角字符算两格，其余算一格。
func displayCells(text string) int {
	cells := 0
	for _, r := range text {
		if r > 0x2E80 {
			cells += 2
			continue
		}
		cells++
	}
	return cells
}

// cardIsRed 报告这张牌是否该用红色：红桃、方块与大王。
func cardIsRed(id int) bool {
	if id >= 52 {
		return id == 53
	}
	switch cardSuit(id) {
	case 1, 3:
		return true
	}
	return false
}

func (f *Feature) toggleGameCard(card int) {
	f.gameMu.Lock()
	if f.gameSelected == nil {
		f.gameSelected = map[int]bool{}
	}
	f.gameSelected[card] = !f.gameSelected[card]
	f.gameMu.Unlock()
	f.invalidate()
}

// gameChatPanel 是牌局右侧的伴生聊天面板：消息流 + 快捷短语 + 输入行。
func (f *Feature) gameChatPanel(c ui.C, view gameStateView) {
	i18n := f.deps.I18n
	theme := c.Theme()

	f.gameMu.Lock()
	log := make([]gameChatLine, len(f.gameChatLog))
	copy(log, f.gameChatLog)
	f.gameMu.Unlock()

	ui.Column(c).Width(280).FillHeight().Background(theme.Card).Children(func() {
		ui.Text(c, i18n.T("lanchat.game.chat.title")).FontSize(12).Bold().
			PadX(kit.PagePad).PadY(8)
		ui.Divider(c)

		if len(log) == 0 {
			ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("lanchat.game.chat.empty")).FontSize(11).Muted().Pad(24)
			})
		} else {
			// 同主聊天：悬停式滚动条 + 贴底跟随，翻历史时新消息不拽人。
			ui.List(c, &f.gameChatList, len(log), f.gameChatRow).Grow(1).FillWidth().Scrollbars().Follow(true)
		}

		ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(6).Background(theme.Muted).Children(func() {
			phrases := f.gameChatQuickPhrases()
			for start := 0; start < len(phrases); start += 2 {
				end := min(start+2, len(phrases))
				row := make([]string, end-start)
				copy(row, phrases[start:end])
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					for _, phrase := range row {
						if ui.Button(c.Key("lanchat.game.chat.quick."+phrase), phrase).Ghost().Small().Clicked() {
							f.sendGameChat(phrase)
						}
					}
				})
			}
			ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
				// 单行 TextField 原生支持 Submitted：回车即发送。
				field := ui.TextField(c, &f.gameChatInput, "", i18n.T("lanchat.game.chat.placeholder")).FillWidth().Grow(1)
				send := ui.Button(c, i18n.T("lanchat.game.chat.send")).Outline().Small()
				if send.Clicked() || field.Submitted() {
					f.sendGameChat(f.gameChatInput)
				}
			})
		})
	})
}

// gameChatRow 画一条游戏聊天：昵称在上、正文在下；本机消息昵称用主色区分。
func (f *Feature) gameChatRow(row ui.ListRow) {
	f.gameMu.Lock()
	line := f.gameChatLineAt(row.Index)
	f.gameMu.Unlock()
	if line == nil {
		return
	}
	theme := row.C.Theme()
	nick := line.Nick
	if nick == "" {
		nick = shortNode(line.From)
	}
	timeText := ""
	if line.TS > 0 {
		timeText = time.Unix(line.TS, 0).Local().Format("15:04")
	}
	row.Element.PadX(kit.PagePad).PadY(4).FillWidth()
	row.Element.Children(func() {
		ui.Column(row.C).FillWidth().Gap(2).Children(func() {
			ui.Row(row.C).FillWidth().Children(func() {
				nickText := ui.Text(row.C, nick).FontSize(10).Bold()
				if line.Self {
					nickText = nickText.Color(theme.Primary)
				} else {
					nickText = nickText.Muted()
				}
				ui.Text(row.C, timeText).FontSize(10).Muted().Grow(1)
			})
			ui.Text(row.C, line.Text).FontSize(11)
		})
	})
}

func (f *Feature) storageSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.identity")).FontSize(13).Bold()

	machine := f.ident.MachineID
	if machine == "" {
		machine = "-"
	}
	database := i18n.T("lanchat.dbUnavailableShort")
	if f.deps.DB != nil {
		database = f.deps.DB.Path()
	}
	f.kv(c, i18n.T("lanchat.nodeId"), dash(f.ident.NodeID))
	f.kv(c, i18n.T("lanchat.machineId"), dash(machine))
	f.kv(c, i18n.T("lanchat.database"), database)
	f.kv(c, i18n.T("lanchat.configPath"), f.cfgPath())

	udpPort, tcpPort := f.cfg.UDPPort, f.cfg.TCPPort
	if snapshot := f.snapshot(); snapshot.Running {
		if snapshot.UDPPort > 0 {
			udpPort = snapshot.UDPPort
		}
		if snapshot.TCPPort > 0 {
			tcpPort = snapshot.TCPPort
		}
	}
	ui.Text(c, i18n.Tf("lanchat.portsHint",
		"udp", strconv.Itoa(udpPort),
		"tcp", strconv.Itoa(tcpPort),
		"h5", strconv.Itoa(f.cfg.H5.Port),
	)).FontSize(10).Muted()
}

func (f *Feature) roleLabel(role string) string {
	switch role {
	case RoleLeader:
		return f.deps.I18n.T("lanchat.role.leader")
	case RoleStandby:
		return f.deps.I18n.T("lanchat.role.standby")
	default:
		return f.deps.I18n.T("lanchat.role.follower")
	}
}

func (f *Feature) kv(c ui.C, label, value string) {
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Text(c, label).FontSize(10).Muted()
		ui.Text(c, value).FontSize(11)
	})
}

func (f *Feature) cfgPath() string {
	return Dir(f.deps.Paths.Root)
}

func dash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

// errorBar 展示最近一次错误，关闭后清空。
func (f *Feature) errorBar(c ui.C) {
	if f.errText == "" {
		return
	}
	f.notice.Reopen()
	f.notice.View(c, alert.Spec{
		Status:      ui.StatusDanger,
		Description: f.errText,
		Closable:    true,
	}).FillWidth().PadX(kit.PagePad).PadTop(kit.PagePad)
	if f.notice.Closed() {
		f.errText = ""
	}
}

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}
