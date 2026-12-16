package lanchat

import (
	"strconv"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 本文件放三款牌桌与游戏聊天共用的视觉组件：扑克牌、牌背、立体棋子、
// 五子棋棋盘、麻将牌与牌型摘要。颜色全部来自 kit.GamePalette / c.Theme()，
// 页面不写死 hex。

// ---------- 通用小工具 ----------

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// gameCardSize 是扑克牌的四档尺寸：座位小牌 / 底牌 / 中央出牌区 / 手牌。
type gameCardSize int

const (
	cardTiny gameCardSize = iota
	cardMini
	cardMid
	cardHand
)

type gameCardMetrics struct {
	w, h, radius, pad              float32
	rankSize, suitSize, centerSize float32
	jokerRankSize, jokerCenterSize float32
}

func gameCardMetricsFor(sz gameCardSize) gameCardMetrics {
	switch sz {
	case cardTiny:
		return gameCardMetrics{w: 30, h: 42, radius: 4, pad: 3, rankSize: 9.5, suitSize: 8, centerSize: 15, jokerRankSize: 7, jokerCenterSize: 12}
	case cardMini:
		return gameCardMetrics{w: 37, h: 52, radius: 5, pad: 4, rankSize: 11, suitSize: 9, centerSize: 17, jokerRankSize: 9, jokerCenterSize: 15}
	case cardMid:
		return gameCardMetrics{w: 50, h: 70, radius: 6, pad: 5, rankSize: 13, suitSize: 10.5, centerSize: 23, jokerRankSize: 10, jokerCenterSize: 20}
	default:
		return gameCardMetrics{w: 58, h: 82, radius: 7, pad: 5, rankSize: 15, suitSize: 12, centerSize: 28, jokerRankSize: 11, jokerCenterSize: 24}
	}
}

// cardRankText 返回牌面角标的点数/字母。
func cardRankText(card int) string {
	switch cardRank(card) {
	case 11:
		return "J"
	case 12:
		return "Q"
	case 13:
		return "K"
	case 14:
		return "A"
	case 15:
		return "2"
	case 16:
		return "小王"
	case 17:
		return "大王"
	}
	return strconv.Itoa(cardRank(card))
}

// cardSuitGlyph 返回牌面花色符号。
func cardSuitGlyph(card int) string {
	switch cardSuit(card) {
	case 0:
		return "♠"
	case 1:
		return "♥"
	case 2:
		return "♣"
	case 3:
		return "♦"
	}
	return ""
}

// cardRankName 返回牌型摘要里的点数名。
func cardRankName(rank int) string {
	switch rank {
	case 11:
		return "J"
	case 12:
		return "Q"
	case 13:
		return "K"
	case 14:
		return "A"
	case 15:
		return "2"
	case 16:
		return "小王"
	case 17:
		return "大王"
	}
	return strconv.Itoa(rank)
}

// gameComboSummary 用 parseCombo 推导牌型摘要，如「对子 · A」「炸弹 · 7」「王炸」；
// 非法牌型返回空串。
func gameComboSummary(i18n *kit.I18n, cards []int) string {
	if i18n == nil || len(cards) == 0 {
		return ""
	}
	combo, ok := parseCombo(cards)
	if !ok || combo.kind == comboNone {
		return ""
	}
	var key string
	switch combo.kind {
	case comboSingle:
		key = "lanchat.game.combo.single"
	case comboPair:
		key = "lanchat.game.combo.pair"
	case comboTriple:
		key = "lanchat.game.combo.triple"
	case comboTripleSingle:
		key = "lanchat.game.combo.tripleSingle"
	case comboTriplePair:
		key = "lanchat.game.combo.triplePair"
	case comboStraight:
		key = "lanchat.game.combo.straight"
	case comboDoubleStraight:
		key = "lanchat.game.combo.doubleStraight"
	case comboBomb:
		key = "lanchat.game.combo.bomb"
	case comboRocket:
		return i18n.T("lanchat.game.combo.rocket")
	default:
		return ""
	}
	name := i18n.T(key)
	switch combo.kind {
	case comboStraight, comboDoubleStraight:
		return name
	case comboRocket:
		return name
	default:
		if combo.rank > 0 {
			return name + " " + cardRankName(combo.rank)
		}
		return name
	}
}

// ---------- 扑克牌 ----------

// gameCardNode 画一张纸牌。cc 必须是已按位置区分过的 key 上下文（同帧里
// 手牌 / 底牌 / 牌河里的同一张牌不能共用 key）。
//
// clickable 且给了 onClick 时，在牌内叠加一块透明命中条：hitW 通常取扇形里
// 这张牌露出来的宽度（被后一张盖住的部分不抢点击），选中牌浮在最上层时传整张宽。
func gameCardNode(cc ui.C, card int, sz gameCardSize, selected, clickable bool, hitW float32, onClick func()) ui.Box {
	theme := cc.Theme()
	pal := kit.GamePalette(*theme)
	m := gameCardMetricsFor(sz)
	label := cardLabel(card)

	box := ui.Column(cc).Size(m.w, m.h).Radius(m.radius).
		Gradient(ui.ToBottomRight, pal.CardFrom, pal.CardTo)
	if selected {
		box = box.Border(2, theme.Primary)
	} else {
		box = box.Border(1, pal.CardEdge).Shadow(gfx.ShadowXS)
	}

	red := cardIsRed(card)
	ink := pal.CardInk
	if red {
		ink = pal.SuitRed
	}

	box.Children(func() {
		if card >= 52 {
			// 王：左上竖排「小/大王」，右下大「王」字。
			mark := "小"
			if card == 53 {
				mark = "大"
			}
			corner := ui.Column(cc).Absolute().Top(m.pad).Left(m.pad + 1).Items(ui.Start).Gap(0)
			corner.Children(func() {
				ui.Text(cc, mark).FontSize(m.jokerRankSize).Bold().Color(ink).LineHeight(m.jokerRankSize + 1)
				ui.Text(cc, "王").FontSize(m.suitSize).Bold().Color(ink).LineHeight(m.suitSize + 1)
			})
			ui.Text(cc, "王").FontSize(m.jokerCenterSize).Bold().Color(ink).LineHeight(m.jokerCenterSize + 2).
				Absolute().Right(m.pad - 1).Bottom(m.pad - 2)
		} else {
			suit := cardSuitGlyph(card)
			corner := ui.Column(cc).Absolute().Top(m.pad).Left(m.pad).Items(ui.Start).Gap(0)
			corner.Children(func() {
				ui.Text(cc, cardRankText(card)).FontSize(m.rankSize).Bold().Color(ink).LineHeight(m.rankSize + 2)
				ui.Text(cc, suit).FontSize(m.suitSize).Color(ink).LineHeight(m.suitSize + 1)
			})
			ui.Text(cc, suit).FontSize(m.centerSize).Color(ink).LineHeight(m.centerSize + 2).
				Absolute().Right(m.pad - 1).Bottom(m.pad - 2)
		}
		// 透明命中条：盖在牌面上，只覆盖露出来的那一条，避免被相邻牌的点击区域抢走。
		if clickable && onClick != nil && hitW > 0 {
			hitKey := cc.Key("hit")
			id := ui.ID(hitKey)
			strip := ui.Column(hitKey).Size(min(hitW, m.w), m.h).Absolute().Left(0).Top(0).
				Hit(id, label).Tooltip(label).Hover(ui.Look{})
			if strip.Clicked() {
				onClick()
			}
		}
	})
	return box
}

// gameCardsRow 画一排不可点的牌（底牌 / 座位出的牌 / 中央出牌区）。
// keyPrefix 用来把同一帧里不同区域的牌分开命名。
func (f *Feature) gameCardsStrip(c ui.C, keyPrefix string, cards []int, sz gameCardSize) {
	row := c.Key(keyPrefix)
	ui.Row(row).Items(ui.Center).Gap(3).Children(func() {
		for i, card := range cards {
			gameCardNode(row.KeyInt(i), card, sz, false, false, 0, nil)
		}
	})
}

// cardBack 画一枚牌背图标（座位剩牌数旁的小牌背）。
func cardBack(parent ui.C, w, h float32) ui.Box {
	pal := kit.GamePalette(*parent.Theme())
	return ui.Column(parent).Size(w, h).Radius(max(2, w*0.2)).
		Gradient(ui.ToBottomRight, pal.CardBackFrom, pal.CardBackTo).
		Border(1, pal.CardBackEdge)
}

// gameAvatar 画一位玩家的头像：优先真实头像，否则用首字兜底。
func (f *Feature) gameAvatar(c ui.C, players, nicks []string, seat int, size float32) {
	nodeID := ""
	if seat >= 0 && seat < len(players) {
		nodeID = players[seat]
	}
	nick := ""
	if seat >= 0 && seat < len(nicks) {
		nick = nicks[seat]
	}
	f.avatarBadge(c, nodeID, nick, size)
}

// cardBacksView 用自绘画一叠牌背：vertical 时竖向叠放（对手手牌），否则横向并排。
// count 为 0 时不占位，调用方应先判断。
func cardBacksView(c ui.C, count int, vertical bool, tileW, tileH, step float32) {
	if count <= 0 {
		return
	}
	pal := kit.GamePalette(*c.Theme())
	shown := count
	if vertical && shown > 8 {
		shown = 8
	}
	if shown <= 0 {
		return
	}
	var w, h float32
	if vertical {
		w, h = tileW, tileH+float32(shown-1)*step
	} else {
		w, h = tileW+float32(shown-1)*step, tileH
	}
	ui.Slot(c).Size(w, h).Draw(func(d *ui.DrawContext) {
		if d.Canvas == nil {
			return
		}
		for i := 0; i < shown; i++ {
			r := gfx.Rect{X: d.Rect.X, Y: d.Rect.Y, Width: tileW, Height: tileH}
			if vertical {
				r.Y += float32(i) * step
			} else {
				r.X += float32(i) * step
			}
			d.Canvas.RoundedBorder(r, max(2, tileW*0.18), 1, pal.CardBackEdge, pal.CardBackFrom)
		}
	})
}

// ---------- 五子棋：棋子与棋盘 ----------

const gomokuBoardMax = 548

// gameBoardGeometry 是棋盘上格点与坐标的几何：边距、线距。
type boardGeom struct {
	size, margin, step float32
}

func newBoardGeom(size float32) boardGeom {
	margin := size * 0.066
	return boardGeom{size: size, margin: margin, step: (size - 2*margin) / float32(gomokuSize-1)}
}

func (g boardGeom) at(idx int) float32 {
	return g.margin + float32(idx)*g.step
}

// gomokuCoord 把盘面下标换算成 A–O + 15-y 的坐标（如 H8）。
func gomokuCoord(cell int) string {
	if cell < 0 || cell >= gomokuCellCount {
		return ""
	}
	x := cell % gomokuSize
	y := cell / gomokuSize
	return string(rune('A'+x)) + strconv.Itoa(gomokuSize-y)
}

// drawStone 在 rect 内画一颗棋子；rect 是落点格子，棋子直径取其 84%。
func drawStone(canvas *gfx.Canvas, rect gfx.Rect, pal kit.GameColors, white, last bool) {
	if canvas == nil {
		return
	}
	diam := min(rect.Width, rect.Height) * 0.84
	if diam <= 4 {
		return
	}
	r := gfx.Rect{
		X:      rect.X + (rect.Width-diam)/2,
		Y:      rect.Y + (rect.Height-diam)/2,
		Width:  diam,
		Height: diam,
	}
	radius := diam / 2
	canvas.Elevate(r, radius, gfx.ShadowSM)
	if white {
		canvas.FillGradient(r, radius, 135, []gfx.GradientStop{
			gfx.Stop(0, pal.StoneLight),
			gfx.Stop(0.55, pal.StoneLight.Mix(pal.StoneEdge, 0.18)),
			gfx.Stop(1, pal.StoneLight.Mix(pal.StoneEdge, 0.55)),
		})
		canvas.RoundedBorder(r, radius, 1, pal.StoneEdge, gfx.Color{})
	} else {
		canvas.FillGradient(r, radius, 135, []gfx.GradientStop{
			gfx.Stop(0, pal.StoneDark.Mix(pal.StoneLight, 0.28)),
			gfx.Stop(0.46, pal.StoneDark),
			gfx.Stop(1, pal.StoneDark.Mix(gfx.RGBA(0, 0, 0, 1), 0.55)),
		})
	}
	if last {
		dot := diam * 0.25
		dr := gfx.Rect{X: r.X + (diam-dot)/2, Y: r.Y + (diam-dot)/2, Width: dot, Height: dot}
		ink := pal.StoneLastDark
		if !white {
			ink = pal.StoneLastLight
		}
		canvas.Rounded(dr, dot/2, ink)
	}
}

// stoneView 画一枚静态棋子图标（玩家条用）。
func stoneView(c ui.C, white bool, size float32) {
	cc := c.Key("stone")
	ui.Slot(cc).Size(size, size).Draw(func(d *ui.DrawContext) {
		drawStone(d.Canvas, d.Rect, kit.GamePalette(*d.Theme), white, false)
	})
}

// drawGomokuBoard 画木色棋盘底：木色渐变、外框、网格线、星位与坐标。
func drawGomokuBoard(d *ui.DrawContext, g boardGeom) {
	if d.Canvas == nil {
		return
	}
	canvas := d.Canvas
	pal := kit.GamePalette(*d.Theme)
	rect := d.Rect
	radius := max(8, g.size*0.018)
	canvas.Elevate(rect, radius, gfx.ShadowMD)
	canvas.FillGradient(rect, radius, 135, []gfx.GradientStop{
		gfx.Stop(0, pal.WoodFrom),
		gfx.Stop(1, pal.WoodTo),
	})
	canvas.RoundedBorder(rect, radius, 1, pal.WoodLine.WithAlpha(0.45), gfx.Color{})

	end := g.at(gomokuSize - 1)
	lineColor := pal.WoodLine.WithAlpha(0.9)
	ox, oy := rect.X, rect.Y
	for i := 0; i < gomokuSize; i++ {
		p := g.at(i)
		width := max(1, g.step*0.03)
		if i == 0 || i == gomokuSize-1 {
			width = max(1.8, g.step*0.06)
		}
		canvas.Fill(gfx.Rect{X: ox + g.margin, Y: oy + p - width/2, Width: end - g.margin, Height: width}, lineColor)
		canvas.Fill(gfx.Rect{X: ox + p - width/2, Y: oy + g.margin, Width: width, Height: end - g.margin}, lineColor)
	}
	star := max(2.2, g.step*0.1)
	for _, pt := range [][2]int{{3, 3}, {11, 3}, {3, 11}, {11, 11}, {7, 7}} {
		cx, cy := ox+g.at(pt[0]), oy+g.at(pt[1])
		canvas.Rounded(gfx.Rect{X: cx - star, Y: cy - star, Width: star * 2, Height: star * 2}, star, pal.WoodLine)
	}
	// 坐标：底边 A–O，左边 15–1（从上到下）。
	fontSize := clampF32(g.step*0.3, 7.5, 10.5)
	style := gfx.TextStyle{Size: fontSize, Weight: 600, Color: pal.WoodInk}
	cell := g.step * 1.25
	const letters = "ABCDEFGHIJKLMNO"
	for i := 0; i < gomokuSize; i++ {
		cx, cy := ox+g.at(i), oy+end+g.step*0.62
		canvas.LabelCenter(string(letters[i]), gfx.Rect{X: cx - cell/2, Y: cy - cell/2, Width: cell, Height: cell}, style)
		nx, ny := ox+g.margin-g.step*0.62, oy+g.at(i)
		canvas.LabelCenter(strconv.Itoa(gomokuSize-i), gfx.Rect{X: nx - cell/2, Y: ny - cell/2, Width: cell, Height: cell}, style)
	}
}

// ---------- 麻将牌 ----------

type mahjongTileSize int

const (
	mjTileMicro mahjongTileSize = iota
	mjTileMini
	mjTileHand
)

var mahjongNumGlyphs = [9]string{"一", "二", "三", "四", "五", "六", "七", "八", "九"}

// mahjongTileFace 返回牌面：数字/字 + 花色（字牌为空）+ 字色。
func mahjongTileFace(kind int, pal kit.GameColors) (num, suit string, ink gfx.Color) {
	if kind < 0 || kind >= mahjongKindCount {
		return "?", "", pal.TileWind
	}
	if kind >= 27 {
		honors := []string{"东", "南", "西", "北", "中", "发", "白"}
		colors := []gfx.Color{pal.TileWind, pal.TileWind, pal.TileWind, pal.TileWind, pal.TileZhong, pal.TileFa, pal.TileBai}
		return honors[kind-27], "", colors[kind-27]
	}
	num = mahjongNumGlyphs[kind%9]
	switch kind / 9 {
	case 0:
		return num, "万", pal.TileWan
	case 1:
		return num, "条", pal.TileTiao
	default:
		return num, "筒", pal.TileTong
	}
}

// mahjongTileNode 画一张麻将牌。cc 为已按位置区分的 key 上下文。
// hot 用于最近弃牌/响应目标的金色描边；clickable 时可点并带手型与悬停投影。
func mahjongTileNode(cc ui.C, kind int, sz mahjongTileSize, hot, clickable bool) ui.Box {
	theme := cc.Theme()
	pal := kit.GamePalette(*theme)
	var w, h, radius, numSize, suitSize, honorSize float32
	switch sz {
	case mjTileMicro:
		w, h, radius, numSize, suitSize, honorSize = 22, 30, 3.5, 9, 7, 11
	case mjTileMini:
		w, h, radius, numSize, suitSize, honorSize = 26, 36, 4, 11, 8, 13
	default:
		w, h, radius, numSize, suitSize, honorSize = 40, 54, 6, 17, 11.5, 19
	}
	num, suit, ink := mahjongTileFace(kind, pal)
	label := mahjongTileLabel(kind)

	box := ui.Column(cc).Size(w, h).Radius(radius).
		Gradient(ui.ToBottom, pal.TileFrom, pal.TileTo).
		Border(1, pal.TileEdge.WithAlpha(0.7)).Shadow(gfx.ShadowXS)
	if hot {
		box = box.Border(2, pal.Gold)
	}
	if clickable {
		box = box.Hit(ui.ID(cc), label).Tooltip(label).
			Hover(ui.Look{}.Shadow(gfx.ShadowMD).Border(theme.Primary))
	}
	box.Children(func() {
		body := ui.Column(cc).Fill().Items(ui.Center).Justify(ui.Center).Gap(0)
		body.Children(func() {
			if suit == "" {
				ui.Text(cc, num).FontSize(honorSize).Bold().Color(ink).LineHeight(honorSize + 1)
				return
			}
			ui.Text(cc, num).FontSize(numSize).Bold().Color(ink).LineHeight(numSize + 1)
			ui.Text(cc, suit).FontSize(suitSize).Bold().Color(ink).LineHeight(suitSize + 1)
		})
	})
	return box
}

// mahjongMeldTiles 返回一组副露包含的牌（碰 3 张 / 杠 4 张）。
func mahjongMeldTiles(meld mahjongMeldView) []int {
	n := 3
	if meld.Type == "gang" {
		n = 4
	}
	tiles := make([]int, n)
	for i := range tiles {
		tiles[i] = meld.Kind
	}
	return tiles
}

// mahjongMeldName 返回副露名（碰 / 杠），走 i18n。
func mahjongMeldName(i18n *kit.I18n, meld mahjongMeldView) string {
	if meld.Type == "gang" {
		return i18n.T("lanchat.mahjong.gang")
	}
	return i18n.T("lanchat.mahjong.peng")
}

// gameChip 画一个小胶囊徽标/标签：gold 为金色高亮（地主、最近弃牌等），否则中性。
func gameChip(c ui.C, pal kit.GameColors, text string, gold bool) ui.Box {
	theme := c.Theme()
	bg := theme.Muted
	fg := theme.MutedForeground
	border := theme.Border
	if gold {
		bg = pal.GoldSoft
		fg = pal.Gold
		border = pal.Gold.WithAlpha(0.5)
	}
	box := ui.Row(c).Items(ui.Center).PadX(6).PadY(2).Radius(8).Background(bg).Border(1, border)
	box.Children(func() {
		ui.Text(c, text).FontSize(10).Bold().Color(fg)
	})
	return box
}

// ---------- 尺寸估算 ----------

const (
	gameChatWidthDefault   float32 = 280
	gameChatCollapsedWidth float32 = 48
)

// gameChatWidth 返回当前右侧游戏聊天栏宽度：280 展开 / 48 折叠。
func (f *Feature) gameChatWidth() float32 {
	if f.gameChatCollapsed {
		return gameChatCollapsedWidth
	}
	return gameChatWidthDefault
}

// gameContentWidth 估算牌桌区可用宽度：页面宽度 − 聊天栏 − 分隔线/页边距/滚动条与牌桌内边距。
func (f *Feature) gameContentWidth(c ui.C) float32 {
	return max(float32(300), c.Bounds().Width-f.gameChatWidth()-78)
}

// gameBoardSize 估算五子棋棋盘边长：同时受可用宽度与可用高度约束，缩放到 320–548 之间。
func (f *Feature) gameBoardSize(c ui.C) float32 {
	availW := f.gameContentWidth(c) - 12
	availH := c.Bounds().Height - 258
	size := min(availW, availH)
	return clampF32(size, 320, gomokuBoardMax)
}
