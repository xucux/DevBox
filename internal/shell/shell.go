// Package shell 是主界面骨架：左侧导航 + 内容区 + 状态栏。
//
// 它不知道任何 feature 的内部，只按导航表把当前选中项交给占位内容；
// 每个 feature 接入时，在这里把占位替换成 feature.View，别在 shell 里写业务。
package shell

import (
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/core"
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/caps"
)

// projectRepoURL 是本项目的开源地址，展示在设置的「关于」里。
const projectRepoURL = "https://github.com/xucux/DevBox"

// Deps 是外壳的依赖，全部由 app.Boot 注入，便于测试里替换。
type Deps struct {
	I18n    *kit.I18n
	ThemeID kit.ThemeID
	// Mode 是明暗模式（浅色/深色/跟随系统）；SystemDark 是调用方读到的系统外观。
	Mode       kit.Mode
	SystemDark bool
	// Invalidate 用于系统外观变化后触发重绘；可为 nil（测试）。
	Invalidate func()
	Caps       caps.Caps
	Version    string
	OS         string
	// VersionHistory 是内嵌的版本迭代记录（新的在前），在「关于」里展示。
	VersionHistory []core.VersionEntry
	// OnPrefs 在用户切换主题/语言后回调，用于落盘。可为 nil（测试）。
	OnPrefs func(themeID kit.ThemeID, mode kit.Mode, lang kit.Lang)
	// Clipboard 是剪贴板偏好的当前值；OnClipboard 在用户改动后回调（落盘 + 热应用）。
	Clipboard   core.ClipboardConfig
	OnClipboard func(core.ClipboardConfig)
	// Shortcuts 是两条系统级全局快捷键的当前值；OnShortcuts 在用户保存后回调
	// （落盘 + 重新注册），返回非空字符串表示已保存但注册失败（如组合被占用）。
	Shortcuts   core.ShortcutSettings
	OnShortcuts func(core.ShortcutSettings) string
	// AutoStart 是系统里的开机自启状态；SetAutoStart 负责写系统并返回失败原因。
	AutoStart    bool
	AutoStartErr string
	SetAutoStart func(bool) error
	// BetaUpdates 是「接收测试版」开关的当前值；OnBetaUpdates 在改动后回调落盘。
	BetaUpdates   bool
	OnBetaUpdates func(bool)
	// UpdateProxy 是更新链路的代理设置（core.UpdateConfig.Proxy 的归一化值）；
	// OnUpdateProxy 在改动后回调落盘。
	UpdateProxy   string
	OnUpdateProxy func(string)
	// UpdateSource 是更新源（github / mirror）；UpdateMirror 是镜像前缀。
	UpdateSource   string
	OnUpdateSource func(string)
	UpdateMirror   string
	OnUpdateMirror func(string)
	// SkippedVersion 是用户跳过自动提示的版本；OnSkipVersion 负责落盘。
	SkippedVersion string
	OnSkipVersion  func(string)
	// UpdateDir 是更新包的下载缓存目录。
	UpdateDir string
	// UpdateShare 是局域网共享更新包的缓存索引；与 lanchat 共用同一份（可为 nil）。
	UpdateShare *updatecore.ShareStore
	// LanFetch 是局域网拉取实现（lanchat 注入）；为 nil 时跳过局域网步骤。
	LanFetch updatecore.PeerFetcher
	// LANShare 是「局域网共享更新包」开关的当前值；OnLANShare 在改动后回调落盘。
	LANShare   bool
	OnLANShare func(bool)
	// InstallUpdate 供测试注入安装动作；为 nil 时走 updatecore.Install。
	InstallUpdate func(*updatecore.Release, string, func()) error
	// AutoUpdateDelay / AutoUpdateInterval / AutoUpdateRetryDelay 是静默自动检查的
	// 首次延迟、轮询间隔与网络不通后的重试间隔；0 表示用默认值
	// （3 秒 / 3 小时 / 30 秒）。测试注入毫秒级的值就能跑真实定时循环。
	AutoUpdateDelay      time.Duration
	AutoUpdateInterval   time.Duration
	AutoUpdateRetryDelay time.Duration
	// Log 是日志（可为 nil，测试）；静默检查的失败只写这里，不进界面。
	Log *core.Logger
	// NewUpdateBackend 供测试注入；为 nil 时走 internal/core/update。
	NewUpdateBackend func(updatecore.Settings) (UpdateBackend, error)
	// Post 把回调投递到窗口线程（后台下载/检查用）；为 nil 时直接调用。
	Post func(func()) bool
	// Views 是按导航项 ID 注册的页面。没注册的显示「建设中」占位。
	// 外壳只负责分发，不认识任何 feature 的内部结构。
	Views map[string]View
	// Unread 返回某个导航项（目前只有 lanchat）的未读数；可为 nil。
	Unread func(id string) int
	// ToggleMiniPanel 显示/收起迷你便签面板；为 nil 时标题栏不画该按钮
	// （测试或平台建不出面板窗口时）。由 app.Boot 注入，外壳只管点击。
	ToggleMiniPanel func()
	// TitlebarTools 是固定到标题栏的工具 ID 初始值（来自配置，顺序即显示顺序）。
	TitlebarTools []string
	// OnTitlebarTools 在用户增删/重排固定工具后回调，用于落盘。可为 nil（测试）。
	OnTitlebarTools func([]string)
	// Elevated 表示当前进程已经是管理员；为真时不再显示「以管理员身份重启」。
	Elevated bool
	// RelaunchElevated 请求以管理员身份重启（内部弹系统确认框并异步拉起副本）；
	// 为 nil 时（测试）设置页不画该入口。
	RelaunchElevated func()
}

// View 是内容区页面。feature 实现它即可注册到外壳；用接口而不是裸函数，
// 是因为 viva vet 不允许把「每帧的 ui 值」做成的函数类型长期存起来。
type View interface {
	View(c ui.C)
}

// Lifetime 是可选的生命周期钩子：页面被切到时 OnShow、被切走时 OnHide。
//
// 后台轮询类功能（进程表、端口表）靠它做到「切走即停」，
// 不实现也不会报错——外壳用类型断言探测。
type Lifetime interface {
	OnShow()
	OnHide()
}

// TitlebarHeight 是自绘标题栏的逻辑高度。
//
// 主窗口必须用 WindowCustomTitlebar 并把这个高度传给 app.Config，
// 否则框架按钮与页面标题栏会错位。
const TitlebarHeight = 32

// ChatSettingsOpener 是局域网聊天页暴露给标题栏的「打开设置」入口。
type ChatSettingsOpener interface {
	OpenChatSettings()
}

// Shell 持有界面偏好状态。所有字段只在窗口线程写。
type Shell struct {
	deps         Deps
	theme        gfx.Theme
	themeID      kit.ThemeID
	mode         kit.Mode
	systemDark   bool
	active       string
	navCollapsed bool // 仅当前窗口，下次启动仍展示完整导航。

	// 设置弹窗：打开状态与左侧选中的分类。都是纯界面状态，不落盘。
	settingsOpen bool
	settingsTab  settingsTab

	// 剪贴板偏好的界面副本：改动即时回调落盘，不点「完成」也不丢。
	clip       core.ClipboardConfig
	ignoreText string

	// 全局快捷键：已保存的值、编辑草稿与最近一次保存结果。
	shortcuts     core.ShortcutSettings
	miniHotkey    string
	miniHotkeyOn  bool
	transHotkey   string
	transHotkeyOn bool
	shortcutErr   string
	shortcutNote  string

	// 开机自启：状态以系统为准，写入失败时回滚并保留原因。
	autoStart    bool
	autoStartErr string

	// 提权重启：等待系统确认框期间按钮置灰；失败原因留在设置页。
	elevatePending bool
	elevateErr     string

	// 版本历史：列表数据来自内嵌 JSON，弹窗开关与当前条目是纯界面状态。
	// historyAllOpen/historyPage 是「全部更新记录」分页弹窗的开关与页码。
	history        []core.VersionEntry
	historyOpen    bool
	historyIdx     int
	historyAllOpen bool
	historyPage    int
	repoErr        string
	// md 是版本详情弹窗的 Markdown 渲染状态（解析与排版缓存归它持有）。
	md mdview.State

	// 软件更新：beta 开关、检查/下载状态与发布说明。
	app            *vivaapp.Application
	betaUpdates    bool
	skippedVersion string
	// 更新代理：proxyMode 是界面上的三选（system/none/manual），
	// proxyURL 是自定义模式的输入框内容；proxyErr 是校验失败的原因。
	proxy     string
	proxyMode string
	proxyURL  string
	proxyErr  string
	// 更新源：github 直连 / mirror 走加速前缀；mirrorCustom 表示下拉选了「自定义」，
	// mirrorText 是自定义输入框里的地址。预设项直接写进 updateMirror。
	updateSource string
	updateMirror string
	mirrorCustom bool
	mirrorText   string
	mirrorErr    string
	updater      UpdateBackend
	updState     updateState
	updRelease   *updatecore.Release
	updErr       string
	updProgress  float32
	// updSource 是当前下载的局域网来源节点昵称（空 = 普通 HTTP 下载）。
	updSource string
	// lanShare 是「局域网共享更新包」开关的界面值。
	lanShare bool
	updMD    mdview.State
	// 静默自动检查：autoStop 停掉定时循环（测试与退出时用）；updAutoPending 是
	// 「后台静默检查在途」——它不占 updState，免得每 3 小时把界面翻成「检查中」；
	// toastedVersion 记住已经弹过通知的版本，同一个版本不再重复打扰。
	// autoGen 是投递代次：定时器只投递，Stop 把代次 +1 让「已排队未执行」的那一轮作废。
	autoStop       func()
	autoGen        int
	updAutoPending bool
	toastedVersion string
	// 更新弹窗与通知：自动检查命中后弹 Toast，顶栏图标同步出现。
	updateOpen    bool
	updateToastID ui.ToastID
	toaster       ui.Toaster
	updModalMD    mdview.State

	// shown 是上一次声明内容区时激活的页面 ID，用于触发 OnShow/OnHide。
	shown string

	// 标题栏工具快捷入口：固定清单、工具目录缓存、下拉菜单开关与命令面板。
	titlebarTools []string
	toolEntries   []kit.ToolEntry
	toolsMenuOpen bool
	palette       toolPalette
}

// New 构建外壳，默认选中第一个导航项。
func New(d Deps) *Shell {
	s := &Shell{
		deps:           d,
		history:        d.VersionHistory,
		betaUpdates:    d.BetaUpdates,
		skippedVersion: d.SkippedVersion,
		lanShare:       d.LANShare,
		clip:           d.Clipboard.WithDefaults(),
		autoStart:      d.AutoStart,
		autoStartErr:   d.AutoStartErr,
		themeID:        kit.NormalizeThemeID(string(d.ThemeID)),
		mode:           kit.NormalizeMode(string(d.Mode)),
		systemDark:     d.SystemDark,
		active:         items()[0].ID,
	}
	s.ignoreText = strings.Join(s.clip.IgnoreApps, ", ")
	s.shortcuts = normalizeShortcutSettings(d.Shortcuts)
	s.applyShortcutDrafts()
	s.toolEntries = s.loadToolEntries()
	s.titlebarTools = s.normalizePinned(d.TitlebarTools)
	s.initUpdateProxy(d.UpdateProxy)
	s.updateSource = core.NormalizeUpdateSource(d.UpdateSource)
	if mirror, err := core.NormalizeUpdateMirror(d.UpdateMirror); err == nil {
		s.updateMirror = mirror
	} else {
		s.updateMirror = core.DefaultUpdateMirror
	}
	s.mirrorText = s.updateMirror
	s.mirrorCustom = !isMirrorPreset(s.updateMirror)
	s.theme = kit.Build(s.themeID, s.Dark())
	s.toaster.Position = ui.ToastTopCenter
	s.toaster.Timeout = 12 * time.Second
	return s
}

// Theme 返回当前主题的稳定指针，交给 ui.PageConfig.Theme；
// 切换主题时原地替换结构体内容，指针本身不变。
func (s *Shell) Theme() *gfx.Theme { return &s.theme }

// Active 返回当前选中的导航项 ID。
func (s *Shell) Active() string { return s.active }

// Dark 返回当前实际是否深色（跟随系统时取系统外观）。
func (s *Shell) Dark() bool { return s.mode.ResolveDark(s.systemDark) }

// Activate 切到指定功能页（供 handoff 或托盘菜单调用）。ID 不存在时忽略。
func (s *Shell) Activate(featureID string) {
	for _, it := range items() {
		if it.ID == featureID {
			s.active = featureID
			if s.deps.Invalidate != nil {
				s.deps.Invalidate()
			}
			return
		}
	}
}

// Mode 返回当前明暗模式。
func (s *Shell) Mode() kit.Mode { return s.mode }

// SetSystemDark 由系统外观监听调用：只有「跟随系统」时才真的切换。
func (s *Shell) SetSystemDark(dark bool) {
	if s.mode != kit.ModeSystem || s.systemDark == dark {
		return
	}
	s.systemDark = dark
	s.theme = kit.Build(s.themeID, s.Dark())
	if s.deps.Invalidate != nil {
		s.deps.Invalidate()
	}
}

// View 声明整页：左侧导航 + 内容区，最后叠一层设置弹窗。
//
// 原本底部还有一条状态栏（版本/平台/能力），信息重复且常年没人看：
// 版本、平台、能力探测都搬进了设置弹窗的「关于」，这里不再画。
func (s *Shell) View(c ui.C) {
	// 更新安装完成后要退出事件循环，先留住应用句柄（后台 goroutine 用）。
	if s.app == nil {
		s.app = ui.Application(c)
	}
	ui.Column(c).Fill().Children(func() {
		s.paletteShortcut(c)
		s.titlebar(c)
		ui.Divider(c)
		ui.Row(c).Grow(1).FillWidth().FillHeight().Children(func() {
			s.sidebar(c)
			ui.Divider(c)
			ui.Column(c).Grow(1).Basis(0).FillHeight().Background(kit.PageSurface(s.themeID, s.Dark())).Children(func() {
				if s.header(c) {
					ui.Divider(c)
				}
				s.content(c)
			})
		})
	})

	// 弹窗声明在页面最后：它自带遮罩与键盘作用域，压在整页之上。
	s.settings(c)
	// 全部更新记录分页弹窗叠在设置弹窗之上；详情弹窗再叠在它之上。
	s.historyList(c)
	s.versionDetail(c)
	// 更新弹窗：顶栏更新图标或通知 Toast 的「查看」打开。
	s.updateDialog(c)
	// 命令面板压在设置与更新弹窗之上：快捷键随时唤起，选择后直达功能页/工具/操作。
	s.paletteModal(c)
	// 自绘文件选择器再叠一层，任何功能都能调用 kit.OpenFilePicker。
	kit.FilePickerModal(c)
	// 图片选择器是独立组件，只列图片；两弹窗各自维护开关，同一时刻只会开一个。
	kit.ImagePickerModal(c)
	// 内置保存选择器：选目录 + 文件名，替代系统原生保存对话框。
	kit.SaveFilePickerModal(c)
	// 通知层最后声明：它画在页面与弹窗之上，由框架维护进出与超时。
	ui.Toasts(c, &s.toaster)
	if id, ok := s.toaster.Acted(); ok && id == s.updateToastID {
		s.openUpdateDialog()
	}
}

// current 返回当前选中的导航项；ID 失效时回落到第一项。
// Navigate 切换到指定导航项；托盘等窗口线程回调也走这里。
func (s *Shell) Navigate(id string) {
	for _, it := range items() {
		if it.ID != id {
			continue
		}
		s.active = id
		if s.deps.Invalidate != nil {
			s.deps.Invalidate()
		}
		return
	}
}

func (s *Shell) current() Item {
	all := items()
	for _, it := range all {
		if it.ID == s.active {
			return it
		}
	}
	return all[0]
}

// onOff 把布尔能力翻成「可用/不可用」。
func (s *Shell) onOff(v bool) string {
	if v {
		return s.deps.I18n.T("common.on")
	}
	return s.deps.I18n.T("common.off")
}

// setMode 直接设定明暗模式：设置弹窗里是单选，不是循环切换。
func (s *Shell) setMode(m kit.Mode) {
	m = kit.NormalizeMode(string(m))
	if m == s.mode {
		return
	}
	s.mode = m
	s.theme = kit.Build(s.themeID, s.Dark())
	s.notify()
}

// setTheme 换整套配色。配色与明暗是两个维度，互不重置。
func (s *Shell) setTheme(id kit.ThemeID) {
	id = kit.NormalizeThemeID(string(id))
	if id == s.themeID {
		return
	}
	s.themeID = id
	s.theme = kit.Build(s.themeID, s.Dark())
	s.notify()
}

// ThemeID 返回当前配色，供测试断言。
func (s *Shell) ThemeID() kit.ThemeID { return s.themeID }

// setLang 直接切换界面语言；已经是该语言时什么也不做。
func (s *Shell) setLang(lang kit.Lang) {
	if kit.NormalizeLang(string(lang)) == s.deps.I18n.Lang() {
		return
	}
	s.deps.I18n.SetLang(lang)
	s.refreshToolCatalog()
	s.notify()
}

// notify 落盘并安排下一帧：改语言/配色后当前这一帧的文案还是旧的，
// 不主动申请重绘就可能停在旧文案上（视觉上像点了没反应）。
func (s *Shell) notify() {
	if s.deps.OnPrefs != nil {
		s.deps.OnPrefs(s.themeID, s.mode, s.deps.I18n.Lang())
	}
	s.invalidate()
}

// invalidate 请求重绘；测试里 Deps.Invalidate 为 nil。
func (s *Shell) invalidate() {
	if s.deps.Invalidate != nil {
		s.deps.Invalidate()
	}
}

// OpenSettings 打开设置弹窗（供侧栏入口与将来的托盘菜单调用）。
func (s *Shell) OpenSettings() {
	if s.settingsOpen {
		return
	}
	// 快捷键草稿不跨次保留：上次没点「应用」就关掉，重新打开应回到已保存值。
	s.applyShortcutDrafts()
	s.shortcutErr, s.shortcutNote = "", ""
	s.settingsOpen = true
	s.invalidate()
}

// CloseSettings 关闭设置弹窗。
func (s *Shell) CloseSettings() {
	if !s.settingsOpen {
		return
	}
	s.settingsOpen = false
	s.invalidate()
}

// SettingsOpen 报告设置弹窗是否打开，供测试断言。
func (s *Shell) SettingsOpen() bool { return s.settingsOpen }
