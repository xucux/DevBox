package sticky

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 便签落盘的静默期：停手 500ms 再写，避免每敲一个字都刷盘。
const saveDebounce = 500 * time.Millisecond

// Deps 是便签模块的依赖。
type Deps struct {
	Store *Store
	I18n  *kit.I18n
}

// Feature 是便签页。字段只在窗口线程读写。
type Feature struct {
	deps Deps

	loaded bool
	app    *app.Application
	saved  string // 上次落盘时的内容快照
	queued bool
	err    string
	query  string

	// toaster 是操作反馈（已新建…）；notice 是错误条的开关状态。
	toaster ui.Toaster
	notice  *alert.Alert
}

// New 构造便签页。
func New(d Deps) *Feature { return &Feature{deps: d, notice: alert.New()} }

// View 声明整页：工具条 + 便签卡片流。
//
// 外壳标题栏已经写了「便签」，这里不再重复标题：工具条只放搜索、条数与新建。
// TopBar 隐藏外壳顶栏：便签页自带工具条。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.loaded = true
		f.saved = f.snapshot()
	}

	i18n := f.deps.I18n
	theme := c.Theme()
	items := f.deps.Store.Items()
	visible := filterNotes(items, f.query)

	ui.Column(c).Fill().Pad(kit.PagePad).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			ui.TextField(c, &f.query, "", i18n.T("sticky.search")).Width(280)
			ui.Text(c, i18n.Tf("sticky.count", "n", strconv.Itoa(len(visible)))).FontSize(11).Muted()
			ui.Spacer(c)
			if ui.Button(c, i18n.T("sticky.new")).Outline().Clicked() {
				f.add()
			}
		})

		f.errorBar(c)

		if len(items) == 0 {
			empty.View(c, empty.Spec{
				Icon:        kit.IconEmptyInbox,
				Boxed:       true,
				Title:       i18n.T("sticky.empty"),
				Description: i18n.T("sticky.emptyHint"),
			}, func() {
				if ui.Button(c, i18n.T("sticky.new")).Clicked() {
					f.add()
				}
			}).Grow(1).FillWidth()
			return
		}
		if len(visible) == 0 {
			empty.View(c, empty.Spec{
				Icon:  kit.IconEmptyInbox,
				Boxed: true,
				Title: i18n.T("sticky.noMatch"),
			}, nil).Grow(1).FillWidth()
			return
		}

		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Flow(c).Gap(12).Children(func() {
				for idx, n := range visible {
					f.card(c.KeyInt(idx), n, theme)
				}
			})
		})
	})

	// Toast 声明在页面最后：它自带层级，压在内容之上。
	ui.Toasts(c, &f.toaster)

	// 内容变了就排一次保存（文本编辑不像按钮那样有 Clicked，只能比对快照）。
	if f.snapshot() != f.saved && !f.queued {
		f.scheduleSave()
	}
}

// card 声明一张便签卡：色块 + 图标动作 / 正文 / 时间 + 转笔记。
//
// 卡片边界是刚需：浅色主题下便签底色和页面背景很接近，没有描边就分不出卡片。
// 置顶卡用主色描边——置顶状态要在卡片上直接看得出来，而不是只靠按钮文字变化。
func (f *Feature) card(c ui.C, n *Note, theme *gfx.Theme) {
	i18n := f.deps.I18n
	dark := kit.IsDark(*theme)
	hue := kit.StickyColor(n.Color)
	bg := kit.StickySurface(theme.Card, hue, dark)
	border := theme.Border
	if n.Pinned {
		border = theme.Primary
	}

	ui.Column(c).Width(300).Height(216).Pad(12).Gap(8).Radius(12).
		Background(bg).Border(1, border).Children(func() {
		// 颜色条 + 置顶/删除
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			for idx, cid := range kit.StickyColors() {
				cc := c.KeyInt(idx)
				chip := ui.Row(cc).Size(16, 16).Radius(5).
					Background(kit.StickyHue(cid)).
					Hit(ui.ID(cc), "color:"+string(cid))
				if string(cid) == n.Color {
					chip = chip.Border(2, theme.Foreground)
				} else {
					chip = chip.Border(1, theme.Border)
				}
				if chip.Clicked() {
					n.Color = string(cid)
					f.deps.Store.Touch(n)
					f.saveNow()
				}
			}
			ui.Spacer(c)

			pinLabel := i18n.T("sticky.pin")
			if n.Pinned {
				pinLabel = i18n.T("sticky.unpin")
			}
			if ui.Button(c, pinLabel).Icon(kit.IconActionPin).Ghost().Small().IconOnly().
				Tooltip(pinLabel).Clicked() {
				n.Pinned = !n.Pinned
				f.deps.Store.Touch(n)
				f.saveNow()
			}
			copyLabel := i18n.T("sticky.copy")
			if ui.Button(c, copyLabel).Icon(kit.IconActionCopy).Ghost().Small().IconOnly().
				Tooltip(copyLabel).Clicked() {
				f.copyNote(n)
			}
			if ui.Button(c, i18n.T("sticky.delete")).Icon(kit.IconActionDelete).Ghost().Small().IconOnly().
				Tooltip(i18n.T("sticky.delete")).Clicked() {
				f.deps.Store.Remove(n.ID)
				f.saveNow()
			}
		})

		// 输入框底色跟卡片一致，否则深色主题下会像在卡片上挖了个洞。
		ui.TextArea(c, &n.Text, "", i18n.T("sticky.placeholder")).
			FillWidth().Grow(1).Background(bg).Border(0, bg)

		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Text(c, f.relativeTime(n.UpdatedAt)).FontSize(11).Muted()
			ui.Spacer(c)
			label := i18n.T("sticky.toNote")
			if handoff.Has("notes") && ui.Button(c, label).Icon(kit.IconNavNotes).Ghost().Small().IconOnly().
				Tooltip(label).Clicked() {
				f.toNote(n)
			}
		})
	})
}

// errorBar 画一条错误：给人话，并给「复制详情」——原始错误报给开发者时需要原文。
func (f *Feature) errorBar(c ui.C) {
	if f.err == "" {
		return
	}
	f.notice.Reopen()
	f.notice.View(c, alert.Spec{
		Status:      ui.StatusDanger,
		Description: f.err,
		Action:      f.deps.I18n.T("common.copyDetails"),
		Closable:    true,
	}).FillWidth()
	if f.notice.ActionClicked() {
		_ = clip.SetClipboardText(f.err)
	}
	if f.notice.Closed() {
		f.err = ""
	}
}

// relativeTime 把时间说成人话：刚刚 / N 分钟前 / N 小时前，超过一天给到分钟。
func (f *Feature) relativeTime(t time.Time) string {
	i18n := f.deps.I18n
	elapsed := time.Since(t)
	switch {
	case elapsed < time.Minute:
		return i18n.T("sticky.justNow")
	case elapsed < time.Hour:
		return i18n.Tf("sticky.minutesAgo", "n", strconv.Itoa(int(elapsed.Minutes())))
	case elapsed < 24*time.Hour:
		return i18n.Tf("sticky.hoursAgo", "n", strconv.Itoa(int(elapsed.Hours())))
	default:
		return t.Local().Format("01-02 15:04")
	}
}

// filterNotes 按搜索词过滤（只看正文，不落盘、不改顺序）。
func filterNotes(items []*Note, query string) []*Note {
	q := strings.TrimSpace(strings.ToLower(query))
	if q == "" {
		return items
	}
	out := make([]*Note, 0, len(items))
	for _, n := range items {
		if strings.Contains(strings.ToLower(n.Text), q) {
			out = append(out, n)
		}
	}
	return out
}

// add 新建便签并立即落盘（空便签也要重启后还在，否则用户会以为点坏了）。
func (f *Feature) add() {
	f.deps.Store.Add()
	f.saveNow()
	f.toaster.Show(f.deps.I18n.T("sticky.created"), "", ui.ToastSuccess)
}

// copyNote 把便签正文复制到剪贴板：空便签给提示而不是静默复制一串空白。
func (f *Feature) copyNote(n *Note) {
	text := strings.TrimSpace(n.Text)
	if text == "" {
		f.toaster.Show(f.deps.I18n.T("sticky.copyEmpty"), "", ui.ToastWarning)
		return
	}
	if err := clip.SetClipboardText(text); err != nil {
		f.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("sticky.copyFailed"), err)
		return
	}
	f.err = ""
	f.toaster.Show(f.deps.I18n.T("sticky.copied"), "", ui.ToastSuccess)
}

// toNote 把便签转成笔记：正文直接作为内容，标题取首行。
func (f *Feature) toNote(n *Note) {
	text := strings.TrimSpace(n.Text)
	if text == "" {
		f.err = f.deps.I18n.T("sticky.emptyContent")
		return
	}
	title := firstLine(text)
	if err := handoff.Send("notes", handoff.Payload{Kind: "markdown", Title: title, Text: text}); err != nil {
		f.err = err.Error()
		return
	}
	f.err = ""
	handoff.Navigate("notes")
}

// scheduleSave 排一次延后保存，避免逐字刷盘。
func (f *Feature) scheduleSave() {
	snapshot := f.snapshot()
	f.queued = true
	if f.app == nil {
		f.saveNow()
		f.queued = false
		return
	}
	f.app.PostAfter(saveDebounce, func() {
		f.queued = false
		if f.snapshot() != snapshot {
			f.scheduleSave()
			return
		}
		f.saveNow()
	})
}

// saveNow 立即落盘并刷新快照。
func (f *Feature) saveNow() {
	if err := f.deps.Store.Save(); err != nil {
		f.err = err.Error()
		return
	}
	f.err = ""
	f.saved = f.snapshot()
}

// snapshot 把「会影响落盘的内容」拍成一个字符串，用于判断是否有改动。
// 按 ID 排序，避免置顶/时间变化引起的顺序差异造成假改动。
func (f *Feature) snapshot() string {
	items := f.deps.Store.Items()
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	var b strings.Builder
	for _, n := range items {
		fmt.Fprintf(&b, "%s|%t|%s|%s\n", n.ID, n.Pinned, n.Color, n.Text)
	}
	return b.String()
}

// firstLine 取首行做标题，过长截断。
func firstLine(text string) string {
	line := text
	if idx := strings.IndexByte(text, '\n'); idx >= 0 {
		line = text[:idx]
	}
	line = strings.TrimSpace(strings.TrimLeft(line, "#"))
	if runes := []rune(line); len(runes) > 40 {
		line = string(runes[:40]) + "…"
	}
	return line
}
