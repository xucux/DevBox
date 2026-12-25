package notes

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/kit"
)

// previewLineHeight 是预览正文的行高：比正文字号大一档，读长文不挤。
const previewLineHeight = 24

// dragThreshold 是「拖选」与「点击」的分界：按下后移动超过这么多像素才算拖选，
// 否则松手时按点击处理（打开链接、清空选区）。
const dragThreshold = 3

// codeButtonSize 与 codeButtonPad 是代码块右上角「复制」按钮的占位：
// CodeInset 让代码块右侧留出这么多空白，文字不会钻到按钮底下；按钮再用同样的尺寸定位。
// 尺寸参考 motty：22×22 的静音小按钮，默认灰字不抢代码块的视觉。
const (
	codeButtonSize = 22
	codeButtonPad  = 5
)

// codeCopiedHold 是复制成功后对勾态停留的时长。
const codeCopiedHold = 1500 * time.Millisecond

// previewCodeKey 是代码块按钮的 Key 起点：列表行用的是 0..n，按钮另起一段避免串位。
const previewCodeKey = 1 << 16

// previewView 声明 Markdown 预览。
//
// 渲染交给框架的 ui/markdown：真实表格、行内样式、代码块底色与语法着色、链接命中区、
// 可选中的文本都由它提供，解析与排版缓存归 State，同源同宽重绘不重复排版。
// 滚动交给 ui.Scroll：控件高度取文档高度，State.Offset 恒为 0。
func (f *Feature) previewView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	if strings.TrimSpace(f.draftText()) == "" {
		ui.Paragraph(c, i18n.T("notes.emptyPreview"), 3).FontSize(13).Muted().PadX(f.documentInset()).PadY(22)
		return
	}

	f.md.Source = f.draftText()
	f.md.Style = mdview.Style{
		Size:       15,
		LineHeight: previewLineHeight,
		CodeInset:  codeButtonSize + 2*codeButtonPad,
		Highlight:  kit.HighlightCode,
	}
	f.md.Look = kit.MarkdownLook(*theme)

	area := ui.Scroll(c).Grow(1).FillWidth().PadX(f.documentInset()).PadY(22).Scrollbars()
	state := area.ScrollState()
	// 文章目录点击后挂起的滚动目标：在这一帧声明完滚动区后应用。
	if f.tocScrollPending {
		state.ScrollTo(f.tocScrollY)
		f.tocScrollPending = false
	}
	// 缩略导航拖动挂起的滚动目标，同样在这一帧声明完滚动区后应用。
	if f.miniScrollPending {
		state.ScrollTo(f.miniScrollY)
		f.miniScrollPending = false
	}
	// 文档高度要排版之后才知道，首帧是 0：把滚动区的内容高度抬到上一帧的文档高度，
	// 控件高度同时兜到可视区高度，首帧才不会塌成一条缝（照 ui/textview 的做法）。
	laidOut := f.md.Height()
	state.Content = max(state.Content, laidOut)
	height := max(laidOut, state.Viewport)
	// 记下滚动指标：缩略导航在后面的绘制回调里读这些值画视口框。
	f.previewViewport = state.Viewport
	f.previewContent = height
	f.previewOffset = state.Offset
	area.Children(func() {
		// Stack：预览控件在流内，复制按钮绝对定位叠在代码块右上角。
		// 按钮的坐标取自 State.Codes()——相对文档原点，而文档原点就是 Stack 的内容原点
		// （State.Offset 恒为 0），所以 Left/Top 可以直接用 Bounds。
		ui.Stack(c).FillWidth().Height(height).Children(func() {
			control := mdview.View(c, i18n.T("notes.previewBody"), &f.md).
				FillWidth().Height(height)
			// 点过缩略导航后把键盘焦点还给预览控件（复制/快捷键仍可用）。
			if f.viewMode != viewEdit && f.minimap.focusContent {
				control.RequestFocus()
				f.minimap.focusContent = false
			}
			if control.Shortcut(ui.Primary, "c") {
				if text := f.md.SelectedText(); text != "" {
					c.After(func() { _ = app.SetClipboardText(text) })
				}
			}
			if control.Shortcut(ui.Primary, "a") {
				f.md.Selection = mdview.Selection{Anchor: 0, Focus: f.md.TextLen()}
			}
			for idx, code := range f.md.Codes() {
				f.codeButton(c, idx, code)
			}
		})
	})

	// 高度只有画完这一帧才知道：排版结果和声明时的高度对不上（首帧、可视区还没量过、
	// 窗口变宽变窄）就再要一帧，让滚动区按真实高度排布。排版对同一宽度是确定的，
	// 所以最多再要一帧就收敛，不会一直重绘。
	c.After(func() {
		if f.md.Height() != laidOut || height <= 0 {
			f.validate()
		}
	})
}

// codeButton 在一个代码块的右上角画「复制」按钮。
//
// 参考motty：22×22 静音按钮，默认 MutedForeground 灰字；复制成功后 1.5s
// 变成绿色对勾。绝对定位的元素不占位、画在流内子元素之后、命中优先于它们，
// 所以点按钮不会触发预览区的框选，也不会挡住滚动。
func (f *Feature) codeButton(c ui.C, idx int, code components.MarkdownCode) {
	i18n := f.deps.I18n
	theme := c.Theme()

	icon, label, color := kit.IconActionCopy, i18n.T("notes.copyCode"), theme.MutedForeground
	if f.codeCopiedIdx == idx && time.Since(f.codeCopiedAt) < codeCopiedHold {
		icon, label, color = kit.IconActionCheck, i18n.T("notes.codeCopied"), theme.Success
	}

	cc := c.KeyInt(previewCodeKey + idx)
	button := ui.Row(cc).Size(codeButtonSize, codeButtonSize).Radius(6).Items(ui.Center).
		Hit(ui.ID(cc), label).
		Hover(ui.Look{}.Background(theme.Hover)).
		Absolute().
		Top(code.Bounds.Y + codeButtonPad).
		Left(code.Bounds.X + code.Bounds.Width - codeButtonSize - codeButtonPad)
	if button.Clicked() {
		f.copyCode(code.Text)
		f.codeCopiedIdx = idx
		f.codeCopiedAt = time.Now()
		// 对勾态到期要退回默认：排一次唤醒重绘。
		if f.application != nil {
			f.application.PostAfter(codeCopiedHold, f.validate)
		}
	}
	button.Children(func() {
		ui.Icon(cc, icon).Size(15, 15).Color(color)
	})
}

// copyCode 把代码块原文放进剪贴板，并弹一条 Toast。
func (f *Feature) copyCode(text string) {
	if text == "" {
		return
	}
	if err := app.SetClipboardText(text); err != nil {
		f.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("notes.copyFailed"), err)
		return
	}
	f.toaster.Show(f.deps.I18n.T("notes.codeCopied"), "", ui.ToastSuccess)
	f.validate()
}

// mdPointer 处理预览区的指针：主键拖动框选，单击链接打开，单击空白清空选区。
//
// 事件目标既可能是控件本身，也可能是某个链接的命中区——LinkIndex 把后者换回链接序号。
func (f *Feature) mdPointer(event gfx.PointerEvent) gfx.EventResult {
	at := gfx.Point{X: event.X, Y: event.Y}
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		offset, ok := f.md.OffsetAt(at)
		if !ok {
			return gfx.EventResult{}
		}
		f.md.Selection = mdview.Selection{Anchor: offset, Focus: offset}
		f.mdDragging, f.mdMoved = true, false
		f.mdDownX, f.mdDownY = event.X, event.Y
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerMove:
		if !f.mdDragging {
			return gfx.EventResult{}
		}
		if !f.mdMoved && math.Abs(float64(event.X-f.mdDownX)) < dragThreshold &&
			math.Abs(float64(event.Y-f.mdDownY)) < dragThreshold {
			return gfx.EventResult{Handled: true}
		}
		f.mdMoved = true
		if offset, ok := f.md.OffsetAt(at); ok {
			f.md.Selection.Focus = offset
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerUp:
		if !f.mdDragging {
			return gfx.EventResult{}
		}
		f.mdDragging = false
		if f.mdMoved {
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		// 没拖动就是一次点击：先清掉选区，落在链接上再打开它。
		f.md.Selection = mdview.Selection{}
		if index, ok := f.md.LinkIndex(event.Target); ok {
			f.openLink(f.md.Link(index))
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

// openLink 用系统默认程序打开链接；只放行 http/https/mailto（框架侧同样会校验）。
func (f *Feature) openLink(link string) {
	if link == "" {
		return
	}
	if err := app.OpenURL(link); err != nil {
		f.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("notes.openLinkFailed"), err)
	}
}

// clearSelection 清掉预览选区。
//
// 选区偏移是「渲染后文本」的字节偏移，换一篇笔记或从编辑切回预览后不再有意义。
func (f *Feature) clearSelection() {
	f.md.Selection = mdview.Selection{}
	f.mdDragging, f.mdMoved = false, false
}
