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

// ============================================================
// 五子棋
// ============================================================

// gomokuTable 画五子棋牌桌：顶部双方玩家条、木色棋盘、底部状态栏。
func (f *Feature) gomokuTable(c ui.C, view gomokuStateView, isHost bool) {
	i18n := f.deps.I18n
	theme := c.Theme()
	pal := kit.GamePalette(*theme)
	my := view.MyIndex
	playing := view.Phase == gomokuPhasePlaying
	size := f.gameBoardSize(c)
	geom := newBoardGeom(size)

	surface := c.Key("lanchat.gomoku.surface")
	ui.Column(surface).FillWidth().Pad(12).Gap(8).Radius(16).
		Gradient(ui.ToBottomRight, pal.TableFrom, pal.TableTo).
		Border(1, pal.TableBorder).Children(func() {

		strip := surface.Key("lanchat.gomoku.strip")
		ui.Row(strip).FillWidth().Items(ui.Center).Justify(ui.Between).Gap(8).Children(func() {
			f.gomokuPlayerCard(strip.Key("lanchat.gomoku.black"), view, 0, my, playing, pal)
			moves := 0
			for _, v := range view.Board {
				if v != 0 {
					moves++
				}
			}
			vs := strip.Key("lanchat.gomoku.vs")
			ui.Column(vs).Items(ui.Center).Gap(0).Children(func() {
				ui.Text(vs, "VS").FontSize(11).Bold().Muted()
				ui.Text(vs, i18n.Tf("lanchat.gomoku.moveCount", "n", strconv.Itoa(moves))).FontSize(10).Muted()
			})
			f.gomokuPlayerCard(strip.Key("lanchat.gomoku.white"), view, 1, my, playing, pal)
		})

		row := surface.Key("lanchat.gomoku.boardrow")
		ui.Row(row).FillWidth().Justify(ui.Center).Children(func() {
			board := row.Key("lanchat.gomoku.board")
			ui.Stack(board).Size(size, size).Children(func() {
				base := board.Key("lanchat.gomoku.base")
				ui.Slot(base).Absolute().Inset(0).Draw(func(d *ui.DrawContext) {
					drawGomokuBoard(d, geom)
				})
				f.gomokuBoardCells(board, view, my, playing, geom, pal)
			})
		})

		f.gomokuFooter(surface.Key("lanchat.gomoku.footer"), view, my, isHost, pal, theme, i18n)
	})
}

// gomokuPlayerCard 画玩家条的一侧：棋子图标 + 昵称/先后手 + 当前回合的「思考中」。
func (f *Feature) gomokuPlayerCard(c ui.C, view gomokuStateView, seat, my int, playing bool, pal kit.GameColors) {
	i18n := f.deps.I18n
	theme := c.Theme()
	active := playing && view.Turn == seat
	white := seat == 1

	card := ui.Row(c).Items(ui.Center).Gap(8).PadSides(5, 10, 5, 9).Radius(12).
		Background(pal.SeatSurface).Border(1, pal.SeatBorder)
	if active {
		card = card.Border(1.5, theme.Primary).Background(theme.Secondary)
	} else {
		card = card.Opacity(0.82)
	}
	card.Children(func() {
		stoneView(c.Key("stone"), white, 22)
		info := c.Key("info")
		ui.Column(info).Gap(0).Children(func() {
			nameRow := info.Key("name")
			ui.Row(nameRow).Items(ui.Center).Gap(5).Children(func() {
				nick := ""
				if seat >= 0 && seat < len(view.Nicks) {
					nick = view.Nicks[seat]
				}
				ui.Text(nameRow, nick).FontSize(12.5).Bold().MaxWidth(96).Ellipsis()
				if seat == my {
					gameChip(nameRow.Key("you"), pal, i18n.T("lanchat.game.you"), false)
				}
			})
			sub := i18n.T("lanchat.gomoku.black") + " · " + i18n.T("lanchat.gomoku.first")
			if white {
				sub = i18n.T("lanchat.gomoku.white") + " · " + i18n.T("lanchat.gomoku.second")
			}
			ui.Text(info, sub).FontSize(10).Muted()
		})
		if active {
			turn := c.Key("turn")
			ui.Row(turn).Items(ui.Center).Gap(4).PadX(7).PadY(2).Radius(9).
				Background(theme.Primary).Children(func() {
				ui.Text(turn, i18n.T("lanchat.gomoku.thinking")).FontSize(10).Bold().Color(theme.PrimaryForeground)
			})
		}
	})
}

// gomokuBoardCells 在棋盘底板上叠 15×15 个落点：空位可点时提供悬停预落子，
// 棋子由格子的 Draw 自绘（含最后一手标记点）。
func (f *Feature) gomokuBoardCells(board ui.C, view gomokuStateView, my int, playing bool, geom boardGeom, pal kit.GameColors) {
	cellSize := geom.step
	for y := 0; y < gomokuSize; y++ {
		for x := 0; x < gomokuSize; x++ {
			cell := y*gomokuSize + x
			stone := 0
			if cell < len(view.Board) {
				stone = view.Board[cell]
			}
			key := board.KeyInt(cell)
			clickable := playing && view.Turn == my && stone == 0
			box := ui.Column(key).Size(cellSize, cellSize).Radius(cellSize / 2).
				Absolute().Left(geom.at(x) - cellSize/2).Top(geom.at(y) - cellSize/2)
			label := gomokuCoord(cell)
			if clickable {
				ghost := pal.GhostBlack
				if view.Turn == 1 {
					ghost = pal.GhostWhite
				}
				box = box.Hit(ui.ID(key), label).Tooltip(label).Hover(ui.Look{}.Background(ghost))
			}
			isLast := cell == view.LastCell
			box = box.Draw(func(d *ui.DrawContext) {
				if stone == 0 || d.Canvas == nil {
					return
				}
				drawStone(d.Canvas, d.Rect, pal, stone == 2, isLast)
			})
			if clickable && box.Clicked() {
				f.gamePlace(cell)
			}
		}
	}
}

// gomokuFooter 画底部状态栏：轮次提示 / 最近一手坐标 / 规则与房主操作。
func (f *Feature) gomokuFooter(c ui.C, view gomokuStateView, my int, isHost bool, _ kit.GameColors, theme *gfx.Theme, i18n *kit.I18n) {
	playing := view.Phase == gomokuPhasePlaying
	status := view.Message
	if playing {
		if view.Turn == my {
			status = i18n.T("lanchat.gomoku.yourTurn")
		} else {
			name := ""
			if view.Turn >= 0 && view.Turn < len(view.Nicks) {
				name = view.Nicks[view.Turn]
			}
			status = i18n.Tf("lanchat.gomoku.turn", "name", name)
		}
	}

	ui.Row(c).FillWidth().Items(ui.Center).Justify(ui.Between).Gap(8).PadX(2).Children(func() {
		contentW := f.gameContentWidth(c)
		statusMax := float32(260)
		if contentW < 520 {
			statusMax = 170
		}
		left := c.Key("status")
		ui.Row(left).Items(ui.Center).Gap(7).Children(func() {
			dot := theme.MutedForeground
			if playing && view.Turn == my {
				dot = theme.Primary
			}
			ui.Column(left.Key("dot")).Size(6, 6).Radius(3).Background(dot)
			ui.Text(left, status).FontSize(12).Bold().MaxWidth(statusMax).Ellipsis()
			if view.LastCell >= 0 {
				ui.Text(left, i18n.Tf("lanchat.game.lastMove", "coord", gomokuCoord(view.LastCell))).
					FontSize(10.5).Muted()
			}
		})

		right := c.Key("actions")
		ui.Row(right).Items(ui.Center).Gap(6).Children(func() {
			if contentW > 560 {
				ui.Text(right, i18n.T("lanchat.gomoku.rule")).FontSize(10).Muted()
			}
			if view.Phase == gomokuPhaseFinished {
				if isHost {
					if ui.Button(right.Key("again"), i18n.T("lanchat.game.again")).Outline().Small().Clicked() {
						f.resetHostRoom()
					}
					if ui.Button(right.Key("close"), i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
						f.closeRoom()
					}
				} else {
					ui.Text(right, i18n.T("lanchat.game.waitHostAgain")).FontSize(10).Muted()
				}
				return
			}
			if isHost {
				if ui.Button(right.Key("close"), i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
					f.closeRoom()
				}
			}
		})
	})
}

// ============================================================
// 麻将
// ============================================================

// mahjongSeatNick 返回麻将座位昵称。
func mahjongSeatNick(view mahjongStateView, seat int) string {
	if seat >= 0 && seat < len(view.Nicks) {
		if n := strings.TrimSpace(view.Nicks[seat]); n != "" {
			return n
		}
	}
	if seat >= 0 && seat < len(view.Players) {
		return shortNode(view.Players[seat])
	}
	return ""
}

func mahjongSeatCount(view mahjongStateView, seat int) int {
	if seat >= 0 && seat < len(view.Counts) {
		return view.Counts[seat]
	}
	return 0
}

// mahjongTable 画麻将牌桌：对家在上、上家左、下家右、我在下；中央四家牌河围着
// 牌墙信息；窄窗口把中段折成上下堆叠，避免挤压。
func (f *Feature) mahjongTable(c ui.C, view mahjongStateView, isHost bool) {
	i18n := f.deps.I18n
	theme := c.Theme()
	pal := kit.GamePalette(*theme)
	my := view.MyIndex
	if my < 0 || my >= 4 {
		my = 0
	}
	right := (my + 1) % 4
	opposite := (my + 2) % 4
	left := (my + 3) % 4
	narrow := f.gameContentWidth(c) < 560

	surface := c.Key("lanchat.mj.surface")
	ui.Column(surface).FillWidth().Pad(10).Gap(8).Radius(16).
		Gradient(ui.ToBottomRight, pal.TableFrom, pal.TableTo).
		Border(1, pal.TableBorder).Children(func() {

		top := surface.Key("lanchat.mj.top")
		ui.Row(top).FillWidth().Justify(ui.Center).Children(func() {
			f.mahjongTopSeat(top.Key("lanchat.mj.seat."+strconv.Itoa(opposite)), view, opposite,
				i18n.T("lanchat.mahjong.role.opposite"), pal, theme, i18n, narrow)
		})

		mid := surface.Key("lanchat.mj.mid")
		if narrow {
			ui.Column(mid).FillWidth().Gap(6).Children(func() {
				sides := mid.Key("sides")
				ui.Row(sides).FillWidth().Items(ui.Start).Justify(ui.Between).Gap(6).Children(func() {
					f.mahjongSideSeat(sides.Key("lanchat.mj.seat."+strconv.Itoa(left)), view, left,
						i18n.T("lanchat.mahjong.role.left"), pal, theme, i18n, true)
					f.mahjongSideSeat(sides.Key("lanchat.mj.seat."+strconv.Itoa(right)), view, right,
						i18n.T("lanchat.mahjong.role.right"), pal, theme, i18n, true)
				})
				f.mahjongCenterBoard(mid.Key("lanchat.mj.center"), view, my, left, opposite, right, pal, i18n, true)
			})
		} else {
			row := mid.Key("row")
			ui.Row(row).FillWidth().Items(ui.Start).Gap(8).Children(func() {
				f.mahjongSideSeat(row.Key("lanchat.mj.seat."+strconv.Itoa(left)), view, left,
					i18n.T("lanchat.mahjong.role.left"), pal, theme, i18n, false)
				f.mahjongCenterBoard(row.Key("lanchat.mj.center"), view, my, left, opposite, right, pal, i18n, false)
				f.mahjongSideSeat(row.Key("lanchat.mj.seat."+strconv.Itoa(right)), view, right,
					i18n.T("lanchat.mahjong.role.right"), pal, theme, i18n, false)
			})
		}

		if view.Phase == mahjongPhaseFinished {
			f.mahjongResult(surface.Key("lanchat.mj.result"), view, isHost, pal, i18n)
			return
		}
		f.mahjongMyBar(surface.Key("lanchat.mj.mybar"), view, my, pal, i18n)
		f.mahjongHand(surface.Key("lanchat.mj.hand"), view)
	})

	if isHost && view.Phase != mahjongPhaseFinished {
		if ui.Button(c, i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
			f.closeRoom()
		}
	}
}

// mahjongTopSeat 画对家面板：头像、昵称/角色、张数、副露与横排牌背。
func (f *Feature) mahjongTopSeat(c ui.C, view mahjongStateView, seat int, role string, pal kit.GameColors, theme *gfx.Theme, i18n *kit.I18n, narrow bool) {
	count := mahjongSeatCount(view, seat)
	panel := ui.Row(c).Items(ui.Center).Gap(8).PadSides(5, 10, 5, 9).Radius(12).
		Background(pal.SeatSurface).Border(1, pal.SeatBorder)
	if view.Phase != mahjongPhaseFinished && view.Turn == seat {
		panel = panel.Border(1.5, theme.Primary).Background(theme.Secondary)
	}
	panel.Children(func() {
		f.gameAvatar(c.Key("avatar"), view.Players, view.Nicks, seat, 28)
		info := c.Key("info")
		ui.Column(info).Gap(0).Children(func() {
			nameRow := info.Key("name")
			ui.Row(nameRow).Items(ui.Center).Gap(5).Children(func() {
				ui.Text(nameRow, mahjongSeatNick(view, seat)).FontSize(12.5).Bold().MaxWidth(96).Ellipsis()
				gameChip(nameRow.Key("role"), pal, role, false)
			})
			ui.Text(info, i18n.Tf("lanchat.mahjong.handCount", "n", strconv.Itoa(count))).FontSize(10).Muted()
		})
		if len(view.Melds) > seat && len(view.Melds[seat]) > 0 {
			f.mahjongMeldStrip(c.Key("melds"), view.Melds[seat], pal)
		}
		if !narrow && count > 0 {
			cardBacksView(c.Key("backs"), count, false, 8, 13, 10)
		}
	})
}

// mahjongSideSeat 画上家 / 下家的竖排座位面板：头像昵称、张数、竖叠牌背与副露。
func (f *Feature) mahjongSideSeat(c ui.C, view mahjongStateView, seat int, role string, pal kit.GameColors, theme *gfx.Theme, i18n *kit.I18n, narrow bool) {
	w := clampF32(f.gameContentWidth(c)*0.17, 96, 126)
	count := mahjongSeatCount(view, seat)
	panel := ui.Column(c).Width(w).Shrink(0).Items(ui.Center).Gap(5).Pad(8).Radius(12).
		Background(pal.SeatSurface).Border(1, pal.SeatBorder)
	if view.Phase != mahjongPhaseFinished && view.Turn == seat {
		panel = panel.Border(1.5, theme.Primary).Background(theme.Secondary)
	}
	panel.Children(func() {
		head := c.Key("head")
		ui.Row(head).Items(ui.Center).Gap(6).Children(func() {
			f.gameAvatar(head.Key("avatar"), view.Players, view.Nicks, seat, 26)
			info := head.Key("info")
			ui.Column(info).Gap(0).Children(func() {
				ui.Text(info, mahjongSeatNick(view, seat)).FontSize(12).Bold().MaxWidth(w - 54).Ellipsis()
				ui.Text(info, role).FontSize(9.5).Muted()
			})
		})
		ui.Text(c, i18n.Tf("lanchat.mahjong.handCount", "n", strconv.Itoa(count))).FontSize(10).Muted()
		if count > 0 && !narrow {
			cardBacksView(c.Key("backs"), count, true, 12, 16, 7)
		}
		if len(view.Melds) > seat && len(view.Melds[seat]) > 0 {
			f.mahjongMeldStrip(c.Key("melds"), view.Melds[seat], pal)
		}
	})
}

// mahjongMeldStrip 画一组副露：碰/杠 文案 + 对应张数的小牌。
func (f *Feature) mahjongMeldStrip(c ui.C, melds []mahjongMeldView, pal kit.GameColors) {
	i18n := f.deps.I18n
	ui.Flow(c).Gap(5).LineGap(2).Items(ui.Center).Children(func() {
		for i, meld := range melds {
			group := c.Key(strconv.Itoa(i))
			ui.Row(group).Items(ui.Center).Gap(2).Children(func() {
				ui.Text(group, mahjongMeldName(i18n, meld)).FontSize(9.5).Bold().Muted()
				for j, kind := range mahjongMeldTiles(meld) {
					mahjongTileNode(group.KeyInt(j), kind, mjTileMicro, false, false)
				}
			})
		}
	})
}

// mahjongCenterBoard 画中央牌河 + 牌墙信息。stacked 时（窄窗口）牌墙在上、
// 四家牌河按行折行；否则上家左、下家右、对家在上、我的在下围着牌墙。
func (f *Feature) mahjongCenterBoard(c ui.C, view mahjongStateView, my, left, opposite, right int, pal kit.GameColors, i18n *kit.I18n, stacked bool) {
	poolW := float32(113)
	if stacked {
		// 窄窗口：四家牌河挤在一行，每家收窄到 3 张牌一行。
		poolW = 88
	}
	labelOf := func(seat int) string {
		if seat == my {
			return i18n.T("lanchat.mahjong.myDiscards")
		}
		return i18n.Tf("lanchat.mahjong.discardsOf", "name", mahjongSeatNick(view, seat))
	}
	poolAt := func(parent ui.C, key string, seat int) {
		f.mahjongPool(parent.Key(key), labelOf(seat), view.Discards, seat, view, pal, poolW)
	}
	if stacked {
		ui.Column(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
			f.mahjongHub(c.Key("hub"), view, pal, i18n)
			pools := c.Key("pools")
			ui.Flow(pools).FillWidth().Gap(6).LineGap(6).Items(ui.Start).Children(func() {
				poolAt(pools, "p.opposite", opposite)
				poolAt(pools, "p.left", left)
				poolAt(pools, "p.right", right)
				poolAt(pools, "p.me", my)
			})
		})
		return
	}
	pools := c.Key("pools")
	ui.Row(pools).Grow(1).FillWidth().Items(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
		poolAt(pools, "p.left", left)
		mid := pools.Key("mid")
		ui.Column(mid).Items(ui.Center).Gap(4).Children(func() {
			poolAt(mid, "p.opposite", opposite)
			f.mahjongHub(mid.Key("hub"), view, pal, i18n)
			poolAt(mid, "p.me", my)
		})
		poolAt(pools, "p.right", right)
	})
}

// mahjongPool 画一家的牌河：标签 + 自动折行的小牌；最近弃牌金色描边。
func (f *Feature) mahjongPool(c ui.C, label string, discards [][]int, seat int, view mahjongStateView, pal kit.GameColors, width float32) {
	var kinds []int
	if seat >= 0 && seat < len(discards) {
		kinds = discards[seat]
	}
	ui.Column(c).Width(width).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(10).Muted().Ellipsis()
		if len(kinds) == 0 {
			return
		}
		tiles := c.Key("tiles")
		ui.Flow(tiles).Gap(3).LineGap(3).Children(func() {
			for i, kind := range kinds {
				hot := view.LastDiscard >= 0 && seat == view.LastFrom && i == len(kinds)-1 && kind == view.LastDiscard
				mahjongTileNode(tiles.KeyInt(i), kind, mjTileMini, hot, false)
			}
		})
	})
}

// mahjongHub 画中央牌墙信息块：剩余张数大数字 + 说明。
func (f *Feature) mahjongHub(c ui.C, view mahjongStateView, pal kit.GameColors, i18n *kit.I18n) {
	const size = 104
	hub := ui.Column(c).Size(size, size).Radius(20).Items(ui.Center).Justify(ui.Center).Gap(1).
		Background(pal.SeatSurface).Border(1, pal.SeatBorder)
	hub.Children(func() {
		ui.Text(c, strconv.Itoa(view.Wall)).FontSize(26).Bold()
		ui.Text(c, i18n.T("lanchat.mahjong.wallLabel")).FontSize(10).Muted()
	})
}

// mahjongResult 画结算结果卡：消息 + 房主操作 / 客人等待文案。
func (f *Feature) mahjongResult(c ui.C, view mahjongStateView, isHost bool, pal kit.GameColors, i18n *kit.I18n) {
	ui.Column(c).FillWidth().Items(ui.Center).Gap(8).PadY(8).Children(func() {
		card := c.Key("card")
		ui.Column(card).Items(ui.Center).PadX(16).PadY(8).Radius(14).
			Background(pal.GoldSoft).Border(1, pal.Gold).Children(func() {
			ui.Text(card, view.Message).FontSize(13).Bold()
		})
		row := c.Key("actions")
		ui.Row(row).Items(ui.Center).Gap(8).Children(func() {
			if isHost {
				if ui.Button(row.Key("again"), i18n.T("lanchat.game.again")).Outline().Clicked() {
					f.resetHostRoom()
				}
				if ui.Button(row.Key("close"), i18n.T("lanchat.game.close")).Ghost().Small().Clicked() {
					f.closeRoom()
				}
				return
			}
			ui.Text(row, i18n.T("lanchat.game.waitHostAgain")).FontSize(10.5).Muted()
		})
	})
}

// mahjongMyBar 画自家信息行与动作条：身份 / 张数 / 副露在左，响应或出牌操作在右。
func (f *Feature) mahjongMyBar(c ui.C, view mahjongStateView, my int, pal kit.GameColors, i18n *kit.I18n) {
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadX(4).MinHeight(36).Children(func() {
		f.gameAvatar(c.Key("avatar"), view.Players, view.Nicks, my, 26)
		ui.Text(c, mahjongSeatNick(view, my)).FontSize(12.5).Bold()
		gameChip(c.Key("you"), pal, i18n.T("lanchat.game.you"), false)
		ui.Text(c, i18n.Tf("lanchat.mahjong.handCount", "n", strconv.Itoa(len(view.Hand)))).FontSize(10).Muted()
		if len(view.Melds) > my && len(view.Melds[my]) > 0 {
			f.mahjongMeldStrip(c.Key("melds"), view.Melds[my], pal)
		}
		ui.Spacer(c)

		switch {
		case view.ClaimOp != "":
			row := c.Key("claim")
			ui.Row(row).Items(ui.Center).Gap(6).Children(func() {
				name := ""
				if view.LastFrom >= 0 && view.LastFrom < 4 {
					name = mahjongSeatNick(view, view.LastFrom)
				}
				prompt := i18n.Tf("lanchat.mahjong.claimPrompt", "name", name, "tile", mahjongTileLabel(view.ClaimKind))
				ui.Text(row, prompt).FontSize(10.5).Bold().Color(pal.Gold).MaxWidth(170).Ellipsis()
				if ui.Button(row.Key("pass"), i18n.T("lanchat.mahjong.pass")).Ghost().Small().Clicked() {
					f.mahjongAct("pass", 0)
				}
				label := mahjongOpLabel(i18n, view.ClaimOp) + " " + mahjongTileLabel(view.ClaimKind)
				if ui.Button(row.Key("op"), label).Small().Clicked() {
					f.mahjongAct(view.ClaimOp, view.ClaimKind)
				}
			})
		case view.CanDiscard:
			row := c.Key("actions")
			ui.Row(row).Items(ui.Center).Gap(6).Children(func() {
				ui.Text(row, i18n.T("lanchat.mahjong.discardHint")).FontSize(10.5).Muted().MaxWidth(160).Ellipsis()
				if view.CanHu {
					if ui.Button(row.Key("hu"), i18n.T("lanchat.mahjong.hu")).Small().Clicked() {
						f.mahjongAct("hu", 0)
					}
				}
				for _, kind := range view.CanGang {
					label := i18n.T("lanchat.mahjong.gang") + " " + mahjongTileLabel(kind)
					if ui.Button(row.Key("gang."+strconv.Itoa(kind)), label).Ghost().Small().Clicked() {
						f.mahjongAct("gang", kind)
					}
				}
			})
		default:
			ui.Text(c, i18n.T("lanchat.mahjong.waiting")).FontSize(10.5).Muted()
		}
	})
}

// mahjongHand 画自己的手牌：按牌种排序的象牙白牌张，轮到出牌时可点即打出。
func (f *Feature) mahjongHand(c ui.C, view mahjongStateView) {
	if len(view.Hand) == 0 {
		return
	}
	clickable := view.CanDiscard
	ui.Flow(c).FillWidth().Justify(ui.Center).Gap(4).LineGap(6).Items(ui.Center).Children(func() {
		for i, kind := range view.Hand {
			box := mahjongTileNode(c.KeyInt(i), kind, mjTileHand, false, clickable)
			if clickable && box.Clicked() {
				f.mahjongAct("discard", kind)
			}
		}
	})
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
