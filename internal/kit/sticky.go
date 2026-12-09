package kit

import "github.com/vivaui/viva/gfx"

// StickyColor 是便签颜色标识，落盘到 stickies.json。
type StickyColor string

const (
	StickyAmber StickyColor = "amber"
	StickyBlue  StickyColor = "blue"
	StickyGreen StickyColor = "green"
	StickyRose  StickyColor = "rose"
	StickySlate StickyColor = "slate"
)

var stickyHues = map[StickyColor]gfx.Color{
	StickyAmber: gfx.RGB(0xE0, 0xA8, 0x2E),
	StickyBlue:  gfx.RGB(0x3B, 0x82, 0xF6),
	StickyGreen: gfx.RGB(0x22, 0xA0, 0x6B),
	StickyRose:  gfx.RGB(0xE0, 0x50, 0x7A),
	StickySlate: gfx.RGB(0x7C, 0x87, 0x98),
}

// StickyColors 按界面展示顺序返回全部便签色。
func StickyColors() []StickyColor {
	return []StickyColor{StickyAmber, StickyBlue, StickyGreen, StickyRose, StickySlate}
}

// NormalizeStickyColor 把配置/文件里的值归一化，未知按 amber。
func NormalizeStickyColor(raw string) StickyColor {
	if _, ok := stickyHues[StickyColor(raw)]; ok {
		return StickyColor(raw)
	}
	return StickyAmber
}

// StickyHue 返回该色的纯色（用于色块选择器）。
func StickyHue(id StickyColor) gfx.Color { return stickyHues[NormalizeStickyColor(string(id))] }

// StickySurface 返回卡片底色：在主题卡片色上混入该色的柔和版本。
//
// 深色下混入比例更高（深底上低比例看不出来），并用主题卡片色做基底，
// 保证便签既带颜色又不脱离整体主题。
func StickySurface(base gfx.Color, id StickyColor, dark bool) gfx.Color {
	amount := float32(0.12)
	if dark {
		amount = 0.22
	}
	return TintSurface(base, StickyHue(id), amount)
}
