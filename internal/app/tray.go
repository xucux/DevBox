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

// trayIcon 用代码画一个 32×32 的像素风「工具箱」图标，省掉二进制资源与图标解码依赖。
//
// 与应用图标同一套骨架：斜开的箱盖 + 方箱 + 挖空的屏幕，
// 但托盘是单色模板图标，只给形状的 alpha，深浅任务栏都由系统着色。
//
// Template 置真：平台按明暗自动着色，所以只需要给出形状的 alpha。
func trayIcon() app.StatusIcon {
	const size = 32
	rgba := make([]byte, size*size*4)

	put := func(x, y int) {
		if x < 0 || y < 0 || x >= size || y >= size {
			return
		}
		idx := (y*size + x) * 4
		rgba[idx] = 255
		rgba[idx+1] = 255
		rgba[idx+2] = 255
		rgba[idx+3] = 255
	}
	clear := func(x, y int) {
		if x < 0 || y < 0 || x >= size || y >= size {
			return
		}
		idx := (y*size + x) * 4
		rgba[idx] = 0
		rgba[idx+1] = 0
		rgba[idx+2] = 0
		rgba[idx+3] = 0
	}

	// 箱盖：上窄下宽的斜四边形，每行左右各错开一格（像素风的斜边）。
	// 盖子停在第 7 行，与箱体之间留一格空隙，否则会和箱顶糊成一坨。
	for i := 0; i < 5; i++ {
		for x := 14 - i; x <= 19+i; x++ {
			put(x, 2+i)
		}
	}
	// 箱体：顶边从第 8 行开始，3 格厚的方框。
	const inset, thickness, top = 4, 3, 8
	for y := top; y < size-inset; y++ {
		for x := inset; x < size-inset; x++ {
			edgeX := x < inset+thickness || x >= size-inset-thickness
			edgeY := y < top+thickness || y >= size-inset-thickness
			if edgeX || edgeY {
				put(x, y)
			}
		}
	}
	// 屏幕：把箱子中间挖空，读起来是「带屏幕的箱子」。边框留厚一点，别像个相框。
	for y := top + thickness + 3; y < size-inset-thickness-3; y++ {
		for x := inset + thickness + 3; x < size-inset-thickness-3; x++ {
			clear(x, y)
		}
	}

	return app.StatusIcon{Size: size, RGBA: rgba, Template: true}
}

// trayUnreadIcon 是「有未读」的托盘图标：保留盒子形状，右上角叠一个红点。
//
// Template 必须关掉：模板图标会被系统整体着色，红点就没了。
func trayUnreadIcon() app.StatusIcon {
	const size = 32
	base := trayIcon()
	rgba := append([]byte(nil), base.RGBA...)

	put := func(x, y int, r, g, b, a uint8) {
		if x < 0 || y < 0 || x >= size || y >= size {
			return
		}
		idx := (y*size + x) * 4
		rgba[idx] = r
		rgba[idx+1] = g
		rgba[idx+2] = b
		rgba[idx+3] = a
	}

	// 红点画在右上角，外圈留白，深浅任务栏上都能看清。
	const cx, cy = 23, 9
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := x-cx, y-cy
			d2 := dx*dx + dy*dy
			switch {
			case d2 <= 36: // 半径 6：红点
				put(x, y, 226, 64, 58, 255)
			case d2 <= 100: // 半径 10：留白环
				put(x, y, 255, 255, 255, 255)
			}
		}
	}
	return app.StatusIcon{Size: size, RGBA: rgba, Template: false}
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

// addTray 挂上托盘图标与菜单，返回未读闪烁控制器（托盘不可用时为 nil）。
// 托盘失败不阻断启动（Windows 上偶发失败）。
func addTray(application *app.Application, i18n *kit.I18n, win *app.Window, log *core.Logger, togglePanel func(), unread func() int, openChat func()) *trayUnread {
	if application == nil || win == nil {
		return nil
	}

	show := func() {
		win.Show()
		_ = win.RequestAttention()
	}

	var statusItem *app.StatusItem
	statusItem, err := application.AddStatusItem(app.StatusItemConfig{
		Tooltip: "DevBox",
		Icon:    trayIcon(),
		Menu: func() []app.MenuItem {
			count := 0
			if unread != nil {
				count = unread()
			}
			if statusItem != nil {
				tooltip := "DevBox"
				if count > 0 {
					tooltip = i18n.Tf("tray.unread", "n", strconv.Itoa(count))
				}
				statusItem.SetTooltip(tooltip)
			}
			items := []app.MenuItem{
				{Title: i18n.T("tray.show"), OnSelect: show},
				{Title: i18n.T("tray.hide"), OnSelect: win.Hide},
			}
			if count > 0 && openChat != nil {
				items = append(items, app.MenuItem{
					Title:    i18n.Tf("tray.lanchatUnread", "n", strconv.Itoa(count)),
					OnSelect: openChat,
				})
			}
			if togglePanel != nil {
				items = append(items, app.MenuItem{Title: i18n.T("tray.mini"), OnSelect: togglePanel})
			}
			items = append(items,
				app.MenuItem{Separator: true},
				app.MenuItem{Title: i18n.T("tray.quit"), OnSelect: application.Quit},
			)
			return items
		},
	})
	if err != nil {
		if log != nil {
			log.Warn("托盘图标创建失败，功能降级为主窗口常驻", "err", err)
		}
		return nil
	}
	return newTrayUnread(application, statusItem, i18n)
}
