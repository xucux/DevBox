package lanchat

import (
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// chatNavigation 把在线状态放在标签旁，避免占用单独一行顶栏。
func (f *Feature) chatNavigation(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	snapshot := f.snapshot()
	status := i18n.T("lanchat.header.offline")
	dot := theme.MutedForeground
	if snapshot.Running {
		online := 1 // 包括自己
		for _, peer := range snapshot.Peers {
			if peer.Connected {
				online++
			}
		}
		status = i18n.Tf("lanchat.header.status", "role", f.roleLabel(snapshot.Role), "n", strconv.Itoa(online))
		dot = theme.Success
	}
	ui.Row(c).FillWidth().Shrink(0).Height(chatHeaderHeight).PadX(12).Gap(7).Items(ui.Center).Background(theme.Card).Children(func() {
		keys := [...]string{"lanchat.tab.chat", "lanchat.tab.contacts", "lanchat.tab.game", "lanchat.tab.settings"}
		icons := [...]gfx.Icon{kit.IconNavAIChat, kit.IconActionUsers, kit.IconActionDice, kit.IconNavSettings}
		ui.Tabs(c, &f.tab, []int{tabChat, tabContacts, tabGame, tabSettings}, func(tab int) string {
			return i18n.T(keys[tab])
		}).TabIcons(func(idx int) gfx.Icon { return icons[idx] }).Line().Shrink(0)
		ui.Spacer(c)
		ui.Column(c).Size(7, 7).Radius(4).Background(dot).Shrink(0)
		ui.Text(c, status).FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
	})
	ui.Divider(c)
}

func (f *Feature) openContacts() {
	f.contactsTab = contactsTabFriends
	f.tab = tabContacts
	f.invalidate()
}

// chatHeaderHeight 是顶部标签栏、会话列表标题行与聊天页头的统一高度：
// 三者在同一水平带内，左侧「最近会话」与右侧聊天页头的分隔线才能对齐。
const chatHeaderHeight = 50

func (f *Feature) conversationList(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	width := min(max(c.Bounds().Width*0.225, 208), 302)
	ui.Column(c).Width(width).Shrink(0).FillHeight().Background(theme.Card).Children(func() {
		ui.Row(c).FillWidth().Height(chatHeaderHeight).Shrink(0).PadLeft(16).PadRight(12).Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("lanchat.chat.recent")).FontSize(15).Bold().Grow(1).Ellipsis()
			if chatIconButton(c, kit.IconActionPlus, i18n.T("lanchat.chat.start")).Clicked() {
				f.openContacts()
			}
		})
		ui.Divider(c)
		if len(f.conversations) == 0 {
			ui.Column(c).FillWidth().Pad(18).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("lanchat.chat.emptyConversations")).FontSize(12).Muted()
			})
			return
		}
		// 选中状态跟随会话 ID。新消息使列表重排时，不能按旧下标打开另一个会话。
		list := &f.convList
		list.Label = f.conversationLabel
		now := time.Now()
		// 帧内快照：右键菜单「删除会话」的回调会在本帧列表仍在声明时触发，
		// 直接把 f.conversations 换短会让 List 继续按旧行数取到越界下标而 panic。
		convs := f.conversations
		ui.Column(c).Grow(1).Basis(0).FillWidth().Pad(6).Children(func() {
			ui.List(c, list, len(convs), func(row ui.ListRow) {
				if row.Index < 0 || row.Index >= len(convs) {
					return
				}
				f.conversationRow(row, convs[row.Index], now)
			}).Fill().Scrollbars()
		})
		if idx := list.Selected(); list.Changed() && idx >= 0 && idx < len(convs) {
			if id := convs[idx].ID; id != f.activeConv {
				f.selectConversation(id)
			}
		}
		if idx := list.Selected(); idx < 0 || idx >= len(convs) || convs[idx].ID != f.activeConv {
			list.Select(-1)
			for i := range convs {
				if convs[i].ID == f.activeConv {
					list.Select(i)
					list.ScrollIntoView(i)
					break
				}
			}
		}
	})
}

func (f *Feature) conversationLabel(idx int) string {
	if idx < 0 || idx >= len(f.conversations) {
		return ""
	}
	return f.convDisplayTitle(f.conversations[idx])
}

// conversationTime 以本地日历为准，昨天可能跨月、跨年，或不足 24 小时。
func conversationTime(at, now time.Time, i18n *kit.I18n) string {
	if at.IsZero() {
		return ""
	}
	at = at.In(now.Location())
	if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
		return at.Format("15:04")
	}
	yesterday := now.AddDate(0, 0, -1)
	if at.Year() == yesterday.Year() && at.YearDay() == yesterday.YearDay() {
		return i18n.T("lanchat.chat.yesterday")
	}
	if at.Year() != now.Year() {
		return at.Format("2006/01/02")
	}
	return at.Format("01/02")
}

func (f *Feature) conversationRow(row ui.ListRow, conv Conversation, now time.Time) {
	c := row.C
	theme, i18n := c.Theme(), f.deps.I18n
	title := f.convDisplayTitle(conv)
	preview := strings.TrimSpace(conv.LastText)
	if preview == "" {
		preview = i18n.T("lanchat.chat.noPreview")
	} else if strings.ContainsAny(preview, "\r\n\t") {
		preview = strings.Join(strings.Fields(preview), " ")
	}
	selected := f.activeConv == conv.ID
	secondary := theme.MutedForeground
	row.Element.Height(66).FillWidth().Items(ui.Center).PadX(10).Gap(10).Radius(9)
	if selected {
		row.Element.Background(theme.Secondary)
		secondary = kit.EnsureContrast(secondary, 4.5, theme.Secondary)
	} else {
		row.Element.Hover(ui.Look{}.Background(theme.Hover))
	}
	if row.Focused() {
		row.Element.Ring(1, theme.Ring)
	}
	row.Element.Children(func() {
		f.conversationAvatar(c, conv, title, 38)
		ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Gap(5).Children(func() {
				ui.Text(c, title).Grow(1).Basis(0).FontSize(13).Bold().Ellipsis().EllipsisTooltip(true)
				if f.convMuted(conv) {
					ui.Text(c, i18n.T("lanchat.mute.badge")).FontSize(10).Color(secondary).Shrink(0)
				}
				if when := conversationTime(conv.LastAt, now, i18n); when != "" {
					ui.Text(c, when).FontSize(10).Color(secondary).Shrink(0)
				}
			})
			ui.Row(c).FillWidth().Height(19).Items(ui.Center).Gap(5).Children(func() {
				ui.Text(c, preview).FontSize(11.5).Grow(1).Basis(0).Color(secondary).Ellipsis()
				if conv.Mentions > 0 || conv.Unread > 0 {
					label := unreadLabel(conv.Unread)
					if conv.Mentions > 0 {
						label = "@"
					}
					ui.Row(c).MinWidth(19).Height(19).Shrink(0).PadX(5).Radius(10).
						Background(theme.Danger).Items(ui.Center).Justify(ui.Center).Children(func() {
						ui.Text(c, label).FontSize(10).Bold().Color(theme.DangerForeground)
					})
				}
			})
		})
	})
	if f.chat != nil {
		ui.ContextMenu(c, row.Element, func(menu *ui.MenuItems) {
			if menu.Item(i18n.T("lanchat.conv.delete")).Destructive().Clicked() {
				f.deleteConversation(conv.ID)
			}
			menu.Separator()
			if menu.Item(i18n.T("lanchat.conv.clearAll")).Destructive().Clicked() {
				f.clearConvOpen = true
				f.invalidate()
			}
		})
	}
}

// deleteConversation 把会话从本机「最近会话」列表移除，聊天记录仍保留。
// 正在查看它时关闭当前聊天页；重新从联系人/群聊入口打开或收到新消息即恢复。
func (f *Feature) deleteConversation(convID string) {
	if f.chat == nil || convID == "" {
		return
	}
	if err := f.chat.HideConversation(convID); err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	if f.activeConv == convID {
		f.activeConv = ""
		f.messages = nil
		f.replyTo = nil
		f.resetMention()
		f.msgSelects = nil
		f.blessPending, f.blessBursts = nil, nil
		f.clearPending()
	}
	if f.filesOpen && f.filesConv == convID {
		f.filesOpen = false
	}
	if f.searchOpen && f.searchConv == convID {
		f.searchOpen = false
	}
	f.toaster.Show(f.deps.I18n.T("lanchat.conv.deletedKept"), "", ui.ToastSuccess)
	f.reloadChat()
	f.invalidate()
}

// clearRecentConversations 清空本机全部会话与消息（群资料与联系人保留）。
func (f *Feature) clearRecentConversations() {
	if f.chat == nil {
		return
	}
	if err := f.chat.ClearConversations(); err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	f.activeConv = ""
	f.messages = nil
	f.replyTo = nil
	f.resetMention()
	f.msgSelects = nil
	f.blessPending, f.blessBursts = nil, nil
	f.clearPending()
	f.filesOpen = false
	f.searchOpen = false
	f.reloadChat()
	f.invalidate()
}

// clearConvDialog 是「清空最近聊天记录」的确认弹窗：全清不可恢复，先问一句。
func (f *Feature) clearConvDialog(c ui.C) {
	if !f.clearConvOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.clearConvOpen, i18n.T("lanchat.conv.clearAll"), ui.ModalSpec{Width: 420},
		func() {
			ui.Text(c, i18n.T("lanchat.conv.clearDesc")).FontSize(12).Muted()
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.clearConvOpen = false
			}
			if ui.Button(c, i18n.T("lanchat.conv.clearConfirm")).DestructiveOutline().Clicked() {
				f.clearConvOpen = false
				f.clearRecentConversations()
			}
		})
}

// 群头像跟随群设置。只读取进入可见范围的群，刷新会话后再重新查询。
func (f *Feature) conversationAvatar(c ui.C, conv Conversation, title string, size float32) {
	if strings.HasPrefix(conv.ID, "m:") {
		f.assistantBadge(c, size)
		return
	}
	if groupID := GroupIDFromConv(conv.ID); groupID != "" {
		preset, ok := f.convAvatars[groupID]
		if !ok {
			if f.convAvatars == nil {
				f.convAvatars = make(map[string]string)
			}
			group, _ := f.groupForConv(conv.ID)
			preset = group.Avatar
			f.convAvatars[groupID] = preset
		}
		f.groupBadge(c, Group{Avatar: preset, Name: title}, size)
		return
	}
	f.avatarBadge(c, DirectPeerID(conv.ID, f.ident.NodeID), title, size)
}

func (f *Feature) groupBadge(c ui.C, group Group, size float32) {
	if bitmap := f.groupAvatarBitmap(group, int(size), kit.IsDark(*c.Theme())); bitmap != nil {
		ui.Image(c, *bitmap).Size(size, size).Shrink(0)
		return
	}
	f.avatarBadge(c, "", group.Name, size)
}

func (f *Feature) chatPlaceholder(c ui.C, text string, start bool) {
	theme := c.Theme()
	ui.Column(c).Grow(1).Basis(0).FillWidth().Justify(ui.Center).Items(ui.Center).Gap(12).Children(func() {
		ui.Icon(c, kit.IconNavAIChat).Size(36, 36).Color(theme.MutedForeground)
		ui.Text(c, text).FontSize(13).Muted()
		if start && len(f.conversations) == 0 {
			if ui.Button(c, f.deps.I18n.T("lanchat.chat.start")).Icon(kit.IconActionUserPlus).Clicked() {
				f.openContacts()
			}
		}
	})
}
