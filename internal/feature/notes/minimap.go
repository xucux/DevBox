package notes

import (
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 缩略导航的尺寸与内边距（像素）：浮在内容区右上角，不占布局空间。
const (
	minimapWidth  = 96
	minimapHeight = 200
	minimapTop    = 10
	minimapRight  = 10
	minimapPad    = 8
	minimapRadius = 10
)

// 缩略图里一行的样式分类，决定细条的颜色与粗细。
const (
	miniBlank = iota
	miniNormal
	miniHeadingStrong
	miniHeading
	miniCode
	miniFence
	miniQuote
	miniList
	miniRule
)

// miniSourceLine 是一条源码逻辑行（不含换行）的缩略信息。
type miniSourceLine struct {
	start, end int // 在源码里的字节范围
	cols       int // 整行显示列宽（CJK 记 2）
	indent     int // 正文起点缩进列宽
	kind       int
}

// miniSourceCache 按草稿字符串缓存逻辑行，避免每帧重新切行。
type miniSourceCache struct {
	text    string
	lines   []miniSourceLine
	maxCols int
	valid   bool
}

// minimapState 是缩略导航的会话状态：只在窗口线程读写。
type minimapState struct {
	handlers ui.Handlers
	dragging bool
	// grab 是按住视口框时，指针在框内的文档偏移（像素）。
	grab float32
	// 上一帧画出的内区与滚动指标：指针事件按它换算目标滚动位置。
	inner    gfx.Rect
	offset   float32
	viewport float32
	content  float32
	ready    bool
	// focusContent 表示指针刚点过缩略导航：下一帧把键盘焦点还给正文控件，
	// 免得点完缩略图就敲不了字（或预览快捷键失效）。
	focusContent bool
}

// minimapView 在内容区右上角声明缩略透明导航。
//
// 用 ui.Control 自绘：半透明圆角底 + 整篇笔记的缩略行条 + 当前视口方框。
// 点击/拖动/滚轮都换算成当前视图（编辑或预览）的滚动偏移。
func (f *Feature) minimapView(c ui.C) {
	if f.active == "" || f.err != "" || strings.TrimSpace(f.draftText()) == "" {
		f.minimap.ready = false
		return
	}
	label := f.deps.I18n.T("notes.minimap")
	ui.Control(c, label, &f.minimap.handlers).
		Absolute().Top(minimapTop).Right(minimapRight).
		Size(minimapWidth, minimapHeight).
		Tooltip(f.deps.I18n.T("notes.minimapHint")).
		Draw(f.minimapDraw)
}

// minimapDraw 画整块缩略导航：底板、行条与视口框。
func (f *Feature) minimapDraw(d *ui.DrawContext) {
	if d.Canvas == nil || d.Rect.Width <= 0 || d.Rect.Height <= 0 {
		return
	}
	m := &f.minimap
	theme := d.Theme
	canvas := d.Canvas
	rect := d.Rect
	inner := gfx.Rect{
		X:      rect.X + minimapPad,
		Y:      rect.Y + minimapPad,
		Width:  rect.Width - 2*minimapPad,
		Height: rect.Height - 2*minimapPad,
	}
	m.inner = inner

	hovered := d.State.Hovered || m.dragging
	bgAlpha, borderAlpha := float32(0.66), float32(0.5)
	if hovered {
		bgAlpha, borderAlpha = 0.86, 0.85
	}
	canvas.Rounded(rect, minimapRadius, d.Fade(theme.Muted.WithAlpha(bgAlpha)))
	canvas.RoundedBorder(rect, minimapRadius, 1, d.Fade(theme.Border.WithAlpha(borderAlpha)), gfx.Color{})

	canvas.Clip(inner)
	defer canvas.Unclip()

	text := f.draftText()
	lines := f.miniSourceLines(text)
	if f.viewMode == viewEdit {
		f.drawMiniEditor(d, inner, text, lines, hovered)
	} else {
		f.drawMiniPreview(d, inner, lines, hovered)
	}
	f.drawMiniViewport(d, inner, hovered)
}

// drawMiniEditor 按编辑器的视觉行画缩略条，并用 TextareaLayout 的滚动状态标视口。
func (f *Feature) drawMiniEditor(d *ui.DrawContext, inner gfx.Rect, text string, lines []miniSourceLine, hovered bool) {
	m := &f.minimap
	s := f.cur()
	if s == nil {
		m.ready = false
		return
	}
	layout := s.field.GetArea()
	if layout == nil || !layout.Painted || len(layout.Rows) == 0 || layout.LineHeight <= 0 {
		m.ready = false
		return
	}
	content := float32(len(layout.Rows)) * layout.LineHeight
	viewport := layout.Content.Height
	if content <= 0 || viewport <= 0 {
		m.ready = false
		return
	}
	offset := clampFloat(layout.Scroll, 0, max(0, content-viewport))
	m.offset, m.viewport, m.content, m.ready = offset, viewport, content, true

	maxCols := max(1, f.miniSrc.maxCols)
	scale := inner.Height / content
	li := 0
	for i, row := range layout.Rows {
		start, end := max(row.Start, 0), min(row.End, len(text))
		if start > end {
			continue
		}
		// 视觉行序号单调递增，逻辑行游标只需向前走。
		for li < len(lines) && lines[li].end < start {
			li++
		}
		raw := strings.TrimSuffix(text[start:end], "\r")
		if strings.TrimSpace(raw) == "" {
			continue
		}
		kind, indent := miniNormal, 0
		if li < len(lines) && lines[li].start <= start && start <= lines[li].end {
			kind = lines[li].kind
			// 折行续行从最左起画，只有行首那一段保留缩进。
			if start == lines[li].start {
				indent = lines[li].indent
			}
		}
		cols := displayCols(raw)
		center := inner.Y + (float32(i)+0.5)*layout.LineHeight*scale
		rowH := layout.LineHeight * scale
		barH := miniBarHeight(kind, rowH)
		r, ok := miniBarRect(inner, cols, indent, maxCols, center, barH)
		if !ok {
			continue
		}
		drawMiniBar(d, r, barH, kind, hovered)
	}
}

// drawMiniPreview 按 Markdown 已排版块的垂直范围画缩略条（反映图片/代码块/表格的真实高度），
// 滚动指标取 previewView 声明时记下的值。
func (f *Feature) drawMiniPreview(d *ui.DrawContext, inner gfx.Rect, lines []miniSourceLine, hovered bool) {
	m := &f.minimap
	content, viewport := f.previewContent, f.previewViewport
	if content <= 0 || viewport <= 0 {
		m.ready = false
		return
	}
	offset := clampFloat(f.previewOffset, 0, max(0, content-viewport))
	m.offset, m.viewport, m.content, m.ready = offset, viewport, content, true

	anchors := f.md.View.Anchors()
	if len(anchors) == 0 || len(lines) == 0 {
		return
	}
	maxCols := max(1, f.miniSrc.maxCols)
	scale := inner.Height / content
	li := 0
	for _, block := range anchors {
		if block.End < block.Start || block.Bottom <= block.Top {
			continue
		}
		for li < len(lines) && lines[li].end <= block.Start {
			li++
		}
		first := li
		for li < len(lines) && lines[li].start < block.End {
			li++
		}
		blockLines := lines[first:li]
		visible := 0
		for _, ln := range blockLines {
			if ln.kind != miniBlank {
				visible++
			}
		}
		if visible == 0 {
			continue
		}
		blockH := block.Bottom - block.Top
		rowH := blockH / float32(visible) * scale
		k := 0
		for _, ln := range blockLines {
			if ln.kind == miniBlank {
				continue
			}
			docY := block.Top + blockH*(float32(k)+0.5)/float32(visible)
			k++
			center := inner.Y + docY*scale
			barH := miniBarHeight(ln.kind, rowH)
			r, ok := miniBarRect(inner, ln.cols, ln.indent, maxCols, center, barH)
			if !ok {
				continue
			}
			drawMiniBar(d, r, barH, ln.kind, hovered)
		}
	}
}

// drawMiniViewport 画当前视口所在的半透明方框。
func (f *Feature) drawMiniViewport(d *ui.DrawContext, inner gfx.Rect, hovered bool) {
	m := &f.minimap
	if m.content <= 0 || m.viewport <= 0 || inner.Height <= 0 {
		return
	}
	y0 := inner.Y + clampFloat(m.offset/m.content, 0, 1)*inner.Height
	y1 := inner.Y + clampFloat((m.offset+m.viewport)/m.content, 0, 1)*inner.Height
	const minH = 10
	if h := y1 - y0; h < minH {
		mid := (y0 + y1) / 2
		y0, y1 = mid-minH/2, mid+minH/2
		if y0 < inner.Y {
			y1 += inner.Y - y0
			y0 = inner.Y
		}
		if y1 > inner.Y+inner.Height {
			y0 -= y1 - (inner.Y + inner.Height)
			y1 = inner.Y + inner.Height
			if y0 < inner.Y {
				y0 = inner.Y
			}
		}
	}
	r := gfx.Rect{X: inner.X, Y: y0, Width: inner.Width, Height: y1 - y0}
	fillA, borderA := float32(0.08), float32(0.34)
	if hovered {
		fillA, borderA = 0.16, 0.62
	}
	theme := d.Theme
	d.Canvas.Rounded(r, 3, d.Fade(theme.Primary.WithAlpha(fillA)))
	d.Canvas.RoundedBorder(r, 3, 1, d.Fade(theme.Primary.WithAlpha(borderA)), gfx.Color{})
}

// drawMiniBar 画一条缩略行条。
func drawMiniBar(d *ui.DrawContext, r gfx.Rect, barH float32, kind int, hovered bool) {
	radius := min(barH/2, 1.5)
	d.Canvas.Rounded(r, radius, d.Fade(miniKindColor(d.Theme, kind, hovered)))
}

// miniKindColor 返回各类行的颜色：标题用主色、代码块偏绿、正文用低透明度前景。
func miniKindColor(theme *gfx.Theme, kind int, hovered bool) gfx.Color {
	pick := func(idle, hot float32) float32 {
		if hovered {
			return hot
		}
		return idle
	}
	switch kind {
	case miniHeadingStrong:
		return theme.Primary.WithAlpha(pick(0.82, 0.95))
	case miniHeading:
		return theme.Foreground.WithAlpha(pick(0.62, 0.82))
	case miniCode:
		return theme.Success.WithAlpha(pick(0.48, 0.7))
	case miniFence:
		return theme.MutedForeground.WithAlpha(pick(0.4, 0.58))
	case miniQuote:
		return theme.MutedForeground.WithAlpha(pick(0.55, 0.75))
	case miniList:
		return theme.Foreground.WithAlpha(pick(0.46, 0.66))
	case miniRule:
		return theme.Border.WithAlpha(pick(0.85, 1))
	default:
		return theme.Foreground.WithAlpha(pick(0.36, 0.55))
	}
}

// miniBarHeight 按行槽高度决定细条粗细：标题更醒目，正文最多 2px。
func miniBarHeight(kind int, rowH float32) float32 {
	switch kind {
	case miniHeadingStrong:
		return clampFloat(rowH*0.62, 2, 3)
	case miniHeading:
		return clampFloat(rowH*0.58, 1.5, 2.5)
	case miniRule:
		return 1
	default:
		return clampFloat(rowH*0.5, 1, 2)
	}
}

// miniBarRect 把列宽/缩进换算成内区里的细条矩形。
func miniBarRect(inner gfx.Rect, cols, indent, maxCols int, center, barH float32) (gfx.Rect, bool) {
	if cols <= 0 || maxCols <= 0 {
		return gfx.Rect{}, false
	}
	indent = min(indent, cols-1)
	xFrac := clampFloat(float32(indent)/float32(maxCols), 0, 1)
	wFrac := float32(cols-indent) / float32(maxCols)
	x := inner.X + xFrac*inner.Width
	w := wFrac * inner.Width
	if w < 2 {
		w = 2
	}
	if x+w > inner.X+inner.Width {
		w = inner.X + inner.Width - x
	}
	if w < 1 {
		return gfx.Rect{}, false
	}
	return gfx.Rect{X: x, Y: center - barH/2, Width: w, Height: barH}, true
}

// miniSourceLines 返回按草稿缓存的源码逻辑行（文本没变就直接复用）。
func (f *Feature) miniSourceLines(text string) []miniSourceLine {
	if f.miniSrc.valid && f.miniSrc.text == text {
		return f.miniSrc.lines
	}
	lines := make([]miniSourceLine, 0, strings.Count(text, "\n")+1)
	maxCols := 0
	fenceChar, fenceLen := byte(0), 0
	for off := 0; off <= len(text); {
		end := strings.IndexByte(text[off:], '\n')
		next := len(text) + 1
		if end >= 0 {
			end += off
			next = end + 1
		} else {
			end = len(text)
		}
		raw := strings.TrimSuffix(text[off:end], "\r")
		trimmed := strings.TrimLeft(raw, " \t")
		lead := len(raw) - len(trimmed)
		indent := displayCols(raw[:lead])
		cols := displayCols(raw)
		kind := miniNormal
		if fenceChar != 0 {
			if fenceClose(trimmed, fenceChar, fenceLen) {
				kind = miniFence
				fenceChar, fenceLen = 0, 0
			} else {
				kind = miniCode
			}
		} else if strings.TrimSpace(raw) == "" {
			kind = miniBlank
		} else if c, n := fenceOpen(trimmed); n > 0 {
			kind = miniFence
			fenceChar, fenceLen = c, n
		} else if level, _, ok := atxHeading(trimmed); ok {
			if level <= 2 {
				kind = miniHeadingStrong
			} else {
				kind = miniHeading
			}
		} else if isMiniRule(trimmed) {
			kind = miniRule
		} else if strings.HasPrefix(trimmed, ">") {
			kind = miniQuote
			indent += quoteMarkerCols(trimmed)
		} else if prefix := listMarkerCols(trimmed); prefix > 0 {
			kind = miniList
			indent += prefix
		}
		lines = append(lines, miniSourceLine{
			start:  off,
			end:    off + len(raw),
			cols:   cols,
			indent: min(indent, max(cols-1, 0)),
			kind:   kind,
		})
		if cols > maxCols {
			maxCols = cols
		}
		off = next
	}
	f.miniSrc = miniSourceCache{text: text, lines: lines, maxCols: maxCols, valid: true}
	return lines
}

// isMiniRule 识别分隔线：同一字符（-、*、_）至少 3 个，中间可夹空白。
func isMiniRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	ch := trimmed[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	n := 0
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case ch:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// quoteMarkerCols 是引用标记 "> " 的显示列宽。
func quoteMarkerCols(trimmed string) int {
	if len(trimmed) >= 2 && trimmed[1] == ' ' {
		return 2
	}
	return 1
}

// listMarkerCols 返回列表标记（"- "、"1. " 等）的显示列宽；不是列表行返回 0。
func listMarkerCols(trimmed string) int {
	if len(trimmed) >= 2 &&
		(trimmed[0] == '-' || trimmed[0] == '*' || trimmed[0] == '+') &&
		(trimmed[1] == ' ' || trimmed[1] == '\t') {
		return 2
	}
	i := 0
	for i < len(trimmed) && i < 9 && trimmed[i] >= '0' && trimmed[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(trimmed) && (trimmed[i] == '.' || trimmed[i] == ')') &&
		(trimmed[i+1] == ' ' || trimmed[i+1] == '\t') {
		return i + 2
	}
	return 0
}

// displayCols 估算字符串的显示列宽：CJK/全角记 2，tab 记 4，其余记 1。
func displayCols(s string) int {
	cols := 0
	for _, r := range s {
		switch {
		case r == '\t':
			cols += 4
		case r > 0x7F && wideRune(r):
			cols += 2
		default:
			cols++
		}
	}
	return cols
}

// wideRune 判断东亚全角/宽字符。
func wideRune(r rune) bool {
	return r >= 0x1100 && (r <= 0x115F ||
		r == 0x2329 || r == 0x232A ||
		(r >= 0x2E80 && r <= 0xA4CF && r != 0x303F) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE30 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) ||
		(r >= 0x20000 && r <= 0x3FFFD))
}

func clampFloat(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// minimapPointer 处理缩略导航的指针：点选/拖动视口框都写回当前视图的滚动位置。
func (f *Feature) minimapPointer(event gfx.PointerEvent) gfx.EventResult {
	m := &f.minimap
	if !m.ready || m.inner.Width <= 0 || m.inner.Height <= 0 || m.content <= 0 {
		return gfx.EventResult{}
	}
	docYAt := func(y float32) float32 {
		return clampFloat((y-m.inner.Y)/m.inner.Height, 0, 1) * m.content
	}
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		if event.X < m.inner.X || event.X > m.inner.X+m.inner.Width ||
			event.Y < m.inner.Y || event.Y > m.inner.Y+m.inner.Height {
			return gfx.EventResult{}
		}
		m.dragging = true
		// 指针按下会把焦点交给自绘控件：下一帧还给正文（编辑或预览）。
		m.focusContent = true
		docY := docYAt(event.Y)
		if docY >= m.offset && docY <= m.offset+m.viewport {
			m.grab = docY - m.offset
		} else {
			m.grab = m.viewport / 2
			f.minimapScrollTo(docY - m.grab)
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerMove:
		if !m.dragging {
			return gfx.EventResult{}
		}
		f.minimapScrollTo(docYAt(event.Y) - m.grab)
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerUp:
		if !m.dragging {
			return gfx.EventResult{}
		}
		m.dragging = false
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

// minimapScroll 让滚轮停在缩略图上时也能滚动正文。
func (f *Feature) minimapScroll(event gfx.ScrollEvent) gfx.EventResult {
	if event.DeltaY == 0 || !f.minimap.ready {
		return gfx.EventResult{}
	}
	f.minimapScrollTo(f.minimap.offset + event.DeltaY)
	return gfx.EventResult{Handled: true, Repaint: true}
}

// minimapScrollTo 把当前视图滚动到 y（内容像素），按模式写回编辑器或预览。
func (f *Feature) minimapScrollTo(y float32) {
	m := &f.minimap
	y = clampFloat(y, 0, max(0, m.content-m.viewport))
	if y == m.offset {
		return
	}
	if f.viewMode == viewEdit {
		s := f.cur()
		if s == nil {
			return
		}
		layout := s.field.GetArea()
		if layout == nil || !layout.Painted {
			return
		}
		layout.ScrollBy(y - layout.Scroll)
	} else {
		f.miniScrollPending = true
		f.miniScrollY = y
	}
	m.offset = y
	f.validate()
}
