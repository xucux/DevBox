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

// 面板里便签格子的固定尺寸与右侧动作列宽度。
//
// 152 宽是「340 默认宽度下正好两列」算出来的：340 - 2*8(pad) - 6(滚动条 gutter) = 318，
// (318 - 6) / 2 = 156，留 4px 余量防止取整把第二列挤下去。
const (
	panelCellWidth  = 152
	panelCellHeight = 104
	panelRailWidth  = 16
)

// View 声明面板界面：半透明纸面上的便签格子 + 标题行动作。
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
		// 新建、主窗口、收起三颗图标都放这一行：底部那一行省给便签格子。
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).MovesWindow().Children(func() {
			ui.Text(c, i18n.T("panel.title")).FontSize(12).Bold()
			ui.Text(c, fmt.Sprintf("%d", len(items))).FontSize(10).Muted()
			ui.Spacer(c)
			// 百分比要写出来：滑杆本身不带刻度，用户不知道当前多少。
			ui.Text(c, fmt.Sprintf("%.0f%%", p.opacity.Value)).FontSize(10).Muted()
			ui.Slider(c, &p.opacity).Width(60).Range(50, 100).Step(5)

			newLabel := i18n.T("panel.new")
			if ui.Button(c, newLabel).Icon(kit.IconActionPlus).Ghost().Small().IconOnly().
				Tooltip(newLabel).Clicked() {
				p.deps.Store.Add()
				p.saveNow()
			}
			if p.deps.OnOpenMain != nil {
				mainLabel := i18n.T("panel.openMain")
				if ui.Button(c, mainLabel).Icon(kit.IconActionExpand).Ghost().Small().IconOnly().
					Tooltip(mainLabel).Clicked() {
					p.deps.OnOpenMain()
				}
			}
			closeLabel := i18n.T("panel.close")
			if ui.Button(c, closeLabel).Icon(kit.IconActionClose).Ghost().Small().IconOnly().
				Tooltip(closeLabel).Clicked() && p.deps.OnClose != nil {
				p.deps.OnClose()
			}
		})

		if p.err != "" {
			ui.Text(c, p.err).FontSize(10).Muted()
		}

		if len(items) == 0 {
			ui.Text(c, i18n.T("sticky.empty")).FontSize(11).Muted().Pad(8)
			return
		}
		// Scrollbars 是悬浮显示、可拖动的那种；6px 比页面默认粗一档，小窗里更好抓。
		ui.Scroll(c).Grow(1).FillWidth().Scrollbars().ScrollbarSize(6).PadRight(6).Children(func() {
			ui.Flow(c).FillWidth().Gap(6).LineGap(6).Children(func() {
				for _, n := range items {
					p.cell(c.Key("sticky.panel."+n.ID), n, paper)
				}
			})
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

// cell 是一个便签格子：正文直接贴在纸面上（无卡片底色、无边框），
// 右侧极窄一列放竖直色条与复制——原来「色条 + 复制」占掉整整一行。
func (p *Panel) cell(c ui.C, n *Note, paper gfx.Color) {
	i18n := p.deps.I18n
	theme := c.Theme()
	hue := kit.StickyHue(kit.NormalizeStickyColor(n.Color))
	ui.Row(c).Width(panelCellWidth).Height(panelCellHeight).Pad(4).Radius(6).Gap(2).Clip().
		Children(func() {
			// 高度写死：格子是固定的，正文长了在编辑框里自己滚，不许把格子撑破。
			ui.TextArea(c, &n.Text, "", i18n.T("sticky.placeholder")).
				Grow(1).Height(panelCellHeight-8).FontSize(11).
				Background(paper).Border(0, paper)
			// 窄列不用 ui.Button：最小号图标按钮也有 32px，塞进 16px 会横向溢出盖住正文。
			// 16×16 的自绘命中 + 小图标既省地方，也仍然是「有标签的可点区域」。
			ui.Column(c).Width(panelRailWidth).FillHeight().Gap(2).Items(ui.Center).Children(func() {
				ui.Row(c).Width(3).Grow(1).Radius(2).Background(hue)
				copyLabel := i18n.T("sticky.copy")
				copyHit := ui.Row(c).Size(12, 16).Radius(4).Items(ui.Center).
					Hit(ui.ID(c), copyLabel).Hover(ui.Look{}.Background(theme.Hover))
				clicked := copyHit.Clicked()
				copyHit.Children(func() {
					ui.Icon(c, kit.IconActionCopy).Size(11, 11).Color(theme.MutedForeground)
				})
				if clicked {
					p.copyNote(n)
				}
			})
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
