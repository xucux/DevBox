package lanchat

import (
	"math/rand/v2"
	"strconv"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 骰子消息：Kind=dice，Text 存点数。
//
// 骰面是项目内第一处自绘（Box.Draw + gfx.Canvas）：先用 Elevate 落投影，
// 再用 FillGradient 做「上亮下暗」的塑料面，最后用 Rounded 画凹刻圆点。
// 颜色一律从主题派生：浅色主题偏纸白，深色主题偏中性灰，都不写死 hex。
const (
	diceSize = 64
	diceMin  = 1
	diceMax  = 6
)

// rollDice 返回一次掷骰结果（1–6）。
func rollDice() int { return rand.IntN(diceMax-diceMin+1) + diceMin }

// sendDice 掷一枚骰子并发送。不碰输入框：用户正打到一半的文字要留着。
func (f *Feature) sendDice() {
	if f.chat == nil || f.activeConv == "" {
		return
	}
	f.sendMessageKind(MsgKindDice, strconv.Itoa(rollDice()), false)
}

// diceValue 把消息正文解析成合法点数；脏数据回落到 1，不让界面画出空骰子。
func diceValue(text string) int {
	value, err := strconv.Atoi(text)
	if err != nil || value < diceMin || value > diceMax {
		return diceMin
	}
	return value
}

// dicePips 返回点数的点位，坐标归一化到 0/0.5/1 的九宫格。
func dicePips(value int) [][2]float32 {
	switch value {
	case 2:
		return [][2]float32{{0, 0}, {1, 1}}
	case 3:
		return [][2]float32{{0, 0}, {0.5, 0.5}, {1, 1}}
	case 4:
		return [][2]float32{{0, 0}, {1, 0}, {0, 1}, {1, 1}}
	case 5:
		return [][2]float32{{0, 0}, {1, 0}, {0.5, 0.5}, {0, 1}, {1, 1}}
	case 6:
		return [][2]float32{{0, 0}, {1, 0}, {0, 0.5}, {1, 0.5}, {0, 1}, {1, 1}}
	default:
		return [][2]float32{{0.5, 0.5}}
	}
}

// diceView 在当前位置声明一枚骰子。
func diceView(c ui.C, value int, size float32) {
	ui.Column(c).Size(size, size).Draw(func(d *ui.DrawContext) {
		drawDice(d, value)
	})
}

// drawDice 画骰体与点位；尺寸取自元素实际矩形，DPI 与布局变化都不用改调用方。
func drawDice(d *ui.DrawContext, value int) {
	rect := d.Rect
	size := min(rect.Width, rect.Height)
	if size <= 4 {
		return
	}
	theme := *d.Theme
	canvas := d.Canvas

	// 投影会画到元素矩形之外，向内收一点避免被父容器裁掉。
	inset := size * 0.055
	face := gfx.Rect{
		X:      rect.X + inset,
		Y:      rect.Y + inset,
		Width:  size - 2*inset,
		Height: size - 2*inset,
	}
	faceSize := min(face.Width, face.Height)
	radius := faceSize * 0.2

	hi, lo, edge, pip, sheen := dicePalette(theme)
	canvas.Elevate(face, radius, gfx.ShadowMD)
	canvas.FillGradient(face, radius, 135, []gfx.GradientStop{
		gfx.Stop(0, hi),
		gfx.Stop(1, lo),
	})
	canvas.RoundedBorder(face, radius, 1, edge, gfx.Color{})

	// 顶部一道窄高光：塑料骰子的倒角，比整面纯渐变更像实物。
	// 只占面上沿一小条，太高会变成「白条」而不是受光边。
	sheenRect := gfx.Rect{
		X:      face.X + faceSize*0.18,
		Y:      face.Y + faceSize*0.06,
		Width:  faceSize * 0.64,
		Height: faceSize * 0.09,
	}
	canvas.Rounded(sheenRect, sheenRect.Height/2, sheen)

	pipRadius := faceSize * 0.072
	pit := diceMix(lo, gfx.Color{}, 0.18)
	for _, point := range dicePips(value) {
		cx := face.X + face.Width*(0.24+point[0]*0.52)
		cy := face.Y + face.Height*(0.24+point[1]*0.52)
		// 先垫一层略大的暗色，边缘就有「凹刻」的厚度。
		canvas.Rounded(gfx.Rect{
			X: cx - pipRadius*1.18, Y: cy - pipRadius*1.18,
			Width: pipRadius * 2.36, Height: pipRadius * 2.36,
		}, pipRadius, pit)
		canvas.Rounded(gfx.Rect{
			X: cx - pipRadius, Y: cy - pipRadius,
			Width: pipRadius * 2, Height: pipRadius * 2,
		}, pipRadius, pip)
	}
}

// dicePalette 派生骰面配色：亮面、暗面、描边、点数、高光。
func dicePalette(theme gfx.Theme) (hi, lo, edge, pip, sheen gfx.Color) {
	if kit.IsDark(theme) {
		// 深色主题的背景很暗：骰面要明显亮于背景才看得出形状，点数则压回深色。
		hi = diceMix(theme.Card, theme.Foreground, 0.42)
		lo = diceMix(theme.Card, theme.Foreground, 0.22)
		edge = diceMix(theme.Border, theme.Foreground, 0.30)
		pip = theme.Background
		sheen = diceMix(hi, theme.Foreground, 0.30)
		sheen.Alpha = 0.12
		return
	}
	hi = diceMix(theme.Card, theme.Background, 0.90)
	lo = diceMix(theme.Card, theme.Muted, 0.55)
	edge = theme.Border
	pip = theme.Foreground
	sheen = diceMix(hi, theme.Background, 0.55)
	sheen.Alpha = 0.55
	return
}

// diceMix 在线性分量上把 base 向 tint 插值；kit.mix 未导出，这里保留同样的语义。
func diceMix(base, tint gfx.Color, t float32) gfx.Color {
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

// diceContent 画骰子气泡内容：一枚拟物骰子 + 点数文字。
func (f *Feature) diceContent(c ui.C, msg Message) {
	value := diceValue(msg.Text)
	cc := c.Key("lanchat.dice." + msg.ID)
	ui.Row(cc).Items(ui.Center).Gap(10).Children(func() {
		diceView(cc, value, diceSize)
		ui.Column(cc).Gap(2).Children(func() {
			ui.Text(cc, f.deps.I18n.Tf("lanchat.dice.label", "n", strconv.Itoa(value))).
				FontSize(13).Bold()
			ui.Text(cc, f.deps.I18n.T("lanchat.dice.hint")).FontSize(9).Muted()
		})
	})
}
