package app

import (
	"bytes"
	"image/png"
	"strconv"
	"sync"
	"time"

	"github.com/vivaui/viva/app"

	"github.com/xucux/devbox/assets"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// trayBlinkInterval 是未读闪烁的亮/灭间隔。
const trayBlinkInterval = 500 * time.Millisecond

// traySize 是托盘图标的边长：32 是任务栏在高 DPI 下仍然锐利的最小尺寸，
// 各平台会自行缩放到自己画的大小。
const traySize = 32

var (
	trayLogoOnce sync.Once
	trayLogoPix  []byte
)

// trayIcon 是主 logo 的缩略版（彩色，不做模板着色）。
//
// 早先用代码手绘 32×32 单色箱子、Template=true，系统会把图标整体染成
// 灰/黑——任务栏上就是一个「灰色小图标」，和窗口、安装包的图标完全不是一回事。
// 现在直接把 assets/app-icon.png 按格心采样缩到 32：源图本来就是 1024 = 32 格×32px
// 的像素画，一格取一个中心像素就能无损还原，双线性反而会把像素边缘糊掉。
func trayIcon() app.StatusIcon {
	return app.StatusIcon{Size: traySize, RGBA: trayLogoRGBA(), Template: false}
}

// trayLogoRGBA 返回预乘前后的直通 RGBA 像素（StatusIcon 要求非预乘）。
// 解析失败时给全透明图标：托盘不阻断启动，也不该画出错位的色块。
func trayLogoRGBA() []byte {
	trayLogoOnce.Do(func() {
		trayLogoPix = make([]byte, traySize*traySize*4)
		img, err := png.Decode(bytes.NewReader(assets.AppIcon))
		if err != nil {
			return
		}
		bounds := img.Bounds()
		if bounds.Dx() < traySize || bounds.Dy() < traySize {
			return
		}
		stepX := float64(bounds.Dx()) / traySize
		stepY := float64(bounds.Dy()) / traySize
		for y := 0; y < traySize; y++ {
			for x := 0; x < traySize; x++ {
				sx := bounds.Min.X + int(float64(x)*stepX+stepX/2)
				sy := bounds.Min.Y + int(float64(y)*stepY+stepY/2)
				r, g, bl, a := img.At(sx, sy).RGBA()
				idx := (y*traySize + x) * 4
				// At().RGBA() 已经是非预乘的 16 位色，直接取高位。
				trayLogoPix[idx+0] = byte(r >> 8)
				trayLogoPix[idx+1] = byte(g >> 8)
				trayLogoPix[idx+2] = byte(bl >> 8)
				trayLogoPix[idx+3] = byte(a >> 8)
			}
		}
	})
	return append([]byte(nil), trayLogoPix...)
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
	// TogglePanel 显示/收起迷你便签面板。
	TogglePanel func()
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
