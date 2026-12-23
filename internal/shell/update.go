package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/core"
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/kit"
)

// updateState 是「更新」分类的界面状态。只在一个窗口线程写。
type updateState int

const (
	updateIdle        updateState = iota // 还没检查
	updateChecking                       // 正在拉 latest.json
	updateLatest                         // 已是最新
	updateAvailable                      // 发现新版本
	updateDownloading                    // 正在下载安装包
	updateInstalling                     // 已交给安装程序，等待退出
)

// 静默自动检查的节奏：启动后 3 秒先查一次，之后每 3 小时一轮；
// 网络不通（超时/断网/DNS 失败等传输错误）隔 30 秒重试，每轮最多尝试 3 次（含首次）。
// 首次延迟、间隔与重试延迟都可以由 shell.Deps 注入（测试用毫秒级值）。
const (
	autoUpdateCheckDelay  = 3 * time.Second
	autoUpdateRetryDelay  = 30 * time.Second
	autoUpdateMaxAttempts = 3
	autoUpdateEvery       = 3 * time.Hour
)

// UpdateBackend 是更新检查与下载的最小接口；internal/core/update.Manager 实现它，
// 测试可以注入假实现。
type UpdateBackend interface {
	Check(ctx context.Context) (*updatecore.Release, error)
	Download(ctx context.Context, release *updatecore.Release, dir string, progress func(float32)) (string, error)
}

// updatePane 是「更新」分类：手动检查、beta 通道开关、下载并安装。
func (s *Shell) updatePane(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()

	ui.Text(c, i18n.T("settings.update.title")).FontSize(13).Bold()
	channel := i18n.T("settings.update.channelStable")
	if s.betaUpdates {
		channel = i18n.T("settings.update.channelBeta")
	}
	sourceLabel := i18n.T("settings.update.sourceGitHub")
	if s.updateSource == core.UpdateSourceMirror {
		sourceLabel = i18n.T("settings.update.sourceMirror")
	}
	ui.Text(c, i18n.Tf("settings.update.current", "version", s.deps.Version)+" · "+channel+" · "+sourceLabel).
		FontSize(12).Muted()

	// 更新源：GitHub 直连或镜像加速；镜像地址在下面单独配置。
	ui.Row(c).FillWidth().Items(ui.Center).Gap(12).PadTop(10).Children(func() {
		ui.Text(c, i18n.T("settings.update.source")).FontSize(13).Grow(1)
		source := s.updateSource
		choice := ui.Choice(c, &source, []string{core.UpdateSourceGitHub, core.UpdateSourceMirror},
			func(value string) string {
				if value == core.UpdateSourceMirror {
					return i18n.T("settings.update.sourceMirror")
				}
				return i18n.T("settings.update.sourceGitHub")
			}).Width(280)
		if choice.Changed() && source != s.updateSource {
			if s.updateBusy() {
				s.invalidate()
			} else {
				s.setUpdateSource(source)
			}
		}
	})
	ui.Text(c, i18n.T("settings.update.sourceHint")).FontSize(11).Muted()

	if s.updateSource == core.UpdateSourceMirror {
		ui.Text(c, i18n.T("settings.update.mirror")).FontSize(13).PadTop(8)
		customLabel := i18n.T("settings.update.mirrorCustom")
		presets := make([]string, 0, len(core.UpdateMirrorPresets)+1)
		for _, preset := range core.UpdateMirrorPresets {
			presets = append(presets, preset.Label)
		}
		presets = append(presets, customLabel)
		mirrorChoice := s.mirrorChoiceLabel(customLabel)
		presetSelect := ui.Select(c.KeyInt(keyUpdateMirrorPreset), &mirrorChoice, presets, nil).FillWidth().PadTop(4)
		if presetSelect.Changed() && mirrorChoice != s.mirrorChoiceLabel(customLabel) {
			s.setMirrorChoice(mirrorChoice, customLabel)
		}
		if s.mirrorCustom {
			beforeMirror := s.mirrorText
			ui.TextField(c.KeyInt(keyUpdateMirror), &s.mirrorText, "",
				i18n.T("settings.update.mirrorPlaceholder")).FillWidth().PadTop(6)
			if s.mirrorText != beforeMirror {
				s.applyMirrorText()
			}
			if s.mirrorErr != "" {
				ui.Text(c, s.mirrorErr).FontSize(11).Color(theme.Danger).PadTop(4)
			}
		}
		ui.Text(c, i18n.T("settings.update.mirrorProxyHint")).FontSize(11).Muted().PadTop(6)
	}

	// beta 开关：值同样在 Clicked 第一次读取时才写回，先读 Clicked 再比较。
	before := s.betaUpdates
	cc := c.KeyInt(keyUpdateBeta)
	var betaSwitch ui.Box
	ui.Row(cc).FillWidth().Items(ui.Center).Gap(12).PadTop(10).Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, i18n.T("settings.update.beta")).FontSize(13)
			ui.Text(cc, i18n.T("settings.update.betaHint")).FontSize(11).Muted()
		})
		betaSwitch = ui.Switch(cc, &s.betaUpdates, "").Hit(ui.ID(cc), i18n.T("settings.update.beta"))
	})
	if betaSwitch.Clicked() && s.betaUpdates != before {
		if s.updateBusy() {
			// 检查/下载/安装过程中不切通道，否则结果与开关状态会对不上。
			s.betaUpdates = before
			s.invalidate()
		} else {
			s.setBetaUpdates()
		}
	}

	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadTop(10).Children(func() {
		check := ui.Button(c.KeyInt(keyUpdateCheck), i18n.T("settings.update.check")).Outline().
			Disabled(s.updateBusy())
		if check.Clicked() {
			s.checkUpdate(false, nil)
		}
		if s.updState == updateChecking || s.updState == updateDownloading {
			ui.Spinner(c)
		}
	})
	// 静默检查固定走镜像（不看上面的「更新源」），这里讲清楚，免得用户以为它也在走 GitHub。
	ui.Text(c, i18n.T("settings.update.autoHint")).FontSize(11).Muted()

	// 镜像通道直连，网络代理不再生效；隐藏代理控件，避免用户以为还在用。
	if s.updateSource != core.UpdateSourceMirror {
		s.updateProxyView(c)
	}

	// 局域网共享更新包：开关同时控制「从邻居拉取」和「向邻居提供」。
	{
		shareBefore := s.lanShare
		shareKey := c.KeyInt(keyUpdateLANShare)
		var shareSwitch ui.Box
		ui.Row(shareKey).FillWidth().Items(ui.Center).Gap(12).PadTop(10).Children(func() {
			ui.Column(shareKey).Grow(1).Gap(2).Children(func() {
				ui.Text(shareKey, i18n.T("settings.update.lanShare")).FontSize(13)
				ui.Text(shareKey, i18n.T("settings.update.lanShareHint")).FontSize(11).Muted()
				if s.deps.UpdateShare != nil {
					ui.Text(shareKey, i18n.Tf("settings.update.lanShareCount", "n", strconv.Itoa(s.deps.UpdateShare.Count()))).
						FontSize(11).Muted()
				}
			})
			shareSwitch = ui.Switch(shareKey, &s.lanShare, "").Hit(ui.ID(shareKey), i18n.T("settings.update.lanShare"))
		})
		if shareSwitch.Clicked() && s.lanShare != shareBefore {
			if s.updateBusy() {
				s.lanShare = shareBefore
				s.invalidate()
			} else {
				s.setLANShare()
			}
		}
	}

	switch s.updState {
	case updateChecking:
		ui.Text(c, i18n.T("settings.update.checking")).FontSize(11).Muted()
	case updateLatest:
		ui.Text(c, i18n.T("settings.update.upToDate")).FontSize(12)
	case updateAvailable:
		s.updateReleaseView(c)
	case updateDownloading:
		ui.Text(c, s.updateProgressText(i18n)).FontSize(12)
		ui.Progress(c, s.updProgress).FillWidth()
	case updateInstalling:
		ui.Text(c, i18n.T("settings.update.installing")).FontSize(12)
	}

	if s.updErr != "" {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadTop(6).Children(func() {
			ui.Text(c, i18n.Tf("settings.update.failed", "err", s.updErr)).
				FontSize(11).Color(theme.Danger).Ellipsis().Grow(1)
			if ui.Button(c.KeyInt(keyUpdateCopyErr), i18n.T("common.copyDetails")).Ghost().Small().Clicked() {
				_ = vivaapp.SetClipboardText(s.updErr)
			}
		})
	}
}

// updateProxyView 是「网络代理」一行：三选模式 + 自定义地址。
//
// 只作用于更新链路（检查 feed 与下载安装包）；改完即生效，不要求点「检查更新」。
// 地址非法时保留错误提示、不写配置——静默回落会让用户以为代理已生效。
func (s *Shell) updateProxyView(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()

	// 一行放标签 + 三选，说明折到下一行：弹窗固定高度，纵向每省 20px 都值钱。
	choices := []string{core.UpdateProxySystem, core.UpdateProxyNone, "manual"}
	mode := s.proxyMode
	ui.Row(c).FillWidth().Items(ui.Center).Gap(12).PadTop(10).Children(func() {
		ui.Text(c, i18n.T("settings.update.proxy")).FontSize(13).Grow(1)
		choice := ui.Choice(c, &mode, choices, func(value string) string {
			switch value {
			case core.UpdateProxyNone:
				return i18n.T("settings.update.proxyNone")
			case "manual":
				return i18n.T("settings.update.proxyManual")
			default:
				return i18n.T("settings.update.proxySystem")
			}
		}).Width(280)
		if choice.Changed() && mode != s.proxyMode {
			s.setProxyMode(mode)
		}
	})
	ui.Text(c, i18n.T("settings.update.proxyHint")).FontSize(11).Muted()

	if s.proxyMode != "manual" {
		return
	}

	before := s.proxyURL
	ui.TextField(c.KeyInt(keyUpdateProxy), &s.proxyURL, "",
		i18n.T("settings.update.proxyPlaceholder")).FillWidth().PadTop(6)
	if s.proxyURL != before {
		s.applyProxyText()
	}
	if s.proxyErr != "" {
		ui.Text(c, s.proxyErr).FontSize(11).Color(theme.Danger).PadTop(4)
	}

	// 常见本机代理客户端（Clash 系 7897/7890、SOCKS5 7897）一键填入：
	// 让用户手打地址与端口是这几行代码唯一要解决的事。
	// 只用短标签 + Tooltip 放完整地址——设置内容区约 570px，三条完整 URL 会挤成两行。
	ui.Row(c).FillWidth().Items(ui.Center).Gap(6).PadTop(6).Children(func() {
		ui.Text(c, i18n.T("settings.update.proxyPresets")).FontSize(11).Muted()
		for idx, preset := range updateProxyPresets {
			if ui.Button(c.KeyInt(keyUpdateProxyPreset+idx), preset.Label).Outline().Small().
				Tooltip(preset.URL).Clicked() {
				s.applyProxyPreset(preset.URL)
			}
		}
	})
}

// updateProxyPreset 是一个「快捷填入」项：短标签给按钮，完整地址进输入框与 Tooltip。
type updateProxyPreset struct {
	Label string
	URL   string
}

// updateProxyPresets 是本机代理客户端最常见的监听地址，顺序按国内使用频率。
var updateProxyPresets = []updateProxyPreset{
	{Label: "HTTP :7897", URL: "http://127.0.0.1:7897"},
	{Label: "HTTP :7890", URL: "http://127.0.0.1:7890"},
	{Label: "SOCKS5 :7897", URL: "socks5://127.0.0.1:7897"},
}

// applyProxyPreset 填入一个预设地址并立即生效。
//
// 复用 applyProxyText：校验、落盘、清掉旧代理下的检查结果都走同一条链路，
// 预设值也要过一遍归一化（万一以后有人手改成非法地址）。
func (s *Shell) applyProxyPreset(url string) {
	s.proxyMode = "manual"
	s.proxyURL = url
	s.applyProxyText()
}

// initUpdateProxy 把配置里的归一化值还原成界面状态。
func (s *Shell) initUpdateProxy(raw string) {
	value, err := core.NormalizeUpdateProxy(raw)
	if err != nil {
		// 配置里存了非法值（手改 config.json）：当作跟随系统，避免更新彻底不可用。
		value = core.UpdateProxySystem
	}
	s.proxy = value
	switch value {
	case core.UpdateProxySystem:
		s.proxyMode = core.UpdateProxySystem
		s.proxyURL = ""
	case core.UpdateProxyNone:
		s.proxyMode = core.UpdateProxyNone
		s.proxyURL = ""
	default:
		s.proxyMode = "manual"
		s.proxyURL = value
	}
}

// setProxyMode 切换代理模式：跟随系统/不使用立即生效，自定义等地址合法再落盘。
func (s *Shell) setProxyMode(mode string) {
	switch mode {
	case core.UpdateProxyNone:
		s.proxyMode = core.UpdateProxyNone
		s.proxyErr = ""
		s.applyUpdateProxy(core.UpdateProxyNone)
	case "manual":
		s.proxyMode = "manual"
		s.proxyErr = ""
		// 从 system/none 切到自定义时输入框还是空的：先不写配置，等用户填地址。
		if s.proxyURL == "" {
			s.invalidate()
			return
		}
		s.applyProxyText()
	default:
		s.proxyMode = core.UpdateProxySystem
		s.proxyErr = ""
		s.applyUpdateProxy(core.UpdateProxySystem)
	}
}

// applyProxyText 校验输入框里的地址，合法才写配置。
func (s *Shell) applyProxyText() {
	value, err := core.NormalizeUpdateProxy(s.proxyURL)
	if err != nil {
		s.proxyErr = err.Error()
		s.invalidate()
		return
	}
	if value == core.UpdateProxySystem || value == core.UpdateProxyNone {
		// 输入框里填了 "system"/"none" 这类关键字：按语义处理，不当地址。
		s.proxyErr = ""
		s.applyUpdateProxy(value)
		return
	}
	s.proxyErr = ""
	s.applyUpdateProxy(value)
}

// applyUpdateProxy 落盘代理设置并清掉旧设置下的检查结果。
func (s *Shell) applyUpdateProxy(value string) {
	if value == s.proxy {
		s.invalidate()
		return
	}
	s.proxy = value
	if s.deps.OnUpdateProxy != nil {
		s.deps.OnUpdateProxy(value)
	}
	s.resetUpdateCheck()
	s.invalidate()
}

// updateReleaseView 展示新版本信息、更新说明与操作按钮。
func (s *Shell) updateReleaseView(c ui.C) {
	i18n := s.deps.I18n
	rel := s.updRelease
	if rel == nil {
		return
	}

	ui.Text(c, i18n.Tf("settings.update.available", "version", rel.Version)).FontSize(13).Bold().PadTop(12)
	if !rel.Date.IsZero() {
		ui.Text(c, i18n.Tf("settings.update.releasedAt", "date", rel.Date.Local().Format("2006-01-02"))).
			FontSize(11).Muted()
	}

	ui.Text(c, i18n.T("settings.update.notes")).FontSize(12).PadTop(8)
	notes := s.updateNotes(rel)
	if strings.TrimSpace(notes) == "" {
		ui.Text(c, i18n.T("settings.update.noNotes")).FontSize(11).Muted()
	} else {
		s.updateNotesView(c, notes)
	}

	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadTop(8).Children(func() {
		if ui.Button(c.KeyInt(keyUpdateInstall), i18n.T("settings.update.download")).Clicked() {
			s.startUpdate()
		}
		if rel.NotesURL != "" {
			if ui.Button(c.KeyInt(keyUpdateNotes), i18n.T("settings.update.notesPage")).Outline().Clicked() {
				s.openURL(rel.NotesURL)
			}
		}
	})
}

// updateNotesView 在固定高度的滚动区里渲染发布说明（Markdown）。
func (s *Shell) updateNotesView(c ui.C, source string) {
	theme := c.Theme()
	s.updMD.Source = source
	s.updMD.Style = mdview.Style{
		Size:       theme.Metrics.FontSizeM,
		LineHeight: 20,
		Highlight:  kit.HighlightCode,
	}
	s.updMD.Look = kit.MarkdownLook(*theme)

	area := ui.Scroll(c).FillWidth().Height(180).Pad(10).Scrollbars()
	state := area.ScrollState()
	laidOut := s.updMD.Height()
	state.Content = max(state.Content, laidOut)
	height := max(laidOut, state.Viewport)
	area.Children(func() {
		mdview.View(c, s.deps.I18n.T("settings.update.notes"), &s.updMD).FillWidth().Height(height)
	})
	c.After(func() {
		if s.updMD.Height() != laidOut {
			s.invalidate()
		}
	})
}

// AutoCheckUpdate 启动静默检查的定时循环：启动后 3 秒先查一次，之后每 3 小时一次，
// 直到进程退出或 StopAutoCheckUpdate。网络不通时隔 30 秒重试，每轮最多尝试 3 次
// （含首次）。命中新版本时弹 Toast 并点亮顶栏图标。
func (s *Shell) AutoCheckUpdate() {
	s.StopAutoCheckUpdate()
	delay := s.deps.AutoUpdateDelay
	if delay <= 0 {
		delay = autoUpdateCheckDelay
	}
	every := s.deps.AutoUpdateInterval
	if every <= 0 {
		every = autoUpdateEvery
	}
	retry := s.deps.AutoUpdateRetryDelay
	if retry <= 0 {
		retry = autoUpdateRetryDelay
	}
	gen := s.autoGen
	retries := &autoRetryTimer{}
	onCrash := func(crashed any) {
		s.logUpdate("静默检查更新崩溃", "panic", crashed)
	}

	var run func(attempt int)
	var scheduleRetry func(attempt int)
	// scheduleRetry 在 retry 后把 attempt 那一轮投递到窗口线程；队列满时再等一轮，
	// 不让重试链因为一次投递失败断掉。
	scheduleRetry = func(attempt int) {
		retries.after(retry, func() {
			guardTick(func() {
				if !s.postOk(func() { run(attempt) }) {
					scheduleRetry(attempt)
				}
			}, onCrash)
		})
	}
	// run 只在窗口线程执行：代次对不上说明循环已被 Stop/重开，作废这一轮。
	// attempt 从 1 起，网络不通时由 scheduleRetry 递增，直到 autoUpdateMaxAttempts。
	run = func(attempt int) {
		if gen != s.autoGen {
			return
		}
		s.checkUpdate(true, func() {
			if gen != s.autoGen || attempt >= autoUpdateMaxAttempts {
				return
			}
			scheduleRetry(attempt + 1)
		})
	}

	loopStop := autoCheckLoop(delay, every, func() {
		// 定时器跑在它自己的 goroutine 上：这里只投递，界面状态一律回窗口线程改。
		// 投递时带上代次，Stop 之后排队的那一轮就不会再开新检查（见 run）。
		s.post(func() { run(1) })
	}, onCrash)
	s.autoStop = func() {
		loopStop()
		retries.stop()
	}
}

// StopAutoCheckUpdate 停掉静默检查的定时循环与在途的重试定时器；没启动过时是空操作。
func (s *Shell) StopAutoCheckUpdate() {
	// 先让代次前进：已投递但还没执行的那一轮会在 run 里作废。
	// 注意不能把它放进 autoStop 的 if 里——没启动过也要让在途的那轮失效。
	s.autoGen++
	if s.autoStop == nil {
		return
	}
	s.autoStop()
	s.autoStop = nil
}

// autoRetryTimer 是静默检查网络失败后的重试定时器：同一时刻只留一个待触发的 timer，
// 重复排期替换旧的；stop 可在任意线程调用（退出/测试收尾时取消尚未触发的重试）。
type autoRetryTimer struct {
	mu      sync.Mutex
	timer   *time.Timer
	stopped bool
}

// after 在 d 之后触发 fn；已经 stop 过则忽略。
func (t *autoRetryTimer) after(d time.Duration, fn func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(d, fn)
}

func (t *autoRetryTimer) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

// autoCheckLoop 首次延迟 first、之后每 every 调一次 tick，返回停止函数。
//
// tick 跑在 timer 自己的 goroutine 上：那里的一次 panic 会掀掉整个进程，
// 所以不管 tick 干什么，这里都兜住——记日志（onPanic）后照常排下一次，
// 「自动检查失败不影响主进程」就落在这一层。
// 停止函数可以在任意线程调用：它既停掉在途的 timer，也拦住已经跑完的那一轮再续期。
func autoCheckLoop(first, every time.Duration, tick func(), onPanic func(any)) (stop func()) {
	var mu sync.Mutex
	var timer *time.Timer
	stopped := false

	var run func()
	run = func() {
		mu.Lock()
		halted := stopped
		mu.Unlock()
		if halted {
			return
		}
		guardTick(tick, onPanic)
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		timer = time.AfterFunc(every, run)
	}

	mu.Lock()
	timer = time.AfterFunc(first, run)
	mu.Unlock()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		if timer != nil {
			timer.Stop()
		}
	}
}

// guardTick 跑一次定时任务；panic 交给 onPanic，绝不上抛。
func guardTick(tick func(), onPanic func(any)) {
	defer func() {
		if crashed := recover(); crashed != nil && onPanic != nil {
			onPanic(crashed)
		}
	}()
	tick()
}

// logUpdate 写一条更新相关的日志；没有日志设施（测试）时忽略。
//
// 静默检查的失败只落在这里：用户没主动问，就不该在界面上留红字。
func (s *Shell) logUpdate(msg string, keyvals ...any) {
	if s.deps.Log == nil {
		return
	}
	s.deps.Log.Warn(msg, keyvals...)
}

// CheckUpdate 立即检查一次更新；auto 为真表示来自静默检查（启动后 3 秒与每 3 小时那一轮，
// 走镜像通道、命中后弹 Toast）；设置页与托盘的手动检查用 auto=false。
func (s *Shell) CheckUpdate(auto bool) { s.checkUpdate(auto, nil) }

// checkUpdate 在后台拉取 latest.json；结果回窗口线程。
//
// auto 为真时是静默检查（启动后 3 秒与每 3 小时那一轮）：固定走镜像通道，
// 失败只记日志——不动界面、也不抹掉已经发现的版本。
// onNetworkFailure 只给静默检查的调度用：检查因网络不通失败时在窗口线程回调一次，
// 用来排 30 秒后的重试（其余失败重试无益，不回调）。
//
// 静默检查不占 updState（只在途标记 updAutoPending）：否则每 3 小时就会把设置页/弹窗
// 翻成「正在检查」，顶栏图标也跟着闪一下，而用户根本没要求这次检查。
func (s *Shell) checkUpdate(auto bool, onNetworkFailure func()) {
	if s.updateBusy() {
		return
	}
	// 设置页的手动检查直接打开更新弹窗，用户不用再去点右上角图标。
	if !auto {
		s.updateOpen = true
	}
	prevState, prevRelease := s.updState, s.updRelease
	updater, err := s.newUpdater(auto)
	if err != nil {
		// 连客户端都建不起来（公钥/镜像地址异常）：静默检查当作没发生。
		if auto {
			s.logUpdate("静默检查更新无法启动", "err", err)
			return
		}
		s.updState = updateIdle
		s.updErr = kit.Humanize(err)
		s.invalidate()
		return
	}
	s.updater = updater
	if auto {
		s.updAutoPending = true
	} else {
		s.updState = updateChecking
		s.updRelease = nil
		s.updErr = ""
		s.updProgress = 0
		s.invalidate()
	}

	go func() {
		// 后台 goroutine 里的 panic 会掀掉整个进程：兜住，并把在途标记/状态收回来
		// （否则会卡在「检查中」，之后所有检查都被 updateBusy 挡住）。
		defer func() {
			if crashed := recover(); crashed != nil {
				s.logUpdate("检查更新崩溃", "auto", auto, "panic", crashed)
				s.post(func() {
					if auto {
						s.updAutoPending = false
					}
					if s.updater != updater {
						return
					}
					s.settleCheckFailed(auto, prevState, prevRelease, fmt.Errorf("检查更新异常：%v", crashed))
					s.invalidate()
				})
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		release, err := updater.Check(ctx)
		s.post(func() {
			if auto {
				s.updAutoPending = false
			}
			// 检查期间用户切了通道/源：旧通道的结果直接丢弃。
			if s.updater != updater {
				return
			}
			if err != nil {
				s.settleCheckFailed(auto, prevState, prevRelease, err)
				s.invalidate()
				if auto && onNetworkFailure != nil && isNetworkError(err) {
					onNetworkFailure()
				}
				return
			}
			if release == nil {
				// 静默检查发现「已是最新」时，不要把已经亮起来的更新入口灭掉。
				if auto && prevState == updateAvailable && prevRelease != nil {
					s.updRelease = prevRelease
					s.updState = prevState
					s.invalidate()
					return
				}
				s.updRelease = nil
				s.updState = updateLatest
				s.invalidate()
				return
			}
			if auto && release.Version == s.skippedVersion {
				// 用户明确跳过这个版本：不再弹通知、不点亮顶栏图标。
				s.updState = updateIdle
				s.updRelease = nil
				s.invalidate()
				return
			}
			s.updRelease = release
			s.updState = updateAvailable
			s.updMD.Selection = mdview.Selection{}
			s.updMD.Offset = 0
			s.updModalMD.Selection = mdview.Selection{}
			s.updModalMD.Offset = 0
			if auto {
				s.showUpdateToast(release)
			}
			s.invalidate()
		})
	}()
}

// settleCheckFailed 收拾一次失败的检查：手动检查留红字，静默检查只在日志里留痕。
//
// 只在窗口线程调用（由 post 投递进来）。
func (s *Shell) settleCheckFailed(auto bool, prevState updateState, prevRelease *updatecore.Release, err error) {
	if auto {
		// 用户没主动问，就不在设置页留红字；已有的「可更新」结果也不能被一场网络抖动抹掉。
		s.logUpdate("静默检查更新失败", "err", err)
		s.updState = prevState
		s.updRelease = prevRelease
		return
	}
	s.updState = updateIdle
	s.updErr = kit.Humanize(err)
}

// isNetworkError 判断一次检查失败是不是「网络不通」：超时、DNS 失败、断网、
// 连接被拒/重置、读到一半断开等传输层错误。这类失败隔一会儿重试有可能恢复；
// 验签失败、feed 契约不符、配置错误（重定向到非 HTTPS 等）重试无益，不算。
func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	// url.Error 本身实现了 net.Error，但它也包着「重定向到非 HTTPS」这类配置错误，
	// 必须先拆出底层错误再判断，不能直接当传输错误。
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return isNetworkError(urlErr.Err)
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// updateSettings 组装一次检查/下载的配置。
//
// 静默检查（auto）强制走镜像通道：它在后台跑，GitHub 直连在国内经常超时，
// 静默失败等于永远发现不了新版；用户选的「更新源」只作用于手动检查。
// 镜像通道本身直连（core/update 会忽略代理），也不改信任链——签名仍用内置公钥校验。
func (s *Shell) updateSettings(auto bool) updatecore.Settings {
	settings := updatecore.Settings{
		Current: s.deps.Version,
		Beta:    s.betaUpdates,
		Proxy:   s.proxy,
		Source:  s.updateSource,
		Mirror:  s.updateMirror,
	}
	if auto {
		settings.Source = core.UpdateSourceMirror
		if settings.Mirror == "" {
			settings.Mirror = core.DefaultUpdateMirror
		}
	}
	return settings
}

// newUpdater 走真实实现或测试注入的后端。
func (s *Shell) newUpdater(auto bool) (UpdateBackend, error) {
	settings := s.updateSettings(auto)
	if s.deps.NewUpdateBackend != nil {
		return s.deps.NewUpdateBackend(settings)
	}
	return updatecore.New(settings)
}

// showUpdateToast 弹出「可更新」通知；点「查看」会打开更新弹窗。
//
// 同一个版本只弹一次：3 小时一轮的静默检查会反复发现同一个版本，
// 每次都弹就成了骚扰（用户没点「跳过此版本」，不代表想每小时被打断一次）。
func (s *Shell) showUpdateToast(release *updatecore.Release) {
	if release == nil {
		return
	}
	if s.toastedVersion == release.Version {
		return
	}
	i18n := s.deps.I18n
	title := i18n.Tf("update.toast.title", "app", i18n.T("app.name"), "version", release.Version)
	s.updateToastID = s.toaster.ShowConfig(title, i18n.T("update.toast.desc"), ui.ToastInfo,
		ui.ToastConfig{Action: i18n.T("update.toast.action")})
	s.toastedVersion = release.Version
}

// openUpdateDialog 打开更新弹窗；已是最新或没有结果时也允许打开，用于查看状态。
func (s *Shell) openUpdateDialog() {
	if s.updateOpen {
		return
	}
	s.updateOpen = true
	s.invalidate()
}

// closeUpdateDialog 收起更新弹窗，保留已发现的新版本与顶栏图标。
func (s *Shell) closeUpdateDialog() {
	if !s.updateOpen {
		return
	}
	s.updateOpen = false
	s.invalidate()
}

// skipUpdate 记住用户跳过的版本：以后自动检查不再提示它。
func (s *Shell) skipUpdate() {
	release := s.updRelease
	if release == nil {
		return
	}
	s.skippedVersion = release.Version
	if s.deps.OnSkipVersion != nil {
		s.deps.OnSkipVersion(release.Version)
	}
	if s.updateToastID != 0 {
		s.toaster.Close(s.updateToastID)
		s.updateToastID = 0
	}
	s.updRelease = nil
	s.updState = updateIdle
	s.updErr = ""
	s.updateOpen = false
	s.invalidate()
}

// updateProgressText 返回下载进度文案；走局域网时带上来源节点昵称。
func (s *Shell) updateProgressText(i18n *kit.I18n) string {
	percent := fmt.Sprintf("%d", int(s.updProgress*100))
	if strings.TrimSpace(s.updSource) != "" {
		return i18n.Tf("settings.update.downloadingLan", "peer", s.updSource, "percent", percent)
	}
	return i18n.Tf("settings.update.downloading", "percent", percent)
}

// setLANShare 把开关值回传装配层落盘并重绘（同时通知 lanchat 更新运行期开关）。
func (s *Shell) setLANShare() {
	if s.deps.OnLANShare != nil {
		s.deps.OnLANShare(s.lanShare)
	}
	s.invalidate()
}

// startUpdate 下载安装包并交给平台安装逻辑；安装开始时应用会退出。
//
// 获取顺序：本地缓存命中 → 局域网邻居分块拉取（开关开启）→ 配置源 HTTP 下载。
// 前两步任何失败都静默回退下一步；成功后把安装包登记进共享索引。
func (s *Shell) startUpdate() {
	if s.updater == nil || s.updRelease == nil || s.updState != updateAvailable {
		return
	}
	release := *s.updRelease
	updater := s.updater
	app := s.app
	lanShare := s.lanShare
	betaUpdates := s.betaUpdates
	s.updState = updateDownloading
	s.updProgress = 0
	s.updSource = ""
	s.updErr = ""
	s.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		last := -1
		report := func(fraction float32) {
			step := int(fraction * 100)
			if step == last {
				return
			}
			last = step
			s.post(func() {
				if s.updater != updater {
					return
				}
				s.updProgress = fraction
				s.invalidate()
			})
		}
		artifact, err := s.obtainUpdateArtifact(ctx, &release, updater, lanShare, report)
		if err != nil {
			s.post(func() {
				if s.updater != updater {
					return
				}
				s.updState = updateAvailable
				s.updSource = ""
				s.updErr = kit.Humanize(err)
				s.invalidate()
			})
			return
		}
		s.registerSharedArtifact(&release, updater, betaUpdates)
		s.post(func() {
			if s.updater != updater {
				return
			}
			s.updState = updateInstalling
			s.updProgress = 1
			s.invalidate()
		})
		quit := func() {
			if app != nil {
				app.Quit()
			}
		}
		install := s.deps.InstallUpdate
		if install == nil {
			install = updatecore.Install
		}
		if err := install(&release, artifact, quit); err != nil {
			s.post(func() {
				if s.updater != updater {
					return
				}
				s.updState = updateAvailable
				s.updSource = ""
				s.updErr = kit.Humanize(err)
				s.invalidate()
			})
		}
	}()
}

// obtainUpdateArtifact 按「本地缓存 → 局域网邻居 → 配置源 HTTP」获取并校验安装包。
func (s *Shell) obtainUpdateArtifact(ctx context.Context, release *updatecore.Release, updater UpdateBackend, lanShare bool, progress func(float32)) (string, error) {
	dir := s.deps.UpdateDir
	// 1) 本地已校验缓存：命中直接复用，不碰网络。
	if dir != "" {
		if path, ok := updatecore.CachedArtifact(dir, release.Asset); ok {
			return path, nil
		}
	}
	// 2) 局域网邻居共享（开关打开、已装配拉取器、资产摘要合法）。
	sha := updatecore.NormalizeSHA256(release.Asset.SHA256)
	fileName := updatecore.AssetFileName(release.Asset)
	if lanShare && s.deps.LanFetch != nil && dir != "" &&
		updatecore.ValidSHA256(sha) && release.Asset.Size > 0 {
		req := updatecore.PeerFetchRequest{
			SHA256: sha, FileName: fileName, Size: release.Asset.Size, Dir: dir,
		}
		result, err := s.deps.LanFetch.FetchUpdate(ctx, req, func(peer string) {
			s.post(func() {
				if s.updater != updater {
					return
				}
				s.updSource = peer
				s.invalidate()
			})
		}, func(done, total int64) {
			if total > 0 {
				progress(float32(done) / float32(total))
			}
		})
		if err == nil && result.Path != "" {
			return result.Path, nil
		}
		if err != nil {
			s.logUpdate("局域网更新包拉取失败，回退配置源", "err", err)
		}
		s.post(func() {
			if s.updater != updater {
				return
			}
			if s.updSource != "" {
				s.updSource = ""
				s.invalidate()
			}
		})
	}
	// 3) 现有 HTTP 下载（GitHub / 镜像 / 代理 / 续传都不变）。
	return updater.Download(ctx, release, dir, progress)
}

// registerSharedArtifact 把刚校验成功的安装包登记进共享索引；失败只记日志不影响安装。
func (s *Shell) registerSharedArtifact(release *updatecore.Release, updater UpdateBackend, betaUpdates bool) {
	if s.deps.UpdateShare == nil || release == nil {
		return
	}
	channel := ""
	if provider, ok := updater.(interface{ Channel() string }); ok {
		channel = provider.Channel()
	}
	if channel == "" {
		if betaUpdates {
			channel = "beta"
		} else {
			channel = "stable"
		}
	}
	asset := release.Asset
	err := s.deps.UpdateShare.Register(updatecore.Artifact{
		SHA256:   updatecore.NormalizeSHA256(asset.SHA256),
		FileName: updatecore.AssetFileName(asset),
		Size:     asset.Size,
		Version:  release.Version,
		Channel:  channel,
		OS:       asset.OS,
		Arch:     asset.Arch,
		Format:   asset.Format,
	})
	if err != nil {
		s.logUpdate("登记局域网共享更新包失败", "err", err)
	}
}

// updateDialog 声明更新弹窗：顶栏更新图标或通知 Toast 的「查看」都会打开它。
func (s *Shell) updateDialog(c ui.C) {
	if !s.updateOpen {
		return
	}
	i18n := s.deps.I18n
	title := i18n.T("update.dialog.upToDate")
	switch {
	case s.updState == updateChecking:
		title = i18n.T("update.dialog.checking")
	case s.updRelease != nil:
		title = i18n.Tf("update.dialog.title", "app", i18n.T("app.name"), "version", s.updRelease.Version)
	}
	ui.Modal(c, &s.updateOpen, title, ui.ModalSpec{Width: 680, Height: 520},
		func() { s.updateDialogBody(c) },
		func() { s.updateDialogFooter(c) },
	)
}

// updateDialogBody 是弹窗正文：检查中给加载态，有结果时给说明与更新日志。
func (s *Shell) updateDialogBody(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()

	if s.updState == updateChecking {
		ui.Column(c).Fill().Center().Gap(10).Children(func() {
			ui.Spinner(c).Size(22, 22).Shrink(0)
			ui.Text(c, i18n.T("settings.update.checking")).FontSize(12).Muted()
		})
		return
	}

	release := s.updRelease
	if release == nil {
		text := i18n.T("settings.update.upToDate")
		color := theme.Foreground
		if s.updErr != "" {
			text = i18n.Tf("settings.update.failed", "err", s.updErr)
			color = theme.Danger
		}
		ui.Text(c, text).FontSize(12).Color(color)
		s.updateDialogOptions(c)
		return
	}

	ui.Text(c, i18n.Tf("update.dialog.description",
		"app", i18n.T("app.name"), "version", s.deps.Version)).FontSize(12).Muted()
	s.updateDialogOptions(c)
	ui.Text(c, i18n.T("settings.update.notes")).FontSize(12).PadTop(10)
	ui.Column(c).FillWidth().Height(250).Radius(8).Border(1, theme.Border).Pad(12).Children(func() {
		s.updateDialogNotes(c, release)
	})

	if s.updState == updateDownloading {
		ui.Text(c, s.updateProgressText(i18n)).FontSize(11).PadTop(8)
		ui.Progress(c, s.updProgress).FillWidth()
	}
	if s.updState == updateInstalling {
		ui.Text(c, i18n.T("settings.update.installing")).FontSize(11).PadTop(8)
	}
	if s.updErr != "" {
		ui.Text(c, i18n.Tf("settings.update.failed", "err", s.updErr)).
			FontSize(11).Color(theme.Danger).PadTop(8).Ellipsis()
	}
}

// updateDialogNotes 在弹窗的边框盒子里渲染发布说明。
func (s *Shell) updateDialogNotes(c ui.C, release *updatecore.Release) {
	i18n := s.deps.I18n
	notes := s.updateNotes(release)
	if strings.TrimSpace(notes) == "" {
		ui.Text(c, i18n.T("settings.update.noNotes")).FontSize(11).Muted()
		return
	}
	theme := c.Theme()
	s.updModalMD.Source = notes
	s.updModalMD.Style = mdview.Style{
		Size:       theme.Metrics.FontSizeM,
		LineHeight: 20,
		Highlight:  kit.HighlightCode,
	}
	s.updModalMD.Look = kit.MarkdownLook(*theme)

	area := ui.Scroll(c).Grow(1).FillWidth().Scrollbars()
	state := area.ScrollState()
	laidOut := s.updModalMD.Height()
	state.Content = max(state.Content, laidOut)
	height := max(laidOut, state.Viewport)
	area.Children(func() {
		mdview.View(c, i18n.T("settings.update.notes"), &s.updModalMD).FillWidth().Height(height)
	})
	c.After(func() {
		if s.updModalMD.Height() != laidOut {
			s.invalidate()
		}
	})
}

// updateDialogOptions 是弹窗正文里的「更新源 / 通道」两行选择。
//
// 放在正文而不是底部：底部留给动作按钮，两个选择器在窄弹窗里也不会和按钮挤在一起。
func (s *Shell) updateDialogOptions(c ui.C) {
	i18n := s.deps.I18n

	ui.Row(c).FillWidth().Items(ui.Center).Gap(20).PadTop(12).Children(func() {
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("update.dialog.source")).FontSize(11).Muted()
			source := s.updateSource
			sourceChoice := ui.Choice(c.KeyInt(keyUpdDlgSource), &source,
				[]string{core.UpdateSourceGitHub, core.UpdateSourceMirror}, func(value string) string {
					if value == core.UpdateSourceMirror {
						return i18n.T("settings.update.sourceMirror")
					}
					return i18n.T("settings.update.sourceGitHub")
				}).Width(150)
			// 检查/下载中不切通道：Choice 的链式 Disabled 不生效（AGENTS 铁律 6）。
			if sourceChoice.Changed() && source != s.updateSource && !s.updateBusy() {
				s.setUpdateSource(source)
				s.checkUpdate(false, nil)
			}
		})
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("update.dialog.channel")).FontSize(11).Muted()
			channelValue := "stable"
			if s.betaUpdates {
				channelValue = "beta"
			}
			channelChoice := ui.Choice(c.KeyInt(keyUpdDlgChannel), &channelValue,
				[]string{"stable", "beta"}, func(value string) string {
					if value == "beta" {
						return i18n.T("update.dialog.source.beta")
					}
					return i18n.T("update.dialog.source.stable")
				}).Width(150)
			if channelChoice.Changed() && !s.updateBusy() {
				beta := channelValue == "beta"
				if beta != s.betaUpdates {
					s.betaUpdates = beta
					s.setBetaUpdates()
					s.checkUpdate(false, nil)
				}
			}
		})
		if s.updateBusy() {
			ui.Spinner(c)
		}
	})
}

// updateDialogFooter 是弹窗底部的动作按钮。
func (s *Shell) updateDialogFooter(c ui.C) {
	i18n := s.deps.I18n

	switch s.updState {
	case updateAvailable:
		if ui.Button(c, i18n.T("update.dialog.skip")).Outline().Clicked() {
			s.skipUpdate()
		}
		if ui.Button(c, i18n.T("update.dialog.later")).Secondary().Clicked() {
			s.closeUpdateDialog()
		}
		if ui.Button(c, i18n.T("update.dialog.install")).Clicked() {
			s.startUpdate()
		}
	case updateChecking, updateDownloading, updateInstalling:
		if ui.Button(c, i18n.T("update.dialog.later")).Secondary().Clicked() {
			s.closeUpdateDialog()
		}
	default:
		if ui.Button(c, i18n.T("update.dialog.close")).Clicked() {
			s.closeUpdateDialog()
		}
	}
}

// updateTitlebarButton 在顶栏画更新入口：只有发现新版本时出现，并带一个绿点。
//
// 静默检查不占 updState（见 checkUpdate），所以这里不会每 3 小时闪一下。
func (s *Shell) updateTitlebarButton(c ui.C) {
	if s.updState != updateAvailable || s.updRelease == nil {
		return
	}
	theme := c.Theme()
	label := s.deps.I18n.T("titlebar.updateAvailable")
	// 容器取控件高度（与相邻图标按钮同为 32×32），不跟标题栏高度绑定：
	// Stack 的子元素按起始边摆放，容器一旦比按钮高，按钮就会贴在顶部、与右侧居中
	// 的几个图标错位。与按钮同尺寸后由外层 Row 的 Items(Center) 一起居中。
	side := theme.Metrics.ControlHeight
	ui.Stack(c).Size(side, side).Children(func() {
		if ui.Button(c, label).Icon(kit.IconActionUpdate).Color(theme.Success).
			Ghost().IconOnly().Tooltip(label).Clicked() {
			s.openUpdateDialog()
		}
		ui.Row(c).Size(7, 7).Radius(3.5).Background(theme.Success).Absolute().Top(3).Right(4)
	})
}

// setBetaUpdates 落盘开关并清掉旧通道的检查结果。
func (s *Shell) setBetaUpdates() {
	if s.deps.OnBetaUpdates != nil {
		s.deps.OnBetaUpdates(s.betaUpdates)
	}
	s.resetUpdateCheck()
	s.invalidate()
}

// setUpdateSource 切换 GitHub / 镜像源并落盘；旧源下的检查结果作废。
func (s *Shell) setUpdateSource(source string) {
	source = core.NormalizeUpdateSource(source)
	if source == s.updateSource {
		return
	}
	s.updateSource = source
	if s.deps.OnUpdateSource != nil {
		s.deps.OnUpdateSource(source)
	}
	s.resetUpdateCheck()
	s.invalidate()
}

// isMirrorPreset 判断镜像前缀是否等于某个预设项。
func isMirrorPreset(mirror string) bool {
	for _, preset := range core.UpdateMirrorPresets {
		if preset.URL == mirror {
			return true
		}
	}
	return false
}

// mirrorPresetLabel 返回镜像前缀对应的预设短名；不是预设时返回空串。
func mirrorPresetLabel(mirror string) string {
	for _, preset := range core.UpdateMirrorPresets {
		if preset.URL == mirror {
			return preset.Label
		}
	}
	return ""
}

// mirrorChoiceLabel 是镜像地址下拉当前应显示的文案：自定义模式显示「自定义」，
// 否则显示当前预设的主机名。
func (s *Shell) mirrorChoiceLabel(customLabel string) string {
	if s.mirrorCustom {
		return customLabel
	}
	if label := mirrorPresetLabel(s.updateMirror); label != "" {
		return label
	}
	return customLabel
}

// setMirrorChoice 处理镜像地址下拉的选择：选预设直接切换并落盘；
// 选「自定义」只切换界面模式（保留当前地址供编辑），等用户改输入框再落盘。
func (s *Shell) setMirrorChoice(choice, customLabel string) {
	if choice == customLabel {
		s.mirrorCustom = true
		s.mirrorErr = ""
		s.mirrorText = s.updateMirror
		s.invalidate()
		return
	}
	for _, preset := range core.UpdateMirrorPresets {
		if preset.Label != choice {
			continue
		}
		s.mirrorCustom = false
		s.mirrorErr = ""
		s.mirrorText = preset.URL
		s.applyMirrorURL(preset.URL)
		return
	}
}

// applyMirrorText 校验自定义输入框里的镜像地址，合法才落盘；非法时保留错误提示。
func (s *Shell) applyMirrorText() {
	mirror, err := core.NormalizeUpdateMirror(s.mirrorText)
	if err != nil {
		s.mirrorErr = err.Error()
		s.invalidate()
		return
	}
	s.mirrorErr = ""
	s.mirrorText = mirror
	s.applyMirrorURL(mirror)
}

// applyMirrorURL 把已归一化的镜像前缀落盘并清掉旧镜像下的检查结果。
func (s *Shell) applyMirrorURL(mirror string) {
	if mirror == s.updateMirror {
		s.invalidate()
		return
	}
	s.updateMirror = mirror
	if s.deps.OnUpdateMirror != nil {
		s.deps.OnUpdateMirror(mirror)
	}
	s.resetUpdateCheck()
	s.invalidate()
}

// resetUpdateCheck 清掉当前更新结果与说明缓存（切换通道/源/代理后用）。
func (s *Shell) resetUpdateCheck() {
	s.updater = nil
	s.updRelease = nil
	s.updState = updateIdle
	s.updErr = ""
	s.updProgress = 0
	s.updMD.Selection = mdview.Selection{}
	s.updMD.Offset = 0
	s.updModalMD.Selection = mdview.Selection{}
	s.updModalMD.Offset = 0
}

// updateBusy 判断是否已有检查/下载/安装在跑。
//
// 静默检查不占 updState，所以它的在途标记要单独算进来：否则用户刚点「检查更新」
// 会和后台那一轮撞在一起，两份结果互相覆盖。
func (s *Shell) updateBusy() bool {
	return s.updAutoPending ||
		s.updState == updateChecking || s.updState == updateDownloading || s.updState == updateInstalling
}

// updateNotes 按当前界面语言选取发布说明，英文缺失时回落中文。
func (s *Shell) updateNotes(release *updatecore.Release) string {
	if s.deps.I18n.Lang() == kit.LangEN && strings.TrimSpace(release.DescriptionEN) != "" {
		return release.DescriptionEN
	}
	return release.Description
}

// post 把回调放回窗口线程；测试没有 Post 时直接执行。
//
// Post 返回 false 表示队列已满：丢掉这一次更新（进度类回调可以丢），
// 不能退化成在后台线程写界面状态。
func (s *Shell) post(fn func()) {
	if s.deps.Post != nil {
		s.deps.Post(fn)
		return
	}
	fn()
}

// postOk 同 post，但把「是否成功入队」告诉调用方：重试定时器靠它判断要不要补投，
// 否则一次队列满就会让重试链断掉。测试没有 Post 时直接执行并视为成功。
func (s *Shell) postOk(fn func()) bool {
	if s.deps.Post != nil {
		return s.deps.Post(fn)
	}
	fn()
	return true
}
