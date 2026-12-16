package lanchat

import (
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 游戏内伴生聊天栏（LoL 式侧边栏）：可折叠（280 ↔ 48）、头像气泡、
// 快捷短语分区、输入区与标准 Unicode emoji 选择器。
//
// 消息文本仍是普通字符串：标准 emoji 直接作为 Unicode 字符随文本发送与显示，
// 协议零改动；最近使用只保存在内存里，缺省为空时显示提示。

const (
	gameChatEmojiWidth     = 352
	gameEmojiCell          = sigEmojiCell
	gameEmojiScrollH       = 182
	gameChatEmojiMaxRecent = 21
)

// gameEmojiGroupCats 是标准 emoji 分组的展示顺序（与 signatureEmojiGroups 一致）。
var gameEmojiGroupCats = []string{"smile", "gesture", "heart", "mark", "animal", "food", "activity", "object"}

// gameChatUnreadLabel 生成未读胶囊文案里的数量（沿用 unreadLabel 的 99+ 封顶）。
func gameChatUnreadLabel(n int) string { return unreadLabel(n) }

// gameChatParticipantCount 返回当前牌局的参与人数（标题旁的人数 chip）。
func (f *Feature) gameChatParticipantCount(view gameStateView) int {
	switch {
	case view.DDZ != nil:
		return len(view.DDZ.Nicks)
	case view.Gomoku != nil:
		return len(view.Gomoku.Nicks)
	case view.Mahjong != nil:
		return len(view.Mahjong.Nicks)
	}
	return 0
}

// gameChatPanel 是牌局右侧的伴生聊天面板入口：展开态画完整栏，折叠态画 48px 竖条。
func (f *Feature) gameChatPanel(c ui.C, view gameStateView) {
	i18n := f.deps.I18n
	theme := c.Theme()
	if i18n == nil {
		return
	}
	if f.gameChatCollapsed {
		f.gameChatRail(c, theme, i18n)
		return
	}

	f.gameMu.Lock()
	log := make([]gameChatLine, len(f.gameChatLog))
	copy(log, f.gameChatLog)
	f.gameMu.Unlock()

	ui.Column(c).Width(gameChatWidthDefault).FillHeight().Background(theme.Card).Children(func() {
		f.gameChatHeader(c, view, theme, i18n)
		ui.Divider(c)

		if len(log) == 0 {
			f.gameChatEmpty(c, theme, i18n)
		} else {
			// 同主聊天：悬停式滚动条 + 贴底跟随，翻历史时新消息不拽人。
			ui.List(c.Key("lanchat.game.chat.list"), &f.gameChatList, len(log), f.gameChatRow).
				Grow(1).FillWidth().Scrollbars().Follow(true)
		}

		// 不在底部且有未读时浮出胶囊，点击回到底部。
		if !f.gameChatList.AtEnd() && f.gameChatUnread > 0 {
			pill := c.Key("lanchat.game.chat.newpill")
			ui.Row(pill).FillWidth().Justify(ui.Center).PadY(2).Children(func() {
				label := i18n.Tf("lanchat.game.chat.newMessages", "n", gameChatUnreadLabel(f.gameChatUnread))
				if ui.Button(pill.Key("jump"), label).Icon(kit.IconActionDown).Outline().Small().Clicked() {
					f.gameChatList.ScrollToEnd()
					f.gameChatUnread = 0
					f.invalidate()
				}
			})
		}

		ui.Divider(c)
		f.gameChatQuick(c, theme, i18n)
		f.gameChatComposer(c, theme, i18n)
	})
}

// gameChatHeader 画标题栏：标题 + 人数 chip + 折叠按钮。
func (f *Feature) gameChatHeader(c ui.C, view gameStateView, theme *gfx.Theme, i18n *kit.I18n) {
	head := c.Key("lanchat.game.chat.head")
	ui.Row(head).FillWidth().Items(ui.Center).Gap(8).PadSides(8, 8, 8, 14).Height(46).Children(func() {
		ui.Text(head, i18n.T("lanchat.game.chat.title")).FontSize(12.5).Bold()
		if n := f.gameChatParticipantCount(view); n > 0 {
			chip := head.Key("members")
			ui.Row(chip).Items(ui.Center).PadX(7).PadY(2).Radius(9).
				Background(theme.Muted).Border(1, theme.Border).Children(func() {
				ui.Text(chip, i18n.Tf("lanchat.game.chat.members", "n", strconv.Itoa(n))).FontSize(10).Muted()
			})
		}
		ui.Spacer(head)
		label := i18n.T("lanchat.game.chat.collapse")
		if chatIconButton(head.Key("collapse"), kit.IconChevronRight, label).Clicked() {
			f.gameChatCollapsed = true
			f.gameEmojiOpen = false
			f.invalidate()
		}
	})
}

// gameChatRail 画折叠后的 48px 竖条：展开按钮、竖排标题与未读角标。
func (f *Feature) gameChatRail(c ui.C, theme *gfx.Theme, i18n *kit.I18n) {
	rail := c.Key("lanchat.game.chat.rail")
	ui.Column(rail).Width(gameChatCollapsedWidth).FillHeight().Background(theme.Card).
		Items(ui.Center).Gap(10).PadY(8).Children(func() {
		expand := i18n.T("lanchat.game.chat.expand")
		if chatIconButton(rail.Key("expand"), kit.IconChevronLeft, expand).Clicked() {
			f.gameChatCollapsed = false
			f.gameChatUnread = 0
			f.invalidate()
		}

		title := []rune(i18n.T("lanchat.game.chat.title"))
		label := rail.Key("label")
		ui.Column(label).Items(ui.Center).Gap(1).Children(func() {
			for _, r := range title {
				if r == ' ' || r == '\t' {
					continue
				}
				ui.Text(label, string(r)).FontSize(11.5).Bold().Muted()
			}
		})

		if f.gameChatUnread > 0 {
			badge := rail.Key("badge")
			ui.Row(badge).Items(ui.Center).PadX(5).PadY(1).Radius(9).
				Background(theme.Primary).Children(func() {
				ui.Text(badge, gameChatUnreadLabel(f.gameChatUnread)).FontSize(10).Bold().Color(theme.PrimaryForeground)
			})
		}
	})
}

// gameChatEmpty 画空态：图标 + 两行引导文案。
func (f *Feature) gameChatEmpty(c ui.C, theme *gfx.Theme, i18n *kit.I18n) {
	box := c.Key("lanchat.game.chat.empty")
	ui.Column(box).Grow(1).FillWidth().Items(ui.Center).Justify(ui.Center).Gap(8).Pad(18).Children(func() {
		icon := box.Key("icon")
		ui.Row(icon).Size(44, 44).Radius(14).Items(ui.Center).Justify(ui.Center).
			Background(theme.Muted).Border(1, theme.Border).Children(func() {
			ui.Icon(icon, kit.IconActionSmile).Size(20, 20).Color(theme.MutedForeground)
		})
		ui.Text(box, i18n.T("lanchat.game.chat.emptyTitle")).FontSize(12.5).Bold()
		ui.Wrap(box, i18n.T("lanchat.game.chat.emptySub")).FontSize(11).Muted().
			TextCenter().MaxWidth(212)
	})
}

// gameChatQuick 画快捷短语分区：小标题行 + 2×2 等宽 chip，点击即发送。
func (f *Feature) gameChatQuick(c ui.C, theme *gfx.Theme, i18n *kit.I18n) {
	box := c.Key("lanchat.game.chat.quick")
	ui.Column(box).FillWidth().Gap(7).PadSides(10, 14, 10, 14).Children(func() {
		head := box.Key("head")
		ui.Row(head).FillWidth().Items(ui.Center).Children(func() {
			ui.Text(head, i18n.T("lanchat.game.chat.quickTitle")).FontSize(10).Bold().Muted()
			ui.Spacer(head)
			ui.Text(head, i18n.T("lanchat.game.chat.quickHint")).FontSize(10).Muted()
		})
		phrases := f.gameChatQuickPhrases()
		for start := 0; start < len(phrases); start += 2 {
			end := min(start+2, len(phrases))
			rowKey := box.Key("row." + strconv.Itoa(start))
			ui.Row(rowKey).FillWidth().Gap(6).Children(func() {
				for i := start; i < end; i++ {
					phrase := phrases[i]
					cc := rowKey.KeyInt(i)
					chip := ui.Row(cc).Grow(1).Basis(0).Height(28).Radius(8).Background(theme.Muted).
						Border(1, theme.Border).Items(ui.Center).Justify(ui.Center).
						Hit(ui.ID(cc), phrase).Hover(ui.Look{}.Background(theme.Hover).Border(theme.Ring)).Transition()
					clicked := chip.Clicked()
					chip.Children(func() {
						ui.Text(cc, phrase).FontSize(11.5).Muted().Ellipsis()
					})
					if clicked {
						f.sendGameChat(phrase)
					}
				}
			})
		}
	})
}

// gameChatComposer 画输入区：圆角容器内嵌表情按钮 + 输入框 + 发送按钮，下方提示行。
func (f *Feature) gameChatComposer(c ui.C, theme *gfx.Theme, i18n *kit.I18n) {
	box := c.Key("lanchat.game.chat.composer")
	ui.Column(box).FillWidth().Gap(5).PadSides(10, 12, 9, 12).Children(func() {
		rowKey := box.Key("row")
		ui.Row(rowKey).FillWidth().Items(ui.Center).Gap(4).PadSides(2, 3, 2, 4).Radius(11).
			Background(theme.Background).Border(1, theme.Border).Children(func() {
			emojiLabel := i18n.T("lanchat.game.chat.emoji")
			emojiBtn := ui.Button(rowKey.Key("emoji"), emojiLabel).Icon(kit.IconActionSmile).IconOnly().Ghost().Tooltip(emojiLabel)
			if f.gameEmojiOpen {
				emojiBtn = emojiBtn.Outline()
			}
			if emojiBtn.Clicked() {
				f.gameEmojiOpen = !f.gameEmojiOpen
				if f.gameEmojiOpen && f.gameEmojiTab == "" {
					f.gameEmojiTab = "smile"
				}
				f.invalidate()
			}
			f.gameEmojiPanel(rowKey, emojiBtn)

			field := ui.TextField(rowKey.Key("input"), &f.gameChatInput, "", i18n.T("lanchat.game.chat.placeholder")).
				FillWidth().Grow(1).Border(0, theme.Background).Background(theme.Background).Shadow(gfx.ShadowNone)

			// 单行 TextField 原生支持 Submitted：回车即发送。
			send := ui.Button(rowKey.Key("send"), i18n.T("lanchat.game.chat.send")).Small().
				Disabled(strings.TrimSpace(f.gameChatInput) == "")
			if send.Clicked() || field.Submitted() {
				f.sendGameChat(f.gameChatInput)
			}
		})

		hint := box.Key("hint")
		ui.Row(hint).FillWidth().Items(ui.Center).Children(func() {
			ui.Text(hint, i18n.T("lanchat.game.chat.enterHint")).FontSize(10).Muted()
			ui.Spacer(hint)
			ui.Text(hint, i18n.T("lanchat.game.chat.quickSendHint")).FontSize(10).Muted()
		})
	})
}

// ---------- 标准 emoji 选择器 ----------

// gameEmojiTabLabel 返回标准 emoji 面板的 Tab 文案：最近 + 8 组复用签名分组文案。
func gameEmojiTabLabel(i18n *kit.I18n, tab string) string {
	if tab == "recent" {
		return i18n.T("lanchat.game.chat.emojiRecent")
	}
	return i18n.T("lanchat.signature.group." + tab)
}

func gameEmojiTabValid(tab string) bool {
	if tab == "recent" {
		return true
	}
	for _, key := range gameEmojiGroupCats {
		if key == tab {
			return true
		}
	}
	return false
}

// gameEmojiPanel 在表情按钮旁声明标准 emoji 浮层。
//
// 面板必须与锚点按钮在同一次绘制里声明；Popover 自己处理「点锚点只关闭」，
// 按钮点击只需切换 f.gameEmojiOpen。
func (f *Feature) gameEmojiPanel(c ui.C, anchor ui.Box) {
	if f.deps.I18n == nil {
		return
	}
	ui.Popover(c, anchor, &f.gameEmojiOpen, ui.PopoverSpec{Width: gameChatEmojiWidth, Align: ui.End, Padding: 8}, func() {
		f.gameEmojiBody(c)
	})
}

// gameEmojiBody 是面板内容：Tab 行 + 固定高度的滚动网格 + 底部提示。
func (f *Feature) gameEmojiBody(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	tab := f.gameEmojiTab
	if tab == "" || !gameEmojiTabValid(tab) {
		tab = "smile"
	}
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		rowKey := c.Key("lanchat.gameEmoji.tabs")
		ui.Row(rowKey).FillWidth().Items(ui.Center).Gap(2).Children(func() {
			tabs := append([]string{"recent"}, gameEmojiGroupCats...)
			for _, key := range tabs {
				label := gameEmojiTabLabel(i18n, key)
				cc := rowKey.Key(key)
				chip := ui.Row(cc).PadX(6).PadY(3).Radius(6).Items(ui.Center).
					Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(theme.Hover))
				if tab == key {
					chip = chip.Background(theme.Secondary)
				}
				clicked := chip.Clicked()
				chip.Children(func() {
					ui.Text(cc, label).FontSize(11)
				})
				if clicked {
					f.gameEmojiTab = key
					f.invalidate()
				}
			}
		})
		ui.Divider(c)
		ui.Scroll(c.Key("lanchat.gameEmoji.scroll")).Height(gameEmojiScrollH).Scrollbars().Children(func() {
			f.gameEmojiGrid(c, tab)
		})
		ui.Divider(c)
		foot := c.Key("lanchat.gameEmoji.foot")
		ui.Row(foot).FillWidth().Items(ui.Center).Children(func() {
			ui.Text(foot, i18n.T("lanchat.game.chat.emojiFooter")).FontSize(10).Muted()
			ui.Spacer(foot)
			ui.Text(foot, i18n.T("lanchat.game.chat.emojiSend")).FontSize(10).Muted()
		})
	})
}

// gameEmojiGrid 画当前 Tab 的标准 emoji 网格（44px 方格、18 号系统彩色字体）。
func (f *Feature) gameEmojiGrid(c ui.C, tab string) {
	i18n := f.deps.I18n
	theme := c.Theme()
	var list []string
	if tab == "recent" {
		list = append([]string(nil), f.gameEmojiRecent...)
	} else {
		for _, group := range signatureEmojiGroups {
			if group.Key == tab {
				list = group.Glyph
				break
			}
		}
	}
	if len(list) == 0 {
		ui.Text(c, i18n.T("lanchat.game.chat.emojiEmptyRecent")).FontSize(11).Muted().Pad(16)
		return
	}
	flowKey := c.Key("lanchat.gameEmoji.grid")
	ui.Flow(flowKey).FillWidth().Gap(2).LineGap(2).Items(ui.Center).Children(func() {
		for i, glyph := range list {
			cc := flowKey.KeyInt(i)
			cell := ui.Column(cc).Size(gameEmojiCell, gameEmojiCell).Radius(8).
				Items(ui.Center).Justify(ui.Center).
				Hit(ui.ID(cc), glyph).Tooltip(glyph).Hover(ui.Look{}.Background(theme.Hover))
			clicked := cell.Clicked()
			cell.Children(func() {
				ui.Text(cc, glyph).FontSize(18)
			})
			if clicked {
				f.insertGameEmoji(glyph)
			}
		}
	})
}

// insertGameEmoji 把标准 emoji 追加到游戏聊天输入框末尾，并去重置顶到最近列表。
func (f *Feature) insertGameEmoji(glyph string) {
	if glyph == "" {
		return
	}
	f.gameChatInput += glyph
	recent := make([]string, 0, gameChatEmojiMaxRecent)
	recent = append(recent, glyph)
	for _, item := range f.gameEmojiRecent {
		if item == glyph || len(recent) >= gameChatEmojiMaxRecent {
			continue
		}
		recent = append(recent, item)
	}
	f.gameEmojiRecent = recent
	f.invalidate()
}

// ---------- 消息行 ----------

// gameChatRow 画一条游戏聊天：对方 = 头像 +（昵称/时间 + 卡片气泡）；自己 = 右对齐
// 无头像 + 主色昵称与主色淡底描边气泡。
func (f *Feature) gameChatRow(row ui.ListRow) {
	f.gameMu.Lock()
	line := f.gameChatLineAt(row.Index)
	f.gameMu.Unlock()
	if line == nil {
		return
	}
	c := row.C
	theme := c.Theme()
	i18n := f.deps.I18n
	nick := strings.TrimSpace(line.Nick)
	if nick == "" {
		nick = shortNode(line.From)
	}
	if line.Self && i18n != nil {
		nick = i18n.T("lanchat.chat.me")
	}
	timeText := ""
	if line.TS > 0 {
		timeText = time.Unix(line.TS, 0).Local().Format("15:04")
	}

	row.Element.PadX(12).PadY(4).FillWidth().Gap(8).Items(ui.Start)
	if line.Self {
		ui.Spacer(c)
	} else {
		f.avatarBadge(c.Key("lanchat.game.chat.avatar"), line.From, nick, 24)
	}

	colKey := c.Key("lanchat.game.chat.bubble")
	col := ui.Column(colKey).Gap(3).MaxWidth(212)
	if line.Self {
		col = col.Items(ui.End)
	}
	col.Children(func() {
		top := colKey.Key("top")
		ui.Row(top).Items(ui.Center).Gap(6).Children(func() {
			name := ui.Text(top, nick).FontSize(10.5).Bold()
			if line.Self {
				name = name.Color(theme.Primary)
			} else {
				name = name.Muted()
			}
			ui.Text(top, timeText).FontSize(10).Color(theme.MutedForeground)
		})
		bubbleKey := colKey.Key("text")
		border := theme.Border
		if line.Self {
			border = theme.Primary.WithAlpha(0.45)
		}
		bubble := ui.Column(bubbleKey).PadX(10).PadY(6).Radius(10).
			Background(kit.BubbleSurface(*theme, line.Self)).Border(1, border).Shadow(gfx.ShadowXS)
		bubble.Children(func() {
			ui.Wrap(bubbleKey, line.Text).FontSize(12).LineHeight(18).OverflowWrap(ui.OverflowWrapAnywhere)
		})
	})
}
