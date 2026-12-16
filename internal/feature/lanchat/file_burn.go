package lanchat

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 阅后即焚（图片）。
//
// 生命周期：发送方发出不带 Thumb 的 Burn 消息 → 接收方看到遮罩 → 点开才拉原图 →
// 预览并开始 N 秒倒计时 → 到点删盘、清空消息载荷并置 Burnt；同时给发送方回
// 「已查看」，发送方也在同样时长后销毁本地副本（绝不删用户原文件）。
//
// 线程边界：计时器回调在后台线程，一切界面状态与落库都回到窗口线程做（f.post）。

// burnSecs 把任意输入收口成允许的销毁时长；<=0 表示不是阅后即焚。
func burnSecs(value int) int {
	switch value {
	case BurnSec3, BurnSec5, BurnSec10:
		return value
	}
	if value <= 0 {
		return 0
	}
	return BurnSec5
}

// burnRemain 返回距离销毁还剩多少秒（向上取整，最小 0）。
func burnRemain(file *FileMeta, now time.Time) int {
	if file == nil || !file.Burn || file.OpenedAt <= 0 {
		return burnSecs(file.BurnSecs)
	}
	secs := burnSecs(file.BurnSecs)
	remain := secs - int(now.Unix()-file.OpenedAt)
	if remain < 0 {
		return 0
	}
	return remain
}

// openBurnImage 处理「点开阅后即焚图片」：有本地文件就开预览，没有就先拉取。
//
// 拉取成功后由 afterBurnDownload 接着打开并开始计时；中途失败时遮罩上会显示失败态。
func (f *Feature) openBurnImage(msg Message) {
	if f.chat == nil || msg.File == nil || msg.File.Burnt {
		return
	}
	if f.localImageBitmap(msg) != nil {
		f.markBurnOpened(msg)
		f.openImagePreview(msg)
		return
	}

	f.burnMu.Lock()
	if f.burnPending == nil {
		f.burnPending = map[string]bool{}
	}
	f.burnPending[msg.ID] = true
	f.burnMu.Unlock()

	switch msg.File.State {
	case FileStateDone:
		// 标记为已落盘但文件读不出来（被手工删掉/损坏）：重新拉一次。
		f.retryIncoming(msg)
	case FileStateReceiving:
		// 已经在拉，等 HandleFileDone。
	default:
		f.startReceiving(msg)
	}
	f.invalidate()
}

// afterBurnDownload 是接收方落盘后的回调：用户正在等看图的话，立刻打开并开始计时。
func (f *Feature) afterBurnDownload(msgID string) {
	f.burnMu.Lock()
	pending := f.burnPending[msgID]
	delete(f.burnPending, msgID)
	f.burnMu.Unlock()
	if !pending {
		return
	}
	msg, ok, err := f.chat.MessageByID(msgID)
	if err != nil || !ok || msg.File == nil || msg.File.Burnt {
		return
	}
	f.markBurnOpened(msg)
	f.openImagePreview(msg)
}

// markBurnOpened 记录「已阅读」：首次写 OpenedAt、回执发送方、启动倒计时。
func (f *Feature) markBurnOpened(msg Message) {
	if f.chat == nil || msg.File == nil || msg.File.Burnt {
		return
	}
	f.burnMu.Lock()
	_, running := f.burnTimers[msg.ID]
	f.burnMu.Unlock()
	if running {
		return
	}

	first := msg.File.OpenedAt == 0
	if first {
		msg.File.OpenedAt = time.Now().Unix()
		if err := f.chat.UpdateMessage(msg); err != nil {
			f.logWarn("记录阅后即焚开始时间", err)
		}
	}
	f.notifyBurnRead(msg)

	delay := time.Duration(burnRemain(msg.File, time.Now())) * time.Second
	if delay <= 0 {
		delay = time.Second
	}
	f.scheduleBurn(msg.ID, delay)
	f.post(func() {
		f.reloadChat()
		f.invalidate()
	})
}

// notifyBurnRead 把「已查看」回执发给消息作者；私聊就是对方，群聊也只有作者需要。
func (f *Feature) notifyBurnRead(msg Message) {
	engine := f.currentEngine()
	if engine == nil || msg.From == "" || msg.From == f.ident.NodeID {
		return
	}
	engine.SendBurnRead(msg.From, msg.ID, f.ident.NodeID)
}

// HandleBurnRead 发送方收到「对方已查看」：按节点去重，首个回执启动自己的倒计时。
func (f *Feature) HandleBurnRead(fromNode, msgID, actor string) {
	if f.chat == nil {
		return
	}
	msg, ok, err := f.chat.MessageByID(msgID)
	if err != nil || !ok || msg.File == nil || !msg.File.Burn || msg.File.Burnt || msg.From != f.ident.NodeID {
		return
	}
	peer := strings.TrimSpace(actor)
	if peer == "" {
		peer = fromNode
	}
	if peer == "" || containsString(msg.File.BurnReadPeers, peer) {
		return
	}
	msg.File.BurnReadPeers = append(msg.File.BurnReadPeers, peer)
	first := len(msg.File.BurnReadPeers) == 1
	if err := f.chat.UpdateMessage(msg); err != nil {
		f.logWarn("记录阅后即焚回执", err)
	}
	if first {
		delay := time.Duration(burnSecs(msg.File.BurnSecs)) * time.Second
		f.scheduleBurn(msg.ID, delay)
	}
	f.post(func() {
		f.reloadChat()
		f.invalidate()
	})
}

// scheduleBurn 为一条消息安排销毁；重复安排会替换旧计时，不会叠加。
func (f *Feature) scheduleBurn(msgID string, delay time.Duration) {
	f.burnMu.Lock()
	if f.burnTimers == nil {
		f.burnTimers = map[string]*time.Timer{}
	}
	if old := f.burnTimers[msgID]; old != nil {
		old.Stop()
	}
	f.burnTimers[msgID] = time.AfterFunc(delay, func() {
		f.burnMu.Lock()
		delete(f.burnTimers, msgID)
		f.burnMu.Unlock()
		f.post(func() { f.burnDestroy(msgID) })
	})
	needTick := !f.burnTicking
	f.burnTicking = true
	f.burnMu.Unlock()
	if needTick {
		go f.burnTickLoop()
	}
}

// burnTickLoop 在存在计时器时每秒唤醒一次界面，让「还剩 N 秒」真的在走。
func (f *Feature) burnTickLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for range ticker.C {
		f.burnMu.Lock()
		active := len(f.burnTimers) > 0
		if !active {
			f.burnTicking = false
		}
		f.burnMu.Unlock()
		if !active {
			return
		}
		f.post(f.invalidate)
	}
}

// burnDestroy 销毁一条阅后即焚消息的载荷；幂等，重复调用直接返回。
func (f *Feature) burnDestroy(msgID string) {
	if f.chat == nil {
		return
	}
	msg, ok, err := f.chat.MessageByID(msgID)
	if err != nil || !ok || msg.File == nil || msg.File.Burnt {
		return
	}
	f.removeBurnPayload(msg)
	msg.File.Burnt = true
	msg.File.OpenedAt = 0
	msg.File.Thumb = nil
	msg.File.LocalPath = ""
	msg.File.Temp = false
	if err := f.chat.UpdateMessage(msg); err != nil {
		f.logWarn("销毁阅后即焚消息", err)
	}
	delete(f.localImageCache, msgID)
	delete(f.thumbCache, msgID)
	delete(f.gifCache, "bubble:"+msgID)
	delete(f.gifCache, "preview:"+msgID)
	f.reloadChat()
	f.invalidate()
}

// removeBurnPayload 删除本地落盘副本。
//
// 只删两类文件：本机压缩副本（Temp）与我们自己按「<msgID>-<name>」命名的下载文件。
// 用户选的原照片即使 LocalPath 指向它也绝不删除——那是最不可逆的损失。
func (f *Feature) removeBurnPayload(msg Message) {
	if msg.File == nil || strings.TrimSpace(msg.File.LocalPath) == "" {
		return
	}
	path := msg.File.LocalPath
	owned := msg.File.Temp || strings.HasPrefix(filepath.Base(path), msg.ID+"-")
	if !owned {
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		f.logWarn("删除阅后即焚文件", err)
	}
}

// stopBurnTimers 在页面关闭时停掉所有计时器，避免窗口销毁后还有回调进来。
func (f *Feature) stopBurnTimers() {
	f.burnMu.Lock()
	for _, timer := range f.burnTimers {
		timer.Stop()
	}
	f.burnTimers = map[string]*time.Timer{}
	f.burnPending = map[string]bool{}
	f.burnMu.Unlock()
}

// burnCover 是未点开时的遮罩：只告诉用户「这里有一张阅后即焚的图」。
const (
	burnCoverWidth  = 240
	burnCoverHeight = 140
)

func (f *Feature) burnCover(c ui.C, msg Message) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("lanchat.burn.cover." + msg.ID)
	secs := burnSecs(msg.File.BurnSecs)
	hint := i18n.Tf("lanchat.burn.tapToView", "n", strconv.Itoa(secs))
	if msg.File.State == FileStateReceiving {
		hint = i18n.T("lanchat.burn.downloading")
	}
	if msg.File.State == FileStateFailed || msg.File.State == FileStateCanceled {
		hint = i18n.T("lanchat.burn.downloadFailed")
	}

	// 遮罩自己用 Card 底色：与气泡底色拉开一档，边界才看得见。
	box := ui.Column(cc).Width(burnCoverWidth).Height(burnCoverHeight).Radius(10).
		Items(ui.Center).Justify(ui.Center).Gap(6).
		Background(theme.Card).Border(1, theme.Border).
		Hit(ui.ID(cc), hint).Tooltip(hint).Hover(ui.Look{}.Background(theme.Secondary))
	if box.Clicked() {
		f.openBurnImage(msg)
	}
	box.Children(func() {
		ui.Icon(cc, kit.IconActionImage).Size(26, 26).Color(theme.MutedForeground)
		ui.Text(cc, hint).FontSize(11).Muted()
		if msg.File.State == FileStateReceiving {
			progress := f.fileProgressValue(msg.ID)
			percent := 0
			if msg.File.Size > 0 {
				percent = int(progress * 100 / msg.File.Size)
			}
			ui.Text(cc, i18n.Tf("lanchat.file.receiving", "percent", strconv.Itoa(percent))).
				FontSize(9).Muted()
		}
	})
}

// burnBurnt 是销毁后的占位：没有图、没有路径、点不开，也不给「打开文件」入口。
func (f *Feature) burnBurnt(c ui.C, msg Message) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("lanchat.burn.burnt." + msg.ID)
	ui.Column(cc).Width(burnCoverWidth).Height(88).Radius(10).
		Items(ui.Center).Justify(ui.Center).Gap(4).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		ui.Icon(cc, kit.IconActionDelete).Size(20, 20).Color(theme.MutedForeground)
		ui.Text(cc, i18n.T("lanchat.burn.burnt")).FontSize(11).Muted()
	})
}

// burnStatus 返回阅后即焚图片在气泡里的状态行文案。
//
// 已焚毁时返回空：气泡里的占位本身已经写了「已焚毁」，再写一遍是重复。
func (f *Feature) burnStatus(msg Message, own bool) string {
	i18n := f.deps.I18n
	file := msg.File
	if file.Burnt {
		return ""
	}
	if own {
		if len(file.BurnReadPeers) == 0 {
			return i18n.T("lanchat.burn.waiting")
		}
		return i18n.Tf("lanchat.burn.viewedBy", "n", strconv.Itoa(len(file.BurnReadPeers)))
	}
	if file.OpenedAt == 0 {
		// 遮罩上已经有「点击查看 · N 秒」的提示，状态行不再重复一遍。
		return ""
	}
	return i18n.Tf("lanchat.burn.countdown", "n", strconv.Itoa(burnRemain(file, time.Now())))
}
