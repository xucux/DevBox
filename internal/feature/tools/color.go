package tools

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/platform"
)

// colorHistoryLimit 是颜色历史的容量。
const colorHistoryLimit = 100

// rgbColor 是 8 位 RGB 颜色。
type rgbColor struct {
	R, G, B uint8
}

// hex 返回 #RRGGBB。
func (c rgbColor) hex() string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

// color 转成框架颜色，供色块使用。
func (c rgbColor) color() gfx.Color { return gfx.RGB(c.R, c.G, c.B) }

// 调色板方案。
type colorScheme int

const (
	schemeComplement colorScheme = iota
	schemeAnalogous
	schemeTriadic
	schemeTetradic
	schemeShades
)

var colorSchemes = []colorScheme{
	schemeComplement, schemeAnalogous, schemeTriadic, schemeTetradic, schemeShades,
}

// colorState 是颜色工具的状态。
//
// h/s/v 是取色板自己的状态：HSV 在灰度色上没有色相，若每次都从 RGB 反推，
// 拖动到黑/白后色相会跳回 0，所以色相要单独保存。
type colorState struct {
	input   string
	current rgbColor
	scheme  colorScheme
	h, s, v float64

	picking bool
	err     string

	history []rgbColor

	// 两个取色控件的矩形与输入入口；Draw 时写入矩形，指针事件里用来换算比例。
	svRect, hueRect gfx.Rect
	sv, hue         ui.Handlers
}

// newColorState 是颜色工具的默认值。
func newColorState() colorState {
	base, _ := parseHexColor("#4A67F4")
	h, s, v := rgbToHSV(base)
	return colorState{
		input:   base.hex(),
		current: base,
		scheme:  schemeComplement,
		h:       h,
		s:       s,
		v:       v,
	}
}

// colorView 是颜色工具：取色板、转换、调色板、历史与吸管。
func (f *Feature) colorView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	f.errorBar(c, &f.color.err)

	ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Column(c).Width(38).Height(38).Radius(8).Border(1, theme.Border).
					Background(f.color.current.color())
				ui.TextField(c, &f.color.input, "", "#RRGGBB").Width(150).Mono()
				if ui.Button(c, i18n.T("tools.color.apply")).Clicked() {
					f.applyColorInput()
				}
				if ui.Button(c, i18n.T("tools.color.pick")).
					Loading(f.color.picking).Disabled(f.color.picking).Clicked() {
					f.startEyedropper()
				}
				if f.color.picking {
					ui.Spinner(c)
					ui.Text(c, i18n.T("tools.color.picking")).FontSize(11).Muted()
				}
				ui.Spacer(c)
				if ui.Button(c, i18n.T("tools.copy")).Ghost().Small().Clicked() {
					f.copyText(f.color.current.hex(), &f.color.err)
				}
			})

			// PS 风格取色板：左二维色域（S×V），右色相条。
			ui.Row(c).FillWidth().Height(180).Gap(10).Children(func() {
				ui.Control(c, i18n.T("tools.color.field"), &f.color.sv).
					Grow(1).FillHeight().Draw(f.drawSV)
				ui.Control(c, i18n.T("tools.color.hue"), &f.color.hue).
					Width(18).FillHeight().Draw(f.drawHue)
			})

			ui.Grid(c, 300).FillWidth().Gap(8).Children(func() {
				cur := f.color.current
				f.colorValue(c, "HEX", cur.hex())
				f.colorValue(c, "RGB", fmt.Sprintf("rgb(%d, %d, %d)", cur.R, cur.G, cur.B))
				h, s, l := rgbToHSL(cur)
				f.colorValue(c, "HSL", fmt.Sprintf("hsl(%.0f, %.0f%%, %.0f%%)", h, s*100, l*100))
				hv, sv, vv := rgbToHSV(cur)
				f.colorValue(c, "HSV", fmt.Sprintf("hsv(%.0f, %.0f%%, %.0f%%)", hv, sv*100, vv*100))
			})

			ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.color.scheme")).FontSize(11).Muted()
				ui.Choice(c, &f.color.scheme, colorSchemes, func(v colorScheme) string {
					switch v {
					case schemeAnalogous:
						return i18n.T("tools.color.scheme.analogous")
					case schemeTriadic:
						return i18n.T("tools.color.scheme.triadic")
					case schemeTetradic:
						return i18n.T("tools.color.scheme.tetradic")
					case schemeShades:
						return i18n.T("tools.color.scheme.shades")
					default:
						return i18n.T("tools.color.scheme.complement")
					}
				})
				ui.Text(c, i18n.T("tools.color.paletteHint")).FontSize(10).Muted()
				ui.Spacer(c)
			})

			ui.Row(c).FillWidth().Gap(8).Children(func() {
				for i, col := range paletteFor(f.color.current, f.color.scheme) {
					cc := c.KeyInt(6000 + i)
					hex := col.hex()
					swatch := ui.Column(cc).Grow(1).Height(54).Radius(8).
						Border(1, theme.Border).Background(col.color()).
						Hit(ui.ID(cc), hex).Tooltip(hex)
					if swatch.Clicked() {
						f.setColor(col, true)
					}
				}
			})

			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.color.history")).FontSize(11).Muted()
				ui.Text(c, fmt.Sprintf("%d/%d", len(f.color.history), colorHistoryLimit)).
					FontSize(10).Muted()
				ui.Spacer(c)
				if ui.Button(c, i18n.T("tools.color.clearHistory")).Ghost().Small().Clicked() {
					f.color.history = nil
					f.invalidate()
				}
			})

			if len(f.color.history) == 0 {
				ui.Text(c, i18n.T("tools.color.emptyHistory")).FontSize(11).Muted()
			} else {
				ui.Flow(c).FillWidth().Gap(6).LineGap(6).Children(func() {
					for i, col := range f.color.history {
						cc := c.KeyInt(9000 + i)
						hex := col.hex()
						swatch := ui.Column(cc).Width(26).Height(26).Radius(6).
							Border(1, theme.Border).Background(col.color()).
							Hit(ui.ID(cc), hex).Tooltip(hex)
						if swatch.Clicked() {
							f.setColor(col, true)
						}
					}
				})
			}

			ui.Text(c, i18n.T("tools.color.pickHint")).FontSize(10).Muted()
		})
	})
}

// colorValue 是一行「标签 + 只读值 + 复制」。
func (f *Feature) colorValue(c ui.C, label, value string) {
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Text(c, label).FontSize(10).Muted()
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.TextField(c, &value, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, f.deps.I18n.T("tools.copy")).Ghost().Small().Clicked() {
				f.copyText(value, &f.color.err)
			}
		})
	})
}

// setColor 从外部来源应用一个颜色：同步 HEX、HSV 与取色板，按需记入历史。
func (f *Feature) setColor(col rgbColor, record bool) {
	f.color.current = col
	f.color.input = col.hex()
	f.color.h, f.color.s, f.color.v = rgbToHSV(col)
	if record {
		f.addColorHistory(col)
	}
	f.color.err = ""
	f.invalidate()
}

// addColorHistory 把颜色放到历史最前；重复颜色只移动，不重复记录。
func (f *Feature) addColorHistory(col rgbColor) {
	hex := col.hex()
	out := make([]rgbColor, 0, colorHistoryLimit)
	out = append(out, col)
	for _, item := range f.color.history {
		if item.hex() == hex {
			continue
		}
		if len(out) >= colorHistoryLimit {
			break
		}
		out = append(out, item)
	}
	f.color.history = out
}

// applyColorInput 解析输入的 HEX。
func (f *Feature) applyColorInput() {
	col, err := parseHexColor(f.color.input)
	if err != nil {
		f.color.err = err.Error()
		f.invalidate()
		return
	}
	f.setColor(col, true)
}

// drawSV 画饱和度（横）× 明度（纵）色域，并标出当前选点。
func (f *Feature) drawSV(d *ui.DrawContext) {
	f.color.svRect = d.Rect
	hue := hsvToRGB(f.color.h, 1, 1).color()
	d.Canvas.FillGradient(d.Rect, 6, 90, []gfx.GradientStop{
		gfx.Stop(0, gfx.RGB(255, 255, 255)),
		gfx.Stop(1, hue),
	})
	// 透明到黑：Color{} 的零透明度会取相邻停靠点的颜色，所以这里是「淡出到黑」。
	d.Canvas.FillGradient(d.Rect, 6, 180, []gfx.GradientStop{
		gfx.Stop(0, gfx.Color{}),
		gfx.Stop(1, gfx.Color{Alpha: 1}),
	})
	d.Canvas.RoundedOutline(d.Rect, 6, 1, d.Fade(d.Theme.Border))

	cx := d.Rect.X + float32(f.color.s)*d.Rect.Width
	cy := d.Rect.Y + float32(1-f.color.v)*d.Rect.Height
	marker := gfx.Rect{X: cx - 6, Y: cy - 6, Width: 12, Height: 12}
	d.Canvas.Rounded(marker, 6, gfx.RGB(255, 255, 255))
	d.Canvas.RoundedOutline(marker, 6, 1.5, gfx.RGBA(0, 0, 0, 0.55))
}

// drawHue 画竖向色相条，并标出当前色相。
func (f *Feature) drawHue(d *ui.DrawContext) {
	f.color.hueRect = d.Rect
	const sixth = 1.0 / 6.0
	d.Canvas.FillGradient(d.Rect, 4, 180, []gfx.GradientStop{
		gfx.Stop(0, gfx.RGB(255, 0, 0)),
		gfx.Stop(sixth, gfx.RGB(255, 255, 0)),
		gfx.Stop(2*sixth, gfx.RGB(0, 255, 0)),
		gfx.Stop(3*sixth, gfx.RGB(0, 255, 255)),
		gfx.Stop(4*sixth, gfx.RGB(0, 0, 255)),
		gfx.Stop(5*sixth, gfx.RGB(255, 0, 255)),
		gfx.Stop(1, gfx.RGB(255, 0, 0)),
	})
	d.Canvas.RoundedOutline(d.Rect, 4, 1, d.Fade(d.Theme.Border))

	y := d.Rect.Y + float32(f.color.h/360)*d.Rect.Height
	d.Canvas.Fill(gfx.Rect{X: d.Rect.X, Y: y - 1, Width: d.Rect.Width, Height: 2}, gfx.RGB(255, 255, 255))
}

// pickSV 处理色域上的按下与拖动；松开时才记一次历史。
func (f *Feature) pickSV(event gfx.PointerEvent) gfx.EventResult {
	switch event.Kind {
	case gfx.PointerDown:
	case gfx.PointerMove:
		if !event.Captured {
			return gfx.EventResult{}
		}
	case gfx.PointerUp:
		f.addColorHistory(f.color.current)
		return gfx.EventResult{Handled: true, Repaint: true}
	default:
		return gfx.EventResult{}
	}
	r := f.color.svRect
	if r.Width <= 0 || r.Height <= 0 {
		return gfx.EventResult{}
	}
	f.color.s = clamp01(float64((event.X - r.X) / r.Width))
	f.color.v = 1 - clamp01(float64((event.Y-r.Y)/r.Height))
	f.color.current = hsvToRGB(f.color.h, f.color.s, f.color.v)
	f.color.input = f.color.current.hex()
	f.color.err = ""
	f.invalidate()
	return gfx.EventResult{Handled: true, Repaint: true}
}

// pickHue 处理色相条上的按下与拖动。
func (f *Feature) pickHue(event gfx.PointerEvent) gfx.EventResult {
	switch event.Kind {
	case gfx.PointerDown:
	case gfx.PointerMove:
		if !event.Captured {
			return gfx.EventResult{}
		}
	case gfx.PointerUp:
		f.addColorHistory(f.color.current)
		return gfx.EventResult{Handled: true, Repaint: true}
	default:
		return gfx.EventResult{}
	}
	r := f.color.hueRect
	if r.Height <= 0 {
		return gfx.EventResult{}
	}
	f.color.h = clamp01(float64((event.Y-r.Y)/r.Height)) * 360
	f.color.current = hsvToRGB(f.color.h, f.color.s, f.color.v)
	f.color.input = f.color.current.hex()
	f.color.err = ""
	f.invalidate()
	return gfx.EventResult{Handled: true, Repaint: true}
}

// startEyedropper 进入吸管模式：系统光标变十字，点屏幕任意位置取色。
func (f *Feature) startEyedropper() {
	if f.color.picking {
		return
	}
	f.color.picking = true
	f.color.err = ""
	f.invalidate()

	go func() {
		r, g, b, err := platform.PickScreenColor(60 * time.Second)
		f.post(func() {
			f.color.picking = false
			switch {
			case err != nil && isPickCanceled(err):
				// 用户主动取消不算错误，安静回到原状态。
				f.invalidate()
			case err != nil:
				f.color.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.color.pickFailed"), err)
				f.invalidate()
			default:
				col := rgbColor{R: r, G: g, B: b}
				f.setColor(col, true)
				f.toaster.Show(f.deps.I18n.Tf("tools.color.picked", "hex", col.hex()), "", ui.ToastSuccess)
			}
		})
	}()
}

// isPickCanceled 区分「用户取消」与真正的失败。
func isPickCanceled(err error) bool { return errors.Is(err, platform.ErrPickCanceled) }

// parseHexColor 接受 #RGB、#RRGGBB（可省略 #）。
func parseHexColor(s string) (rgbColor, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "#")
	switch len(s) {
	case 3:
		var comp [3]uint8
		for i := 0; i < 3; i++ {
			v, ok := hexNibble(s[i])
			if !ok {
				return rgbColor{}, fmt.Errorf("非法的十六进制颜色 %q", s)
			}
			comp[i] = v*16 + v
		}
		return rgbColor{comp[0], comp[1], comp[2]}, nil
	case 6:
		var comp [3]uint8
		for i := 0; i < 3; i++ {
			hi, ok1 := hexNibble(s[2*i])
			lo, ok2 := hexNibble(s[2*i+1])
			if !ok1 || !ok2 {
				return rgbColor{}, fmt.Errorf("非法的十六进制颜色 %q", s)
			}
			comp[i] = hi*16 + lo
		}
		return rgbColor{comp[0], comp[1], comp[2]}, nil
	default:
		return rgbColor{}, fmt.Errorf("颜色需为 #RGB 或 #RRGGBB")
	}
}

// hexNibble 把单个十六进制字符转成 0~15。
func hexNibble(b byte) (uint8, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// rgbToHSL 返回 h(0~360)、s/l(0~1)。
func rgbToHSL(c rgbColor) (h, s, l float64) {
	r := float64(c.R) / 255
	g := float64(c.G) / 255
	b := float64(c.B) / 255
	maxV := math.Max(r, math.Max(g, b))
	minV := math.Min(r, math.Min(g, b))
	l = (maxV + minV) / 2
	if maxV == minV {
		return 0, 0, l
	}
	d := maxV - minV
	s = d / (1 - math.Abs(2*l-1))
	switch maxV {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	return h, s, l
}

// hslToRGB 把 h(0~360)、s/l(0~1) 转回 RGB。
func hslToRGB(h, s, l float64) rgbColor {
	h = wrapHue(h)
	s = clamp01(s)
	l = clamp01(l)
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	return rgbColor{
		R: uint8(math.Round((sectorR(h, c, x) + m) * 255)),
		G: uint8(math.Round((sectorG(h, c, x) + m) * 255)),
		B: uint8(math.Round((sectorB(h, c, x) + m) * 255)),
	}
}

// rgbToHSV 返回 h(0~360)、s/v(0~1)。
func rgbToHSV(c rgbColor) (h, s, v float64) {
	r := float64(c.R) / 255
	g := float64(c.G) / 255
	b := float64(c.B) / 255
	maxV := math.Max(r, math.Max(g, b))
	minV := math.Min(r, math.Min(g, b))
	v = maxV
	d := maxV - minV
	if maxV == 0 {
		return 0, 0, 0
	}
	s = d / maxV
	if d == 0 {
		return 0, s, v
	}
	switch maxV {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	return h, s, v
}

// hsvToRGB 把 h(0~360)、s/v(0~1) 转成 RGB。
func hsvToRGB(h, s, v float64) rgbColor {
	h = wrapHue(h)
	s = clamp01(s)
	v = clamp01(v)
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
	return rgbColor{
		R: uint8(math.Round((sectorR(h, c, x) + m) * 255)),
		G: uint8(math.Round((sectorG(h, c, x) + m) * 255)),
		B: uint8(math.Round((sectorB(h, c, x) + m) * 255)),
	}
}

// 色相扇区：HSL 与 HSV 的扇区划分相同，只有 c/x/m 的来源不同。
func sectorR(h, c, x float64) float64 {
	switch {
	case h < 60:
		return c
	case h < 120:
		return x
	case h < 180:
		return 0
	case h < 240:
		return 0
	case h < 300:
		return x
	default:
		return c
	}
}

func sectorG(h, c, x float64) float64 {
	switch {
	case h < 60:
		return x
	case h < 120:
		return c
	case h < 180:
		return c
	case h < 240:
		return x
	case h < 300:
		return 0
	default:
		return 0
	}
}

func sectorB(h, c, x float64) float64 {
	switch {
	case h < 60:
		return 0
	case h < 120:
		return 0
	case h < 180:
		return x
	case h < 240:
		return c
	case h < 300:
		return c
	default:
		return x
	}
}

// paletteFor 按方案生成 5 个颜色。
func paletteFor(base rgbColor, scheme colorScheme) []rgbColor {
	h, s, l := rgbToHSL(base)
	shift := func(dh, dl float64) rgbColor {
		return hslToRGB(h+dh, s, l+dl)
	}
	switch scheme {
	case schemeAnalogous:
		return []rgbColor{shift(-60, 0), shift(-30, 0), shift(0, 0), shift(30, 0), shift(60, 0)}
	case schemeTriadic:
		return []rgbColor{shift(0, 0), shift(120, 0), shift(240, 0), shift(0, 0.18), shift(120, -0.12)}
	case schemeTetradic:
		return []rgbColor{shift(0, 0), shift(90, 0), shift(180, 0), shift(270, 0), shift(0, 0.15)}
	case schemeShades:
		return []rgbColor{
			hslToRGB(h, s, 0.15), hslToRGB(h, s, 0.30), hslToRGB(h, s, 0.50),
			hslToRGB(h, s, 0.70), hslToRGB(h, s, 0.85),
		}
	default:
		return []rgbColor{shift(0, 0), shift(180, 0), shift(0, 0.15), shift(180, 0.15), shift(0, -0.15)}
	}
}

// wrapHue 把色相折回 [0, 360)。
func wrapHue(h float64) float64 {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	return h
}

// clamp01 把值限制在 [0, 1]。
func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }
