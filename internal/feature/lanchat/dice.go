package lanchat

import (
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 骰子消息：Kind=dice，Text 存点数（1–6）。
//
// 骰子按三维六面体渲染（见 dice3d.go）：翻滚时在透视下真旋转、跳起再落地，
// 最后停在点数那一面并带一点侧倾。颜色一律从主题派生：浅色主题偏纸白，
// 深色主题偏中性灰，都不写死 hex。
//
// 点数是发送时就定死的（双方看到一致的结果），但界面不立刻揭晓：气泡先滚
// 3 秒，到点才定格并显示「N 点」。
const (
	diceSize = 88
	diceMin  = 1
	diceMax  = 6

	// diceRollDuration 是滚完多久才揭晓结果。
	diceRollDuration = 3 * time.Second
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

// diceRollFor 维护一条骰子消息的动画时钟。
//
// 首次绘制时登记起点并请求下一帧，3 秒后返回定格姿态；历史消息（重启、离线补同步）
// 直接定格，不然每次打开聊天都会把旧骰子重滚一遍。
func (f *Feature) diceRollFor(c ui.C, msg Message, final int) (dicePose, bool) {
	canvas := c.Canvas()
	began, started := f.diceRoll[msg.ID]
	if !started {
		if time.Since(msg.TS) > diceRollWindow {
			return dicePose{rot: diceFixedRotation(final)}, true
		}
		began = canvas.Now()
		if f.diceRoll == nil {
			f.diceRoll = map[string]time.Duration{}
		}
		f.diceRoll[msg.ID] = began
	}
	pose, settled := diceRollPose(msg.ID, canvas.Now()-began, final)
	if !settled {
		canvas.RequestFrame()
	}
	return pose, settled
}

// dicePalette 派生骰面配色：亮面、暗面、描边、点数、高光。
func dicePalette(theme gfx.Theme) (hi, lo, edge, pip, sheen gfx.Color) {
	if kit.IsDark(theme) {
		// 深色主题的背景很暗：骰面要明显亮于背景才看得出形状，点数则压回深色。
		// 亮暗两档拉开距离，三维骰子的三个可见面才有明确的光照层次。
		hi = diceMix(theme.Card, theme.Foreground, 0.52)
		lo = diceMix(theme.Card, theme.Foreground, 0.14)
		edge = diceMix(theme.Border, theme.Foreground, 0.25)
		pip = theme.Background
		sheen = diceMix(hi, theme.Foreground, 0.30)
		sheen.Alpha = 0.12
		return
	}
	hi = diceMix(theme.Card, theme.Background, 0.90)
	lo = diceMix(theme.Card, theme.Foreground, 0.20)
	edge = diceMix(theme.Border, theme.Foreground, 0.28)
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

// diceContent 画骰子气泡内容：一枚三维骰子 + 点数文字。
//
// 滚动中骰子在三维空间翻滚、跳起，文字显示「掷骰中…」；3 秒后定格到真实点数。
func (f *Feature) diceContent(c ui.C, msg Message) {
	final := diceValue(msg.Text)
	pose, settled := f.diceRollFor(c, msg, final)
	cc := c.Key("lanchat.dice." + msg.ID)
	ui.Row(cc).Items(ui.Center).Gap(10).Children(func() {
		diceView(cc, diceSize, pose)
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
