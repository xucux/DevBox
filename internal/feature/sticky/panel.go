package sticky

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 迷你面板的保存静默期与主页面一致。
const panelSaveDebounce = 500 * time.Millisecond

// PanelDeps 是迷你面板的依赖。Store 与便签页共用，改哪边都落同一个文件。
type PanelDeps struct {
	Store   *Store
	I18n    *kit.I18n
	Opacity float32
	// OnOpacity 在用户拖动透明度滑杆后回调（用于落盘）。
	OnOpacity func(float32)
	// OnClose 收起面板（隐藏窗口，不是退出应用）。
	OnClose func()
	// OnOpenMain 把主窗口叫到前台。
	OnOpenMain func()
	// OnSaved 在面板改动落盘后回调，让主窗口重绘（两窗共享同一份便签）。
	OnSaved func()
}

// Panel 是承载便签的迷你面板。字段只在窗口线程读写。
type Panel struct {
	deps PanelDeps

	opacity     ui.SliderState
	lastOpacity float32
	saved       string
	queued      bool
	loaded      bool
	err         string

	// toaster 是面板内的操作反馈（已复制…）。
	toaster ui.Toaster

	app *app.Application
}

// NewPanel 构造面板；透明度用 50~100 的滑杆表示 0.5~1.0。
//
// 比例与百分数是两个单位，别混：Slider.Value 是百分数，配置里存的是 0.5~1.0。
func NewPanel(d PanelDeps) *Panel {
	ratio := clampAlpha(d.Opacity)
	p := &Panel{deps: d, lastOpacity: ratio}
	p.opacity.Value = ratio * 100
	p.opacity.Text = fmt.Sprintf("%.0f%%", p.opacity.Value)
	return p
}

// View 声明面板界面：半透明卡片里的便签列表 + 新建/打开主窗口。
func (p *Panel) View(c ui.C) {
	if p.app == nil {
		p.app = ui.Application(c)
	}
	if !p.loaded {
		p.loaded = true
		p.saved = p.snapshot()
	}

	i18n := p.deps.I18n
	theme := c.Theme()
	items := p.deps.Store.Items()

	// 窗口是逐像素透明的：透明度作用在「纸面」上，而不是窗口整体。
	// 根容器必须有底色，否则 100% 时四周内边距与卡片间隙仍然是透的。
	alpha := clampAlpha(p.opacity.Value / 100)
	paper := theme.Card
	paper.Alpha = alpha

	ui.Column(c).Fill().Pad(8).Gap(6).Radius(10).Background(paper).Children(func() {
		// 整条标题栏都可以拖动窗口（无系统标题栏）。
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).MovesWindow().Children(func() {
			ui.Text(c, i18n.T("panel.title")).FontSize(12).Bold()
			ui.Text(c, fmt.Sprintf("%d", len(items))).FontSize(10).Muted()
			ui.Spacer(c)
			// 百分比要写出来：滑杆本身不带刻度，用户不知道当前多少。
			ui.Text(c, fmt.Sprintf("%.0f%%", p.opacity.Value)).FontSize(10).Muted()
			ui.Slider(c, &p.opacity).Width(76).Range(50, 100).Step(5)
			if ui.Button(c, i18n.T("panel.close")).Ghost().Small().Clicked() && p.deps.OnClose != nil {
				p.deps.OnClose()
			}
		})

		if p.err != "" {
			ui.Text(c, p.err).FontSize(10).Muted()
		}

		if len(items) == 0 {
			ui.Text(c, i18n.T("sticky.empty")).FontSize(11).Muted().Pad(8)
		} else {
			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				for idx, n := range items {
					cc := c.KeyInt(idx)
					// 卡片用「主题卡片色 + 便签色」的柔和底，与纸面同透明度：
					// 100% 时全部不透明，50% 时整体一起变淡。
					card := kit.StickySurface(theme.Card, kit.NormalizeStickyColor(n.Color), kit.IsDark(*theme))
					card.Alpha = alpha
					p.card(cc, n, card)
				}
			})
		}

		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			if ui.Button(c, i18n.T("panel.new")).Outline().Small().Clicked() {
				p.deps.Store.Add()
				p.saveNow()
			}
			ui.Spacer(c)
			if p.deps.OnOpenMain != nil && ui.Button(c, i18n.T("panel.openMain")).Ghost().Small().Clicked() {
				p.deps.OnOpenMain()
			}
		})
	})

	// Toast 声明在页面最后：它自带层级，压在卡片之上。
	ui.Toasts(c, &p.toaster)

	// 拖动滑杆 → 持久化（只在这一帧数值变化时写一次）。
	if ratio := clampAlpha(p.opacity.Value / 100); ratio != p.lastOpacity {
		p.lastOpacity = ratio
		if p.deps.OnOpacity != nil {
			p.deps.OnOpacity(ratio)
		}
	}

	if p.snapshot() != p.saved && !p.queued {
		p.scheduleSave()
	}
}

// card 是面板里的紧凑便签卡：顶部颜色条 + 复制、下面是可编辑正文。
func (p *Panel) card(c ui.C, n *Note, paper gfx.Color) {
	hue := kit.StickyHue(kit.NormalizeStickyColor(n.Color))
	ui.Column(c).FillWidth().Gap(4).Pad(8).Radius(8).Background(paper).Children(func() {
		ui.Row(c).FillWidth().Gap(4).Items(ui.Center).Children(func() {
			ui.Row(c).Height(3).Grow(1).Radius(2).Background(hue)
			copyLabel := p.deps.I18n.T("sticky.copy")
			if ui.Button(c, copyLabel).Icon(kit.IconActionCopy).Ghost().Small().IconOnly().
				Tooltip(copyLabel).Clicked() {
				p.copyNote(n)
			}
		})
		ui.TextArea(c, &n.Text, "", p.deps.I18n.T("sticky.placeholder")).
			FillWidth().Height(66).Background(paper)
	})
}

// copyNote 把正文复制到剪贴板；空便签给提示而不是静默复制一串空白。
func (p *Panel) copyNote(n *Note) {
	text := strings.TrimSpace(n.Text)
	if text == "" {
		p.toaster.Show(p.deps.I18n.T("sticky.copyEmpty"), "", ui.ToastWarning)
		return
	}
	if err := clip.SetClipboardText(text); err != nil {
		p.toaster.Show(p.deps.I18n.T("sticky.copyFailed"), "", ui.ToastError)
		return
	}
	p.toaster.Show(p.deps.I18n.T("sticky.copied"), "", ui.ToastSuccess)
}

// scheduleSave 延后保存，避免逐字刷盘。
func (p *Panel) scheduleSave() {
	snapshot := p.snapshot()
	p.queued = true
	if p.app == nil {
		p.saveNow()
		p.queued = false
		return
	}
	p.app.PostAfter(panelSaveDebounce, func() {
		p.queued = false
		if p.snapshot() != snapshot {
			p.scheduleSave()
			return
		}
		p.saveNow()
	})
}

// saveNow 立即落盘并通知主窗口重绘。
func (p *Panel) saveNow() {
	if err := p.deps.Store.Save(); err != nil {
		p.err = err.Error()
		return
	}
	p.err = ""
	p.saved = p.snapshot()
	if p.deps.OnSaved != nil {
		p.deps.OnSaved()
	}
}

// snapshot 与便签页同一套判定：按 ID 排序后比对内容。
func (p *Panel) snapshot() string {
	items := p.deps.Store.Items()
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	var b strings.Builder
	for _, n := range items {
		fmt.Fprintf(&b, "%s|%t|%s|%s\n", n.ID, n.Pinned, n.Color, n.Text)
	}
	return b.String()
}

func clampAlpha(v float32) float32 {
	if v < 0.5 {
		return 0.5
	}
	if v > 1 {
		return 1
	}
	return v
}
