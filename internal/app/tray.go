package app

import (
	"strconv"
	"time"

	"github.com/vivaui/viva/app"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// trayBlinkInterval 是未读闪烁的亮/灭间隔。
const trayBlinkInterval = 500 * time.Millisecond

const traySize = kit.LogoSize

// 托盘会叠加未读标记，像素与标题栏隔离。
func trayIcon() app.StatusIcon {
	// Viva 画布使用 BGRA，系统托盘使用 RGBA。像素画只有全透明和不透明两档。
	pix := append([]byte(nil), kit.AppLogo().Pix...)
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+2] = pix[i+2], pix[i]
	}
	return app.StatusIcon{Size: traySize, RGBA: pix, Template: false}
}

// trayUnreadIcon 是「有未读」的托盘图标：保留 logo，右上角叠一个红点。
//
// Template 必须关掉（trayIcon 已经是彩色）：模板图标会被系统整体着色，红点就没了。
func trayUnreadIcon() app.StatusIcon {
	base := trayIcon()
	rgba := base.RGBA

	put := func(x, y int, r, g, b, a uint8) {
		if x < 0 || y < 0 || x >= traySize || y >= traySize {
			return
		}
		idx := (y*traySize + x) * 4
		rgba[idx] = r
		rgba[idx+1] = g
		rgba[idx+2] = b
		rgba[idx+3] = a
	}

	// 红点画在右上角，外圈留白，深浅任务栏上都能看清。
	// 半径压到 5/7：logo 本身在 32px 里细节很密，红点再大就盖住箱盖了。
	const cx, cy = 23, 9
	for y := 0; y < traySize; y++ {
		for x := 0; x < traySize; x++ {
			dx, dy := x-cx, y-cy
			d2 := dx*dx + dy*dy
			switch {
			case d2 <= 25: // 半径 5：红点
				put(x, y, 226, 64, 58, 255)
			case d2 <= 49: // 半径 7：留白环
				put(x, y, 255, 255, 255, 255)
			}
		}
	}
	return app.StatusIcon{Size: traySize, RGBA: rgba, Template: false}
}

// trayUnread 负责未读红点与闪烁。所有图标切换都在事件循环线程执行。
type trayUnread struct {
	app  *app.Application
	item *app.StatusItem
	i18n *kit.I18n

	count   int
	on      bool
	running bool
	stop    func()
}

func newTrayUnread(application *app.Application, item *app.StatusItem, i18n *kit.I18n) *trayUnread {
	return &trayUnread{app: application, item: item, i18n: i18n}
}

// SetCount 可由任意 goroutine 调用；内部投递到事件循环线程。
func (t *trayUnread) SetCount(count int) {
	if t == nil || t.app == nil || t.item == nil {
		return
	}
	t.app.Post(func() { t.apply(count) })
}

func (t *trayUnread) apply(count int) {
	t.count = count
	if count > 0 {
		if t.i18n != nil {
			t.item.SetTooltip(t.i18n.Tf("tray.unread", "n", strconv.Itoa(count)))
		}
		if !t.running {
			t.running = true
			t.on = true
			_ = t.item.SetIcon(trayUnreadIcon())
			t.schedule()
		}
		return
	}
	t.stopBlink()
	_ = t.item.SetIcon(trayIcon())
	t.item.SetTooltip("DevBox")
}

func (t *trayUnread) schedule() {
	t.stop = t.app.PostAfter(trayBlinkInterval, t.tick)
}

func (t *trayUnread) tick() {
	if t.count <= 0 {
		t.stopBlink()
		_ = t.item.SetIcon(trayIcon())
		return
	}
	t.on = !t.on
	icon := trayIcon()
	if t.on {
		icon = trayUnreadIcon()
	}
	_ = t.item.SetIcon(icon)
	t.schedule()
}

func (t *trayUnread) stopBlink() {
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	t.running = false
	t.on = false
}

// trayDeps 是托盘菜单绘制与动作需要的东西。动作字段为 nil 时该菜单项不出现：
// 测试注入、平台能力不足（如建不出迷你面板）都能自然降级。
// Show/Hide/Quit 由 addTray 从窗口与应用补上。
type trayDeps struct {
	I18n *kit.I18n
	Win  *app.Window
	Log  *core.Logger
	// Show/Hide 显隐主窗口；Quit 退出应用。
	Show, Hide, Quit func()
	// TogglePanel 显示/收起迷你便签面板；ToggleTranslate 显示/收起快速翻译面板。
	TogglePanel     func()
	ToggleTranslate func()
	// Unread 返回局域网未读条数；OpenChat 打开聊天页。
	Unread   func() int
	OpenChat func()
	// CheckUpdate 走主窗口的更新检查（打开更新弹窗并立即拉取）。
	CheckUpdate func()
	// OpenRepo 用系统浏览器打开开源地址。
	OpenRepo func()
}

// buildTrayMenu 生成托盘菜单的条目。抽成函数是为了能单测：
// 原生托盘菜单（Win32 TrackPopupMenu / NSMenu / Linux DBus）在测试里点不到。
// setTooltip 为 nil 时不更新悬停提示（无托盘的测试路径）。
func buildTrayMenu(deps trayDeps, count int, setTooltip func(string)) []app.MenuItem {
	i18n := deps.I18n
	if setTooltip != nil {
		tooltip := "DevBox"
		if count > 0 {
			tooltip = i18n.Tf("tray.unread", "n", strconv.Itoa(count))
		}
		setTooltip(tooltip)
	}
	items := []app.MenuItem{
		{Title: i18n.T("tray.show"), ID: "tray.show", OnSelect: deps.Show},
		{Title: i18n.T("tray.hide"), ID: "tray.hide", OnSelect: deps.Hide},
	}
	if count > 0 && deps.OpenChat != nil {
		items = append(items, app.MenuItem{
			Title:    i18n.Tf("tray.lanchatUnread", "n", strconv.Itoa(count)),
			ID:       "tray.lanchat-unread",
			OnSelect: deps.OpenChat,
		})
	}
	if deps.TogglePanel != nil {
		items = append(items, app.MenuItem{Title: i18n.T("tray.mini"), ID: "tray.mini", OnSelect: deps.TogglePanel})
	}
	if deps.ToggleTranslate != nil {
		items = append(items, app.MenuItem{
			Title: i18n.T("tray.translate"), ID: "tray.translate", OnSelect: deps.ToggleTranslate,
		})
	}
	// 「检查更新」「开源地址」不随状态变化：前者把主窗口带出来并打开更新弹窗，
	// 后者交给系统浏览器。两条都带 ID，Linux 托盘的菜单跨构建也能命中同一项。
	if deps.CheckUpdate != nil || deps.OpenRepo != nil {
		items = append(items, app.MenuItem{Separator: true})
	}
	if deps.CheckUpdate != nil {
		items = append(items, app.MenuItem{
			Title: i18n.T("tray.checkUpdate"), ID: "tray.check-update", OnSelect: deps.CheckUpdate,
		})
	}
	if deps.OpenRepo != nil {
		items = append(items, app.MenuItem{
			Title: i18n.T("tray.repo"), ID: "tray.repo", OnSelect: deps.OpenRepo,
		})
	}
	items = append(items,
		app.MenuItem{Separator: true},
		app.MenuItem{Title: i18n.T("tray.quit"), ID: "tray.quit", OnSelect: deps.Quit},
	)
	return items
}

// addTray 挂上托盘图标与菜单，返回未读闪烁控制器（托盘不可用时为 nil）。
// 托盘失败不阻断启动（Windows 上偶发失败）。
func addTray(application *app.Application, deps trayDeps) *trayUnread {
	if application == nil || deps.Win == nil {
		return nil
	}
	deps.Show = func() {
		deps.Win.Show()
		_ = deps.Win.RequestAttention()
	}
	deps.Hide = deps.Win.Hide
	deps.Quit = application.Quit

	var statusItem *app.StatusItem
	statusItem, err := application.AddStatusItem(app.StatusItemConfig{
		Tooltip: "DevBox",
		Icon:    trayIcon(),
		Menu: func() []app.MenuItem {
			count := 0
			if deps.Unread != nil {
				count = deps.Unread()
			}
			var setTooltip func(string)
			if statusItem != nil {
				setTooltip = statusItem.SetTooltip
			}
			return buildTrayMenu(deps, count, setTooltip)
		},
	})
	if err != nil {
		if deps.Log != nil {
			deps.Log.Warn("托盘图标创建失败，功能降级为主窗口常驻", "err", err)
		}
		return nil
	}
	return newTrayUnread(application, statusItem, deps.I18n)
}
