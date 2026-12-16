// Package kit 放跨功能复用的界面基础设施：主题、国际化、通用提示。
//
// 页面只允许通过 Theme 令牌取色，禁止在 feature 里写死颜色。
package kit

import (
	"math"

	"github.com/vivaui/viva/gfx"
)

// ThemeID 是配色方案标识，落盘到 config.json 的 ui.theme。
type ThemeID string

const (
	ThemeMono     ThemeID = "mono"
	ThemeMint     ThemeID = "mint"
	ThemeDeepSeek ThemeID = "deepseek"
	ThemeClaude   ThemeID = "claude"
	ThemeNvidia   ThemeID = "nvidia"
)

// modeColors 是一套配色在某个明暗模式下的显式色值。
//
// 背景分三层（canvas → page → card），前景与边框单独给值；
// 品牌色只出现在 accent 上，不再混进中性表面——混色会把层级差值稀释掉。
type modeColors struct {
	accent, onAccent   gfx.Color
	canvas, page, card gfx.Color
	hover, border      gfx.Color
}

// palette 是一套配色：明暗两组显式色值与控件圆角。
// radius 为 0 表示沿用框架默认；控件高度与字号不动——窗口最小 900×560，
// 改高度会让现有布局溢出。
type palette struct {
	id     ThemeID
	light  modeColors
	dark   modeColors
	radius float32
}

// colors 按固定顺序构造一组明暗色值，减少字面量写错字段的机会。
func colors(accent, onAccent, canvas, page, card, hover, border uint32) modeColors {
	return modeColors{
		accent:   gfx.RGB24(accent),
		onAccent: gfx.RGB24(onAccent),
		canvas:   gfx.RGB24(canvas),
		page:     gfx.RGB24(page),
		card:     gfx.RGB24(card),
		hover:    gfx.RGB24(hover),
		border:   gfx.RGB24(border),
	}
}

// inkTokens 是明暗两套前景与语义色；四套配色共用，避免文字色随品牌漂移。
type inkTokens struct {
	fg, muted          gfx.Color
	success, danger    gfx.Color
	dangerInk, warning gfx.Color
}

var (
	lightInk = inkTokens{
		fg: gfx.RGB24(0x14171C), muted: gfx.RGB24(0x5B6470),
		success: gfx.RGB24(0x15803D), danger: gfx.RGB24(0xDC2626),
		dangerInk: gfx.RGB24(0xFFFFFF), warning: gfx.RGB24(0xB45309),
	}
	darkInk = inkTokens{
		fg: gfx.RGB24(0xECEEF2), muted: gfx.RGB24(0x8A93A0),
		success: gfx.RGB24(0x4ADE80), danger: gfx.RGB24(0xF87171),
		dangerInk: gfx.RGB24(0x1A0B0B), warning: gfx.RGB24(0xFBBF24),
	}
)

// palettes 顺序即界面上的展示顺序。黑白保持纯中性，其余三套的灰阶带品牌色偏。
var palettes = []palette{
	{
		id:     ThemeMono,
		light:  colors(0x1A1A1A, 0xFFFFFF, 0xE8E8E8, 0xF2F2F2, 0xFAFAFA, 0xDEDEDE, 0xCBCBCB),
		dark:   colors(0xF2F2F2, 0x111111, 0x080808, 0x141414, 0x1E1E1E, 0x282828, 0x363636),
		radius: 5.5,
	},
	{
		// 薄荷：中性灰阶 + 一点清透的绿（参考 motty 的浅灰面板与薄荷 logo）。
		// 主色比 logo 的 #2BCA8B 压深到 #0B8457——亮绿配白字只有 2:1，过不了按钮的 4.5:1 门禁。
		id:     ThemeMint,
		light:  colors(0x0B8457, 0xFFFFFF, 0xE7E7EB, 0xF0F0F3, 0xF8F8FA, 0xDDDDE2, 0xCFCFD5),
		dark:   colors(0x34D399, 0x06231A, 0x111214, 0x17181B, 0x1F2025, 0x2A2B31, 0x34353C),
		radius: 8,
	},
	{
		id:     ThemeDeepSeek,
		light:  colors(0x4A67F4, 0xFFFFFF, 0xE5E9F6, 0xF3F5FC, 0xFBFCFE, 0xDCE2F1, 0xC9D1E4),
		dark:   colors(0x4A67F4, 0xFFFFFF, 0x070A12, 0x121722, 0x1D2331, 0x262D3D, 0x343D50),
		radius: 7.5,
	},
	{
		id:     ThemeClaude,
		light:  colors(0xB55A3B, 0xFFFFFF, 0xEDE7E1, 0xF7F3EF, 0xFDFBF9, 0xE3D9CF, 0xD4C7BB),
		dark:   colors(0xD97757, 0x231208, 0x0E0907, 0x181310, 0x221B16, 0x2B221B, 0x3B2F27),
		radius: 9,
	},
	{
		id:     ThemeNvidia,
		light:  colors(0x76B900, 0x0A1400, 0xE6EADB, 0xF4F6F0, 0xFCFDF9, 0xDCE2D1, 0xCBD2BE),
		dark:   colors(0x8CD60A, 0x0A1400, 0x080B05, 0x13170E, 0x1C2216, 0x252C1C, 0x333B27),
		radius: 6.5,
	},
}

// chartFade 是图表色向背景渐隐的比例：主色打头，其余四档逐渐贴近背景，
// 黑白方案下就是一条灰阶。框架默认的图表色是固定的蓝色梯度，不随配色变化。
var chartFade = [5]float32{0, 0.18, 0.34, 0.5, 0.64}

// ThemeIDs 返回全部配色标识。
func ThemeIDs() []ThemeID {
	ids := make([]ThemeID, 0, len(palettes))
	for _, p := range palettes {
		ids = append(ids, p.id)
	}
	return ids
}

// NormalizeThemeID 把配置里的字符串归一化成受支持的配色，未知时用 mono。
func NormalizeThemeID(raw string) ThemeID {
	for _, p := range palettes {
		if string(p.id) == raw {
			return p.id
		}
	}
	return ThemeMono
}

// ThemeNameKey 返回配色名称的 i18n 键（theme.<id>）。
func ThemeNameKey(id ThemeID) string { return "theme." + string(id) }

// Build 以框架主题为基线，套用选中的品牌与明暗色板。
//
// 中性色（背景/卡片/边框/悬停）与前景色全部显式给出，不再按比例混入主色；
// 品牌色只落在 Primary/Ring 与少量强调面上。这样四套配色一眼可分，
// 背景→内容区→卡片的层级也不会被染色稀释。
func Build(id ThemeID, dark bool) gfx.Theme {
	theme := gfx.LightTheme()
	if dark {
		theme = gfx.DarkTheme()
	}
	p := paletteFor(id)
	c := p.light
	ink := lightInk
	if dark {
		c = p.dark
		ink = darkInk
	}
	if p.radius > 0 {
		theme.Metrics.RadiusControl = p.radius
	}

	// 弹窗内边距是框架写死的 Metrics.PadSurface + Metrics.GapItem（默认 16+8=24），
	// 浮层默认也是 PadSurface。桌面工具里这套尺寸偏空：一个只有两行字的确认弹窗
	// 四周各 24px，看起来「框大内容小」。统一收紧一档（弹窗 19、浮层 13），
	// 页面级留白仍由 kit.PagePad 单独控制，不受影响。
	theme.Metrics.PadSurface = 13
	theme.Metrics.GapItem = 6

	// 框架把 Background 当作 TextArea/编辑器以及 Outline 按钮的默认填充色，
	// 所以给 card（近白）而不是内容区的 page：编辑器与按钮保持「纸面」，
	// 内容区由 shell 用 PageSurface 单独铺色。
	theme.Background = c.card
	theme.Foreground = ink.fg
	theme.Card = c.card
	theme.CardForeground = ink.fg
	theme.CardElevated = mix(c.card, c.hover, 0.5)
	theme.Popover = c.card
	theme.PopoverForeground = ink.fg
	theme.Muted = mix(c.page, c.canvas, 0.35)
	theme.MutedForeground = ink.muted
	theme.Border = c.border
	theme.Hover = c.hover
	theme.Input = c.border
	theme.Primary = c.accent
	theme.PrimaryForeground = c.onAccent
	theme.Ring = c.accent

	// 选中行、文本选中与「浅底强调」共用一点品牌色；比例足够淡，不影响前景文字。
	weak := float32(0.15)
	if dark {
		weak = 0.22
	}
	theme.Secondary = mix(c.card, c.accent, weak)
	theme.SecondaryForeground = ink.fg
	theme.Accent = c.hover
	theme.AccentForeground = ink.fg
	theme.Selection = theme.Secondary
	theme.SelectionForeground = ink.fg

	theme.Success = ink.success
	theme.Danger = ink.danger
	theme.DangerForeground = ink.dangerInk
	theme.Warning = ink.warning

	// 图表色：主色向内容区渐隐的单色梯度，四套配色各不相同。
	for idx, fade := range chartFade {
		theme.Chart[idx] = mix(c.accent, c.page, fade)
	}

	// 兜底：即使某套色板的对比度没调好，也把文字推到可读范围。
	theme.Foreground = ensureContrast(theme.Foreground, 7.0, theme.Background, theme.Card)
	theme.MutedForeground = ensureContrast(theme.MutedForeground, 4.5, theme.Background, theme.Card)
	theme.CardForeground = ensureContrast(theme.CardForeground, 7.0, theme.Card, theme.CardElevated)
	theme.PopoverForeground = ensureContrast(theme.PopoverForeground, 7.0, theme.Popover)
	theme.SecondaryForeground = ensureContrast(theme.SecondaryForeground, 4.5, theme.Secondary)
	theme.AccentForeground = ensureContrast(theme.AccentForeground, 4.5, theme.Accent)
	theme.SelectionForeground = ensureContrast(theme.SelectionForeground, 4.5, theme.Selection)
	return theme
}

// relativeLuminance 按 WCAG 2.x 计算相对亮度。
func relativeLuminance(c gfx.Color) float64 {
	channel := func(v float32) float64 {
		f := float64(v)
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.Red) + 0.7152*channel(c.Green) + 0.0722*channel(c.Blue)
}

// ContrastRatio 返回两色的对比度（1~21），供测试与调试使用。
func ContrastRatio(a, b gfx.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// ensureContrast 在 fg 对给定底色的最小对比度不足时，把 fg 朝黑或白推进，
// 直到达标（最多推 50%）。底色偏暗就推向白、偏亮就推向黑。
func ensureContrast(fg gfx.Color, target float64, backgrounds ...gfx.Color) gfx.Color {
	if minContrast(fg, backgrounds) >= target {
		return fg
	}
	toward := gfx.RGB(0, 0, 0)
	if len(backgrounds) > 0 && relativeLuminance(backgrounds[0]) < 0.5 {
		toward = gfx.RGB(255, 255, 255)
	}
	for step := 1; step <= 10; step++ {
		candidate := mix(fg, toward, float32(step)*0.05)
		if minContrast(candidate, backgrounds) >= target {
			return candidate
		}
	}
	return fg
}

func minContrast(fg gfx.Color, backgrounds []gfx.Color) float64 {
	min := 21.0
	for _, bg := range backgrounds {
		if ratio := ContrastRatio(fg, bg); ratio < min {
			min = ratio
		}
	}
	return min
}

// mix 按 t∈[0,1] 把 tint 混进 base（sRGB 直接插值，低比例下与感知差异一致）。
// alpha 保持 base 的不变，避免把不透明表面改成半透明。
func mix(base, tint gfx.Color, t float32) gfx.Color {
	if t <= 0 {
		return base
	}
	if t > 1 {
		t = 1
	}
	return gfx.Color{
		Red:   base.Red + (tint.Red-base.Red)*t,
		Green: base.Green + (tint.Green-base.Green)*t,
		Blue:  base.Blue + (tint.Blue-base.Blue)*t,
		Alpha: base.Alpha,
	}
}

func paletteFor(id ThemeID) palette {
	for _, p := range palettes {
		if p.id == id {
			return p
		}
	}
	return palettes[0]
}

// EnsureContrast 是内部 ensureContrast 的导出入口：feature 给自绘卡片配色时用，
// 保证文字在自己选的底色上仍然可读。
func EnsureContrast(fg gfx.Color, target float64, backgrounds ...gfx.Color) gfx.Color {
	return ensureContrast(fg, target, backgrounds...)
}

// TintSurface 把 hue 按 t 混进 base，用于便签这类需要「柔和底色」的表面。
func TintSurface(base, hue gfx.Color, t float32) gfx.Color { return mix(base, hue, t) }

// PageSurface 返回功能页内容区底色：直接取色板里的 page，
// 让「侧栏 → 内容区 → 卡片」三层由设计值决定，而不是从其它令牌里凑。
func PageSurface(id ThemeID, dark bool) gfx.Color {
	p := paletteFor(id)
	if dark {
		return p.dark.page
	}
	return p.light.page
}

// SidebarSurface 返回左侧导航底色：取色板里的 canvas，比内容区低一档。
func SidebarSurface(id ThemeID, dark bool) gfx.Color {
	p := paletteFor(id)
	if dark {
		return p.dark.canvas
	}
	return p.light.canvas
}

// BubbleSurface 返回聊天气泡底色：对方用下沉表面轻混前景，自己用强调色再压深一档。
// 深色下自己气泡的混入比例低一些，避免底色变浅后前景文字掉到 4.5:1 以下。
// 对方气泡的混入量比早期版本略高：纯 Muted 在深色页面里几乎和背景同色，看不出气泡形状。
func BubbleSurface(theme gfx.Theme, own bool) gfx.Color {
	if own {
		tint := float32(0.22)
		if IsDark(theme) {
			tint = 0.16
		}
		return mix(theme.Secondary, theme.Primary, tint)
	}
	tint := float32(0.07)
	if IsDark(theme) {
		tint = 0.10
	}
	return mix(theme.Muted, theme.Foreground, tint)
}

// BubbleShadow 返回气泡投影的层级：深色背景上阴影本来就看不见，用最小档避免发灰。
func BubbleShadow(theme gfx.Theme) gfx.ShadowLevel {
	if IsDark(theme) {
		return gfx.ShadowXS
	}
	return gfx.ShadowSM
}

// IsDark 判断一套主题是不是深色（按背景亮度，不依赖调用方记住模式）。
func IsDark(theme gfx.Theme) bool { return relativeLuminance(theme.Background) < 0.5 }

// LinkColor 返回正文里链接的颜色。
//
// 不用主题 Primary：那是品牌色（暖橙 / 橄榄绿 / 粉紫），和 @ 提及撞色，
// 链接也就失去了「这是能点开的网址」这一层约定俗成的蓝。深色下提亮一档，
// 保证在气泡底色上仍有 4.5:1 以上的对比度。
func LinkColor(theme gfx.Theme) gfx.Color {
	if IsDark(theme) {
		return gfx.RGB24(0x7FB0FF)
	}
	return gfx.RGB24(0x1A5FD0)
}

// StoneColors 返回棋类对弈双方的棋子填色与描边。
//
// 填色是固定深浅两色，不随主题走：跟随主题的「白子」在浅色模式下会与背景撞色
// （浅灰 Muted 几乎不可见）。描边取 MutedForeground，保证浅背景上的浅子、
// 深背景上的深子都有轮廓可辨。
func StoneColors(theme gfx.Theme) (dark, light, border gfx.Color) {
	return gfx.RGB24(0x2E333D), gfx.RGB24(0xF3F4F6), theme.MutedForeground
}

// GameColors 是牌桌 / 纸牌 / 麻将牌 / 棋盘等对局界面专用色。
//
// 「实物」颜色（纸牌纸面、麻将象牙白、棋盘木色、棋子、牌背）是固定色，
// 不随明暗主题反相；牌桌底、座位面板与金色高亮随主题取明暗两套值，
// 其余页面表面与文字仍然从 gfx.Theme 取。
type GameColors struct {
	CardFrom, CardTo         gfx.Color // 纸牌纸面渐变（固定）
	CardInk, SuitRed         gfx.Color // 牌面墨色、红桃/方块/大王（固定）
	CardEdge                 gfx.Color // 牌面内描边
	CardBackFrom, CardBackTo gfx.Color // 牌背渐变（固定）
	CardBackEdge             gfx.Color

	TableFrom, TableTo      gfx.Color // 牌桌底渐变
	TableBorder             gfx.Color
	SeatSurface, SeatBorder gfx.Color // 座位面板半透明底与描边

	WoodFrom, WoodTo                 gfx.Color // 五子棋棋盘木色（固定）
	WoodLine, WoodInk                gfx.Color
	StoneDark, StoneLight, StoneEdge gfx.Color
	StoneLastLight                   gfx.Color // 黑子上的最后一手标记点
	StoneLastDark                    gfx.Color // 白子上的最后一手标记点
	GhostBlack, GhostWhite           gfx.Color // 空位悬停预落子

	Gold, GoldSoft gfx.Color // 地主 / 响应高亮 / 胡牌强调

	TileFrom, TileTo gfx.Color // 麻将牌面象牙白（固定）
	TileEdge         gfx.Color // 牌张底部厚度与描边
	TileWan          gfx.Color // 万
	TileTiao         gfx.Color // 条
	TileTong         gfx.Color // 筒
	TileWind         gfx.Color // 东南西北
	TileZhong        gfx.Color // 红中
	TileFa           gfx.Color // 发财
	TileBai          gfx.Color // 白板
}

// GamePalette 返回当前主题下的游戏专用色。
func GamePalette(theme gfx.Theme) GameColors {
	darkFill, lightFill, stoneEdge := StoneColors(theme)
	pal := GameColors{
		CardFrom:     gfx.RGB24(0xFFFFFF),
		CardTo:       gfx.RGB24(0xEFF1F6),
		CardInk:      gfx.RGB24(0x1A1F2B),
		SuitRed:      gfx.RGB24(0xD5433A),
		CardEdge:     gfx.RGBA(15, 23, 42, 0.14),
		CardBackFrom: gfx.RGB24(0x4462E8),
		CardBackTo:   gfx.RGB24(0x2A3FA8),
		CardBackEdge: gfx.RGBA(255, 255, 255, 0.34),

		WoodFrom:       gfx.RGB24(0xE2C48C),
		WoodTo:         gfx.RGB24(0xCFAE72),
		WoodLine:       gfx.RGB24(0x7A5A30),
		WoodInk:        gfx.RGB24(0x5E421E),
		StoneDark:      darkFill,
		StoneLight:     lightFill,
		StoneEdge:      stoneEdge,
		StoneLastLight: gfx.RGB24(0xF87171),
		StoneLastDark:  gfx.RGB24(0x1E232B),
		GhostBlack:     gfx.RGBA(22, 26, 34, 0.32),
		GhostWhite:     gfx.RGBA(255, 255, 255, 0.58),

		TileFrom:  gfx.RGB24(0xFFFEF8),
		TileTo:    gfx.RGB24(0xF0EADA),
		TileEdge:  gfx.RGB24(0xBFB393),
		TileWan:   gfx.RGB24(0xB23A32),
		TileTiao:  gfx.RGB24(0x1F7A4D),
		TileTong:  gfx.RGB24(0x2B5FA8),
		TileWind:  gfx.RGB24(0x2E3646),
		TileZhong: gfx.RGB24(0xC53030),
		TileFa:    gfx.RGB24(0x1F7A4D),
		TileBai:   gfx.RGB24(0x3F6BD8),
	}
	if IsDark(theme) {
		pal.TableFrom = gfx.RGB24(0x1B263D)
		pal.TableTo = gfx.RGB24(0x0E1524)
		pal.TableBorder = gfx.RGB24(0x2B3A56)
		pal.SeatSurface = gfx.RGBA(11, 17, 29, 0.55)
		pal.SeatBorder = gfx.RGB24(0x27344C)
		pal.Gold = gfx.RGB24(0xF2B84B)
		pal.GoldSoft = gfx.RGBA(242, 184, 75, 0.16)
	} else {
		pal.TableFrom = gfx.RGB24(0xF1F4FC)
		pal.TableTo = gfx.RGB24(0xE2E8F6)
		pal.TableBorder = gfx.RGB24(0xC7D0E4)
		pal.SeatSurface = gfx.RGBA(255, 255, 255, 0.72)
		pal.SeatBorder = gfx.RGB24(0xD5DDEF)
		pal.Gold = gfx.RGB24(0xB7791F)
		pal.GoldSoft = gfx.RGBA(183, 121, 31, 0.14)
	}
	return pal
}
