package lanchat

import (
	"math"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 骰子消息：Kind=dice，Text 存点数。
//
// 骰面是项目内第一处自绘（Box.Draw + gfx.Canvas）：先用 Elevate 落投影，
// 再用 FillGradient 做「上亮下暗」的塑料面，最后用 Rounded 画凹刻圆点。
// 颜色一律从主题派生：浅色主题偏纸白，深色主题偏中性灰，都不写死 hex。
//
// 点数是发送时就定死的（双方看到一致的结果），但界面不立刻揭晓：气泡先滚
// 3 秒（快速换面 + 横向压缩模拟翻转），到点才定格并显示「N 点」。
const (
	diceSize = 64
	diceMin  = 1
	diceMax  = 6

	// diceRollDuration 是滚完多久才揭晓结果。
	diceRollDuration = 3 * time.Second
	// diceRollFaceStep 是滚动时换面的间隔；diceRollFlip 是一次翻转（压扁再展开）的周期。
	diceRollFaceStep = 140 * time.Millisecond
	diceRollFlip     = 280 * time.Millisecond
	// diceRollWindow：只有「刚发出/刚收到」的骰子才播动画，历史消息与离线补同步直接定格，
	// 否则每次重启聊天都会把旧骰子重滚一遍。
	diceRollWindow = 15 * time.Second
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

// diceView 在当前位置声明一枚骰子；squash 是横向压缩比例（翻转动画用，1 为正面）。
func diceView(c ui.C, value int, size, squash float32) {
	if squash <= 0 || squash > 1 {
		squash = 1
	}
	ui.Column(c).Size(size, size).Draw(func(d *ui.DrawContext) {
		drawDice(d, value, squash)
	})
}

// drawDice 画骰体与点位；尺寸取自元素实际矩形，DPI 与布局变化都不用改调用方。
//
// squash < 1 时骰面横向收窄、高度不变、水平居中：这是翻面时的透视，宽度压到最窄的
// 那一帧正好换面，看起来就是在翻转，而不是简单地换数字。
func drawDice(d *ui.DrawContext, value int, squash float32) {
	rect := d.Rect
	size := min(rect.Width, rect.Height)
	if size <= 4 || squash <= 0.02 {
		return
	}
	theme := *d.Theme
	canvas := d.Canvas

	// 投影会画到元素矩形之外，向内收一点避免被父容器裁掉。
	inset := size * 0.055
	drawWidth := max(rect.Width*squash, 2)
	face := gfx.Rect{
		X:      rect.X + (rect.Width-drawWidth)/2 + inset,
		Y:      rect.Y + inset,
		Width:  max(drawWidth-2*inset, 1),
		Height: size - 2*inset,
	}
	radius := min(face.Width, face.Height) * 0.2
	// 圆点与高光按高度算：面被压窄时点距跟着收，点本身不该跟着变形。
	pipRadius := face.Height * 0.072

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
		X:      face.X + face.Width*0.18,
		Y:      face.Y + face.Height*0.06,
		Width:  face.Width * 0.64,
		Height: face.Height * 0.09,
	}
	canvas.Rounded(sheenRect, sheenRect.Height/2, sheen)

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

// diceRollFrame 由「已滚了多久」推出这一帧该显示哪一面、压多窄、是否已经揭晓。
//
// 纯函数：不碰画布也不读时钟，单测可以直接喂时间点。
func diceRollFrame(id string, elapsed time.Duration, final int) (int, float32, bool) {
	if elapsed >= diceRollDuration {
		return final, 1, true
	}
	if elapsed < 0 {
		elapsed = 0
	}
	face := diceFaceAt(id, int(elapsed/diceRollFaceStep))
	// 最后半个翻转周期先收束到真实点数：停下来的那一下看到的就是结果，不会「先定后跳」。
	if diceRollDuration-elapsed < diceRollFlip {
		face = final
	}
	phase := float32(elapsed%diceRollFlip) / float32(diceRollFlip)
	// cos(phase·π) 在 1→-1→1 之间走一趟，取绝对值就是「正面→侧棱→正面」的压缩。
	squash := 0.22 + 0.78*float32(math.Abs(math.Cos(float64(phase)*math.Pi)))
	return face, squash, false
}

// diceFaceAt 是一条消息在某一帧显示的点数：用 ID 与帧序号散列，稳定且不用全局随机源。
func diceFaceAt(id string, step int) int {
	var hash uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		hash ^= uint32(id[i])
		hash *= 16777619
	}
	hash ^= uint32(step+1) * 2654435761
	return int(hash%uint32(diceMax-diceMin+1)) + diceMin
}

// diceRollFor 维护一条骰子消息的动画时钟。
//
// 首次绘制时登记起点并请求下一帧，3 秒后返回真实点数；历史消息（重启、离线补同步）
// 直接定格，不然每次打开聊天都会把旧骰子重滚一遍。
func (f *Feature) diceRollFor(c ui.C, msg Message, final int) (int, float32, bool) {
	canvas := c.Canvas()
	began, started := f.diceRoll[msg.ID]
	if !started {
		if time.Since(msg.TS) > diceRollWindow {
			return final, 1, true
		}
		began = canvas.Now()
		if f.diceRoll == nil {
			f.diceRoll = map[string]time.Duration{}
		}
		f.diceRoll[msg.ID] = began
	}
	face, squash, settled := diceRollFrame(msg.ID, canvas.Now()-began, final)
	if !settled {
		canvas.RequestFrame()
	}
	return face, squash, settled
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
//
// 滚动中骰子快速换面、左右压缩，文字显示「掷骰中…」；3 秒后定格到真实点数。
func (f *Feature) diceContent(c ui.C, msg Message) {
	final := diceValue(msg.Text)
	face, squash, settled := f.diceRollFor(c, msg, final)
	cc := c.Key("lanchat.dice." + msg.ID)
	ui.Row(cc).Items(ui.Center).Gap(10).Children(func() {
		diceView(cc, face, diceSize, squash)
		ui.Column(cc).Gap(2).Children(func() {
			label := f.deps.I18n.Tf("lanchat.dice.label", "n", strconv.Itoa(final))
			if !settled {
				label = f.deps.I18n.T("lanchat.dice.rolling")
			}
			ui.Text(cc, label).FontSize(13).Bold()
			ui.Text(cc, f.deps.I18n.T("lanchat.dice.hint")).FontSize(9).Muted()
		})
	})
}
