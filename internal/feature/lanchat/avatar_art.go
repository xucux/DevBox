package lanchat

import (
	"image"
	"image/color"
	"math"
	"sort"
	"sync"
)

// 预设头像的矢量绘制。
//
// 为什么不用「哈希生成的像素块」：那种图案只能表达「底色 + 一块强调色」，
// 20 个 ID 之间除了颜色几乎分不出来。这里改成一组**矢量图元**（圆、椭圆、
// 圆角矩形、多边形、平滑闭合曲线），在 0..100 的坐标系里描述图案，
// 3× 超采样光栅化后再盒式降采样——输出仍是 image.Image，头像同步链路不变，
// 但轮廓是矢量级的清晰度，且同一 ID 在任何尺寸/任何节点上都一致。
//
// 图元只画「填充」，需要挖空时用底色形状覆盖（如熊猫的耳朵先画黑圆再压白圆）。
// 坐标系统一 100×100，圆形裁切由调用方保证（头像本来就是方的）。

// vecPt 是 0..100 坐标系里的一个点。
type vecPt struct{ x, y float64 }

// vecPoly 是一条已展开成多边形的填充路径。
type vecPoly struct {
	pts  []vecPt
	fill color.NRGBA
}

// avatarArt 是一个预设头像的矢量描述：上下渐变的底 + 若干填充图元。
type avatarArt struct {
	top    color.NRGBA
	bottom color.NRGBA
	polys  []vecPoly
}

// 前景常用色。
var (
	ink       = color.NRGBA{0x1B, 0x1F, 0x28, 0xFF}
	snow      = color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	coal      = color.NRGBA{0x2B, 0x2F, 0x38, 0xFF}
	blush     = color.NRGBA{0xF6, 0x8C, 0x9B, 0xFF}
	gold      = color.NRGBA{0xFF, 0xC8, 0x4D, 0xFF}
	leafGreen = color.NRGBA{0x3F, 0xA9, 0x6A, 0xFF}
)

// render 把矢量描述光栅化成 size×size 的图片。
func (a avatarArt) render(size int) image.Image {
	if size <= 0 {
		return nil
	}
	const ss = 3 // 超采样倍数：3×3 已经能抹平斜边锯齿，再高只是浪费编码时间
	dim := size * ss
	scale := float64(dim) / 100

	canvas := make([]color.NRGBA, dim*dim)
	// 垂直渐变底：两色插值，比纯色底更有体积感，也不抢前景。
	for y := 0; y < dim; y++ {
		t := float64(y) / float64(dim-1)
		bg := lerpColor(a.top, a.bottom, t)
		for x := 0; x < dim; x++ {
			canvas[y*dim+x] = bg
		}
	}
	for _, poly := range a.polys {
		scaled := make([]vecPt, len(poly.pts))
		for i, p := range poly.pts {
			scaled[i] = vecPt{p.x * scale, p.y * scale}
		}
		fillPolygon(canvas, dim, dim, scaled, poly.fill)
	}

	// 盒式降采样回目标尺寸。
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	area := float64(ss * ss)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, al float64
			for dy := 0; dy < ss; dy++ {
				for dx := 0; dx < ss; dx++ {
					c := canvas[(y*ss+dy)*dim+(x*ss+dx)]
					r += float64(c.R)
					g += float64(c.G)
					b += float64(c.B)
					al += float64(c.A)
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r / area), G: uint8(g / area),
				B: uint8(b / area), A: uint8(al / area),
			})
		}
	}
	return img
}

// fillPolygon 用扫描线（奇偶规则）填充多边形；像素按 alpha 混到画布上。
func fillPolygon(canvas []color.NRGBA, w, h int, pts []vecPt, fill color.NRGBA) {
	if len(pts) < 3 {
		return
	}
	minY, maxY := pts[0].y, pts[0].y
	for _, p := range pts {
		if p.y < minY {
			minY = p.y
		}
		if p.y > maxY {
			maxY = p.y
		}
	}
	y0 := max(int(minY), 0)
	y1 := min(int(maxY)+1, h)
	xs := make([]float64, 0, 16)
	for y := y0; y < y1; y++ {
		yc := float64(y) + 0.5
		xs = xs[:0]
		for i := 0; i < len(pts); i++ {
			p1 := pts[i]
			p2 := pts[(i+1)%len(pts)]
			if (p1.y <= yc) == (p2.y <= yc) {
				continue
			}
			xs = append(xs, p1.x+(yc-p1.y)*(p2.x-p1.x)/(p2.y-p1.y))
		}
		if len(xs) < 2 {
			continue
		}
		sort.Float64s(xs)
		for i := 0; i+1 < len(xs); i += 2 {
			start := int(xs[i] - 0.5)
			if start < 0 {
				start = 0
			}
			end := int(xs[i+1] - 0.5)
			if end > w {
				end = w
			}
			for x := start; x < end; x++ {
				idx := y*w + x
				canvas[idx] = blendOver(canvas[idx], fill)
			}
		}
	}
}

// blendOver 把 src（可半透明）叠加到 dst 上。
func blendOver(dst, src color.NRGBA) color.NRGBA {
	if src.A == 255 {
		return src
	}
	if src.A == 0 {
		return dst
	}
	a := float64(src.A) / 255
	return color.NRGBA{
		R: uint8(float64(src.R)*a + float64(dst.R)*(1-a)),
		G: uint8(float64(src.G)*a + float64(dst.G)*(1-a)),
		B: uint8(float64(src.B)*a + float64(dst.B)*(1-a)),
		A: 255,
	}
}

func lerpColor(a, b color.NRGBA, t float64) color.NRGBA {
	mix := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t) }
	return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: 255}
}

// ---------- 图元 ----------

// vdisc 是实心圆。
func vdisc(cx, cy, r float64, fill color.NRGBA) vecPoly {
	return vellipse(cx, cy, r, r, fill)
}

// vellipse 用 64 段折线逼近椭圆。
func vellipse(cx, cy, rx, ry float64, fill color.NRGBA) vecPoly {
	const segments = 64
	pts := make([]vecPt, segments)
	for i := 0; i < segments; i++ {
		angle := 2 * 3.141592653589793 * float64(i) / segments
		pts[i] = vecPt{cx + rx*cos(angle), cy + ry*sin(angle)}
	}
	return vecPoly{pts: pts, fill: fill}
}

// vrect 是圆角矩形；r 为 0 时是直角。
func vrect(x, y, w, h, r float64, fill color.NRGBA) vecPoly {
	if r <= 0 {
		return vpoly(fill, x, y, x+w, y, x+w, y+h, x, y+h)
	}
	r = minf(r, minf(w, h)/2)
	var pts []vecPt
	// 四个角各用 8 段小圆弧；角度从左上角开始顺时针。
	type corner struct {
		cx, cy, from float64
	}
	corners := []corner{
		{x + r, y + r, 180},
		{x + w - r, y + r, 270},
		{x + w - r, y + h - r, 0},
		{x + r, y + h - r, 90},
	}
	for _, c := range corners {
		for i := 0; i <= 8; i++ {
			angle := (c.from + 90*float64(i)/8) * 3.141592653589793 / 180
			pts = append(pts, vecPt{c.cx + r*cos(angle), c.cy + r*sin(angle)})
		}
	}
	return vecPoly{pts: pts, fill: fill}
}

// vpoly 用展平的 x,y 序列构造多边形。
func vpoly(fill color.NRGBA, coords ...float64) vecPoly {
	pts := make([]vecPt, 0, len(coords)/2)
	for i := 0; i+1 < len(coords); i += 2 {
		pts = append(pts, vecPt{coords[i], coords[i+1]})
	}
	return vecPoly{pts: pts, fill: fill}
}

// vblob 把给定点当作闭合曲线的控制点，用 Catmull-Rom 平滑后展开成多边形。
// 耳朵、云朵、叶片这类有机形状用它，比手写几十个点好维护。
func vblob(fill color.NRGBA, coords ...float64) vecPoly {
	n := len(coords) / 2
	if n < 3 {
		return vpoly(fill, coords...)
	}
	ctrl := make([]vecPt, n)
	for i := 0; i < n; i++ {
		ctrl[i] = vecPt{coords[i*2], coords[i*2+1]}
	}
	const steps = 8
	pts := make([]vecPt, 0, n*steps)
	for i := 0; i < n; i++ {
		p0 := ctrl[(i-1+n)%n]
		p1 := ctrl[i]
		p2 := ctrl[(i+1)%n]
		p3 := ctrl[(i+2)%n]
		for s := 0; s < steps; s++ {
			t := float64(s) / steps
			pts = append(pts, catmullRom(p0, p1, p2, p3, t))
		}
	}
	return vecPoly{pts: pts, fill: fill}
}

// catmullRom 是标准 Catmull-Rom 插值（tension 0.5）。
func catmullRom(p0, p1, p2, p3 vecPt, t float64) vecPt {
	t2 := t * t
	t3 := t2 * t
	f := func(a, b, c, d float64) float64 {
		return 0.5 * ((2 * b) + (-a+c)*t + (2*a-5*b+4*c-d)*t2 + (-a+3*b-3*c+d)*t3)
	}
	return vecPt{f(p0.x, p1.x, p2.x, p3.x), f(p0.y, p1.y, p2.y, p3.y)}
}

// vline 是一条线段（用细长的四边形表示，省掉描边支持）。
func vline(x1, y1, x2, y2, width float64, fill color.NRGBA) vecPoly {
	dx, dy := x2-x1, y2-y1
	length := sqrt(dx*dx + dy*dy)
	if length == 0 {
		return vpoly(fill)
	}
	nx, ny := -dy/length*width/2, dx/length*width/2
	return vpoly(fill,
		x1+nx, y1+ny, x2+nx, y2+ny,
		x2-nx, y2-ny, x1-nx, y1-ny,
	)
}

// 小工具：避免在 20 个图案里反复写 math. 前缀。
func cos(v float64) float64     { return math.Cos(v) }
func sin(v float64) float64     { return math.Sin(v) }
func sqrt(v float64) float64    { return math.Sqrt(v) }
func minf(a, b float64) float64 { return math.Min(a, b) }

// avatarBitmapCache 缓存「按尺寸渲染好的位图」：聊天气泡每帧都会请求头像，
// 不缓存等于每帧重新光栅化。
var avatarBitmapCache sync.Map // "id/size" -> *gfx.Bitmap
