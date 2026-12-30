package tools

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 图片裁剪弹窗：在源图上框选导出区域，支持比例锁定、8 向拖拽与精确输入。
// 非破坏式：确认前不改工具状态；确认时把选区（源图像素）记回 imgEditState，
// 由「生成预览」把「裁剪 → 缩放 → 编码」一次完成。

const (
	cropViewW      = 480
	cropViewH      = 380
	cropPad        = 8
	cropMinPx      = 16 // 选区最小边长（源图像素）
	cropHandleHit  = 9  // 手柄命中半径（视口像素）
	cropHandleDraw = 4  // 手柄绘制半边长（视口像素）
)

// 比例选项下标。
const (
	cropAspectFree = iota
	cropAspectOriginal
	cropAspect11
	cropAspect43
	cropAspect34
	cropAspect169
	cropAspect916
)

var cropAspectChoices = []int{
	cropAspectFree, cropAspectOriginal, cropAspect11,
	cropAspect43, cropAspect34, cropAspect169, cropAspect916,
}

// cropAspectKey 返回比例选项的 i18n 键。
func cropAspectKey(aspect int) string {
	switch aspect {
	case cropAspectOriginal:
		return "tools.imgedit.cropAspectOriginal"
	case cropAspect11:
		return "tools.imgedit.cropAspect11"
	case cropAspect43:
		return "tools.imgedit.cropAspect43"
	case cropAspect34:
		return "tools.imgedit.cropAspect34"
	case cropAspect169:
		return "tools.imgedit.cropAspect169"
	case cropAspect916:
		return "tools.imgedit.cropAspect916"
	}
	return "tools.imgedit.cropAspectFree"
}

// cropAspectRatio 返回比例 w/h；free 或无效返回 false。
func cropAspectRatio(aspect, srcW, srcH int) (float64, bool) {
	switch aspect {
	case cropAspectOriginal:
		if srcW > 0 && srcH > 0 {
			return float64(srcW) / float64(srcH), true
		}
	case cropAspect11:
		return 1, true
	case cropAspect43:
		return 4.0 / 3.0, true
	case cropAspect34:
		return 3.0 / 4.0, true
	case cropAspect169:
		return 16.0 / 9.0, true
	case cropAspect916:
		return 9.0 / 16.0, true
	}
	return 0, false
}

// 拖拽手柄：四角 + 四边。
const (
	cropHandleNW = iota
	cropHandleN
	cropHandleNE
	cropHandleW
	cropHandleE
	cropHandleSW
	cropHandleS
	cropHandleSE
)

// 拖拽模式。
const (
	cropDragNone = iota
	cropDragMove
	cropDragResize
	cropDragNew
)

// 字段下标。
const (
	cropFieldX = iota
	cropFieldY
	cropFieldW
	cropFieldH
)

// cropRect 是源图像素坐标下的选区（X/Y 为左上角）。
type cropRect struct{ X, Y, W, H int }

// imgCropDialog 是裁剪弹窗状态（只在一个 Feature 的 imgEditState 里存活）。
type imgCropDialog struct {
	open       bool
	srcW, srcH int
	x, y       int
	w, h       int
	aspect     int

	xText, yText, wText, hText string

	dragKind   int
	dragHandle int
	dragX      float32 // 按下时的视口坐标
	dragY      float32
	dragBase   cropRect
	newStartX  float64 // 新建选区起点（源图坐标）
	newStartY  float64

	handlers ui.Handlers
	viewRect gfx.Rect // 最近一次绘制的视口矩形
	imgRect  gfx.Rect // 整图在视口里的显示矩形
	cropView gfx.Rect // 选区在视口里的显示矩形
	scale    float64  // 视口像素 / 源图像素
}

// rect 返回当前选区。
func (d *imgCropDialog) rect() cropRect {
	return cropRect{X: d.x, Y: d.y, W: d.w, H: d.h}
}

func (d *imgCropDialog) setRect(r cropRect) {
	d.x, d.y, d.w, d.h = r.X, r.Y, r.W, r.H
}

// minSide 返回当前图片允许的最小选区边长。
func (d *imgCropDialog) minSide() int {
	return max(min(cropMinPx, d.srcW, d.srcH), 1)
}

// lockedRatio 返回当前锁定的宽高比；自由比例返回 false。
func (d *imgCropDialog) lockedRatio() (float64, bool) {
	return cropAspectRatio(d.aspect, d.srcW, d.srcH)
}

// syncTexts 把选区写回四个输入框。
func (d *imgCropDialog) syncTexts() {
	d.xText = strconv.Itoa(d.x)
	d.yText = strconv.Itoa(d.y)
	d.wText = strconv.Itoa(d.w)
	d.hText = strconv.Itoa(d.h)
}

// resetSelection 把选区恢复为整图，比例恢复自由。
func (d *imgCropDialog) resetSelection() {
	d.aspect = cropAspectFree
	d.setRect(clampCropRect(cropRect{X: 0, Y: 0, W: d.srcW, H: d.srcH}, d.srcW, d.srcH, d.minSide()))
	d.syncTexts()
}

// onAspectChanged 在选择新比例后把当前选区调整成同比例（以当前框中心为锚）。
func (d *imgCropDialog) onAspectChanged() {
	ratio, ok := d.lockedRatio()
	if !ok {
		return
	}
	cur := clampCropRect(d.rect(), d.srcW, d.srcH, d.minSide())
	cx := float64(cur.X) + float64(cur.W)/2
	cy := float64(cur.Y) + float64(cur.H)/2
	w := math.Min(float64(cur.W), float64(d.srcW))
	h := w / ratio
	if h > float64(cur.H) || h > float64(d.srcH) {
		h = math.Min(float64(cur.H), float64(d.srcH))
		w = h * ratio
	}
	if w > float64(d.srcW) {
		w = float64(d.srcW)
		h = w / ratio
	}
	next := cropRect{
		X: int(math.Round(cx - w/2)),
		Y: int(math.Round(cy - h/2)),
		W: max(int(math.Round(w)), 1),
		H: max(int(math.Round(h)), 1),
	}
	d.setRect(clampCropRect(next, d.srcW, d.srcH, d.minSide()))
	d.syncTexts()
}

// applyTextField 把某个输入框的文本应用为选区；文本非法时保持选区不变。
func (d *imgCropDialog) applyTextField(field int) bool {
	raw := ""
	switch field {
	case cropFieldX:
		raw = d.xText
	case cropFieldY:
		raw = d.yText
	case cropFieldW:
		raw = d.wText
	case cropFieldH:
		raw = d.hText
	}
	val, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	cur := clampCropRect(d.rect(), d.srcW, d.srcH, d.minSide())
	next := cur
	ratio, locked := d.lockedRatio()
	switch field {
	case cropFieldX:
		next.X = val
	case cropFieldY:
		next.Y = val
	case cropFieldW:
		w := max(val, 1)
		if locked {
			// 锁定比例时先按原图能容纳的最大尺寸夹住，避免后续 clamp 破坏比例。
			w = min(w, max(min(d.srcW, int(math.Floor(float64(d.srcH)*ratio))), 1))
			next.W = w
			next.H = max(int(math.Round(float64(w)/ratio)), 1)
		} else {
			next.W = w
		}
	case cropFieldH:
		h := max(val, 1)
		if locked {
			h = min(h, max(min(d.srcH, int(math.Floor(float64(d.srcW)/ratio))), 1))
			next.H = h
			next.W = max(min(int(math.Round(float64(h)*ratio)), d.srcW), 1)
		} else {
			next.H = h
		}
	}
	next = clampCropRect(next, d.srcW, d.srcH, d.minSide())
	d.setRect(next)
	// 当前输入框：用户原文恰好等于最终值就保留，避免打断输入；其余字段全部回写规范值。
	values := [4]string{strconv.Itoa(d.x), strconv.Itoa(d.y), strconv.Itoa(d.w), strconv.Itoa(d.h)}
	targets := [4]*string{&d.xText, &d.yText, &d.wText, &d.hText}
	for i := range targets {
		if i == field && strings.TrimSpace(raw) == values[i] {
			continue
		}
		*targets[i] = values[i]
	}
	return true
}

// clampCropRect 把选区夹进图片内并保证不小于最小边长。
func clampCropRect(r cropRect, imgW, imgH, minSide int) cropRect {
	if imgW < 1 {
		imgW = 1
	}
	if imgH < 1 {
		imgH = 1
	}
	minW := min(max(minSide, 1), imgW)
	minH := min(max(minSide, 1), imgH)
	if r.W < minW {
		r.W = minW
	}
	if r.H < minH {
		r.H = minH
	}
	if r.W > imgW {
		r.W = imgW
	}
	if r.H > imgH {
		r.H = imgH
	}
	if r.X > imgW-r.W {
		r.X = imgW - r.W
	}
	if r.Y > imgH-r.H {
		r.Y = imgH - r.H
	}
	if r.X < 0 {
		r.X = 0
	}
	if r.Y < 0 {
		r.Y = 0
	}
	return r
}

// cropResize 按手柄拖动计算新选区。px/py 为鼠标在源图坐标下的位置；
// locked 时按 ratio = w/h 保持比例，并始终夹在图片内。
func cropResize(base cropRect, handle int, px, py float64, ratio float64, locked bool, imgW, imgH, minSide int) cropRect {
	west := handle == cropHandleNW || handle == cropHandleW || handle == cropHandleSW
	east := handle == cropHandleNE || handle == cropHandleE || handle == cropHandleSE
	north := handle == cropHandleNW || handle == cropHandleN || handle == cropHandleNE
	south := handle == cropHandleSW || handle == cropHandleS || handle == cropHandleSE
	minS := float64(max(min(minSide, min(imgW, imgH)), 1))

	if locked && ratio > 0 {
		switch {
		case west || east:
			if !north && !south {
				// 左右边手柄：垂直方向中心保持，按比例推宽/高。
				anchorX := float64(base.X + base.W)
				dirX := -1.0
				if east {
					anchorX = float64(base.X)
					dirX = 1
				}
				rawW := math.Max((px-anchorX)*dirX, 0)
				w := math.Max(rawW, minS*math.Max(ratio, 1))
				maxW := math.Max(float64(imgW)-anchorX, 0)
				if dirX < 0 {
					maxW = math.Max(anchorX, 0)
				}
				maxW = math.Min(maxW, float64(imgH)*ratio)
				w = math.Min(w, maxW)
				h := w / ratio
				x := anchorX
				if dirX < 0 {
					x = anchorX - w
				}
				cy := float64(base.Y) + float64(base.H)/2
				y := clampFloat64(cy-h/2, 0, math.Max(float64(imgH)-h, 0))
				return clampCropRect(roundRect(x, y, w, h), imgW, imgH, minSide)
			}
			// 角手柄：对角为锚点，取较大的同比例尺寸（跟手）。
			anchorX, anchorY := float64(base.X), float64(base.Y)
			dirX, dirY := 1.0, 1.0
			switch handle {
			case cropHandleNW:
				anchorX, anchorY = float64(base.X+base.W), float64(base.Y+base.H)
				dirX, dirY = -1, -1
			case cropHandleNE:
				anchorX, anchorY = float64(base.X), float64(base.Y+base.H)
				dirX, dirY = 1, -1
			case cropHandleSW:
				anchorX, anchorY = float64(base.X+base.W), float64(base.Y)
				dirX, dirY = -1, 1
			}
			rawW := math.Max((px-anchorX)*dirX, 0)
			rawH := math.Max((py-anchorY)*dirY, 0)
			w := math.Max(math.Max(rawW, rawH*ratio), minS*math.Max(1, ratio))
			maxW := math.Max(float64(imgW)-anchorX, 0)
			if dirX < 0 {
				maxW = math.Max(anchorX, 0)
			}
			maxH := math.Max(float64(imgH)-anchorY, 0)
			if dirY < 0 {
				maxH = math.Max(anchorY, 0)
			}
			w = math.Min(w, math.Min(maxW, maxH*ratio))
			h := w / ratio
			x := anchorX
			if dirX < 0 {
				x = anchorX - w
			}
			y := anchorY
			if dirY < 0 {
				y = anchorY - h
			}
			return clampCropRect(roundRect(x, y, w, h), imgW, imgH, minSide)
		default:
			// 上下边手柄：水平中心保持，按比例推高/宽。
			anchorY := float64(base.Y + base.H)
			dirY := -1.0
			if south {
				anchorY = float64(base.Y)
				dirY = 1
			}
			rawH := math.Max((py-anchorY)*dirY, 0)
			h := math.Max(rawH, minS*math.Max(1/ratio, 1))
			maxH := math.Max(float64(imgH)-anchorY, 0)
			if dirY < 0 {
				maxH = math.Max(anchorY, 0)
			}
			maxH = math.Min(maxH, float64(imgW)/ratio)
			h = math.Min(h, maxH)
			w := h * ratio
			y := anchorY
			if dirY < 0 {
				y = anchorY - h
			}
			cx := float64(base.X) + float64(base.W)/2
			x := clampFloat64(cx-w/2, 0, math.Max(float64(imgW)-w, 0))
			return clampCropRect(roundRect(x, y, w, h), imgW, imgH, minSide)
		}
	}

	// 自由比例：只移动被拖的边，另一维保持；越界/过小夹到合法范围。
	left := float64(base.X)
	right := float64(base.X + base.W)
	top := float64(base.Y)
	bottom := float64(base.Y + base.H)
	if west {
		left = clampFloat64(px, 0, right-minS)
	} else if east {
		right = clampFloat64(px, left+minS, float64(imgW))
	}
	if north {
		top = clampFloat64(py, 0, bottom-minS)
	} else if south {
		bottom = clampFloat64(py, top+minS, float64(imgH))
	}
	return clampCropRect(roundRect(left, top, math.Max(right-left, minS), math.Max(bottom-top, minS)), imgW, imgH, minSide)
}

// cropNewRect 由「框外拖动」拉出新选区：start 为起点，cur 为当前点（均为源图坐标）。
func cropNewRect(startX, startY, curX, curY, ratio float64, locked bool, imgW, imgH, minSide int) cropRect {
	minS := float64(max(min(minSide, min(imgW, imgH)), 1))
	dirX := 1.0
	if curX < startX {
		dirX = -1
	}
	dirY := 1.0
	if curY < startY {
		dirY = -1
	}
	if locked && ratio > 0 {
		rawW := math.Abs(curX - startX)
		rawH := math.Abs(curY - startY)
		w := math.Max(math.Max(rawW, rawH*ratio), minS*math.Max(1, ratio))
		maxW := math.Max(float64(imgW)-startX, 0)
		if dirX < 0 {
			maxW = math.Max(startX, 0)
		}
		maxH := math.Max(float64(imgH)-startY, 0)
		if dirY < 0 {
			maxH = math.Max(startY, 0)
		}
		w = math.Min(w, math.Min(maxW, maxH*ratio))
		h := w / ratio
		x := startX
		if dirX < 0 {
			x = startX - w
		}
		y := startY
		if dirY < 0 {
			y = startY - h
		}
		return clampCropRect(roundRect(x, y, w, h), imgW, imgH, minSide)
	}
	left := math.Min(startX, curX)
	right := math.Max(startX, curX)
	top := math.Min(startY, curY)
	bottom := math.Max(startY, curY)
	return clampCropRect(roundRect(left, top, math.Max(right-left, minS), math.Max(bottom-top, minS)), imgW, imgH, minSide)
}

// roundRect 把浮点选区四舍五入成整数像素。
func roundRect(x, y, w, h float64) cropRect {
	return cropRect{
		X: int(math.Round(x)),
		Y: int(math.Round(y)),
		W: max(int(math.Round(w)), 1),
		H: max(int(math.Round(h)), 1),
	}
}

func clampFloat64(v, lo, hi float64) float64 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// handlePoint 返回第 i 个手柄在视口里的坐标。
func cropHandlePoint(r gfx.Rect, i int) (float32, float32) {
	mx := r.X + r.Width/2
	my := r.Y + r.Height/2
	switch i {
	case cropHandleNW:
		return r.X, r.Y
	case cropHandleN:
		return mx, r.Y
	case cropHandleNE:
		return r.X + r.Width, r.Y
	case cropHandleW:
		return r.X, my
	case cropHandleE:
		return r.X + r.Width, my
	case cropHandleSW:
		return r.X, r.Y + r.Height
	case cropHandleS:
		return mx, r.Y + r.Height
	case cropHandleSE:
		return r.X + r.Width, r.Y + r.Height
	}
	return mx, my
}

// handleAt 返回视口坐标命中的手柄下标；未命中返回 -1。
func (d *imgCropDialog) handleAt(vx, vy float32) int {
	best, bestDist := -1, float32(cropHandleHit*cropHandleHit*2+1)
	for i := 0; i < 8; i++ {
		hx, hy := cropHandlePoint(d.cropView, i)
		dx, dy := vx-hx, vy-hy
		if dx > -cropHandleHit && dx < cropHandleHit && dy > -cropHandleHit && dy < cropHandleHit {
			if dist := dx*dx + dy*dy; dist < bestDist {
				best, bestDist = i, dist
			}
		}
	}
	return best
}

func pointInRect(x, y float32, r gfx.Rect) bool {
	return r.Width > 0 && r.Height > 0 && x >= r.X && x <= r.X+r.Width && y >= r.Y && y <= r.Y+r.Height
}

// toSrc 把视口坐标换算成源图坐标（夹在图片内）。
func (d *imgCropDialog) toSrc(vx, vy float32) (float64, float64) {
	if d.scale <= 0 {
		return 0, 0
	}
	x := (float64(vx) - float64(d.imgRect.X)) / d.scale
	y := (float64(vy) - float64(d.imgRect.Y)) / d.scale
	return clampFloat64(x, 0, float64(d.srcW)), clampFloat64(y, 0, float64(d.srcH))
}

// pointer 处理弹窗取景视口的拖拽与悬停光标。
func (d *imgCropDialog) pointer(event gfx.PointerEvent) gfx.EventResult {
	if !d.open || d.scale <= 0 {
		return gfx.EventResult{}
	}
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		if !d.dragBegin(event.X, event.Y) {
			return gfx.EventResult{}
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerMove:
		if d.dragKind != cropDragNone {
			if !event.Captured {
				return gfx.EventResult{}
			}
			d.dragUpdate(event.X, event.Y)
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		if cursor := d.hoverCursor(event.X, event.Y); cursor != d.handlers.Cursor {
			d.handlers.Cursor = cursor
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		return gfx.EventResult{}
	case gfx.PointerUp:
		if d.dragKind == cropDragNone {
			return gfx.EventResult{}
		}
		d.dragKind = cropDragNone
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

// dragBegin 按位置决定本次拖拽是调整手柄、平移选区还是新建选区。
func (d *imgCropDialog) dragBegin(vx, vy float32) bool {
	cur := d.rect()
	d.dragX, d.dragY = vx, vy
	d.dragBase = cur
	if h := d.handleAt(vx, vy); h >= 0 {
		d.dragKind = cropDragResize
		d.dragHandle = h
		return true
	}
	if pointInRect(vx, vy, d.cropView) {
		d.dragKind = cropDragMove
		return true
	}
	if pointInRect(vx, vy, d.imgRect) {
		sx, sy := d.toSrc(vx, vy)
		d.dragKind = cropDragNew
		d.newStartX, d.newStartY = sx, sy
		return true
	}
	return false
}

// dragUpdate 根据当前指针位置更新选区（每次基于按下时的快照计算，避免累积误差）。
func (d *imgCropDialog) dragUpdate(vx, vy float32) {
	switch d.dragKind {
	case cropDragMove:
		dx := float64(vx-d.dragX) / d.scale
		dy := float64(vy-d.dragY) / d.scale
		x := clampFloat64(float64(d.dragBase.X)+dx, 0, float64(max(d.srcW-d.dragBase.W, 0)))
		y := clampFloat64(float64(d.dragBase.Y)+dy, 0, float64(max(d.srcH-d.dragBase.H, 0)))
		d.setRect(cropRect{X: int(math.Round(x)), Y: int(math.Round(y)), W: d.dragBase.W, H: d.dragBase.H})
		d.syncTexts()
	case cropDragResize:
		px, py := d.toSrc(vx, vy)
		ratio, locked := d.lockedRatio()
		d.setRect(cropResize(d.dragBase, d.dragHandle, px, py, ratio, locked, d.srcW, d.srcH, d.minSide()))
		d.syncTexts()
	case cropDragNew:
		px, py := d.toSrc(vx, vy)
		ratio, locked := d.lockedRatio()
		d.setRect(cropNewRect(d.newStartX, d.newStartY, px, py, ratio, locked, d.srcW, d.srcH, d.minSide()))
		d.syncTexts()
	}
}

// hoverCursor 按指针所在区域给出光标。
func (d *imgCropDialog) hoverCursor(vx, vy float32) gfx.PointerCursor {
	if h := d.handleAt(vx, vy); h >= 0 {
		switch h {
		case cropHandleNW, cropHandleSE:
			return gfx.PointerCursorResizeNWSE
		case cropHandleNE, cropHandleSW:
			return gfx.PointerCursorResizeNESW
		case cropHandleN, cropHandleS:
			return gfx.PointerCursorResizeVertical
		default:
			return gfx.PointerCursorResizeHorizontal
		}
	}
	if pointInRect(vx, vy, d.cropView) {
		return gfx.PointerCursorHand
	}
	if pointInRect(vx, vy, d.imgRect) {
		return gfx.PointerCursorCrosshair
	}
	return gfx.PointerCursorDefault
}

// draw 绘制取景视口：整图、框外蒙层、三等分参考线、边框、8 个手柄与尺寸提示。
func (d *imgCropDialog) draw(dc *ui.DrawContext, bmp *gfx.Bitmap) {
	d.viewRect = dc.Rect
	theme := dc.Theme
	dc.Canvas.Rounded(dc.Rect, 12, theme.Secondary)
	if bmp == nil || d.srcW <= 0 || d.srcH <= 0 || dc.Rect.Width <= 0 || dc.Rect.Height <= 0 {
		return
	}
	fw, fh := fitBox(d.srcW, d.srcH, int(dc.Rect.Width)-cropPad*2, int(dc.Rect.Height)-cropPad*2)
	img := gfx.Rect{
		X:      dc.Rect.X + (dc.Rect.Width-fw)/2,
		Y:      dc.Rect.Y + (dc.Rect.Height-fh)/2,
		Width:  fw,
		Height: fh,
	}
	d.imgRect = img
	d.scale = float64(fw) / float64(d.srcW)
	dc.Canvas.Clip(dc.Rect)
	dc.Canvas.DrawBitmapRegion(*bmp,
		gfx.Rect{X: 0, Y: 0, Width: float32(bmp.Width), Height: float32(bmp.Height)}, img)

	c := clampCropRect(d.rect(), d.srcW, d.srcH, d.minSide())
	cr := gfx.Rect{
		X:      img.X + float32(float64(c.X)*d.scale),
		Y:      img.Y + float32(float64(c.Y)*d.scale),
		Width:  float32(float64(c.W) * d.scale),
		Height: float32(float64(c.H) * d.scale),
	}
	d.cropView = cr

	// 框外蒙层（四块），框内保持原图亮度。
	shade := gfx.RGBA(0, 0, 0, 0.55)
	fillArea(dc.Canvas, gfx.Rect{X: dc.Rect.X, Y: dc.Rect.Y, Width: dc.Rect.Width, Height: cr.Y - dc.Rect.Y}, shade)
	fillArea(dc.Canvas, gfx.Rect{
		X: dc.Rect.X, Y: cr.Y + cr.Height, Width: dc.Rect.Width,
		Height: dc.Rect.Y + dc.Rect.Height - (cr.Y + cr.Height),
	}, shade)
	fillArea(dc.Canvas, gfx.Rect{X: dc.Rect.X, Y: cr.Y, Width: cr.X - dc.Rect.X, Height: cr.Height}, shade)
	fillArea(dc.Canvas, gfx.Rect{
		X: cr.X + cr.Width, Y: cr.Y, Width: dc.Rect.X + dc.Rect.Width - (cr.X + cr.Width),
		Height: cr.Height,
	}, shade)

	// 三等分参考线。
	guide := gfx.RGBA(255, 255, 255, 0.35)
	for i := 1; i <= 2; i++ {
		gx := cr.X + cr.Width*float32(i)/3
		gy := cr.Y + cr.Height*float32(i)/3
		fillArea(dc.Canvas, gfx.Rect{X: gx - 0.5, Y: cr.Y, Width: 1, Height: cr.Height}, guide)
		fillArea(dc.Canvas, gfx.Rect{X: cr.X, Y: gy - 0.5, Width: cr.Width, Height: 1}, guide)
	}
	// 边框与 8 个手柄。
	edge := gfx.RGBA(255, 255, 255, 0.95)
	dc.Canvas.Border(cr, 2, edge, gfx.RGBA(0, 0, 0, 0))
	for i := 0; i < 8; i++ {
		hx, hy := cropHandlePoint(cr, i)
		fillArea(dc.Canvas, gfx.Rect{
			X: hx - cropHandleDraw, Y: hy - cropHandleDraw,
			Width: cropHandleDraw * 2, Height: cropHandleDraw * 2,
		}, edge)
	}
	// 尺寸提示：框下方居中；贴底时改放框内顶部。
	label := fmt.Sprintf("%d × %d", c.W, c.H)
	tip := gfx.Rect{X: cr.X + cr.Width/2 - 50, Y: cr.Y + cr.Height + 4, Width: 100, Height: 18}
	if tip.Y+tip.Height > dc.Rect.Y+dc.Rect.Height-4 {
		tip.Y = cr.Y + 4
	}
	if tip.X < dc.Rect.X+4 {
		tip.X = dc.Rect.X + 4
	}
	if tip.X+tip.Width > dc.Rect.X+dc.Rect.Width-4 {
		tip.X = dc.Rect.X + dc.Rect.Width - 4 - tip.Width
	}
	dc.Canvas.Rounded(tip, 4, gfx.RGBA(10, 14, 22, 0.82))
	dc.Canvas.LabelCenter(label, tip, gfx.TextStyle{Size: 10, Color: gfx.RGBA(255, 255, 255, 0.94)})
	dc.Canvas.Unclip()
}

// drawPreview 在右侧预览小窗里直接画裁剪框内的画面（GPU 区域绘制，无 CPU 重采样）。
func (d *imgCropDialog) drawPreview(dc *ui.DrawContext, bmp *gfx.Bitmap) {
	theme := dc.Theme
	dc.Canvas.Rounded(dc.Rect, 10, theme.Secondary)
	if bmp == nil || d.srcW <= 0 || d.srcH <= 0 || bmp.Width <= 0 || bmp.Height <= 0 {
		return
	}
	c := clampCropRect(d.rect(), d.srcW, d.srcH, d.minSide())
	sx := float64(c.X) * float64(bmp.Width) / float64(d.srcW)
	sy := float64(c.Y) * float64(bmp.Height) / float64(d.srcH)
	sw := float64(c.W) * float64(bmp.Width) / float64(d.srcW)
	sh := float64(c.H) * float64(bmp.Height) / float64(d.srcH)
	sw = math.Max(math.Min(sw, float64(bmp.Width)-sx), 1)
	sh = math.Max(math.Min(sh, float64(bmp.Height)-sy), 1)
	sx = clampFloat64(sx, 0, float64(bmp.Width)-sw)
	sy = clampFloat64(sy, 0, float64(bmp.Height)-sh)
	source := gfx.Rect{X: float32(sx), Y: float32(sy), Width: float32(sw), Height: float32(sh)}
	fw, fh := fitBox(c.W, c.H, int(dc.Rect.Width)-16, int(dc.Rect.Height)-16)
	dst := gfx.Rect{
		X:      dc.Rect.X + (dc.Rect.Width-fw)/2,
		Y:      dc.Rect.Y + (dc.Rect.Height-fh)/2,
		Width:  fw,
		Height: fh,
	}
	dc.Canvas.DrawBitmapRegion(*bmp, source, dst)
}

// fillArea 只在宽高为正时填充，避免边缘出现负尺寸。
func fillArea(canvas *gfx.Canvas, r gfx.Rect, color gfx.Color) {
	if r.Width <= 0 || r.Height <= 0 {
		return
	}
	canvas.Fill(r, color)
}

// openImgCropDialog 打开裁剪弹窗（以当前选区或整图为初始框）。
func (f *Feature) openImgCropDialog() {
	if f.edit.srcW <= 0 || f.edit.srcH <= 0 {
		return
	}
	d := &f.edit.cropDialog
	d.srcW, d.srcH = f.edit.srcW, f.edit.srcH
	if f.edit.cropped {
		d.x, d.y, d.w, d.h = f.edit.cropX, f.edit.cropY, f.edit.cropW, f.edit.cropH
	} else {
		d.x, d.y, d.w, d.h = 0, 0, d.srcW, d.srcH
	}
	d.setRect(clampCropRect(d.rect(), d.srcW, d.srcH, d.minSide()))
	d.aspect = cropAspectFree
	d.dragKind = cropDragNone
	d.scale = 0
	d.handlers = ui.Handlers{Pointer: d.pointer}
	d.syncTexts()
	d.open = true
	f.invalidate()
}

// applyCropDialog 把弹窗里的选区应用回工具：更新工作尺寸并清空旧输出。
func (f *Feature) applyCropDialog() {
	d := &f.edit.cropDialog
	r := clampCropRect(d.rect(), d.srcW, d.srcH, d.minSide())
	if r.X == 0 && r.Y == 0 && r.W == f.edit.srcW && r.H == f.edit.srcH {
		f.edit.resetCrop()
	} else {
		f.edit.cropped = true
		f.edit.cropX, f.edit.cropY, f.edit.cropW, f.edit.cropH = r.X, r.Y, r.W, r.H
	}
	d.open = false
	d.dragKind = cropDragNone
	f.edit.widthText = strconv.Itoa(f.edit.effW())
	f.edit.heightText = strconv.Itoa(f.edit.effH())
	f.edit.clearOutput()
	f.edit.err = ""
	f.invalidate()
}

// clearEditCrop 清除已应用的裁剪，恢复整图尺寸。
func (f *Feature) clearEditCrop() {
	if !f.edit.cropped {
		return
	}
	f.edit.resetCrop()
	f.edit.widthText = strconv.Itoa(f.edit.srcW)
	f.edit.heightText = strconv.Itoa(f.edit.srcH)
	f.edit.clearOutput()
	f.edit.err = ""
	f.invalidate()
}

// imgCropDialog 是裁剪弹窗本体：左侧取景框，右侧比例 / 精确尺寸 / 预览 / 重置。
func (f *Feature) imgCropDialog(c ui.C) {
	d := &f.edit.cropDialog
	if !d.open {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &d.open, i18n.T("tools.imgedit.cropTitle"),
		ui.ModalSpec{Width: 780, Height: 520},
		func() {
			ui.Row(c).Fill().Gap(16).Children(func() {
				ui.Column(c).Width(cropViewW).Gap(6).Children(func() {
					ui.Control(c, i18n.T("tools.imgedit.cropArea"), &d.handlers).
						Size(cropViewW, cropViewH).
						Draw(func(dc *ui.DrawContext) { d.draw(dc, f.edit.preview) })
					ui.Text(c, i18n.T("tools.imgedit.cropHint")).FontSize(10).Muted()
				})
				ui.Column(c).Grow(1).Basis(0).Gap(8).Children(func() {
					ui.Text(c, i18n.T("tools.imgedit.cropAspect")).FontSize(11).Muted()
					if ui.Select(c, &d.aspect, cropAspectChoices, func(v int) string {
						return i18n.T(cropAspectKey(v))
					}).FillWidth().Changed() {
						d.onAspectChanged()
						f.invalidate()
					}
					ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
						ui.Text(c, "X").FontSize(11).Muted()
						if ui.TextField(c, &d.xText, "", "X").Width(94).Mono().Changed() {
							if d.applyTextField(cropFieldX) {
								f.invalidate()
							}
						}
						ui.Text(c, "Y").FontSize(11).Muted()
						if ui.TextField(c, &d.yText, "", "Y").Width(94).Mono().Changed() {
							if d.applyTextField(cropFieldY) {
								f.invalidate()
							}
						}
					})
					ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
						ui.Text(c, i18n.T("tools.imgedit.width")).FontSize(11).Muted()
						if ui.TextField(c, &d.wText, "", "宽").Width(80).Mono().Changed() {
							if d.applyTextField(cropFieldW) {
								f.invalidate()
							}
						}
						ui.Text(c, i18n.T("tools.imgedit.height")).FontSize(11).Muted()
						if ui.TextField(c, &d.hText, "", "高").Width(80).Mono().Changed() {
							if d.applyTextField(cropFieldH) {
								f.invalidate()
							}
						}
					})
					ui.Text(c, i18n.T("tools.imgedit.cropPreview")).FontSize(11).Muted()
					ui.Slot(c).FillWidth().Height(110).Draw(func(dc *ui.DrawContext) {
						d.drawPreview(dc, f.edit.preview)
					})
					ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
						ui.Text(c, i18n.Tf("tools.imgedit.cropSel",
							"w", strconv.Itoa(d.w), "h", strconv.Itoa(d.h),
							"sw", strconv.Itoa(d.srcW), "sh", strconv.Itoa(d.srcH))).
							FontSize(10).Muted()
						ui.Spacer(c)
						if ui.Button(c, i18n.T("tools.imgedit.cropReset")).Ghost().Small().Clicked() {
							d.resetSelection()
							f.invalidate()
						}
					})
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				d.open = false
				d.dragKind = cropDragNone
				f.invalidate()
			}
			if ui.Button(c, i18n.T("tools.imgedit.cropApply")).Clicked() {
				f.applyCropDialog()
			}
		})
	// 通过 ×、Esc、点遮罩关闭时结束拖拽并释放指针捕获状态。
	if !d.open {
		d.dragKind = cropDragNone
	}
}
