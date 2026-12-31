package lanchat

import (
	"context"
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
	"github.com/vivaui/viva/ui/imagepreview"
	"github.com/vivaui/viva/ui/video"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/kit"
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
	// Bots 返回本机创建的机器人（配置在 AI 助手 › 机器人页）。
	// 只读、只在窗口线程调用：机器人进群只能由创建者发起（计划 D-33）。
	Bots func() []core.AIBot
	// BotRunner 生成机器人回复（调模型 + 可选工具）。
	// 为 nil 时机器人只进群不说话（测试、或还没装配好）。
	BotRunner BotRunner
	// AppVersion 是本机应用版本（如 0.1.17），随发现/握手/心跳广播给对端；
	// 用于邀请机器人前确认主节点认不认新的群操作（见 version.go）。
	AppVersion string
	// Notes 提供笔记列表与正文（只读）。为空时「发送笔记」入口不出现。
	// 写入走 handoff.Send("notes", ...)，不在 feature 之间直接调用。
	Notes NoteSource
	// UpdateShare 是局域网共享更新包的缓存索引（可为 nil：测试或未启用共享）。
	// 与 shell 共用 app.Boot 创建的同一份 ShareStore（feature 之间不互相 import）。
	UpdateShare *updatecore.ShareStore
	// LANShare 是「局域网共享更新包」开关的初始值（来自配置，默认开）。
	LANShare bool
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

	// 局域网共享更新包：lanShare 是开关（atomic，网络线程也会读），updateHub 管理拉取/提供服务端会话。
	lanShare  atomic.Bool
	updateHub *updateShareHub

	tab            int
	visible        bool // 当前页是否处于壳层激活状态；由 OnShow/OnHide 维护
	manualInput    string
	autoAcceptText string
	imageAutoText  string
	noticeText     string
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
	// focusComposer 表示「本帧把焦点送进输入框」：点「引用回复」后用户要直接接着打字，
	// 但 TextArea 早在上一帧就出现过，AutoFocus 不会再生效，只能在声明时 RequestFocus。
	focusComposer bool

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
	// allConversations 含已隐藏（从最近会话删除但保留记录）的会话：
	// 只给群聊联系人入口用，最近会话列表看 conversations。
	allConversations []Conversation
	messages         []Message
	activeConv       string
	// openDirectPeer 是群聊里点了对方头像、待下一帧开头切换的私聊对象。
	// 头像热点在消息列表声明过程中求值：当场 startConversation 会经 reloadChat
	// 换掉 f.messages，同一遍剩余行仍按旧行数声明，越界 panic。
	openDirectPeer string
	convList       ui.ListState
	convAvatars    map[string]string
	msgList        ui.ListState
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
	// mentionIndex 是方向键选中的候选下标（0 起）；mentionQueryKey 是上次的「会话 + 查询串」，
	// 键位一变就把下标收回第一行，避免过滤后选中项停留在一个不相干的人身上。
	mentionIndex    int
	mentionQueryKey string
	// composerKeys 是输入框按键的接管点：Viva v0.6.12 的 TextArea 没有 OnKey，
	// 用同名作用域下的 Control 把行导航键（↑↓/Home/End/PageUp/PageDown）接出来，
	// 才能在不丢光标移动的前提下让 ↑↓ 选 @ 候选。见 composer() / composerKey。
	composerKeys ui.Handlers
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

	// 会话右键菜单的「清空最近聊天记录」确认弹窗。
	clearConvOpen bool
	// 消息免打扰配置弹窗：草稿在弹窗内修改，点「保存」才一次性写回配置并落盘。
	muteOpen        bool
	muteDraftAll    bool
	muteDraftPeers  map[string]bool
	muteDraftGroups map[string]bool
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
	note          noteState
	groupCreating bool
	groupName     string
	groupPicks    map[string]bool
	invitePicks   map[string]bool
	leaveConfirm  bool
	// 建群草稿：是否隐藏群、群头像预设 ID。
	groupHidden bool
	groupAvatar string

	// 机器人：ID → 头像字符（头像/成员行每帧都要画，不能为了一个 emoji 查库）。
	botAvatars map[string]string
	// botRuleOpen / botRuleBotID 是本群触发方式弹窗；botKickConfirm 是移除确认。
	botRuleOpen    bool
	botRuleBotID   string
	botRuleFollow  bool
	botRulePicks   []string
	botKickConfirm string
	// botAlignTried 记录「已尝试过的机器人快照对齐」（群 ID/机器人 ID）：
	// 主节点一直拒绝时不能每帧重发。
	botAlignTried map[string]bool
	// botCancel 是「停止生成」用的取消句柄（按群/机器人键）；只在窗口线程读写。
	botCancel map[string]context.CancelFunc
	// botPending 是「思考中」占位（键同 botCancel）：机器人已触发、模型还在生成。
	// 不是消息，不落库不同步；生成结束（成功/失败/空）即移除。只在窗口线程读写。
	botPending map[string]botPendingReply

	// 群成员 / 群设置弹窗；groupDialogConv 把弹窗钉在打开时的会话上，
	// 避免切换到别的会话后误改另一个群。
	membersOpen     bool
	settingsOpen    bool
	groupDialogConv string
	groupDraftName  string
	groupDraftAnn   string
	groupErr        string
	kickConfirm     string
	transferConfirm string
	disbandConfirm  bool

	// 群公告：折叠状态按群记在内存，详情弹窗钉在打开时的会话上。
	annCollapsed map[string]bool
	annOpen      bool
	annConv      string

	// 头像选择：预设头像弹窗（个人 / 群共用）与裁剪编辑弹窗（avatar_editor.go）。
	avatarPickerOpen     bool
	avatarPickerGroup    string // 非空表示正在给该群会话选预设头像
	avatarPickerCategory string // 当前系列 ID
	avatarPickerDark     bool   // 预设弹窗的明/暗预览
	avatarEditorOpen     bool
	avatarEditor         *avatarEditor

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
	previewMsg      Message // 当前预览的图片消息；GIF 动图逐帧取它的画面

	// 媒体播放弹窗（mp4 / flv / mp3）：播放器与界面状态只在窗口线程读写。
	mediaOpen     bool
	mediaMsg      Message
	mediaKind     mediaKind
	mediaPlayer   *video.Player
	mediaMuted    bool
	mediaSeek     ui.SliderState
	mediaAutoOpen string // 点击了未下载的媒体文件：落盘后自动打开播放器
	localImageCache *bitmapLRU
	// gifCache 缓存解码好的 GIF 动图（键为 bubble:<id> / preview:<id>）；只在窗口线程读写。
	gifCache map[string]gifCacheEntry
	gifSeq   int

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
	thumbCache      *bitmapLRU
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
	// 聊天栏纯 UI 状态（只在窗口线程读写）：折叠、未读提示与标准 emoji 选择器。
	gameChatCollapsed bool
	gameChatUnread    int
	gameEmojiOpen     bool
	gameEmojiTab      string
	gameEmojiRecent   []string

	unread           atomic.Int64
	soundAlert       atomic.Bool
	soundName        atomic.Value // string：当前提示音（didi / keke）
	systemNotify     atomic.Bool
	mute             atomic.Value // muteConfig：供网络线程做免打扰判断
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
	f := &Feature{
		deps:             d,
		incoming:         map[string]*incomingTransfer{},
		outgoing:         map[string]*outgoingTransfer{},
		fileProgress:     map[string]int64{},
		thumbCache:       newBitmapLRU(thumbCacheItems, thumbCacheBytes),
		rooms:            map[string]GameRoom{},
		gameSelected:     map[int]bool{},
		annCollapsed:     map[string]bool{},
		windowHidden:     d.WindowHidden,
		windowFocused:    d.WindowFocused,
		requestAttention: d.RequestAttention,

		imagePreview:    imagepreview.New(),
		localImageCache: newBitmapLRU(localImageCacheItems, localImageCacheBytes),
		gifCache:        map[string]gifCacheEntry{},
		burnPending:     map[string]bool{},
		burnTimers:      map[string]*time.Timer{},
		emojiCache:      map[string]*gfx.Bitmap{},
		diceRoll:        map[string]time.Duration{},
		emojiTab:        emojiTabRecent,
		emojiSub:        emojiTabRecent,
		updateHub:       newUpdateShareHub(),
	}
	f.lanShare.Store(d.LANShare)
	f.soundName.Store(AlertSoundDidi)
	f.composerKeys.Key = f.composerKey
	return f
}

// currentSoundName 返回当前提示音名称；尚未加载配置时回落 didi。
func (f *Feature) currentSoundName() string {
	if name, ok := f.soundName.Load().(string); ok && name != "" {
		return normalizeAlertSound(name)
	}
	return AlertSoundDidi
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
	// 消息免打扰：不响提示音、不闪任务栏、不弹系统通知；消息本身照常落库并计未读。
	if f.messageMuted(msg) {
		return
	}
	if f.soundAlert.Load() {
		playAlertSound(f.currentSoundName())
	}
	// 只有真正聚焦在窗口上才算「看到了」：窗口被遮挡、最小化时也要提醒。
	if f.windowIsFocused() {
		return
	}
	if f.requestAttention != nil {
		f.requestAttention()
	}
	// 系统弹窗通知默认关闭，由设置页单独开启。
	if !f.systemNotify.Load() {
		return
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

// TopBar 的在线状态已经并入聊天导航。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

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
	f.StopBotReplies()
	f.stopH5()
	if f.updateHub != nil {
		f.updateHub.closeAll()
	}
	f.stopEngine()
	f.stopBurnTimers()
	f.closeTransfers()
	f.closeMedia()
}

// SetLANShare 更新「局域网共享更新包」开关（设置页切换时由 app 回调）。
func (f *Feature) SetLANShare(enabled bool) { f.lanShare.Store(enabled) }

// LANShareEnabled 返回当前是否允许拉取/提供局域网更新包。
func (f *Feature) LANShareEnabled() bool { return f.lanShare.Load() }

// View 声明整页：消息 / 联系人 / 设置。
func (f *Feature) View(c ui.C) {
	if !f.loaded {
		f.bootstrap()
	}
	if f.application == nil {
		f.application = ui.Application(c)
	}
	// 上一帧点中的头像在整页声明前切换私聊：列表按新会话重新声明，避免
	// 「行数按旧会话、正文读新会话」的错位（fixdoc/2026-12-16-群聊点头像私聊闪退.md）。
	if peer := f.openDirectPeer; peer != "" {
		f.openDirectPeer = ""
		f.startConversation(peer)
	}

	f.chatNavigation(c)
	if f.tab != tabContacts {
		f.friendsDrawn = false
	}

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
	f.mediaDialog(c)
	f.filesDialog(c)
	f.searchDialog(c)
	f.doodleDialog(c)
	f.notePickerDialog(c)
	f.noteViewDialog(c)
	f.linkConfirmDialog(c)
	f.clearConvDialog(c)
	f.muteDialog(c)
	f.groupMembersDialog(c)
	f.groupSettingsDialog(c)
	f.botRuleDialog(c)
	f.announcementDialog(c)
	f.avatarPickerDialog(c)
	f.avatarEditorDialog(c)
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

	// 启动阶段只提示第一条错误，避免一次弹出多条互相覆盖；全部改走自动消失的 toast。
	reported := false
	reportFirst := func(text string) {
		if reported {
			return
		}
		reported = true
		f.toastError(text)
	}
	cfg, cfgErr := LoadConfig(root)
	if cfgErr != nil {
		reportFirst(cfgErr.Error())
	}

	ident, identErr := loadIdentity(root)
	if identErr != nil {
		reportFirst(identErr.Error())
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
	f.soundName.Store(cfg.SoundName)
	f.systemNotify.Store(cfg.SystemNotify)
	f.publishMute()
	f.autoAcceptText = strconv.Itoa(cfg.AutoAcceptMB)
	f.imageAutoText = strconv.Itoa(cfg.AutoAcceptImageMB)
	f.h5PortText = strconv.Itoa(cfg.H5.Port)
	f.nick.Store(cfg.Nickname)
	f.visibility.Store(cfg.Visibility)
	f.applyTransferSettings()

	profile, profileErr := loadProfile(root)
	if profileErr != nil {
		reportFirst(profileErr.Error())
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

	if dbErr := f.ensureSchema(); dbErr != nil {
		reportFirst(f.deps.I18n.Tf("lanchat.dbUnavailable", "err", dbErr.Error()))
	}
	if f.deps.DB != nil {
		f.chat = NewChatStore(f.deps.DB, ident.NodeID)
		f.reloadChat()
	}

	if identErr == nil {
		if err := f.persist(); err != nil {
			reportFirst(f.deps.I18n.Tf("lanchat.saveFailed", "err", err.Error()))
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
// 返回是否保存成功：校验失败/落盘失败都会弹出 toast 并保留旧配置。
func (f *Feature) applyAndSave(parseAuto bool) bool {
	// 签名必须「标准 emoji 开头」：不合法就整单不落盘（配置是一整份 JSON，
	// 没法只保存昵称而不保存签名）。提示直接指出怎么改。
	f.cfg.Signature = normalizeSignature(f.cfg.Signature)
	if issue := signatureIssue(f.cfg.Signature); issue != "" {
		f.sigErr = f.deps.I18n.T(issue)
		f.toastError(f.sigErr)
		return false
	}
	f.sigErr = ""
	if parseAuto {
		value, err := strconv.Atoi(strings.TrimSpace(f.autoAcceptText))
		if err != nil || value < 0 || value > 4096 {
			f.toastError(f.deps.I18n.T("lanchat.autoAcceptInvalid"))
			return false
		}
		f.cfg.AutoAcceptMB = value

		// 图片上限单独校验：界面上填的是 1–64 的整数，留空按默认 2MB。
		imageText := strings.TrimSpace(f.imageAutoText)
		if imageText == "" {
			f.cfg.AutoAcceptImageMB = DefaultAutoAcceptImageMB
		} else {
			imageValue, imageErr := strconv.Atoi(imageText)
			if imageErr != nil || imageValue < 1 || imageValue > 64 {
				f.toastError(f.deps.I18n.T("lanchat.imageAutoInvalid"))
				return false
			}
			f.cfg.AutoAcceptImageMB = imageValue
		}
		f.imageAutoText = strconv.Itoa(f.cfg.AutoAcceptImageMB)
	}
	if err := f.persist(); err != nil {
		f.toastError(f.deps.I18n.Tf("lanchat.saveFailed", "err", err.Error()))
		return false
	}
	f.noticeText = f.deps.I18n.T("lanchat.saved")
	f.nick.Store(f.cfg.Nickname)
	f.visibility.Store(f.cfg.Visibility)
	f.soundAlert.Store(f.cfg.SoundAlert)
	f.soundName.Store(f.cfg.SoundName)
	f.systemNotify.Store(f.cfg.SystemNotify)
	f.publishMute()
	f.h5PortText = strconv.Itoa(f.cfg.H5.Port)
	f.applyTransferSettings()
	f.syncEngine()
	f.restartH5IfNeeded()
	f.invalidate()
	return true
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
		AppVersion:     f.deps.AppVersion,
	})
	f.setEngine(engine)
	if err := engine.Start(); err != nil {
		f.setEngine(nil)
		f.toastError(f.deps.I18n.Tf("lanchat.startFailed", "err", err.Error()))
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
	ui.Row(c).FillWidth().Grow(1).Basis(0).Children(func() {
		f.conversationList(c)
		ui.Divider(c)
		f.chatPane(c)
	})
}

func (f *Feature) chatPane(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).Grow(1).Basis(0).FillHeight().Children(func() {
		if f.chat == nil {
			f.chatPlaceholder(c, i18n.T("lanchat.chat.dbUnavailable"), false)
			return
		}
		if f.activeConv == "" {
			hint := i18n.T("lanchat.chat.pick")
			if len(f.conversations) == 0 {
				hint = i18n.T("lanchat.contacts.hint")
			}
			f.chatPlaceholder(c, hint, true)
			return
		}
		if group, ok := f.groupForConv(f.activeConv); ok {
			f.groupHeader(c, group)
		} else {
			f.directHeader(c)
		}
		ui.Divider(c)
		// 空会话但已有思考占位时也要走列表：占位气泡是唯一可见内容。
		if len(f.messages) == 0 && f.botPendingRowCount(f.activeConv) == 0 {
			f.chatPlaceholder(c, i18n.T("lanchat.chat.noMessages"), false)
		} else {
			ui.Column(c).FillWidth().Grow(1).Basis(0).PadY(6).Children(func() {
				f.messageList(c)
			})
		}
		ui.Divider(c)
		f.composer(c)
	})
}

func (f *Feature) messageList(c ui.C) {
	// 弹层锚点只在本次绘制内有效：局部变量避开跨帧保存 Box 的限制。
	var menuAnchor ui.Box
	// 思考占位追加在真实消息之后（同一张列表里虚拟化）：滚动、贴底跟随
	// 与普通消息行为一致。占位不是消息，不落库不同步，生成结束即消失。
	pending := f.botPendingFor(f.activeConv)
	// 帧内快照：列表行回调在同一遍声明中触发，点击/菜单若改了 f.messages，
	// 仍按快照渲染剩余行并做越界保护（同类问题见 conversationList）。
	msgs := f.messages
	// Scrollbars 是悬停式滚动条：平时隐藏，指针浮上来或视图滚动时才出现。
	// Follow(true) 让新消息只在「本来就贴底」时自动跟随：手动翻历史时
	// 用户的位置优先，不被新消息拽回底部；滚回底部后恢复跟随。
	// 注意：TextSelectionArea 不能包在 ui.List 外面——列表的行是在列表自己的
	// Draw 回调里声明的（虚拟化），绘制时已经不在容器的选择区内，文本收集不到。
	// 所以选择区放在每个气泡里面，见 bubble()。
	list := ui.List(c, &f.msgList, len(msgs)+len(pending), func(row ui.ListRow) {
		if row.Index < 0 {
			return
		}
		if row.Index < len(msgs) {
			f.messageRow(row, msgs, &menuAnchor)
			return
		}
		if i := row.Index - len(msgs); i < len(pending) {
			f.botPendingRow(row, pending[i])
		}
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

	// 回到底部悬在列表上，翻看历史时不挤占最后一行。
	if !f.msgList.AtEnd() {
		jump := f.deps.I18n.T("lanchat.chat.jumpLatest")
		if ui.Button(c, jump).Icon(kit.IconActionDown).IconOnly().Tooltip(jump).Outline().
			Absolute().Right(14).Bottom(12).Clicked() {
			f.msgList.ScrollToEnd()
		}
	}
	if f.menuMsgID != "" && menuAnchor.Valid() {
		ui.Popover(c, menuAnchor, &f.menuOpen, ui.PopoverSpec{Width: 150, Align: ui.End, Padding: 4}, func() {
			f.messageMenu(c, f.menuMsg)
		})
	}
}

func (f *Feature) composerTools(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
		emojiButton := chatIconButton(c, kit.IconActionSmile, i18n.T("lanchat.emoji.button"))
		if f.emojiOpen {
			emojiButton = emojiButton.Outline()
		}
		if emojiButton.Clicked() {
			f.emojiOpen = !f.emojiOpen
		}
		f.emojiPanel(c, emojiButton)
		imageBtn := chatIconButton(c, kit.IconActionImage, i18n.T("lanchat.file.sendImage"))
		if f.imageMenuOpen {
			imageBtn = imageBtn.Outline()
		}
		if imageBtn.Clicked() {
			f.imageMenuOpen = !f.imageMenuOpen
		}
		if f.imageMenuOpen {
			ui.Popover(c, imageBtn, &f.imageMenuOpen, ui.PopoverSpec{Width: 176, Align: ui.Start, Padding: 4}, func() {
				f.imageSendMenu(c)
			})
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
		if chatIconButton(c, kit.IconActionDice, i18n.T("lanchat.dice.button")).Clicked() {
			f.sendDice()
		}
	})
}

func (f *Feature) composer(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	height := min(max(c.Bounds().Height*0.08, 40), 88)
	mod := "Ctrl"
	if runtime.GOOS == "darwin" {
		mod = "⌘"
	}
	ui.Column(c).FillWidth().Shrink(0).Background(theme.Card).PadX(kit.PagePad).PadTop(6).PadBottom(10).Gap(4).Children(func() {
		f.composerTools(c)
		f.replyBar(c)
		f.pendingBar(c)
		// Enter 在 TextArea 里被平台写成换行：识别到只多一个换行就当作 Enter。
		// before 取上一帧结束时的快照 f.inputSeen——Field 绑定下声明前后读到的是
		// 同一份编辑器文本，只有跨帧比对才能看出「这一帧多出来的换行」。
		// 候选框开着时它是「选人」，关着才是「发送」——顺序反了就会「选个人把消息发出去」。
		before := f.inputSeen
		// Viva v0.6.12 的 TextArea（kindTextarea）还不接受 Box.OnKey（v0.7.2 才放开）：
		// 声明一个 0×0、不进 Tab 的 Control，把输入框的字段 ID 放进它的 parts 作用域，
		// 行导航键就会先送到 composerKey，再转发给 Field.Key 照常移动光标。
		ctrlLabel := i18n.T("lanchat.chat.input")
		ui.Control(c.Key("lanchat.composer.keys"), ctrlLabel, &f.composerKeys).
			Absolute().Left(0).Top(0).Size(0, 0).
			HitWith(f.composerKeys.Parts().At(0), ctrlLabel, gfx.HitOptions{
				Role: gfx.RoleGroup, SkipTab: true, SkipFocus: true,
			})
		area := ui.TextArea(c, &f.input, ctrlLabel, i18n.T("lanchat.chat.placeholder"),
			ui.WithID(f.composerKeys.Parts().At(1))).
			FillWidth().Height(height).FontSize(14).PadX(4).PadY(5).OnPaste(f.handlePaste).
			Background(theme.Card).Border(0, theme.Card).Radius(0).Shadow(gfx.ShadowNone)
		// 引用菜单在本帧的消息列表里处理完，composer 随后声明：这里补一次焦点请求，
		// 让用户点完「引用回复」就能直接打字（RequestFocus 只对事件触发的这一帧有效）。
		if f.focusComposer {
			area.RequestFocus()
			f.focusComposer = false
		}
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

		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).PadLeft(4).Children(func() {
			ui.Text(c, i18n.Tf("lanchat.chat.keyHint", "mod", mod)).FontSize(11).Muted().Grow(1).Basis(0).Ellipsis()
			sendLabel := i18n.T("lanchat.chat.send")
			if ui.Button(c, sendLabel).Icon(kit.IconActionSend).MinWidth(86).Clicked() {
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
	details := []string{state}
	if peer.IP != "" && peer.IP != title {
		details = append(details, peer.IP)
	}
	details = append(details, f.roleLabel(peer.Role))
	details = append(details, f.versionLabel(peer.AppVersion))
	return title, strings.Join(details, " · ")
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

func (f *Feature) headerActions(c ui.C) {
	i18n := f.deps.I18n
	if chatIconButton(c, kit.IconActionSearch, i18n.T("lanchat.search.entry")).Clicked() {
		f.openChatSearch(f.activeConv)
	}
	if chatIconButton(c, kit.IconActionFolder, i18n.T("lanchat.files.entry")).Clicked() {
		f.openChatFiles(f.activeConv)
	}
}

func (f *Feature) directHeader(c ui.C) {
	title, subtitle := f.chatHeader()
	ui.Row(c).FillWidth().Height(chatHeaderHeight).Shrink(0).Background(c.Theme().Card).
		PadX(kit.PagePad).Items(ui.Center).Gap(8).Children(func() {
		f.conversationAvatar(c, Conversation{ID: f.activeConv}, title, 36)
		ui.Column(c).Grow(1).Basis(0).Gap(3).PadLeft(3).Children(func() {
			ui.Text(c, title).FillWidth().FontSize(15).Bold().Ellipsis().EllipsisTooltip(true)
			ui.Text(c, subtitle).FillWidth().FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		})
		f.headerActions(c)
	})
}

func (f *Feature) groupHeader(c ui.C, group Group) {
	i18n := f.deps.I18n
	announcement := strings.TrimSpace(group.Announcement)
	ui.Row(c).FillWidth().Height(chatHeaderHeight).Shrink(0).PadX(kit.PagePad).Background(c.Theme().Card).
		Gap(8).Items(ui.Center).Children(func() {
		f.groupBadge(c, group, 36)
		ui.Column(c).Grow(1).Basis(0).Gap(3).PadLeft(3).Children(func() {
			ui.Text(c, group.Name).FillWidth().FontSize(15).Bold().Ellipsis().EllipsisTooltip(true)
			details := []string{f.groupMemberCount(group)}
			if group.IsOwner(f.ident.NodeID) {
				details = append(details, i18n.T("lanchat.group.owner"))
			}
			if group.Hidden {
				details = append(details, i18n.T("lanchat.group.hidden"))
			}
			ui.Text(c, strings.Join(details, " · ")).FillWidth().FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		})
		if announcement != "" && f.annCollapsed[group.ID] {
			if chatIconButton(c, kit.IconActionAnnouncement, i18n.T("lanchat.group.announcementExpand")).Clicked() {
				delete(f.annCollapsed, group.ID)
				f.invalidate()
			}
		}
		f.headerActions(c)
		members := chatIconButton(c, kit.IconActionUsers, i18n.Tf("lanchat.group.membersTitle", "name", group.Name))
		if f.membersOpen {
			members = members.Outline()
		}
		if members.Clicked() {
			f.openGroupDialog(f.activeConv, true)
		}
		settings := chatIconButton(c, kit.IconNavSettings, i18n.Tf("lanchat.group.settingsTitle", "name", group.Name))
		if f.settingsOpen {
			settings = settings.Outline()
		}
		if settings.Clicked() {
			f.openGroupDialog(f.activeConv, false)
		}
	})
	if announcement != "" && !f.annCollapsed[group.ID] {
		f.groupAnnouncementBar(c, group, announcement)
	}
}

// groupAnnouncementBar 单独一行展示摘要，长公告不会挤走群名和右侧操作。
func (f *Feature) groupAnnouncementBar(c ui.C, group Group, text string) {
	i18n, theme := f.deps.I18n, c.Theme()
	ui.Row(c).FillWidth().Shrink(0).Height(34).Background(theme.Secondary).
		PadLeft(kit.PagePad).PadRight(kit.PagePad).Gap(8).Items(ui.Center).Children(func() {
		key := c.Key("lanchat.ann." + group.ID)
		box := ui.Row(key).Grow(1).Basis(0).Gap(10).PadY(4).Items(ui.Center).
			HitWith(ui.ID(key), text, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
			Hover(ui.Look{}.Background(theme.Hover)).Focus(ui.Look{}.Ring(1, theme.Ring))
		if box.Clicked() {
			f.annOpen = true
			f.annConv = GroupConvID(group.ID)
			f.invalidate()
		}
		box.Children(func() {
			ink := kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary)
			ui.Icon(c, kit.IconActionAnnouncement).Size(15, 15).Color(ink)
			ui.Text(c, i18n.T("lanchat.group.announcement")).FontSize(11).Bold().Color(ink)
			ui.Text(c, strings.Join(strings.Fields(text), " ")).FontSize(12).Color(theme.SecondaryForeground).Grow(1).Basis(0).Ellipsis()
		})
		if chatIconButton(c, kit.IconActionUp, i18n.T("lanchat.group.announcementCollapse")).Clicked() {
			if f.annCollapsed == nil {
				f.annCollapsed = map[string]bool{}
			}
			f.annCollapsed[group.ID] = true
			f.invalidate()
		}
	})
}

// avatarPickerDialog 是预设头像选择弹窗（个人 / 群共用）：
// 五个系列分段 + 明/暗预览开关 + 可滚动网格。
func (f *Feature) avatarPickerDialog(c ui.C) {
	if !f.avatarPickerOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	if f.avatarPickerCategory == "" {
		f.avatarPickerCategory = avatarCategories[0].ID
	}
	title := i18n.T("lanchat.avatarPresetTitle")
	current := ""
	if f.avatarPickerGroup != "" {
		title = i18n.T("lanchat.group.avatarPresetTitle")
		if group, ok := f.groupForConv(f.avatarPickerGroup); ok {
			current = group.Avatar
		}
	}
	categoryIDs := make([]string, 0, len(avatarCategories))
	for _, cat := range avatarCategories {
		categoryIDs = append(categoryIDs, cat.ID)
	}
	ui.Modal(c, &f.avatarPickerOpen, title, ui.ModalSpec{Width: 600, Height: 400},
		func() {
			ui.Column(c).Fill().Gap(10).Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Choice(c, &f.avatarPickerCategory, categoryIDs, func(id string) string {
						for _, cat := range avatarCategories {
							if cat.ID == id {
								return i18n.T(cat.NameKey)
							}
						}
						return id
					}).Width(400)
					ui.Spacer(c)
					ui.Switch(c, &f.avatarPickerDark, i18n.T("lanchat.avatar.darkPreview"))
				})
				ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
					ui.Flow(c).Gap(8).LineGap(8).Children(func() {
						for _, preset := range presetsForCategory(f.avatarPickerCategory) {
							key := c.Key("lanchat.avatar.preset." + preset.ID)
							box := ui.Column(key).Width(88).Pad(6).Radius(8).Items(ui.Center).Gap(4).
								Hit(ui.ID(key), i18n.T(preset.NameKey)).Hover(ui.Look{}.Background(theme.Hover))
							if current == preset.ID {
								box = box.Background(theme.Secondary)
							}
							box.Children(func() {
								if bitmap := presetAvatarBitmap(preset.ID, 56, f.avatarPickerDark); bitmap != nil {
									ui.Image(key, *bitmap).Size(56, 56)
								}
								ui.Text(key, i18n.T(preset.NameKey)).FontSize(9).Muted()
							})
							if box.Clicked() {
								f.selectPresetAvatar(preset.ID, f.avatarPickerDark)
							}
						}
					})
				})
			})
		},
		nil)
	// 通过 ×、Esc、遮罩关闭时清掉群目标，避免下次误改上一个群。
	if !f.avatarPickerOpen {
		f.avatarPickerGroup = ""
	}
}

// openAvatarPresetPicker 打开预设头像弹窗；groupConv 为空表示改个人头像。
func (f *Feature) openAvatarPresetPicker(groupConv string, dark bool) {
	f.avatarPickerOpen = true
	f.avatarPickerGroup = groupConv
	f.avatarPickerDark = dark
	if f.avatarPickerCategory == "" {
		f.avatarPickerCategory = avatarCategories[0].ID
	}
	f.invalidate()
}

// selectPresetAvatar 在弹窗里选中一个预设：个人落 PNG，群提交群头像操作。
func (f *Feature) selectPresetAvatar(id string, dark bool) {
	if f.avatarPickerGroup != "" {
		f.setGroupAvatar(id)
		f.avatarPickerOpen = false
		f.avatarPickerGroup = ""
		f.invalidate()
		return
	}
	f.choosePresetAvatar(id, dark)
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
		nil)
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
	f.transferConfirm = ""
	f.disbandConfirm = false
	f.invitePicks = map[string]bool{}
	// 打开成员/设置弹窗也是「看到了这个群」，顺手对齐机器人快照。
	f.alignBotRefs(group)
	if members {
		f.membersOpen = true
		f.settingsOpen = false
	} else {
		f.settingsOpen = true
		f.membersOpen = false
	}
	f.invalidate()
}

// groupMemberCount 返回成员数文案：有机器人时写「5 人（含 2 个机器人）」。
//
// 只显示人类成员数却看到多出来的头像，用户会以为是 Bug（计划 §9-11）。
func (f *Feature) groupMemberCount(group Group) string {
	i18n := f.deps.I18n
	if len(group.Bots) == 0 {
		return i18n.Tf("lanchat.group.members", "n", strconv.Itoa(len(group.Members)))
	}
	return i18n.Tf("lanchat.bot.count", "n", strconv.Itoa(len(group.Members)), "bots", strconv.Itoa(len(group.Bots)))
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
				ui.Text(c, f.groupMemberCount(group)).FontSize(10).Muted()
				if owner {
					if gate := f.transferGroupGate(); !gate.ok {
						ui.Text(c, f.transferGateMessage(gate)).FontSize(9).Color(c.Theme().Danger)
					}
				}
				ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for _, member := range group.Members {
							f.groupMemberRow(c, group, member, owner)
						}
						// 机器人段放进滚动区：弹窗高度被窗口下限卡死（560 高时只有 520），
						// 成员一多，固定区就会把邀请按钮挤出弹窗外。
						ui.Divider(c)
						f.groupBotSection(c, group)
					})
				})
				ui.Divider(c)
				f.groupInviteSection(c, group)
				if f.transferConfirm != "" {
					ui.Text(c, i18n.T("lanchat.group.transferHint")).FontSize(10).Muted()
				}
				if f.groupErr != "" {
					ui.Text(c, f.groupErr).FontSize(10).Color(c.Theme().Danger)
				}
			})
		},
		nil)
	if !f.membersOpen {
		f.kickConfirm = ""
		f.transferConfirm = ""
	}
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
			if f.transferConfirm == member {
				confirmLabel := i18n.T("lanchat.group.transferConfirm")
				if chatIconButton(cc, kit.IconActionCheck, confirmLabel).
					DestructiveOutline().Clicked() {
					f.transferGroupOwner(member)
				}
				if chatIconButton(cc, kit.IconActionClose, i18n.T("common.cancel")).Clicked() {
					f.transferConfirm = ""
					f.invalidate()
				}
				return
			}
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
			transferLabel := i18n.T("lanchat.group.transfer")
			transferGate := f.transferGroupGate()
			transferBtn := ui.Button(cc, transferLabel).Icon(kit.IconActionSwap).
				Ghost().Small().IconOnly().Tooltip(transferLabel).Disabled(!transferGate.ok)
			if !transferGate.ok {
				transferBtn = transferBtn.Tooltip(f.transferGateMessage(transferGate))
			}
			if transferBtn.Clicked() {
				f.kickConfirm = ""
				f.transferConfirm = member
				f.groupErr = ""
				f.invalidate()
			}
			removeLabel := i18n.T("lanchat.group.remove")
			if ui.Button(cc, removeLabel).Icon(kit.IconActionLogout).
				DestructiveOutline().IconOnly().Tooltip(removeLabel).Clicked() {
				f.kickConfirm = member
				f.transferConfirm = ""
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

// groupBotSection 是成员弹窗里的机器人段。
//
// 邀请只列**自己创建的**（需求原文「只能自己邀请自己创建的」）：别人的机器人
// 在这里根本不会出现，也就不存在「点一下试试」的歧义。
func (f *Feature) groupBotSection(c ui.C, group Group) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.bot.section")).FontSize(10).Muted()

	// 版本门槛：机器人成员要靠主节点认识 inviteBot/updateBot/kickBot 三个 op，
	// 旧版本主节点会直接 return 空群、还会把 bots 字段丢掉（计划 §8 风险 4）。
	// 这里提前拦住并说清原因，而不是让用户点完邀请什么都没发生。
	gate := f.botGroupGate(group)
	leaderOK := gate.ok
	if !leaderOK {
		if gate.unknown {
			ui.Text(c, i18n.T("lanchat.bot.leaderUnknown")).
				FontSize(10).Color(c.Theme().Danger).OverflowWrap(ui.OverflowWrapAnywhere)
		} else {
			ui.Text(c, i18n.Tf("lanchat.bot.leaderTooOld", "name", gate.label, "version", botGroupMinVersion)).
				FontSize(10).Color(c.Theme().Danger).OverflowWrap(ui.OverflowWrapAnywhere)
		}
	}

	// 已在群里的机器人：头像 + 名字 + AI 徽章 + 提供者 + 本群规则。
	for _, bot := range group.Bots {
		cc := c.Key("lanchat.bot.member." + bot.ID)
		ui.Column(cc).FillWidth().Gap(2).Children(func() {
			ui.Row(cc).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				f.avatarBadge(cc, bot.ID, bot.Name, 26)
				ui.Column(cc).Grow(1).Gap(1).Children(func() {
					ui.Row(cc).Gap(6).Items(ui.Center).Children(func() {
						ui.Text(cc, bot.Name).FontSize(12).Grow(1).Ellipsis()
						ui.Badge(cc, i18n.T("lanchat.bot.badge")).Secondary()
					})
					ui.Text(cc, botRuleText(bot, i18n)).FontSize(9).Muted().Ellipsis()
				})
				if bot.Owner == f.ident.NodeID {
					ruleLabel := i18n.T("lanchat.bot.rule")
					if ui.Button(cc, ruleLabel).Ghost().Small().IconOnly().
						Icon(kit.IconActionMore).Tooltip(ruleLabel).Clicked() {
						f.openBotRule(bot)
					}
				}
				if group.IsOwner(f.ident.NodeID) || bot.Owner == f.ident.NodeID {
					if f.botKickConfirm == bot.ID {
						if ui.Button(cc, i18n.T("lanchat.group.removeConfirm")).DestructiveOutline().Small().Clicked() {
							f.kickBot(bot.ID, bot.Name)
						}
						if ui.Button(cc, i18n.T("common.cancel")).Ghost().Small().Clicked() {
							f.botKickConfirm = ""
							f.invalidate()
						}
					} else if ui.Button(cc, i18n.T("lanchat.bot.remove")).Ghost().Small().IconOnly().
						Icon(kit.IconActionLogout).Tooltip(i18n.T("lanchat.bot.remove")).Clicked() {
						f.botKickConfirm = bot.ID
						f.invalidate()
					}
				}
			})
			// 主人不是本机时只显示「由谁提供」，点设置也没用。
			if bot.Owner != f.ident.NodeID && bot.Owner != "" {
				ui.Text(cc, i18n.Tf("lanchat.bot.providedBy", "name", f.memberLabel(bot.Owner))).FontSize(9).Muted()
			}
		})
	}

	// 可邀请的：自己创建、且还不在这个群。
	available := 0
	ui.Row(c).FillWidth().Gap(6).Children(func() {
		for _, bot := range f.myBots() {
			if group.HasBot(bot.ID) {
				continue
			}
			available++
			cc := c.Key("lanchat.bot.invite." + bot.ID)
			label := i18n.Tf("lanchat.bot.invite", "name", bot.Name)
			invite := ui.Button(cc, label).Ghost().Small().Disabled(!leaderOK)
			if !leaderOK {
				invite = invite.Tooltip(i18n.T("lanchat.bot.leaderTooOldShort"))
			}
			if invite.Clicked() {
				f.inviteBot(bot)
			}
		}
	})
	if available == 0 {
		ui.Text(c, i18n.T("lanchat.bot.noneToInvite")).FontSize(10).Muted()
	}
}

// groupGateResult 是群操作（机器人/群主转让）门槛的判定结果。
type groupGateResult struct {
	ok      bool
	label   string // 主节点的展示名（含版本），用于「版本太旧」提示
	unknown bool   // 没有可用主节点连接：文案单独说，不套「版本低于 X」句式
}

// botGroupGate 判断当前群的机器人操作能不能生效：主节点必须够新。
//
// 本机是群主时直接放行：正在跑的就是带机器人功能的代码，不需要靠版本号自证
// （版本号没注入时（如单测）也不该把功能误锁）。群主是别人时必须读到它的版本，
// 没有可用连接就按「无法确认」处理——连不上就发不出去，硬发只会让用户
// 等一个不会来的结果。
func (f *Feature) botGroupGate(group Group) groupGateResult {
	if group.Owner == "" || group.Owner == f.ident.NodeID {
		return groupGateResult{ok: true}
	}
	engine := f.currentEngine()
	if engine == nil {
		return groupGateResult{unknown: true}
	}
	snap := engine.Snapshot()
	if !snap.Running {
		return groupGateResult{unknown: true}
	}
	if snap.Leader == "" || snap.Leader == f.ident.NodeID {
		// 群主不在线、但本机暂时被选为主节点：仍然确认不了对方的版本。
		return groupGateResult{unknown: true}
	}
	label := f.memberLabel(snap.Leader)
	if version := strings.TrimSpace(snap.LeaderVersion); version != "" {
		label += " · v" + version
	}
	return groupGateResult{ok: botGroupSupported(snap.LeaderVersion), label: label}
}

// transferGroupGate 判断群主转让能不能生效：主节点必须认识 transfer 群操作。
//
// 与机器人操作不同，转让的发起方就是群主本人，所以不看群主版本、只看实际
// 盖章的主节点：本机是主节点时直接放行（跑的就是当前代码，不需要靠版本号
// 自证，单测/未注入版本号时也不该把功能误锁）；主节点是别人时必须读到它的
// 版本，读不到按「无法确认」处理。
func (f *Feature) transferGroupGate() groupGateResult {
	engine := f.currentEngine()
	if engine == nil {
		return groupGateResult{unknown: true}
	}
	snap := engine.Snapshot()
	if !snap.Running {
		return groupGateResult{unknown: true}
	}
	if snap.Leader == f.ident.NodeID {
		return groupGateResult{ok: true}
	}
	if snap.Leader == "" {
		return groupGateResult{unknown: true}
	}
	label := f.memberLabel(snap.Leader)
	if version := strings.TrimSpace(snap.LeaderVersion); version != "" {
		label += " · v" + version
	}
	return groupGateResult{ok: groupTransferSupported(snap.LeaderVersion), label: label}
}

// transferGateMessage 把转让门槛结果翻成人话，用于禁用时的提示与点击兜底。
func (f *Feature) transferGateMessage(gate groupGateResult) string {
	i18n := f.deps.I18n
	if gate.unknown {
		return i18n.T("lanchat.group.transferBlockedUnknown")
	}
	return i18n.Tf("lanchat.group.transferBlockedOld", "name", gate.label, "version", groupTransferMinVersion)
}

// myBots 返回本机创建的机器人（配置在 AI 助手 › 机器人页）。
func (f *Feature) myBots() []core.AIBot {
	if f.deps.Bots == nil {
		return nil
	}
	return f.deps.Bots()
}

// botRuleText 是一行「本群规则」文案：覆盖优先，否则说明跟随默认。
func botRuleText(bot BotRef, i18n *kit.I18n) string {
	if len(bot.Triggers) == 0 {
		return i18n.T("lanchat.bot.ruleFollow")
	}
	labels := make([]string, 0, len(bot.Triggers))
	for _, trigger := range bot.Triggers {
		switch trigger {
		case core.BotTriggerAll:
			labels = append(labels, i18n.T("lanchat.bot.trigger.all"))
		case core.BotTriggerKeyword:
			labels = append(labels, i18n.T("lanchat.bot.trigger.keyword"))
		default:
			labels = append(labels, i18n.T("lanchat.bot.trigger.mention"))
		}
	}
	return i18n.Tf("lanchat.bot.ruleValue", "rule", strings.Join(labels, "、"))
}

// openBotRule 打开本群触发方式弹窗，草稿 = 当前覆盖（空 = 跟随默认）。
func (f *Feature) openBotRule(bot BotRef) {
	f.botRuleBotID = bot.ID
	f.botRuleFollow = len(bot.Triggers) == 0
	f.botRulePicks = append([]string(nil), bot.Triggers...)
	f.botRuleOpen = true
	f.invalidate()
}

// botRuleDialog 是本群触发方式：跟随默认 或 自选（与机器人全局的多选组同义）。
func (f *Feature) botRuleDialog(c ui.C) {
	if !f.botRuleOpen {
		return
	}
	i18n := f.deps.I18n
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok {
		f.botRuleOpen = false
		return
	}
	bot, exists := group.Bot(f.botRuleBotID)
	if !exists {
		f.botRuleOpen = false
		return
	}
	ui.Modal(c, &f.botRuleOpen, i18n.Tf("lanchat.bot.ruleTitle", "name", bot.Name),
		ui.ModalSpec{Width: 460, Height: 300},
		func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				follow := f.botRuleFollow
				if ui.Checkbox(c, &follow, i18n.T("lanchat.bot.ruleFollowLabel")).Clicked() {
					f.botRuleFollow = follow
					f.invalidate()
				}
				ui.Divider(c)
				for _, item := range []struct{ key, label string }{
					{core.BotTriggerMention, i18n.T("aichat.bot.trigger.mention")},
					{core.BotTriggerKeyword, i18n.T("aichat.bot.trigger.keyword")},
					{core.BotTriggerAll, i18n.T("aichat.bot.trigger.all")},
				} {
					key := item.key
					checked := botPickHas(f.botRulePicks, key)
					cc := c.Key("lanchat.bot.rule." + key)
					if ui.Checkbox(cc, &checked, item.label).Disabled(f.botRuleFollow).Clicked() {
						f.botRulePicks = toggleTriggerPick(f.botRulePicks, key, checked)
						f.invalidate()
					}
				}
				if !f.botRuleFollow && len(f.botRulePicks) == 0 {
					ui.Text(c, i18n.T("lanchat.bot.ruleNone")).FontSize(10).Color(c.Theme().Danger)
				}
			})
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("common.cancel")).Outline().Small().Clicked() {
					f.botRuleOpen = false
					f.invalidate()
				}
				save := ui.Button(c, i18n.T("common.save")).Small().
					Disabled(!f.botRuleFollow && len(f.botRulePicks) == 0)
				if save.Clicked() {
					triggers := []string(nil)
					if !f.botRuleFollow {
						triggers = append([]string(nil), f.botRulePicks...)
					}
					f.setBotTriggers(bot.ID, triggers)
				}
			})
		})
}

// botPickHas 报告草稿里有没有某个触发项。
func botPickHas(list []string, key string) bool {
	for _, item := range list {
		if item == key {
			return true
		}
	}
	return false
}

// toggleTriggerPick 增删触发项并保持固定顺序（all→mention→keyword）。
func toggleTriggerPick(list []string, key string, on bool) []string {
	out := make([]string, 0, 3)
	for _, item := range list {
		if item != key {
			out = append(out, item)
		}
	}
	if on {
		out = append(out, key)
	}
	ordered := make([]string, 0, len(out))
	for _, candidate := range []string{core.BotTriggerAll, core.BotTriggerMention, core.BotTriggerKeyword} {
		for _, item := range out {
			if item == candidate {
				ordered = append(ordered, item)
				break
			}
		}
	}
	return ordered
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
							ui.Text(c, f.groupMemberCount(group)).FontSize(10).Muted().Grow(1)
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

// groupAvatarSection 是群头像设置：群主可选图片（裁剪）或预设头像（弹窗）。
func (f *Feature) groupAvatarSection(c ui.C, group Group, owner bool) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.group.avatar")).FontSize(10).Muted()
	ui.Row(c).Items(ui.Center).Gap(10).Children(func() {
		f.groupBadge(c, group, 48)
		if owner {
			if ui.Button(c, i18n.T("lanchat.avatar.pickImage")).Outline().Small().Clicked() {
				f.pickGroupAvatar()
			}
			if ui.Button(c, i18n.T("lanchat.avatarPreset")).Outline().Small().Clicked() {
				f.openAvatarPresetPicker(f.groupDialogConv, kit.IsDark(*c.Theme()))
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

// messageTimeLabel 在当天首条或相邻消息间隔至少五分钟时给出时间标记。
// 跨日按本地日历判断，避免把午夜两侧的消息归为同一组。
func messageTimeLabel(previous, current, now time.Time) string {
	if current.IsZero() {
		return ""
	}
	current, previous, now = current.Local(), previous.Local(), now.Local()
	if !previous.IsZero() && previous.Year() == current.Year() && previous.YearDay() == current.YearDay() &&
		current.Sub(previous).Abs() < 5*time.Minute {
		return ""
	}
	if current.Year() != now.Year() {
		return current.Format("2006-01-02  15:04")
	}
	if current.YearDay() != now.YearDay() {
		return current.Format("01-02  15:04")
	}
	return current.Format("15:04")
}

func (f *Feature) messageRow(row ui.ListRow, msgs []Message, menuAnchor *ui.Box) {
	if row.Index < 0 || row.Index >= len(msgs) {
		return
	}
	msg := msgs[row.Index]
	var previous time.Time
	gap := float32(10)
	if row.Index > 0 {
		prev := &msgs[row.Index-1]
		previous = prev.TS
		if prev.From == msg.From {
			gap = 4
		}
	}
	stamp := messageTimeLabel(previous, msg.TS, time.Now())
	if stamp != "" {
		gap = 12
	}
	row.Element.PadX(kit.PagePad).PadTop(gap).PadBottom(4).FillWidth()
	c := row.C
	row.Element.Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			if stamp != "" {
				ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
					ui.Text(c, stamp).FontSize(11).Muted()
				})
			}
			if msg.Kind == MsgKindSystem {
				f.systemNotice(c, msg)
				return
			}
			name := f.senderName(msg)
			// 机器人消息的 From 是主人节点：不按「自己」排版，否则它会被画到右边、
			// 还丢了群聊里的发送人名（主人看到的是「我」说的，那就彻底错了）。
			own := msg.From == f.ident.NodeID && msg.Bot == nil
			ui.Row(c).FillWidth().Items(ui.Start).Gap(10).Children(func() {
				if own {
					ui.Spacer(c)
					f.bubble(row, msg, true, menuAnchor)
					f.messageAvatarFor(c, msg, name)
				} else {
					f.messageAvatarFor(c, msg, name)
					f.bubble(row, msg, false, menuAnchor)
					ui.Spacer(c)
				}
			})
		})
	})
}

// messageAvatarFor 按消息画头像：机器人画自己的，其余走「点击开私聊」。
func (f *Feature) messageAvatarFor(c ui.C, msg Message, name string) {
	if msg.Bot != nil {
		const size = 34
		f.avatarBadge(c, msg.Bot.ID, name, size)
		return
	}
	f.messageAvatar(c, msg.From, name)
}

// messageAvatar 保留群聊中点击对方头像打开私聊的入口。
func (f *Feature) messageAvatar(c ui.C, nodeID, name string) {
	const size = 34
	if nodeID != "" && nodeID != f.ident.NodeID && GroupIDFromConv(f.activeConv) != "" {
		cc := c.Key("lanchat.avatar." + nodeID)
		label := f.deps.I18n.Tf("lanchat.chat.directTo", "name", name)
		avatar := ui.Row(cc).Size(size, size).Shrink(0).Radius(9).
			HitWith(ui.ID(cc), label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
			Focus(ui.Look{}.Ring(1, c.Theme().Ring)).Hover(ui.Look{}.Ring(1, c.Theme().Ring)).Tooltip(label)
		clicked := avatar.Clicked()
		avatar.Children(func() { f.avatarBadge(cc, nodeID, name, size) })
		if clicked {
			f.openDirectPeer = nodeID
			f.invalidate()
		}
		return
	}
	f.avatarBadge(c, nodeID, name, size)
}

// systemNotice 居中显示群事件。较长的成员名和多行通知在同一提示内换行。
func (f *Feature) systemNotice(c ui.C, msg Message) {
	ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
		ui.Column(c).MaxWidthPercent(84).PadX(10).PadY(4).Radius(8).
			Background(c.Theme().Muted).Children(func() {
			ui.Wrap(c, msg.Text).FontSize(12).LineHeight(18).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
		})
	})
}

// avatarBadge 优先采用个人头像，无图时与内置预设一样使用圆角方形。
func (f *Feature) avatarBadge(c ui.C, nodeID, name string, size float32) {
	// 机器人不是节点，头像来自群资料里的快照；它没有用户头像可查。
	if nodeID != "" {
		if emoji, ok := f.botAvatars[nodeID]; ok {
			theme := c.Theme()
			ui.Column(c).Size(size, size).Shrink(0).Radius(size * 0.23).Items(ui.Center).Justify(ui.Center).
				Background(theme.Secondary).Children(func() {
				ui.Text(c, emoji).FontSize(size * 0.55)
			})
			return
		}
	}
	if nodeID != "" {
		if bitmap := f.avatarBitmap(nodeID); bitmap != nil {
			ui.Image(c, *bitmap).Size(size, size).Shrink(0)
			return
		}
	}
	theme := c.Theme()
	bg := theme.Secondary
	ink := kit.EnsureContrast(theme.Primary, 4.5, bg)
	ui.Column(c).Size(size, size).Shrink(0).Radius(size * 0.23).Items(ui.Center).Justify(ui.Center).Background(bg).Children(func() {
		ui.Text(c, avatarInitial(name)).FontSize(max(size*0.42, 11)).Bold().Color(ink)
	})
}

// assistantBadge 画文件传输助手的固定图标头像。
func (f *Feature) assistantBadge(c ui.C, size float32) {
	theme := c.Theme()
	ui.Column(c).Size(size, size).Shrink(0).Radius(size * 0.23).Items(ui.Center).Justify(ui.Center).
		Background(theme.Primary).Children(func() {
		ui.Icon(c, kit.IconNavLanChat).Size(size*0.56, size*0.56).Color(theme.PrimaryForeground)
	})
}

// senderName 返回气泡与头像占位使用的发送人显示名。
func (f *Feature) senderName(msg Message) string {
	// 必须先于「是不是我」：机器人消息的 From 就是主人节点。
	if msg.Bot != nil {
		if name := strings.TrimSpace(msg.Bot.Name); name != "" {
			return name
		}
	}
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

// bubble 的昵称只在群聊里标识对方。正文按内容收缩，操作按钮在气泡靠近窗口中心的一侧。
func (f *Feature) bubble(row ui.ListRow, msg Message, own bool, menuAnchor *ui.Box) {
	c := row.C
	theme := c.Theme()
	ui.Column(c).MaxWidthPercent(bubbleMaxWidthPercent).MaxWidth(bubbleMaxWidth).Gap(3).Children(func() {
		if !own && GroupIDFromConv(f.activeConv) != "" {
			// 机器人的名字后面挂一个 AI 徽章：群里「谁是人谁是机器人」要一眼能分出来。
			ui.Row(c).Gap(5).Items(ui.Center).Children(func() {
				ui.Text(c, f.senderName(msg)).FontSize(12).Muted().Ellipsis().EllipsisTooltip(true)
				if msg.Bot != nil {
					ui.Badge(c, f.deps.I18n.T("lanchat.bot.badge")).Secondary()
				}
			})
		}
		ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
			var more ui.Box
			var overText bool
			if own {
				more = f.bubbleMeta(c, msg, menuAnchor)
			}
			if msg.Revoked {
				text := f.deps.I18n.T("lanchat.message.revokedOther")
				if own {
					text = f.deps.I18n.T("lanchat.message.revokedSelf")
				}
				ui.Wrap(c, text).FontSize(12).Muted().PadY(8)
			} else {
				background := theme.Card
				if own || kit.IsDark(*theme) {
					background = kit.BubbleSurface(*theme, own)
				}
				ui.Column(c).PadX(12).PadY(8).Radius(10).Background(background).
					Shadow(gfx.ShadowXS).Children(func() {
					// 每个气泡各自收集正文和引用的选区。菜单和时间不参与文本复制。
					selection := ui.TextSelectionArea(c, f.selectArea(msg.ID)).FillWidth().Gap(4)
					// 字形的命中区属于选择组件的子作用域，行悬停不会自动覆盖它。
					if canvas := c.Canvas(); canvas != nil {
						scope := canvas.Hovered().Scope()
						tree := c.GetPage().GetTree()
						id := selection.N().ID
						overText = tree.Parent(scope) == id.Scope() && tree.ScopeName(scope) == id.Name()
					}
					selection.Children(func() {
						if msg.ReplyToID != "" {
							f.replyQuote(c, msg)
						}
						f.bubbleContent(c, msg, own)
					})
				})
			}
			if !own {
				more = f.bubbleMeta(c, msg, menuAnchor)
			}
			// 只改变可见度，避免滑过消息时正文重新换行。键盘聚焦时也显示。
			if !overText && (!f.menuOpen || f.menuMsgID != msg.ID) {
				visible := ui.Look{}.Opacity(1)
				more.StateFrom(row.Element).Opacity(0).Hover(visible).Focus(visible).Pressed(visible)
			}
		})
	})
}

// bubbleMeta 在「更多」提示里保留单条消息的准确时间；按钮有独立键盘焦点。
func (f *Feature) bubbleMeta(c ui.C, msg Message, menuAnchor *ui.Box) ui.Box {
	label := f.deps.I18n.T("lanchat.message.more")
	tip := label
	if !msg.TS.IsZero() {
		tip += " · " + msg.TS.Local().Format("2006-01-02 15:04:05")
	}
	theme := c.Theme()
	more := ui.Button(c.Key("lanchat.more."+msg.ID), label).Icon(kit.IconActionMore).Ghost().IconOnly().
		Size(26, 26).Shrink(0).Color(theme.MutedForeground).Tooltip(tip)
	if more.Clicked() {
		if f.menuOpen && f.menuMsgID == msg.ID {
			f.menuOpen = false
		} else {
			f.menuOpen = true
			f.menuMsgID = msg.ID
			f.menuMsg = msg
		}
	}
	// 弹层打开和关闭动画都只能使用当前帧的锚点。
	if menuAnchor != nil && f.menuMsgID == msg.ID {
		*menuAnchor = more
	}
	return more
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
	name := f.replyQuoteName(msg)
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

// replyQuoteName 返回引用块显示的发送人名。
//
// 优先按 ReplyToID 在本机消息里找回原消息，用本地显示名——这样「我给好友的备注」
// 只在本机生效；只有原消息已经不在内存（翻出窗口/被删）时才用随消息携带的昵称。
func (f *Feature) replyQuoteName(msg Message) string {
	if id := strings.TrimSpace(msg.ReplyToID); id != "" {
		for i := range f.messages {
			if f.messages[i].ID == id {
				return f.senderName(f.messages[i])
			}
		}
	}
	return strings.TrimSpace(msg.ReplyToNick)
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
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, i18n.Tf("lanchat.reply.replying", "name", f.senderName(*f.replyTo))).
				FontSize(11).Muted().Ellipsis()
			ui.Text(c, f.replyPreview(*f.replyTo)).FontSize(12).Ellipsis()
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
		// 待发区最多占两行，小窗口只保留一行，其余附件可滚动查看。
		height := float32(46)
		if len(f.pending) > 2 && c.Bounds().Height >= 680 {
			height = 94
		}
		remove := -1
		ui.Scroll(c).Height(height).FillWidth().Scrollbars().Children(func() {
			ui.Flow(c).FillWidth().Gap(6).LineGap(6).Children(func() {
				for i, att := range f.pending {
					if f.pendingChip(c, i, att, theme) {
						remove = i
					}
				}
			})
		})
		// 遍历结束后再删，避免后面的索引落在缩短后的切片外。
		if remove >= 0 {
			f.removePending(remove)
		}
	})
}

// pendingChip 画一个待发送附件：图片给缩略图，文件给图标 + 名称 + 大小。
func (f *Feature) pendingChip(c ui.C, index int, att pendingAttachment, theme *gfx.Theme) bool {
	remove := false
	cc := c.KeyInt(index)
	ui.Row(cc).Pad(4).Radius(6).Gap(6).Items(ui.Center).Width(240).Height(42).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		if att.thumb != nil {
			width, height := fitSize(att.thumb.Width, att.thumb.Height, 32, 32)
			ui.Image(cc, *att.thumb).Size(width, height)
		} else {
			ui.Icon(cc, kit.IconActionFile).Size(16, 16).Color(theme.MutedForeground)
		}
		ui.Column(cc).Grow(1).Basis(0).Gap(1).Children(func() {
			ui.Text(cc, att.item.Name).FontSize(11).Ellipsis().EllipsisTooltip(true)
			ui.Text(cc, humanFileSize(att.item.Size)).FontSize(9).Muted()
		})
		// 图片可以另存为普通文件：粘贴进来的图往往只在临时目录里，用户要留档得能导出。
		if att.image {
			if chatIconButton(cc, kit.IconActionExport, f.deps.I18n.T("lanchat.pending.saveAs")).Clicked() {
				f.savePendingImage(att)
			}
		}
		removeLabel := f.deps.I18n.T("lanchat.pending.remove")
		if chatIconButton(cc, kit.IconActionClose, removeLabel).Clicked() {
			remove = true
		}
	})
	return remove
}

// savePendingImage 把待发送的图片另存到用户选择的位置（系统保存对话框）。
func (f *Feature) savePendingImage(att pendingAttachment) {
	i18n := f.deps.I18n
	source := strings.TrimSpace(att.item.Path)
	if source == "" {
		return
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(att.item.Name)), ".")
	if ext == "" {
		ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(source)), ".")
	}
	if ext == "" {
		ext = "png"
	}
	target, err := app.SaveFile(app.SaveFileOptions{
		Title:            i18n.T("lanchat.pending.saveAs"),
		SuggestedName:    att.item.Name,
		DefaultExtension: ext,
		Filters:          []app.FileFilter{{Name: strings.ToUpper(ext), Pattern: "*." + ext}},
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		f.toastError(i18n.Tf("lanchat.pending.saveFailed", "err", err.Error()))
		f.invalidate()
		return
	}
	data, err := os.ReadFile(source)
	if err == nil {
		err = os.WriteFile(target, data, 0o644)
	}
	if err != nil {
		f.toastError(i18n.Tf("lanchat.pending.saveFailed", "err", err.Error()))
		f.invalidate()
		return
	}
	f.noticeText = i18n.T("lanchat.saved")
	f.invalidate()
}

// bubbleContent 按消息类型分派气泡正文；不认识的类型（未来版本新增）走升级提示兜底。
func (f *Feature) bubbleContent(c ui.C, msg Message, own bool) {
	if !knownMsgKind(msg.Kind) {
		f.unsupportedContent(c, msg)
		return
	}
	if msg.File != nil {
		f.fileContent(c, msg, own)
		return
	}
	f.richContent(c, msg)
}

// unsupportedContent 渲染当前版本不认识的消息类型：只提示升级，不读取未知载荷。
func (f *Feature) unsupportedContent(c ui.C, msg Message) {
	text := f.deps.I18n.T("lanchat.message.upgradeRequired")
	theme := c.Theme()
	ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
		ui.Icon(c, kit.IconInfo).Size(14, 14).Shrink(0).Color(theme.MutedForeground)
		ui.Wrap(c, text).FontSize(12).LineHeight(18).Muted().OverflowWrap(ui.OverflowWrapAnywhere).Grow(1)
	})
}

// richContent 把消息正文按表情标记切段后混排：文本可换行，emoji 行内显示，表情包成卡片。
func (f *Feature) richContent(c ui.C, msg Message) {
	switch msg.Kind {
	case MsgKindDice:
		// 骰子不是文字：正文只存点数，界面画三维骰子。
		f.diceContent(c, msg)
		return
	case MsgKindNote:
		// 笔记不是普通文本：标题 + md 预览 + 「查看全文」。
		f.noteContent(c, msg)
		return
	case MsgKindText, MsgKindFile, MsgKindImage:
		// 常规文本；缺少 File 元数据的文件消息也退化为文本，与旧逻辑一致。
	default:
		f.unsupportedContent(c, msg)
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
					ui.Text(cc, label).FontSize(14).Color(theme.Primary).Bold().
						Background(theme.Secondary).Radius(4).PadX(2)
				} else {
					ui.Text(cc, label).FontSize(14).Color(theme.Primary).Bold()
				}
			case segEmoji:
				if bitmap := f.emojiBitmap(seg.Name, emojiDisplaySize); bitmap != nil {
					ui.Image(cc, *bitmap).Size(emojiDisplaySize, emojiDisplaySize)
					continue
				}
				ui.Text(cc, emojiToken(seg.Name)).FontSize(14)
			case segSticker:
				if bitmap := f.stickerBitmap(seg.ID, stickerDisplaySize); bitmap != nil {
					width, height := fitSize(bitmap.Width, bitmap.Height, stickerDisplaySize, stickerDisplaySize)
					ui.Column(cc).Radius(8).Border(1, theme.Border).Background(theme.Card).Children(func() {
						ui.Image(cc, *bitmap).Size(width, height)
					})
					continue
				}
				ui.Text(cc, stickerToken(seg.ID)).FontSize(14)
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
	ui.Wrap(c, text).FontSize(14).LineHeight(21).OverflowWrap(ui.OverflowWrapAnywhere)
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
		ui.Text(c, display).FontSize(13).Color(kit.LinkColor(*theme)).Ellipsis()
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

// openExternalURL 是打开外部链接的实现；测试替换它，避免真的拉起浏览器。
var openExternalURL = app.OpenURL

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
					f.toastError(i18n.Tf("lanchat.copyFailed", "err", err.Error()))
				}
				f.linkOpen = false
				f.toaster.Show(i18n.T("lanchat.message.copied"), "", ui.ToastSuccess)
			}
			if ui.Button(c, i18n.T("lanchat.link.open")).Clicked() {
				target := f.linkURL
				f.linkOpen = false
				// 打开浏览器走后台线程：Windows 的 ShellExecuteW 同步跑在窗口线程（还是绘制帧里）
				// 会泵消息，浏览器冷启动或壳扩展慢时会重入窗口过程，偶发触发框架的窗口失败路径
				// 让主程序退出；同时也会把界面卡住直到浏览器起来。
				go func() {
					if err := openExternalURL(target); err != nil {
						f.post(func() {
							f.toastError(f.deps.I18n.Tf("lanchat.link.failed", "err", err.Error()))
							f.invalidate()
						})
					}
				}()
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
		f.toastError(err.Error())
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
			if msg.Kind == MsgKindImage {
				if chatIconButton(row.C, kit.IconActionImage, i18n.T("lanchat.files.copyImage")).Clicked() {
					f.copyImageContent(file.LocalPath)
				}
			}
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
		f.toastError(f.deps.I18n.T("lanchat.files.openFailed"))
		f.invalidate()
	}
}

func (f *Feature) copyFilePath(path string) {
	if err := clip.SetClipboardText(path); err != nil {
		f.toastError(f.deps.I18n.T("lanchat.files.copyFailed"))
		f.invalidate()
		return
	}
	f.noticeText = f.deps.I18n.T("lanchat.files.copied")
	f.invalidate()
}

// copyImageContent 把图片文件重新编码成 PNG 放进剪贴板：粘到聊天框里是图片本身，
// 不是一串路径。解码/编码放后台，剪贴板写入与提示回窗口线程。
func (f *Feature) copyImageContent(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	go func() {
		data, err := encodeImageFilePNG(path)
		f.post(func() {
			if err != nil {
				f.toastError(f.deps.I18n.Tf("lanchat.files.copyImageFailed", "err", err.Error()))
			} else if err := clip.SetClipboardImagePNG(data); err != nil {
				f.toastError(f.deps.I18n.Tf("lanchat.files.copyImageFailed", "err", err.Error()))
			} else {
				f.noticeText = f.deps.I18n.T("lanchat.files.imageCopied")
			}
			f.invalidate()
		})
	}()
}

// ---------- 联系人 ----------

const (
	contactAvatarSize = 38
	contactRowHeight  = 64
)

// contactsView 把切换和主操作固定在列表之外，滚到末尾仍可扫描或建群。
func (f *Feature) contactsView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).Fill().Background(theme.Muted).EllipsisTooltip(true).Children(func() {
		ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(10).Gap(14).Items(ui.Center).Background(theme.Card).Children(func() {
			ui.Choice(c, &f.contactsTab, []int{contactsTabFriends, contactsTabGroups}, func(v int) string {
				if v == contactsTabGroups {
					return i18n.T("lanchat.contacts.tab.groups")
				}
				return i18n.T("lanchat.contacts.tab.friends")
			}).Width(172)
			if f.contactsTab == contactsTabGroups {
				ui.Paragraph(c, i18n.T("lanchat.contacts.groupsHint"), 2).Grow(1).FontSize(12).Muted()
				if !f.groupCreating && ui.Button(c, i18n.T("lanchat.group.new")).Icon(kit.IconActionUserPlus).Clicked() {
					f.groupCreating = true
					f.groupName = ""
					f.groupPicks = map[string]bool{}
					f.groupHidden = false
					f.groupAvatar = ""
					f.invalidate()
				}
				return
			}
			ui.Paragraph(c, i18n.T("lanchat.contacts.hint"), 2).Grow(1).FontSize(12).Muted()
			scan := ui.Button(c, i18n.T("lanchat.scan.open")).Icon(kit.IconActionRefresh)
			if f.currentEngine() == nil {
				scan = scan.Disabled(true).Tooltip(i18n.T("lanchat.chat.disabled"))
			}
			if scan.Clicked() {
				f.openScanDialog()
			}
		})
		ui.Divider(c)
		if f.contactsTab == contactsTabGroups {
			f.friendsDrawn = false
			// 打开表单时从顶部显示，避免长列表滚动后建群表单出现在视口外。
			ui.Scroll(c.Key("groups." + strconv.FormatBool(f.groupCreating))).Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(12).Children(func() { f.groupsView(c) })
			})
			return
		}
		f.friendsView(c)
	})
}

func contactSection(c ui.C, title string, count int) {
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(13).Bold()
		ui.Text(c, strconv.Itoa(count)).FontSize(12).Muted()
	})
}

func contactPanel(c ui.C) ui.Box {
	return ui.Column(c).FillWidth().Radius(10).Pad(4).Border(1, c.Theme().Border).Background(c.Theme().Card)
}

func contactEmpty(c ui.C, text string) {
	ui.Row(c).FillWidth().Pad(18).Gap(10).Center().Children(func() {
		ui.Icon(c, kit.IconActionUsers).Size(20, 20).Color(c.Theme().MutedForeground)
		ui.Text(c, text).FontSize(12).Muted().Ellipsis()
	})
}

// contactLine 的整行是会话入口，内嵌的备注按钮独立响应。公开群只响应「加入」。
func contactLine(c ui.C, label string) ui.Box {
	theme := c.Theme()
	row := ui.Row(c).FillWidth().Height(contactRowHeight).PadX(10).Gap(12).Items(ui.Center).Radius(7)
	if label == "" {
		return row
	}
	return row.HitWith(ui.ID(c), label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
		Hover(ui.Look{}.Background(theme.Hover)).Pressed(ui.Look{}.Background(theme.Secondary)).
		Focus(ui.Look{}.Ring(1, theme.Ring)).Transition()
}

// friendsView 保持文件传输助手可见，好友只声明视口附近的行。
func (f *Feature) friendsView(c ui.C) {
	i18n := f.deps.I18n
	if !f.friendsDrawn {
		f.friendsDrawn = true
		f.startPingAll()
	}
	peers := f.snapshot().Peers
	visible := peers[:0]
	for _, peer := range peers {
		if !peer.Invisible {
			visible = append(visible, peer)
		}
	}

	ui.Column(c).Fill().Pad(kit.PagePad).Gap(12).Children(func() {
		contactPanel(c).Children(func() { f.assistantRow(c) })
		title := i18n.T("lanchat.contacts.discovered")
		contactSection(c, title, len(visible))
		if len(visible) == 0 {
			contactPanel(c).Children(func() { contactEmpty(c, i18n.T("lanchat.contacts.empty")) })
			return
		}
		contactPanel(c).FillHeight().MaxHeight(float32(len(visible)*contactRowHeight + 10)).Children(func() {
			list := ui.State[ui.ListState](c, "friends")
			ui.List(c, list, len(visible), func(row ui.ListRow) {
				row.Element.FillWidth().Height(contactRowHeight).Children(func() {
					f.contactRow(row.C, visible[row.Index])
				})
			}).Fill().Scrollbars().Label(title)
		})
	})
}

func (f *Feature) groupsView(c ui.C) {
	i18n := f.deps.I18n
	if f.groupCreating {
		f.groupCreateForm(c)
	}
	var joined []int
	for idx, conv := range f.allConversations {
		if conv.Kind == ConvKindGroup || GroupIDFromConv(conv.ID) != "" {
			joined = append(joined, idx)
		}
	}
	if len(joined) > 0 || !f.groupCreating {
		contactSection(c, i18n.T("lanchat.group.joinedTitle"), len(joined))
		contactPanel(c).Children(func() {
			if len(joined) == 0 {
				contactEmpty(c, i18n.T("lanchat.contacts.groupsEmpty"))
			}
			for _, idx := range joined {
				f.groupConversationRow(c, f.allConversations[idx])
			}
		})
	}
	public := f.publicGroups()
	contactSection(c, i18n.T("lanchat.group.publicTitle"), len(public))
	contactPanel(c).Children(func() {
		if len(public) == 0 {
			contactEmpty(c, i18n.T("lanchat.group.publicEmpty"))
		}
		for _, group := range public {
			f.publicGroupRow(c, group)
		}
	})
}

// 群聊名片中的头像、群名和人数在「我的群聊」与公开群之间保持对齐。
func (f *Feature) groupContactInfo(c ui.C, group Group, name string, count int, last string) {
	if bitmap := f.groupAvatarBitmap(group, contactAvatarSize, kit.IsDark(*c.Theme())); bitmap != nil {
		ui.Image(c, *bitmap).Size(contactAvatarSize, contactAvatarSize)
	} else {
		f.avatarBadge(c, "", name, contactAvatarSize)
	}
	meta := f.groupMemberCount(group)
	if text := strings.TrimSpace(last); text != "" {
		meta += " · " + text
	}
	ui.Column(c).Grow(1).Gap(3).Children(func() {
		ui.Text(c, name).FontSize(14).Bold().Ellipsis()
		ui.Text(c, meta).FontSize(12).Muted().Ellipsis()
	})
}

func (f *Feature) publicGroupRow(c ui.C, group Group) {
	c = c.Key("lanchat.publicgroup." + group.ID)
	contactLine(c, "").Children(func() {
		f.groupContactInfo(c, group, group.Name, len(group.Members), "")
		if ui.Button(c, f.deps.I18n.T("lanchat.group.join")).Icon(kit.IconActionPlus).Outline().Small().Clicked() {
			f.joinPublicGroup(group)
		}
	})
}

func (f *Feature) groupConversationRow(c ui.C, conv Conversation) {
	name := conv.Title
	if strings.TrimSpace(name) == "" {
		name = shortNode(GroupIDFromConv(conv.ID))
	}
	c = c.Key("lanchat.groupconv." + conv.ID)
	row := contactLine(c, name)
	if row.Clicked() {
		f.tab = tabChat
		f.selectConversation(conv.ID)
	}
	row.Children(func() {
		group, _ := f.groupForConv(conv.ID)
		f.groupContactInfo(c, group, name, len(conv.Members), conv.LastText)
		if conv.Mentions > 0 {
			ui.Badge(c, "@").Destructive()
		} else if conv.Unread > 0 {
			ui.Badge(c, unreadLabel(conv.Unread)).Destructive()
		}
		ui.Icon(c, kit.IconChevronRight).Size(16, 16).Color(c.Theme().MutedForeground)
	})
}

func (f *Feature) groupCreateForm(c ui.C) {
	i18n := f.deps.I18n
	if f.groupPicks == nil {
		f.groupPicks = map[string]bool{}
	}
	contactPanel(c).Pad(14).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
			ui.Text(c, i18n.T("lanchat.group.name")).FontSize(12).Bold()
			ui.TextField(c, &f.groupName, i18n.T("lanchat.group.name"), i18n.T("lanchat.group.namePlaceholder")).Grow(1).AutoFocus()
			ui.Text(c, i18n.T("lanchat.group.visibility")).FontSize(12).Bold().PadLeft(6)
			ui.Choice(c, &f.groupHidden, []bool{false, true}, func(hidden bool) string {
				if hidden {
					return i18n.T("lanchat.group.visibilityHidden")
				}
				return i18n.T("lanchat.group.visibilityPublic")
			}).Width(180)
		})
		ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("lanchat.group.pickMembers")).FontSize(12).Bold()
			ui.Text(c, i18n.Tf("lanchat.group.inviteCount", "n", strconv.Itoa(len(f.groupPicks)))).FontSize(12).Muted()
		})
		peers := f.snapshot().Peers
		available := peers[:0]
		for _, peer := range peers {
			if !peer.Invisible && peer.NodeID != f.ident.NodeID {
				available = append(available, peer)
			}
		}
		if len(available) == 0 {
			ui.Text(c, i18n.T("lanchat.group.noContacts")).FontSize(12).Muted()
		} else {
			ui.Scroll(c).FillWidth().MaxHeight(142).Scrollbars().PadRight(8).Children(func() {
				ui.Grid(c, 180).FillWidth().Gap(8).Children(func() {
					for _, peer := range available {
						f.groupMemberPick(c.Key("lanchat.group.pick."+peer.NodeID), peer)
					}
				})
			})
		}
		ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.groupCreating = false
				f.groupName = ""
				f.groupPicks = nil
				f.invalidate()
			}
			if ui.Button(c, i18n.T("lanchat.group.create")).Icon(kit.IconActionCheck).
				Disabled(strings.TrimSpace(f.groupName) == "").Clicked() {
				f.createGroup()
			}
		})
	})
}

func (f *Feature) groupMemberPick(c ui.C, peer PeerView) {
	theme := c.Theme()
	name := f.peerLabel(peer)
	picked := f.groupPicks[peer.NodeID]
	row := ui.Row(c).FillWidth().Height(42).PadX(8).Gap(8).Items(ui.Center).Radius(7).
		HitWith(ui.ID(c), name, gfx.HitOptions{Role: gfx.RoleCheckbox, Checked: picked, Cursor: gfx.PointerCursorHand}).
		Focus(ui.Look{}.Ring(1, theme.Ring))
	if picked {
		row = row.Background(theme.Secondary)
	} else {
		row = row.Background(theme.Muted).Hover(ui.Look{}.Background(theme.Hover))
	}
	if row.Clicked() {
		// createGroup 遍历键收集成员，取消时必须将节点移出集合。
		if picked {
			delete(f.groupPicks, peer.NodeID)
		} else {
			f.groupPicks[peer.NodeID] = true
		}
	}
	row.Children(func() {
		f.avatarBadge(c, peer.NodeID, name, 26)
		ui.Text(c, name).Grow(1).FontSize(13).Ellipsis()
		if picked {
			ui.Icon(c, kit.IconActionCheck).Size(16, 16).Color(kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary))
		}
	})
}

func (f *Feature) assistantRow(c ui.C) {
	i18n := f.deps.I18n
	name := i18n.T("lanchat.h5.assistant")
	subtitle, state := i18n.T("lanchat.h5.assistantHint"), i18n.T("lanchat.h5.enabled")
	if !f.cfg.H5.Enabled {
		subtitle, state = i18n.T("lanchat.h5.needEnable"), i18n.T("lanchat.h5.disabled")
	}
	row := contactLine(c.Key("lanchat.contact.assistant"), name)
	if row.Clicked() {
		f.openAssistant()
	}
	row.Children(func() {
		f.assistantBadge(c, contactAvatarSize)
		ui.Column(c).Grow(1).Gap(3).Children(func() {
			ui.Text(c, name).FontSize(14).Bold()
			ui.Text(c, subtitle).FontSize(12).Muted().Ellipsis()
		})
		if unread := f.assistantUnread(); unread > 0 {
			ui.Badge(c, unreadLabel(unread)).Destructive()
		}
		ui.Text(c, state).FontSize(12).Muted()
		ui.Icon(c, kit.IconChevronRight).Size(16, 16).Color(c.Theme().MutedForeground)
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
		f.toastError(f.deps.I18n.T("lanchat.h5.needEnable"))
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
	i18n, theme := f.deps.I18n, c.Theme()
	name := f.peerLabel(peer)
	alias := f.aliasFor(peer.NodeID)
	subtitle := peer.IP + ":" + strconv.Itoa(peer.TCPPort)
	if peer.Anonymous && alias == "" {
		subtitle = i18n.T("lanchat.network.anonymous")
	} else if alias != "" && strings.TrimSpace(peer.Nick) != "" {
		subtitle += " · " + peer.Nick
	}
	subtitle = f.roleLabel(peer.Role) + " · " + subtitle

	row := contactLine(c.Key("lanchat.contact."+peer.NodeID), name)
	open := row.Clicked()
	row.Children(func() {
		f.avatarBadge(c, peer.NodeID, name, contactAvatarSize)
		ui.Column(c).Grow(1).Gap(3).Children(func() {
			ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
				title := ui.Text(c, name).FontSize(14).Bold().Ellipsis()
				if signature := strings.TrimSpace(peer.Signature); signature != "" {
					title.MaxWidthPercent(55)
					ui.Text(c, signature).FontSize(12).Grow(1).Muted().Ellipsis()
				}
			})
			ui.Text(c, subtitle).FontSize(12).Muted().Ellipsis()
		})

		ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
			state, dot := i18n.T("lanchat.network.offline"), theme.MutedForeground
			if peer.Online {
				state, dot = i18n.T("lanchat.network.online"), theme.Success
			}
			ui.Slot(c).Size(7, 7).Radius(3.5).Background(dot)
			ui.Text(c, state).FontSize(12).Muted()
		})
		// 对齐延迟列，离线节点不显示无意义的占位符。
		ui.Row(c).Width(62).Justify(ui.End).Children(func() {
			if text, color, show := f.pingBadge(peer.NodeID, *theme); show && peer.Online {
				ui.Text(c, text).FontSize(12).Color(kit.EnsureContrast(color, 4.5, theme.Card, theme.Hover))
			}
		})
		if ui.Button(c.Key("lanchat.alias."+peer.NodeID), i18n.T("lanchat.alias.button")).
			Icon(kit.IconActionPencil).Ghost().Small().Clicked() {
			f.openAliasDialog(peer)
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
			f.muteSection(c)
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
		// 顺序也要「先写盘、后启停」：先保存配置，再按保存后的开关状态启停引擎。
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
		if ui.Choice(c, &f.cfg.SoundName, []string{AlertSoundDidi, AlertSoundKeke}, func(v string) string {
			return i18n.T("lanchat.soundAlert." + v)
		}).Changed() {
			f.applyAndSave(false)
		}
		notifyBefore := f.cfg.SystemNotify
		if ui.Checkbox(c, &f.cfg.SystemNotify, i18n.T("lanchat.systemNotify")).Clicked() && f.cfg.SystemNotify != notifyBefore {
			f.applyAndSave(false)
		}
	})
	ui.Text(c, i18n.T("lanchat.soundAlertHint")).FontSize(10).Muted()
	ui.Text(c, i18n.T("lanchat.systemNotifyHint")).FontSize(10).Muted()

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
			f.openAvatarPresetPicker("", kit.IsDark(*c.Theme()))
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
		f.toastError(f.deps.I18n.T("lanchat.manualInvalid"))
		f.invalidate()
		return
	}
	for _, existing := range f.cfg.ManualPeers {
		if existing == addr {
			f.toastError(f.deps.I18n.T("lanchat.manualDuplicate"))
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
		f.toastError(f.deps.I18n.T("lanchat.h5.portInvalid"))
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

// ddzNick 返回座位昵称，空则退回短节点 ID。
func ddzNick(view ddzStateView, seat int) string {
	if seat >= 0 && seat < len(view.Nicks) {
		if n := strings.TrimSpace(view.Nicks[seat]); n != "" {
			return n
		}
	}
	if seat >= 0 && seat < len(view.Players) {
		return shortNode(view.Players[seat])
	}
	return ""
}

func ddzPlayerID(view ddzStateView, seat int) string {
	if seat >= 0 && seat < len(view.Players) {
		return view.Players[seat]
	}
	return ""
}

func ddzCount(view ddzStateView, seat int) int {
	if seat >= 0 && seat < len(view.Counts) {
		return view.Counts[seat]
	}
	return 0
}

// ddzSeatPlays 返回座位最近出的牌：优先 Plays，旧版主节点缺字段时用 LastActor 兜底。
func ddzSeatPlays(view ddzStateView, seat int) []int {
	if view.Plays != nil && seat >= 0 && seat < len(view.Plays) && len(view.Plays[seat]) > 0 {
		return view.Plays[seat]
	}
	if view.LastActor == seat && len(view.LastPlay) > 0 {
		return view.LastPlay
	}
	return nil
}

// ddzSelectedCards 按手牌顺序取出当前选中的牌，顺手过滤掉已经不在手里的旧选择。
func ddzSelectedCards(hand []int, selected map[int]bool) []int {
	if len(selected) == 0 {
		return nil
	}
	picked := make([]int, 0, len(selected))
	for _, card := range hand {
		if selected[card] {
			picked = append(picked, card)
		}
	}
	return picked
}

// ddzTable 画斗地主牌桌：底牌居中在上，上家在左、下家在右，我的座位与手牌在底部。
// 手牌任何时候都展示，只在轮到自己且处于出牌阶段时可点选。
func (f *Feature) ddzTable(c ui.C, view ddzStateView, isHost bool, selected map[int]bool) {
	i18n := f.deps.I18n
	theme := c.Theme()
	pal := kit.GamePalette(*theme)

	myIndex := -1
	for i, player := range view.Players {
		if player == f.ident.NodeID {
			myIndex = i
			break
		}
	}

	surface := c.Key("lanchat.ddz.surface")
	ui.Column(surface).FillWidth().Pad(14).Gap(8).Radius(16).
		Gradient(ui.ToBottomRight, pal.TableFrom, pal.TableTo).
		Border(1, pal.TableBorder).Children(func() {
		if view.Landlord >= 0 && len(view.Bottom) > 0 {
			row := surface.Key("bottom")
			ui.Row(row).FillWidth().Justify(ui.Center).Items(ui.Center).Gap(8).Children(func() {
				gameChip(row.Key("label"), pal, i18n.T("lanchat.game.bottom"), false)
				f.gameCardsStrip(row, "lanchat.ddz.bottom.cards", view.Bottom, cardMini)
			})
		}

		if myIndex >= 0 {
			left, right := (myIndex+2)%3, (myIndex+1)%3
			row := surface.Key("mid")
			ui.Row(row).FillWidth().Items(ui.Start).Justify(ui.Between).Gap(10).Children(func() {
				f.ddzSeatPanel(row.Key("lanchat.ddz.left"), view, left, false)
				f.ddzCenter(row.Key("lanchat.ddz.center"), view, myIndex)
				f.ddzSeatPanel(row.Key("lanchat.ddz.right"), view, right, true)
			})
			f.ddzMyBar(surface.Key("lanchat.ddz.mybar"), view, myIndex, isHost, selected)
			f.ddzHand(surface.Key("lanchat.ddz.hand"), view, myIndex, selected)
		} else {
			// 观战兜底：不认座位就逐行列出。
			for i := range view.Nicks {
				f.ddzSeatPanel(surface.Key("lanchat.ddz.seat."+strconv.Itoa(i)), view, i, i%2 == 1)
			}
		}
	})

	if isHost {
		if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
			f.closeRoom()
		}
	}
}

// ddzSeatPanel 画一位对手的座位：头像 + 昵称 + 身份徽标 + 张数，下方常驻最近动作。
// alignEnd 为 true 时内容右对齐（下家）。
func (f *Feature) ddzSeatPanel(c ui.C, view ddzStateView, seat int, alignEnd bool) {
	i18n := f.deps.I18n
	theme := c.Theme()
	pal := kit.GamePalette(*theme)
	seatW := clampF32(f.gameContentWidth(c)*0.24, 116, 190)

	col := ui.Column(c).Width(seatW).Shrink(0).Pad(9).Radius(12).
		Background(pal.SeatSurface).Border(1, pal.SeatBorder).Gap(7)
	if alignEnd {
		col = col.Items(ui.End)
	}
	col.Children(func() {
		headKey := c.Key("head")
		head := ui.Row(headKey).Items(ui.Center).Gap(7)
		if alignEnd {
			head = head.Justify(ui.End)
		}
		head.Children(func() {
			avatarSize := float32(34)
			nameMax := max(float32(40), seatW-92)
			if seatW < 140 {
				avatarSize = 26
				nameMax = max(float32(26), seatW-86)
			}
			f.avatarBadge(headKey.Key("avatar"), ddzPlayerID(view, seat), ddzNick(view, seat), avatarSize)
			meta := headKey.Key("meta")
			ui.Column(meta).Gap(1).Children(func() {
				nameRow := meta.Key("name")
				ui.Row(nameRow).Items(ui.Center).Gap(4).Children(func() {
					ui.Text(nameRow, ddzNick(view, seat)).FontSize(12).Bold().
						MaxWidth(nameMax).Ellipsis()
					if view.Landlord == seat {
						gameChip(nameRow.Key("role"), pal, i18n.T("lanchat.game.landlord"), true)
					} else if view.Landlord >= 0 {
						gameChip(nameRow.Key("role"), pal, i18n.T("lanchat.game.farmer"), false)
					}
				})
				countRow := meta.Key("count")
				ui.Row(countRow).Items(ui.Center).Gap(4).Children(func() {
					cardBack(countRow, 10, 14)
					ui.Text(countRow, i18n.Tf("lanchat.game.cardsLeft", "n", strconv.Itoa(ddzCount(view, seat)))).
						FontSize(10).Muted()
				})
			})
		})
		playKey := c.Key("play")
		play := ui.Row(playKey).Items(ui.Center).Gap(3).MinHeight(40)
		if alignEnd {
			play = play.Justify(ui.End)
		}
		play.Children(func() {
			if view.Passed != nil && seat < len(view.Passed) && view.Passed[seat] {
				pass := playKey.Key("pass")
				ui.Row(pass).Items(ui.Center).PadX(10).PadY(4).Radius(12).
					Background(theme.Muted).Border(1, theme.Border).Children(func() {
					ui.Text(pass, i18n.T("lanchat.game.pass")).FontSize(11).Bold().Muted()
				})
				return
			}
			if cards := ddzSeatPlays(view, seat); len(cards) > 0 {
				f.gameCardsStrip(playKey, "lanchat.ddz.seat.cards", cards, cardTiny)
			}
		})
	})
}

// ddzCenter 画中央区域：回合提示胶囊 + 出牌区（最近一手牌与牌型）或结算结果卡。
func (f *Feature) ddzCenter(c ui.C, view ddzStateView, myIndex int) {
	i18n := f.deps.I18n
	theme := c.Theme()
	pal := kit.GamePalette(*theme)
	myTurn := view.Turn == myIndex && view.Phase != ddzPhaseFinished

	ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
		if view.Phase == ddzPhaseFinished {
			result := c.Key("result")
			ui.Column(result).Items(ui.Center).Gap(4).PadX(16).PadY(10).Radius(14).
				Background(pal.GoldSoft).Border(1, pal.Gold).Children(func() {
				ui.Text(result, view.Message).FontSize(13).Bold()
			})
			return
		}

		bannerText := ""
		bannerMine := myTurn
		if view.Phase == ddzPhaseBidding {
			if myTurn {
				bannerText = i18n.T("lanchat.game.yourBid")
			} else if view.Turn >= 0 && view.Turn < len(view.Nicks) {
				bannerText = i18n.Tf("lanchat.game.turn", "name", ddzNick(view, view.Turn))
			}
		} else if myTurn {
			bannerText = i18n.T("lanchat.game.yourTurn")
		} else if view.Turn >= 0 && view.Turn < len(view.Nicks) {
			bannerText = i18n.Tf("lanchat.game.turn", "name", ddzNick(view, view.Turn))
		}
		if bannerText != "" {
			banner := c.Key("banner")
			bg, fg, border := pal.SeatSurface, theme.MutedForeground, pal.SeatBorder
			if bannerMine {
				bg, fg, border = kit.BubbleSurface(*theme, true), theme.Primary, theme.Primary.WithAlpha(0.45)
			}
			ui.Row(banner).Items(ui.Center).Gap(7).PadX(12).PadY(5).Radius(14).
				Background(bg).Border(1, border).Children(func() {
				ui.Column(banner.Key("dot")).Size(6, 6).Radius(3).Background(fg)
				ui.Text(banner, bannerText).FontSize(11.5).Bold().Color(fg)
			})
		}

		zone := c.Key("zone")
		if len(view.LastPlay) > 0 && view.LastActor >= 0 && view.LastActor < len(view.Nicks) {
			ui.Column(zone).Items(ui.Center).Gap(6).PadX(16).PadY(10).Radius(14).
				Background(pal.SeatSurface).Border(1, pal.SeatBorder).Children(func() {
				ui.Text(zone, i18n.Tf("lanchat.game.playerPlayed", "name", ddzNick(view, view.LastActor))).
					FontSize(10.5).Bold().Muted()
				f.gameCardsStrip(zone, "lanchat.ddz.zone.cards", view.LastPlay, cardMid)
				if summary := gameComboSummary(i18n, view.LastPlay); summary != "" {
					gameChip(zone.Key("combo"), pal, summary, false)
				}
			})
		} else if view.Message != "" {
			ui.Text(zone, view.Message).FontSize(11).Muted()
		}
	})
}

// ddzMyBar 画自己的座位行与动作条：身份 / 张数在左，已选摘要与操作按钮在右。
func (f *Feature) ddzMyBar(c ui.C, view ddzStateView, seat int, isHost bool, selected map[int]bool) {
	i18n := f.deps.I18n
	theme := c.Theme()
	pal := kit.GamePalette(*theme)
	myTurn := view.Turn == seat && view.Phase != ddzPhaseFinished

	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadX(4).Children(func() {
		f.avatarBadge(c.Key("avatar"), ddzPlayerID(view, seat), ddzNick(view, seat), 26)
		ui.Text(c, ddzNick(view, seat)).FontSize(12.5).Bold()
		if view.Landlord == seat {
			gameChip(c.Key("role"), pal, i18n.T("lanchat.game.landlord"), true)
		} else if view.Landlord >= 0 {
			gameChip(c.Key("role"), pal, i18n.T("lanchat.game.farmer"), false)
		}
		ui.Text(c, i18n.Tf("lanchat.game.cardsLeft", "n", strconv.Itoa(ddzCount(view, seat)))).FontSize(10.5).Muted()
		if myTurn && view.Phase == ddzPhasePlaying {
			ui.Column(c.Key("dot")).Size(6, 6).Radius(3).Background(theme.Primary)
		}
		ui.Spacer(c)

		if view.Phase == ddzPhaseFinished {
			if isHost {
				if ui.Button(c.Key("again"), i18n.T("lanchat.game.again")).Outline().Clicked() {
					f.resetHostRoom()
				}
			} else {
				ui.Text(c, i18n.T("lanchat.game.waitHostAgain")).FontSize(10.5).Muted()
			}
			return
		}
		if !myTurn {
			return
		}
		actions := c.Key("actions")
		if view.Phase == ddzPhaseBidding {
			ui.Row(actions).Items(ui.Center).Gap(8).Children(func() {
				if ui.Button(actions.Key("no"), i18n.T("lanchat.game.bidNo")).Ghost().Clicked() {
					f.gameAct("bid", false, nil)
				}
				if ui.Button(actions.Key("yes"), i18n.T("lanchat.game.bidYes")).Clicked() {
					f.gameAct("bid", true, nil)
				}
			})
			return
		}

		selCards := ddzSelectedCards(view.Hand, selected)
		ui.Row(actions).Items(ui.Center).Gap(8).Children(func() {
			hint := i18n.T("lanchat.game.selNone")
			if n := len(selCards); n > 0 {
				if summary := gameComboSummary(i18n, selCards); summary != "" {
					hint = i18n.Tf("lanchat.game.selSummary", "n", strconv.Itoa(n), "combo", summary)
				} else {
					hint = i18n.Tf("lanchat.game.selCount", "n", strconv.Itoa(n))
				}
			}
			boxBg, boxBorder, ink := pal.SeatSurface, pal.SeatBorder, theme.MutedForeground
			if len(selCards) > 0 {
				boxBg, boxBorder, ink = pal.SeatSurface, theme.Primary.WithAlpha(0.5), theme.Foreground
			}
			hintRow := actions.Key("hint")
			ui.Row(hintRow).Items(ui.Center).PadX(10).PadY(5).Radius(9).
				Background(boxBg).Border(1, boxBorder).Children(func() {
				ui.Text(hintRow, hint).FontSize(11).Bold().Color(ink)
			})
			if ui.Button(actions.Key("pass"), i18n.T("lanchat.game.pass")).Ghost().
				Disabled(len(view.LastPlay) == 0).Clicked() {
				f.gameAct("pass", false, nil)
			}
			if ui.Button(actions.Key("play"), i18n.T("lanchat.game.play")).
				Disabled(len(selCards) == 0).Clicked() {
				cards := append([]int(nil), selCards...)
				sortCards(cards)
				f.gameAct("play", false, cards)
			}
		})
	})
}

// ddzHand 画重叠扇形手牌：未选中的先声明保持扇面顺序，选中的后声明并抬高，
// 浮在最上层。步进按可用宽度压缩，20 张也能落在牌桌内。
func (f *Feature) ddzHand(c ui.C, view ddzStateView, myIndex int, selected map[int]bool) {
	if len(view.Hand) == 0 {
		return
	}
	clickable := view.Turn == myIndex && view.Phase == ddzPhasePlaying
	m := gameCardMetricsFor(cardHand)
	const lift = 18
	n := len(view.Hand)
	maxW := min(f.gameContentWidth(c)-20, 560)
	step := m.w - 18
	if n > 1 {
		if s := (maxW - m.w) / float32(n-1); s < step {
			step = s
		}
	}
	step = clampF32(step, 14, m.w-16)
	total := m.w
	if n > 1 {
		total = m.w + float32(n-1)*step
	}

	order := make([]int, 0, n)
	for i, card := range view.Hand {
		if !selected[card] {
			order = append(order, i)
		}
	}
	for i, card := range view.Hand {
		if selected[card] {
			order = append(order, i)
		}
	}

	row := c.Key("row")
	ui.Row(row).FillWidth().Justify(ui.Center).Children(func() {
		stack := row.Key("stack")
		ui.Stack(stack).Size(total, m.h+lift+4).Children(func() {
			for _, i := range order {
				card := view.Hand[i]
				sel := selected[card]
				bottom := float32(0)
				hitW := step
				if sel {
					bottom = lift
					hitW = m.w
				}
				cc := stack.KeyInt(i)
				box := gameCardNode(cc, card, cardHand, sel, clickable, hitW, func() {
					f.toggleGameCard(card)
				})
				box.Absolute().Left(float32(i) * step).Bottom(bottom)
			}
		})
	})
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

// toastMessage 用自动消失的 toast 提示操作结果或错误（替代原顶部常驻 errorBar）。
// 需在窗口线程调用（事件回调 / f.post / View 声明期间）；空文案直接忽略。
func (f *Feature) toastMessage(text string, kind ui.ToastKind) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	f.toaster.Show(text, "", kind)
	f.invalidate()
}

// toastError 是操作失败/校验错误的默认提示（红色 Error toast）。
func (f *Feature) toastError(text string) {
	f.toastMessage(text, ui.ToastError)
}

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}
