package lanchat

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 涂鸦画板：一笔 = 一条折线（归一化坐标），导出时按同一份数据重新光栅化，
// 所以屏幕尺寸、导出尺寸、窗口缩放三者互不影响。
const (
	doodleExportScale = 2.0  // 导出相对画板尺寸的倍数（2× 保证发出去的图不糊）
	doodleMinExport   = 640  // 导出短边下限（像素）
	doodleSampleStep  = 0.35 // 采样步长（占线宽的比例）：越小折线越顺滑
)

// doodleStroke 是一笔：颜色 + 归一化线宽 + 归一化点序列（0..1）。
//
// 归一化而不是存像素：画板尺寸由窗口决定，发出去的图由导出尺寸决定，
// 两边都按同一份归一化数据重画，用户看到什么就发出什么。
type doodleStroke struct {
	Color  gfx.Color
	Width  float32 // 线宽 / min(画板宽, 画板高)
	Points []gfx.Point
}

// doodlePalette 是画板的固定墨色。
//
// 这一组是「颜料」而不是主题色：跟随主题的红在深色下会变成浅粉，画出来的图
// 就与用户预期不符（发给别人的图不该随我的主题变）。与 StoneColors 同样的取舍。
func doodlePalette() []gfx.Color {
	return []gfx.Color{
		gfx.RGB24(0x1F2328), // 墨黑
		gfx.RGB24(0xD93B2B), // 红
		gfx.RGB24(0xE8891A), // 橙
		gfx.RGB24(0x2E9E5B), // 绿
		gfx.RGB24(0x2B6FE0), // 蓝
	}
}

// doodleWidths 是三档线宽（画板像素）：细、中、粗。
func doodleWidths() []float32 { return []float32{2.5, 5, 9} }

// openDoodle 打开画板并复位笔刷。
//
// 已画内容保留：Esc 或点遮罩关掉可能只是手滑，再打开还能接着画；
// 发送成功才清空画板（sendDoodle 内），清空按钮另算。
func (f *Feature) openDoodle() {
	if f.deps.I18n == nil {
		return
	}
	if f.doodleWidth <= 0 {
		f.doodleWidth = doodleWidths()[1]
	}
	if f.doodleColor.Alpha == 0 {
		f.doodleColor = doodlePalette()[0]
	}
	f.doodleHandlers = ui.Handlers{Pointer: f.doodlePointer}
	f.doodleOpen = true
	f.invalidate()
}

// doodleDialog 是涂鸦弹窗：工具条 + 画板，底部取消/发送。
func (f *Feature) doodleDialog(c ui.C) {
	if !f.doodleOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Modal(c, &f.doodleOpen, i18n.T("lanchat.doodle.title"), ui.ModalSpec{Width: 620, Height: 470},
		func() {
			ui.Column(c).Fill().Gap(10).Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					for i, ink := range doodlePalette() {
						cc := c.Key("lanchat.doodle.color." + strconv.Itoa(i))
						label := i18n.Tf("lanchat.doodle.color", "n", strconv.Itoa(i+1))
						dot := ui.Column(cc).Size(22, 22).Radius(11).Background(ink).
							Hit(ui.ID(cc), label).Hover(ui.Look{}).Tooltip(label)
						if sameColor(ink, f.doodleColor) {
							dot = dot.Border(2, theme.Foreground)
						}
						if dot.Clicked() {
							f.doodleColor = ink
							f.invalidate()
						}
					}
					ui.Column(c).Width(1).Height(18).Background(theme.Border)
					for i, width := range doodleWidths() {
						cc := c.Key("lanchat.doodle.width." + strconv.Itoa(i))
						label := i18n.Tf("lanchat.doodle.width", "n", strconv.Itoa(i+1))
						chip := ui.Row(cc).PadX(8).PadY(4).Radius(6).Items(ui.Center).
							Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(theme.Hover))
						if f.doodleWidth == width {
							chip = chip.Background(theme.Secondary)
						}
						if chip.Clicked() {
							f.doodleWidth = width
							f.invalidate()
						}
						chip.Children(func() {
							// 一根横线比圆点更像「笔锋」：粗细一眼可比。
							ui.Column(c).Width(18).Height(width).Radius(width / 2).Background(theme.Foreground)
						})
					}
					ui.Spacer(c)
					if ui.Button(c, i18n.T("lanchat.doodle.undo")).Ghost().Small().
						Disabled(len(f.doodleStrokes) == 0).Clicked() {
						f.doodleStrokes = f.doodleStrokes[:len(f.doodleStrokes)-1]
						f.invalidate()
					}
					if ui.Button(c, i18n.T("lanchat.doodle.clear")).Ghost().Small().
						Disabled(len(f.doodleStrokes) == 0 && f.doodleActive == nil).Clicked() {
						f.doodleStrokes = nil
						f.doodleActive = nil
						f.invalidate()
					}
				})
				ui.Control(c, i18n.T("lanchat.doodle.canvas"), &f.doodleHandlers).
					Grow(1).FillWidth().Draw(f.drawDoodle)
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.doodleOpen = false
			}
			send := ui.Button(c, i18n.T("lanchat.doodle.send")).Loading(f.doodleSending)
			if f.doodleSending {
				send = send.Disabled(true)
			}
			if send.Clicked() {
				f.sendDoodle()
			}
		})
}

// sameColor 比较两种颜色是否一致（只比前三个通道，画板墨色都是不透明的）。
func sameColor(a, b gfx.Color) bool {
	return a.Red == b.Red && a.Green == b.Green && a.Blue == b.Blue
}

// drawDoodle 画白色纸张 + 全部笔画；空画板时给一句提示。
func (f *Feature) drawDoodle(d *ui.DrawContext) {
	f.doodleRect = d.Rect
	paper := gfx.RGB(255, 255, 255)
	d.Canvas.Rounded(d.Rect, 8, paper)
	d.Canvas.RoundedOutline(d.Rect, 8, 1, d.Fade(d.Theme.Border))
	if len(f.doodleStrokes) == 0 && f.doodleActive == nil {
		d.Canvas.LabelCenter(f.deps.I18n.T("lanchat.doodle.hint"), d.Rect,
			gfx.TextStyle{Size: 12, Color: d.Fade(d.Theme.MutedForeground)})
		return
	}
	// 笔迹夹到画板里：线宽有一半在边界外，不裁剪就会画到纸上（弹窗动画期间
	// 画板矩形与指针坐标的换算也会有微小时差，裁一层更稳）。
	var builder gfx.PathBuilder
	for _, stroke := range f.doodleStrokes {
		f.paintStroke(d, &builder, stroke)
	}
	if f.doodleActive != nil {
		f.paintStroke(d, &builder, *f.doodleActive)
	}
}

// paintStroke 把一笔画到画布上：line 折线 + 圆头圆角，单点画成一颗圆点。
func (f *Feature) paintStroke(d *ui.DrawContext, builder *gfx.PathBuilder, stroke doodleStroke) {
	if len(stroke.Points) == 0 {
		return
	}
	width := stroke.Width * float32(math.Min(float64(d.Rect.Width), float64(d.Rect.Height)))
	if width < 1 {
		width = 1
	}
	if len(stroke.Points) == 1 {
		p := stroke.Points[0]
		size := width
		rect := gfx.Rect{
			X:      d.Rect.X + p.X*d.Rect.Width - size/2,
			Y:      d.Rect.Y + p.Y*d.Rect.Height - size/2,
			Width:  size,
			Height: size,
		}
		d.Canvas.Rounded(rect, size/2, stroke.Color)
		return
	}
	// 路径坐标是「相对 view box 的局部坐标」：DrawPath 会把 path（view box 宽高）
	// 映射到 bounds 里，再传绝对坐标就会把 bounds 的偏移加两遍。
	// 坐标再夹进画板内半个线宽：不裁剪画布，笔迹才不会盖到圆角边框外面。
	margin := float32(width)/2 + 1
	builder.Reset()
	for i, p := range stroke.Points {
		x := clampSpan(p.X*d.Rect.Width, margin, d.Rect.Width-margin)
		y := clampSpan(p.Y*d.Rect.Height, margin, d.Rect.Height-margin)
		if i == 0 {
			builder.MoveTo(x, y)
			continue
		}
		builder.LineTo(x, y)
	}
	d.Canvas.DrawPath(builder.Path(d.Rect.Width, d.Rect.Height), d.Rect, gfx.PathStyle{
		Stroke:      stroke.Color,
		StrokeWidth: width,
		Cap:         gfx.CapRound,
		Join:        gfx.JoinRound,
	})
}

// doodlePointer 处理画板上的按下 / 拖动 / 抬起。
//
// 坐标是窗口像素，要减掉画板矩形再归一化；按住后靠 Captured 才收得到后续 move，
// 指针划出画板也不丢笔（越界点按边界收口）。
func (f *Feature) doodlePointer(event gfx.PointerEvent) gfx.EventResult {
	r := f.doodleRect
	if r.Width <= 0 || r.Height <= 0 {
		return gfx.EventResult{}
	}
	point := gfx.Point{
		X: clamp01(float32((event.X - r.X) / r.Width)),
		Y: clamp01(float32((event.Y - r.Y) / r.Height)),
	}
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		f.doodleActive = &doodleStroke{
			Color:  f.doodleColor,
			Width:  f.doodleWidth / float32(math.Min(float64(r.Width), float64(r.Height))),
			Points: []gfx.Point{point},
		}
		f.invalidate()
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerMove:
		if !event.Captured || f.doodleActive == nil {
			return gfx.EventResult{}
		}
		// 点太密对观感没有帮助，只增加导出时的光栅化开销。
		if last := f.doodleActive.Points[len(f.doodleActive.Points)-1]; math.Hypot(
			float64(point.X-last.X)*float64(r.Width), float64(point.Y-last.Y)*float64(r.Height)) < 1 {
			return gfx.EventResult{Handled: true}
		}
		f.doodleActive.Points = append(f.doodleActive.Points, point)
		f.invalidate()
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerUp:
		if f.doodleActive == nil {
			return gfx.EventResult{}
		}
		f.doodleStrokes = append(f.doodleStrokes, *f.doodleActive)
		f.doodleActive = nil
		f.invalidate()
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

// clampSpan 把值收进 [lo, hi]；画板极窄时 hi < lo，按 lo 收口。
func clampSpan(v, lo, hi float32) float32 {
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

// clamp01 把值收进 [0,1]。
func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// sendDoodle 把画板导成 PNG，再走既有的图片消息链路发送。
//
// 编码与压缩都在后台做：一张 1280 宽的 PNG 编码要几十毫秒，不该卡住窗口线程。
func (f *Feature) sendDoodle() {
	if f.doodleSending || f.chat == nil || f.activeConv == "" {
		return
	}
	if len(f.doodleStrokes) == 0 {
		f.toastError(f.deps.I18n.T("lanchat.doodle.empty"))
		f.invalidate()
		return
	}
	strokes := make([]doodleStroke, len(f.doodleStrokes))
	for i, stroke := range f.doodleStrokes {
		points := make([]gfx.Point, len(stroke.Points))
		copy(points, stroke.Points)
		strokes[i] = doodleStroke{Color: stroke.Color, Width: stroke.Width, Points: points}
	}
	width, height := f.doodleExportSize()
	f.doodleSending = true
	f.invalidate()
	go func() {
		path, err := f.writeDoodlePNG(strokes, width, height)
		if err != nil {
			f.post(func() {
				f.doodleSending = false
				f.toastError(err.Error())
				f.invalidate()
			})
			return
		}
		prepared, err := prepareOutgoingFile(path, f.tmpDir(), true)
		f.post(func() {
			f.doodleSending = false
			if err != nil {
				f.toastError(err.Error())
				f.invalidate()
				return
			}
			f.doodleOpen = false
			f.doodleStrokes = nil
			f.doodleActive = nil
			// 发送的是新画的一张：不带引用回复，也不受「待发送附件」影响。
			f.sendPreparedFileWithReply(prepared, true, 0, false)
			f.invalidate()
		})
	}()
}

// doodleExportSize 按画板当前宽高比换算导出尺寸，短边不低于 doodleMinExport。
func (f *Feature) doodleExportSize() (int, int) {
	width, height := 900.0, 620.0
	if r := f.doodleRect; r.Width > 0 && r.Height > 0 {
		width, height = float64(r.Width)*doodleExportScale, float64(r.Height)*doodleExportScale
	}
	short := math.Min(width, height)
	if short < doodleMinExport {
		k := doodleMinExport / short
		width *= k
		height *= k
	}
	return int(math.Round(width)), int(math.Round(height))
}

// writeDoodlePNG 光栅化并落盘到 tmp/doodle-<nanos>.png。
func (f *Feature) writeDoodlePNG(strokes []doodleStroke, width, height int) (string, error) {
	img := renderDoodle(strokes, width, height)
	if img == nil {
		return "", fmt.Errorf("%s", f.deps.I18n.T("lanchat.doodle.empty"))
	}
	dir := filepath.Join(f.tmpDir(), "doodle")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("doodle-%d.png", time.Now().UnixNano()))
	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		return "", err
	}
	return path, nil
}

// renderDoodle 把归一化笔画光栅化成一张白底图。
//
// 框架的 gfx.Canvas 只能画到窗口，没有离屏光栅化接口，所以这里用 image.RGBA
// 自己合成：2× 超采样后按覆盖率混合，再把超采样层平均下来做抗锯齿。
// 纯函数：不入 model、不碰文件，方便单测。
func renderDoodle(strokes []doodleStroke, width, height int) *image.RGBA {
	if width <= 0 || height <= 0 {
		return nil
	}
	const ss = 2
	sw, sh := width*ss, height*ss
	canvas := make([]float32, sw*sh*4) // 非预乘 RGBA，0..1
	// 纸张始终是白的：发出去的图不该随发送方主题变深变浅。
	for i := 0; i < sw*sh; i++ {
		canvas[i*4+0], canvas[i*4+1], canvas[i*4+2], canvas[i*4+3] = 1, 1, 1, 1
	}
	scale := float32(math.Min(float64(sw), float64(sh)))
	for _, stroke := range strokes {
		if len(stroke.Points) == 0 {
			continue
		}
		mask := make([]float32, sw*sh)
		radius := stroke.Width * scale / 2
		if radius < 0.75 {
			radius = 0.75
		}
		segments := len(stroke.Points) - 1
		if segments < 1 {
			segments = 1 // 单点：原地盖一颗圆点
		}
		// 与屏上一致：笔迹夹进画内半个线宽，导出图上也不会盖到纸边外面。
		inset := float32(radius) + 1
		for i := 0; i < segments; i++ {
			x0 := clampSpan(stroke.Points[i].X*float32(sw), inset, float32(sw)-inset)
			y0 := clampSpan(stroke.Points[i].Y*float32(sh), inset, float32(sh)-inset)
			x1, y1 := x0, y0
			if i+1 < len(stroke.Points) {
				x1 = clampSpan(stroke.Points[i+1].X*float32(sw), inset, float32(sw)-inset)
				y1 = clampSpan(stroke.Points[i+1].Y*float32(sh), inset, float32(sh)-inset)
			}
			stampSegment(mask, sw, sh, float64(x0), float64(y0), float64(x1), float64(y1), float64(radius))
		}
		for i := 0; i < sw*sh; i++ {
			coverage := mask[i]
			if coverage <= 0 {
				continue
			}
			if coverage > 1 {
				coverage = 1
			}
			base := i * 4
			canvas[base+0] = stroke.Color.Red*coverage + canvas[base+0]*(1-coverage)
			canvas[base+1] = stroke.Color.Green*coverage + canvas[base+1]*(1-coverage)
			canvas[base+2] = stroke.Color.Blue*coverage + canvas[base+2]*(1-coverage)
		}
	}

	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			var r, g, b float32
			for dy := 0; dy < ss; dy++ {
				for dx := 0; dx < ss; dx++ {
					i := ((y*ss+dy)*sw + (x*ss + dx)) * 4
					r += canvas[i]
					g += canvas[i+1]
					b += canvas[i+2]
				}
			}
			n := float32(ss * ss)
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(math.Round(float64(r / n * 255))),
				G: uint8(math.Round(float64(g / n * 255))),
				B: uint8(math.Round(float64(b / n * 255))),
				A: 255,
			})
		}
	}
	return out
}

// stampSegment 沿线段按固定步长盖圆点，把覆盖率写进 mask（取最大值，不重复叠加）。
func stampSegment(mask []float32, width, height int, x0, y0, x1, y1, radius float64) {
	dx, dy := x1-x0, y1-y0
	length := math.Hypot(dx, dy)
	steps := int(math.Ceil(length / math.Max(radius*doodleSampleStep, 0.5)))
	if steps < 1 {
		steps = 1
	}
	for step := 0; step <= steps; step++ {
		k := float64(step) / float64(steps)
		stampDisc(mask, width, height, x0+dx*k, y0+dy*k, radius)
	}
}

// stampDisc 在一颗圆点上累加覆盖率（圆边按距离做 1px 过渡）。
func stampDisc(mask []float32, width, height int, cx, cy, radius float64) {
	minX := int(math.Floor(cx - radius - 1))
	maxX := int(math.Ceil(cx + radius + 1))
	minY := int(math.Floor(cy - radius - 1))
	maxY := int(math.Ceil(cy + radius + 1))
	if minX < 0 {
		minX = 0
	}
	if minY < 0 {
		minY = 0
	}
	if maxX >= width {
		maxX = width - 1
	}
	if maxY >= height {
		maxY = height - 1
	}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			dist := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			coverage := radius + 0.5 - dist
			if coverage <= 0 {
				continue
			}
			if coverage > 1 {
				coverage = 1
			}
			i := y*width + x
			if float32(coverage) > mask[i] {
				mask[i] = float32(coverage)
			}
		}
	}
}
