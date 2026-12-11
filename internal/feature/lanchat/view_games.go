package lanchat

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// gameTable 按牌局类型分发到各自的牌桌。
func (f *Feature) gameTable(c ui.C, view gameStateView, isHost bool, selected map[int]bool) {
	switch {
	case view.Gomoku != nil:
		f.gomokuTable(c, *view.Gomoku, isHost)
	case view.Mahjong != nil:
		f.mahjongTable(c, *view.Mahjong, isHost)
	case view.DDZ != nil:
		f.ddzTable(c, *view.DDZ, isHost, selected)
	default:
		ui.Text(c, f.deps.I18n.T("lanchat.game.unsupported")).FontSize(11).Muted()
	}
}

// gomokuTable 画五子棋棋盘：15×15，落子即时提交。
func (f *Feature) gomokuTable(c ui.C, view gomokuStateView, isHost bool) {
	i18n := f.deps.I18n
	theme := c.Theme()
	my := view.MyIndex

	ui.Column(c).FillWidth().Gap(2).Children(func() {
		for seat, nick := range view.Nicks {
			stone := i18n.T("lanchat.gomoku.black")
			if seat == 1 {
				stone = i18n.T("lanchat.gomoku.white")
			}
			line := nick + " · " + stone
			if view.Turn == seat && view.Phase == gomokuPhasePlaying {
				line += "  ●"
			}
			ui.Text(c, line).FontSize(11)
		}
	})

	boardKey := c.Key("lanchat.gomoku.board")
	ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
		ui.Column(boardKey).Gap(1).Children(func() {
			for y := 0; y < gomokuSize; y++ {
				rowKey := boardKey.KeyInt(y)
				ui.Row(rowKey).Gap(1).Children(func() {
					for x := 0; x < gomokuSize; x++ {
						cell := y*gomokuSize + x
						f.gomokuCell(rowKey, view, cell, my, theme)
					}
				})
			}
		})
	})

	ui.Text(c, view.Message).FontSize(12).Bold()

	if view.Phase == gomokuPhaseFinished {
		if isHost {
			if ui.Button(c, i18n.T("lanchat.game.again")).Outline().Clicked() {
				f.resetHostRoom()
			}
			if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
				f.closeRoom()
			}
			return
		}
		ui.Text(c, i18n.T("lanchat.game.waitHostAgain")).FontSize(10).Muted()
		return
	}
	if view.Turn != my {
		turnName := ""
		if view.Turn >= 0 && view.Turn < len(view.Nicks) {
			turnName = view.Nicks[view.Turn]
		}
		ui.Text(c, i18n.Tf("lanchat.gomoku.turn", "name", turnName)).FontSize(10).Muted()
		if isHost {
			if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
				f.closeRoom()
			}
		}
		return
	}
	ui.Text(c, i18n.T("lanchat.gomoku.yourTurn")).FontSize(10).Muted()
	if isHost {
		if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
			f.closeRoom()
		}
	}
}

// gomokuCell 画一个棋盘格：空位是可点的网格点，棋子用固定深浅两色的圆形，
// 不跟随主题——白子跟随主题时会在浅色模式下与背景撞色、几乎不可见。
// 最后一手用 Primary 描边标出。
func (f *Feature) gomokuCell(parent ui.C, view gomokuStateView, cell, my int, theme *gfx.Theme) {
	key := parent.KeyInt(cell % gomokuSize)
	stone := view.Board[cell]
	label := "·"
	clickable := view.Phase == gomokuPhasePlaying && view.Turn == my && stone == 0
	box := ui.Column(key).Width(20).Height(20).Items(ui.Center).Justify(ui.Center).Radius(2)
	if cell == view.LastCell {
		box = box.Border(1.2, theme.Primary)
	}
	if clickable {
		box = box.Hit(ui.ID(key), label).Hover(ui.Look{}.Background(theme.Hover))
	}
	box.Children(func() {
		if stone == 0 {
			ui.Text(key, label).FontSize(12).Color(theme.MutedForeground)
			return
		}
		darkFill, lightFill, border := kit.StoneColors(*theme)
		fill := darkFill
		if stone == 2 {
			fill = lightFill
		}
		ui.Column(key).Size(14, 14).Radius(7).Background(fill).Border(1, border)
	})
	if clickable && box.Clicked() {
		f.gamePlace(cell)
	}
}

// mahjongTable 画麻将牌桌：他家手牌只显示张数，自己的手牌可点击打出。
func (f *Feature) mahjongTable(c ui.C, view mahjongStateView, isHost bool) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for seat, nick := range view.Nicks {
			line := nick
			if view.Turn == seat && view.Phase != mahjongPhaseFinished {
				line += "  ●"
			}
			line += " · " + i18n.Tf("lanchat.mahjong.handCount", "n", strconv.Itoa(view.Counts[seat]))
			if melds := mahjongMeldText(view.Melds[seat]); melds != "" {
				line += " · " + melds
			}
			ui.Text(c, line).FontSize(11)
		}
	})

	ui.Row(c).FillWidth().Items(ui.Center).Gap(12).Children(func() {
		ui.Text(c, i18n.Tf("lanchat.mahjong.wall", "n", strconv.Itoa(view.Wall))).FontSize(10).Muted()
		if view.LastDiscard >= 0 {
			ui.Text(c, i18n.T("lanchat.mahjong.lastDiscard")+"："+mahjongTileLabel(view.LastDiscard)).FontSize(10).Muted()
		}
	})

	for seat := range view.Discards {
		if len(view.Discards[seat]) == 0 {
			continue
		}
		ui.Text(c, view.Nicks[seat]+" 弃牌："+mahjongKindsText(view.Discards[seat])).FontSize(10).Muted()
	}

	ui.Divider(c)
	ui.Text(c, view.Message).FontSize(12).Bold()

	if view.Phase == mahjongPhaseFinished {
		if isHost {
			if ui.Button(c, i18n.T("lanchat.game.again")).Outline().Clicked() {
				f.resetHostRoom()
			}
			if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
				f.closeRoom()
			}
			return
		}
		ui.Text(c, i18n.T("lanchat.game.waitHostAgain")).FontSize(10).Muted()
		return
	}

	if view.ClaimOp != "" {
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			label := mahjongOpLabel(i18n, view.ClaimOp) + " " + mahjongTileLabel(view.ClaimKind)
			if ui.Button(c, label).Outline().Clicked() {
				f.mahjongAct(view.ClaimOp, view.ClaimKind)
			}
			if ui.Button(c, i18n.T("lanchat.mahjong.pass")).Ghost().Clicked() {
				f.mahjongAct("pass", 0)
			}
		})
		return
	}

	// 自己的手牌：按张数展开，点击即打出。
	if len(view.Hand) > 0 {
		ui.Text(c, i18n.T("lanchat.mahjong.myHand")).FontSize(10).Muted()
		for start := 0; start < len(view.Hand); start += 14 {
			end := min(start+14, len(view.Hand))
			rowKey := c.Key("lanchat.mahjong.hand." + strconv.Itoa(start))
			ui.Row(rowKey).Gap(2).Children(func() {
				for offset, kind := range view.Hand[start:end] {
					mahjongTileButton(rowKey, kind, start+offset, view.CanDiscard, theme, func(kind int) {
						f.mahjongAct("discard", kind)
					})
				}
			})
		}
	}

	if view.CanDiscard {
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			if view.CanHu {
				if ui.Button(c, i18n.T("lanchat.mahjong.hu")).Outline().Clicked() {
					f.mahjongAct("hu", 0)
				}
			}
			for _, kind := range view.CanGang {
				label := i18n.T("lanchat.mahjong.gang") + " " + mahjongTileLabel(kind)
				if ui.Button(c, label).Ghost().Clicked() {
					f.mahjongAct("gang", kind)
				}
			}
			ui.Text(c, i18n.T("lanchat.mahjong.discardHint")).FontSize(9).Muted()
		})
	} else if view.Phase == mahjongPhasePlaying {
		ui.Text(c, i18n.T("lanchat.mahjong.waiting")).FontSize(10).Muted()
	}

	if isHost {
		if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
			f.closeRoom()
		}
	}
}

func mahjongTileButton(parent ui.C, kind, index int, clickable bool, theme *gfx.Theme, onClick func(int)) {
	key := parent.KeyInt(index)
	box := ui.Column(key).PadX(3).PadY(3).Radius(4).Background(theme.Muted)
	if clickable {
		box = box.Hit(ui.ID(key), mahjongTileLabel(kind)).Hover(ui.Look{}.Background(theme.Hover))
	}
	box.Children(func() {
		ui.Text(key, mahjongTileLabel(kind)).FontSize(11)
	})
	if clickable && box.Clicked() {
		onClick(kind)
	}
}

func mahjongMeldText(melds []mahjongMeldView) string {
	if len(melds) == 0 {
		return ""
	}
	parts := make([]string, 0, len(melds))
	for _, meld := range melds {
		prefix := "碰"
		if meld.Type == "gang" {
			prefix = "杠"
		}
		parts = append(parts, prefix+mahjongTileLabel(meld.Kind))
	}
	return strings.Join(parts, " ")
}

func mahjongKindsText(kinds []int) string {
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		parts = append(parts, mahjongTileLabel(kind))
	}
	return strings.Join(parts, " ")
}

func mahjongOpLabel(i18n *kit.I18n, op string) string {
	switch op {
	case "hu":
		return i18n.T("lanchat.mahjong.hu")
	case "gang":
		return i18n.T("lanchat.mahjong.gang")
	case "peng":
		return i18n.T("lanchat.mahjong.peng")
	}
	return op
}
