package aichat

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// pickerEntry 是模型选择浮层里的一条「供应商 × 模型」。
type pickerEntry struct {
	provider core.AIProvider
	model    core.AIModel
}

// chatView 声明聊天子页：左会话栏 + 右（顶栏 / 消息流 / 输入区）。
func (f *Feature) chatView(c ui.C) {
	i18n := f.deps.I18n
	f.ensureChatSelection()
	cfg := f.deps.Cfg
	if cfg == nil || len(cfg.AIChat.Providers) == 0 {
		f.emptyView(c, i18n.T("aichat.chat.noProvider"), i18n.T("aichat.chat.openProviders"), func() {
			f.tab = tabProviders
			f.invalidate()
		})
		return
	}
	_, ids := providerLabels(cfg.AIChat.Providers)
	if len(ids) == 0 {
		f.emptyView(c, i18n.T("aichat.chat.noEnabled"), i18n.T("aichat.chat.openProviders"), func() {
			f.tab = tabProviders
			f.invalidate()
		})
		return
	}

	ui.Row(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Width(226).FillHeight().Children(func() {
			f.sessionPanel(c)
		})
		ui.Divider(c)
		// Container：宽度只来自放置，不来自内容——否则消息列表里的长文本（受测内容宽）
		// 会把这一列的最小宽度顶大，把外层 Row 的左会话栏挤扁、输入区挤出窗口。
		ui.Container(c).Grow(1).FillHeight().Children(func() {
			f.chatHeader(c)
			ui.Divider(c)
			if len(f.messages) == 0 {
				ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, i18n.T("aichat.chat.empty")).FontSize(12).Muted().Pad(24)
				})
			} else {
				ui.List(c, &f.msgList, len(f.messages), func(row ui.ListRow) {
					f.messageRow(row)
				}).Grow(1).FillWidth()
			}
			f.chatComposer(c)
		})
	})
	f.sessionDialogs(c)

	// Ctrl+Enter 发送、Esc 停止。
	if ui.Shortcut(c, ui.Primary, "enter") && !f.sending {
		f.sendChat()
	}
	if f.sending && ui.Shortcut(c, 0, "escape") {
		f.stopChat()
	}
}

// sessionPanel 是左栏会话列表：标题 + 条数/时间 + 删除，顶部「新建」。
func (f *Feature) sessionPanel(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(10).PadY(8).Gap(6).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("aichat.sess.title")).FontSize(12).Bold()
		if n := len(f.sessions); n > 0 {
			ui.Text(c, strconv.Itoa(n)).FontSize(10).Muted()
		}
		ui.Spacer(c).Grow(1)
		if ui.Button(c, i18n.T("aichat.sess.new")).Small().Icon(kit.IconActionPlus).Clicked() {
			f.newSession()
		}
	})
	ui.Divider(c)
	if len(f.sessions) == 0 {
		ui.Column(c).Grow(1).FillWidth().Pad(16).Children(func() {
			ui.Wrap(c, i18n.T("aichat.sess.empty")).FontSize(12).Muted().TextCenter()
		})
		return
	}
	ui.List(c, &f.sessList, len(f.sessions), func(row ui.ListRow) {
		f.sessionRow(row)
	}).Grow(1).FillWidth()
	// 选中项同步只在「用户点了另一条」时发生；列表顺序在运行期不重排，下标不会漂。
	if idx := f.sessList.Selected(); idx >= 0 && idx < len(f.sessions) {
		if id := f.sessions[idx].ID; id != f.sessionID {
			f.activateSession(id)
			f.invalidate()
		}
	}
}

// sessionDialogs 是删除会话的二次确认。
func (f *Feature) sessionDialogs(c ui.C) {
	if !f.sessDeleteOpen {
		return
	}
	i18n := f.deps.I18n
	name := i18n.T("aichat.sess.untitled")
	if idx := f.sessionIndex(f.sessDeleteID); idx >= 0 {
		name = f.sessionLabel(f.sessions[idx])
	}
	ui.Modal(c, &f.sessDeleteOpen, i18n.T("aichat.sess.deleteTitle"), ui.ModalSpec{Width: 460, Height: 200},
		func() {
			ui.Text(c, i18n.Tf("aichat.sess.deleteBody", "name", name)).FontSize(12)
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("common.cancel")).Outline().Clicked() {
					f.sessDeleteOpen = false
					f.invalidate()
				}
				if ui.Button(c, i18n.T("aichat.sess.delete")).Destructive().Clicked() {
					f.sessDeleteOpen = false
					f.deleteSession(f.sessDeleteID)
				}
			})
		})
}

// sessionRow 是左栏的一行：标题 + 「N 条 · 时间」+ 删除。
func (f *Feature) sessionRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.sessions) {
		return
	}
	session := f.sessions[row.Index]
	i18n := f.deps.I18n
	theme := row.C.Theme()
	row.Element.PadX(10).PadY(7).Gap(6).Items(ui.Center)
	if session.ID == f.sessionID {
		row.Element.Background(theme.Secondary)
	}
	row.Element.Children(func() {
		ui.Column(row.C).Grow(1).Gap(2).Children(func() {
			ui.Text(row.C, f.sessionLabel(session)).FontSize(12).Bold().Ellipsis()
			meta := i18n.Tf("aichat.sess.meta", "n", strconv.Itoa(len(session.Messages)))
			if !session.UpdatedAt.IsZero() {
				meta += " · " + session.UpdatedAt.Local().Format("01-02 15:04")
			}
			ui.Text(row.C, meta).FontSize(10).Muted().Ellipsis()
		})
		label := i18n.T("aichat.sess.delete")
		if ui.Button(row.C, label).Ghost().XSmall().IconOnly().Icon(kit.IconActionDelete).
			Tooltip(label).Clicked() {
			id := session.ID
			row.C.After(func() { f.askDeleteSession(id) })
		}
	})
}

// chatHeader 是聊天顶栏：会话标题 + 连接状态 + 总 Token。
func (f *Feature) chatHeader(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	title := i18n.T("aichat.sess.untitled")
	if idx := f.sessionIndex(f.sessionID); idx >= 0 {
		title = f.sessionLabel(f.sessions[idx])
	}
	p, m, ok := f.selected()
	sub := i18n.T("aichat.chat.noModel")
	proto := ""
	if ok {
		sub = i18n.Tf("aichat.chat.connected", "provider", p.Name, "model", chooseName(m.Name, m.ID))
		proto = protocolLabel(p.Type)
	}
	total := 0
	for _, msg := range f.messages {
		if msg.Usage == nil {
			continue
		}
		total += msg.Usage.TotalTokens
	}
	ui.Row(c).FillWidth().Height(54).PadX(kit.PagePad).Items(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(13).Bold().Ellipsis()
			ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, "●").FontSize(8).Color(theme.Success)
				ui.Text(c, sub).FontSize(10).Muted().Ellipsis()
				if proto != "" {
					ui.Badge(c, proto).Secondary()
				}
			})
		})
		ui.Column(c).Width(88).Items(ui.End).Gap(1).Children(func() {
			ui.Text(c, i18n.T("aichat.chat.totalTokens")).FontSize(9).Muted()
			label := "—"
			if total > 0 {
				label = formatInt(total)
			}
			ui.Text(c, label).FontSize(16).Bold().Ellipsis()
		})
	})
}

// protocolLabel 返回协议在界面上的短名。
func protocolLabel(protocol string) string {
	switch protocol {
	case core.AIProtocolOpenAIResponses:
		return "OpenAI Responses"
	case core.AIProtocolAnthropic:
		return "Anthropic"
	default:
		return "OpenAI Chat"
	}
}

// messageRow 声明一条消息。
func (f *Feature) messageRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.messages) {
		return
	}
	msg := f.messages[row.Index]
	theme := row.C.Theme()
	row.Element.PadX(kit.PagePad).PadY(5).FillWidth()

	if msg.Role == roleUser {
		row.Element.Children(func() {
			ui.Row(row.C).FillWidth().Children(func() {
				ui.Spacer(row.C).Grow(1)
				ui.Column(row.C).MaxWidthPercent(78).PadX(11).PadY(7).Radius(10).
					Background(theme.Primary).Children(func() {
					// 必须用可折行的 Wrap：OverflowWrap 对单行 Text 不生效，长内容会把整行撑宽。
					ui.Wrap(row.C, msg.Content).FontSize(12.5).LineHeight(19).
						Color(theme.PrimaryForeground).OverflowWrap(ui.OverflowWrapAnywhere)
				})
			})
		})
		return
	}

	row.Element.Children(func() {
		ui.Column(row.C).FillWidth().MaxWidthPercent(88).Gap(5).Children(func() {
			if strings.TrimSpace(msg.Reasoning) != "" {
				f.reasoningRows(row.C, msg)
			}
			f.toolCallRows(row.C, msg)
			if msg.Error {
				f.messageErrorCard(row.C, msg)
			} else {
				f.assistantBubble(row.C, msg)
			}
			if msg.Usage != nil && !msg.Usage.IsZero() {
				f.usageLine(row.C, msg)
			}
			if msg.Stopped {
				ui.Text(row.C, f.deps.I18n.T("aichat.chat.stopped")).FontSize(10).Muted()
			}
		})
	})
}

// assistantBubble 是助手正文气泡 + 三点菜单。
func (f *Feature) assistantBubble(c ui.C, msg Message) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Items(ui.Start).Gap(4).Children(func() {
		ui.Column(c).Grow(1).PadX(11).PadY(8).Radius(10).Background(theme.Card).
			Border(1, theme.Border).Children(func() {
			if msg.Content == "" && f.sending {
				ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
					ui.Spinner(c)
					ui.Text(c, f.deps.I18n.T("aichat.chat.thinkingInProgress")).FontSize(11).Muted()
				})
				return
			}
			f.markdownRow(c, msg)
		})
		if !f.sending {
			f.messageMenu(c, msg)
		}
	})
}

// messageMenu 是气泡右侧的三点菜单：复制 / 删除。
func (f *Feature) messageMenu(c ui.C, msg Message) {
	i18n := f.deps.I18n
	label := i18n.T("aichat.chat.actions")
	more := ui.Button(c, label).Ghost().XSmall().IconOnly().Icon(kit.IconActionMore).Tooltip(label)
	if more.Clicked() {
		// 同一时刻只开一个菜单。
		for id := range f.msgMenuOpen {
			delete(f.msgMenuOpen, id)
		}
		f.msgMenuOpen[msg.ID] = !f.msgMenuOpen[msg.ID]
		f.invalidate()
	}
	open := f.msgMenuOpen[msg.ID]
	ui.Popover(c, more, &open, ui.PopoverSpec{Width: 132, Align: ui.Start, Padding: 4}, func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			if ui.Button(c, i18n.T("aichat.chat.copy")).Ghost().Small().Icon(kit.IconActionCopy).Clicked() {
				_ = clip.SetClipboardText(msg.Content)
				f.msgMenuOpen[msg.ID] = false
				f.toaster.Show(i18n.T("aichat.chat.copied"), "", ui.ToastSuccess)
			}
			if ui.Button(c, i18n.T("aichat.chat.delete")).Ghost().Small().Icon(kit.IconActionDelete).Clicked() {
				f.msgMenuOpen[msg.ID] = false
				c.After(func() { f.deleteMessage(msg.ID) })
			}
		})
	})
	if !open {
		delete(f.msgMenuOpen, msg.ID)
	}
}

// deleteMessage 删除一条消息并落盘。
func (f *Feature) deleteMessage(id string) {
	for i := range f.messages {
		if f.messages[i].ID != id {
			continue
		}
		f.messages = append(f.messages[:i], f.messages[i+1:]...)
		delete(f.mdStates, id)
		delete(f.mdStates, id+".reason")
		delete(f.reasonOpen, id)
		delete(f.msgMenuOpen, id)
		f.persistSession()
		f.invalidate()
		return
	}
}

// usageLine 是气泡下方的 token 用量小字。
func (f *Feature) usageLine(c ui.C, msg Message) {
	u := msg.Usage
	text := f.deps.I18n.Tf("aichat.chat.usage",
		"in", strconv.Itoa(u.PromptTokens),
		"out", strconv.Itoa(u.CompletionTokens),
		"total", strconv.Itoa(u.TotalTokens))
	if msg.Model != "" {
		text += "（" + shortModelLabel(msg.Model) + "）"
	}
	ui.Text(c, text).FontSize(10).Muted().Ellipsis()
}

// shortModelLabel 把过长的模型 ID 前缀省略为 …/model。
func shortModelLabel(id string) string {
	if len([]rune(id)) <= 28 {
		return id
	}
	if idx := strings.LastIndex(id, "/"); idx >= 0 && idx+1 < len(id) {
		return "…/" + id[idx+1:]
	}
	return id
}

// messageErrorCard 是调用失败卡：错误码 badge + 等宽响应体。
func (f *Feature) messageErrorCard(c ui.C, msg Message) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).FillWidth().PadX(10).PadY(8).Radius(10).Background(theme.Card).
		Border(1, theme.Danger).Children(func() {
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Icon(c, kit.IconInfo).Size(13, 13).Color(theme.Danger)
			ui.Text(c, i18n.T("aichat.chat.callError")).FontSize(11).Bold().Color(theme.Danger)
			if msg.ErrorCode != "" {
				ui.Badge(c, msg.ErrorCode)
			}
			ui.Spacer(c).Grow(1)
			if !f.sending {
				f.messageMenu(c, msg)
			}
		})
		body := msg.Content
		if msg.ErrorBody != "" {
			body = i18n.Tf("aichat.chat.errorBody", "code", msg.ErrorCode, "body", msg.ErrorBody)
		}
		ui.Wrap(c, body).FontSize(10).Mono().Color(theme.Danger).OverflowWrap(ui.OverflowWrapAnywhere)
	})
}

// markdownRow 用框架的 Markdown 渲染助手回复。
func (f *Feature) markdownRow(c ui.C, msg Message) {
	state := f.mdStates[msg.ID]
	if state == nil {
		state = &mdview.State{}
		f.mdStates[msg.ID] = state
	}
	state.Source = msg.Content
	state.Style = mdview.Style{
		Size:       c.Theme().Metrics.FontSizeM,
		LineHeight: 20,
		Highlight:  kit.HighlightCode,
	}
	state.Look = kit.MarkdownLook(*c.Theme())
	height := state.Height()
	if height <= 0 {
		height = 22
	}
	mdview.View(c, "assistant", state).FillWidth().Height(height)
	c.After(func() {
		if state.Height() != height {
			f.invalidate()
		}
	})
}

// reasoningRows 在正文上方画「思考过程」折叠条：默认收起，点一下展开全文。
//
// 折叠只决定正文是否显示；生成过程中折叠态也要有转圈，否则用户会以为卡住了。
func (f *Feature) reasoningRows(c ui.C, msg Message) {
	i18n := f.deps.I18n
	theme := c.Theme()
	open := f.reasonOpen[msg.ID]
	inProgress := f.sending && strings.TrimSpace(msg.Content) == ""
	label := i18n.T("aichat.chat.reasoning")
	if inProgress {
		label = i18n.T("aichat.chat.thinkingInProgress")
	}
	preview := strings.TrimSpace(oneLine(msg.Reasoning))
	if runes := []rune(preview); len(runes) > 46 {
		preview = string(runes[:46]) + "…"
	}

	cc := c.Key("aichat.reason." + msg.ID)
	head := ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).PadY(4).PadX(6).Radius(8).
		Background(theme.Card).Border(1, theme.Border).
		HitWith(ui.ID(cc), label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
		Hover(ui.Look{}.Background(theme.Hover))
	if head.Clicked() {
		if open {
			delete(f.reasonOpen, msg.ID)
		} else {
			f.reasonOpen[msg.ID] = true
		}
	}
	head.Children(func() {
		chevron := kit.IconChevronRight
		if open {
			chevron = kit.IconChevronDown
		}
		ui.Icon(cc, chevron).Size(11, 11).Color(theme.MutedForeground)
		ui.Text(cc, label).FontSize(10).Muted()
		if !open && preview != "" {
			ui.Text(cc, preview).FontSize(10).Muted().Ellipsis().Grow(1)
		} else {
			ui.Spacer(cc).Grow(1)
		}
		ui.Text(cc, i18n.Tf("aichat.chat.reasoning.chars", "n",
			strconv.Itoa(len([]rune(strings.TrimSpace(msg.Reasoning)))))).FontSize(9).Muted()
		if inProgress {
			ui.Spinner(cc)
		}
	})
	if !open {
		return
	}
	f.reasoningText(c, msg)
}

// reasoningText 用 Markdown 渲染展开后的思考内容，整体弱化成次要文字色。
func (f *Feature) reasoningText(c ui.C, msg Message) {
	key := msg.ID + ".reason"
	state := f.mdStates[key]
	if state == nil {
		state = &mdview.State{}
		f.mdStates[key] = state
	}
	state.Source = strings.TrimSpace(msg.Reasoning)
	state.Style = mdview.Style{
		Size:       c.Theme().Metrics.FontSizeS,
		LineHeight: 17,
		Highlight:  kit.HighlightCode,
	}
	look := kit.MarkdownLook(*c.Theme())
	// 思考内容整体弱化：正文、引用与链接都用次要文字色，读的时候不抢正文的注意力。
	look.Text = c.Theme().MutedForeground
	look.Muted = c.Theme().MutedForeground
	look.Link = c.Theme().MutedForeground
	state.Look = look
	height := state.Height()
	if height <= 0 {
		height = 18
	}
	mdview.View(c, "reasoning", state).FillWidth().Height(height)
	c.After(func() {
		if state.Height() != height {
			f.invalidate()
		}
	})
}

// chatComposer 是底部输入区：工具 chips + 工具条（模型 / 模式 / 工具 / 清空）+ 输入框与发送。
func (f *Feature) chatComposer(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(6).Background(theme.Card).Children(func() {
		f.toolChips(c)
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			_, m, ok := f.selected()
			label := i18n.T("aichat.chat.pickModel")
			if ok {
				label = chooseName(m.Name, m.ID)
			}
			trigger := ui.Button(c, label).Outline().Small().Icon(kit.IconChevronDown)
			if trigger.Clicked() {
				f.pickerOpen = !f.pickerOpen
				f.invalidate()
			}
			if f.pickerOpen {
				f.modelPickerPopover(c, trigger)
			}
			modes := []string{core.AIChatModeSSE, core.AIChatModeHTTP}
			if ui.Choice(c, &f.mode, modes, func(mode string) string {
				if mode == core.AIChatModeHTTP {
					return i18n.T("aichat.chat.mode.http")
				}
				return i18n.T("aichat.chat.mode.sse")
			}).Changed() {
				f.persistChatPrefs()
			}
			f.toolPickerButton(c)
			ui.Spacer(c).Grow(1)
			traceLabel := i18n.Tf("aichat.trace.title", "n", strconv.Itoa(f.trace.len()))
			if ui.Button(c, traceLabel).Ghost().Small().Clicked() {
				f.resetTraceList()
				f.traceOpen = true
				f.invalidate()
			}
			if !f.sending {
				if ui.Button(c, i18n.T("aichat.chat.clear")).Ghost().Small().Icon(kit.IconActionDelete).Clicked() {
					f.clearChat()
				}
			} else {
				ui.Spinner(c)
			}
		})
		ui.Row(c).FillWidth().Gap(8).Items(ui.End).Children(func() {
			ui.TextArea(c, &f.input, i18n.T("aichat.chat.input"), i18n.T("aichat.chat.placeholder")).
				FillWidth().Grow(1).Height(64)
			if f.sending {
				if ui.Button(c, i18n.T("aichat.chat.stop")).DestructiveOutline().Clicked() {
					f.stopChat()
				}
			} else {
				_, _, ok := f.selected()
				if ui.Button(c, i18n.T("aichat.chat.send")).Icon(kit.IconActionSend).
					Disabled(!ok).Clicked() {
					f.sendChat()
				}
			}
		})
	})
}

// pickerEntries 返回启用供应商下、匹配搜索词的全部模型。
func (f *Feature) pickerEntries() []pickerEntry {
	cfg := f.deps.Cfg
	if cfg == nil {
		return nil
	}
	query := strings.ToLower(strings.TrimSpace(f.pickerQuery))
	words := strings.Fields(query)
	out := make([]pickerEntry, 0, 16)
	for _, p := range cfg.AIChat.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			haystack := strings.ToLower(m.ID + " " + m.Name + " " + p.Name + " " + p.Type)
			matched := true
			for _, word := range words {
				if !strings.Contains(haystack, word) {
					matched = false
					break
				}
			}
			if matched {
				out = append(out, pickerEntry{provider: p, model: m})
			}
		}
	}
	return out
}

// modelPickerPopover 是模型选择浮层：左列搜索 + 模型列表，右列思考强度子面板。
func (f *Feature) modelPickerPopover(c ui.C, anchor ui.Box) {
	i18n := f.deps.I18n
	ui.Popover(c, anchor, &f.pickerOpen, ui.PopoverSpec{Width: 510, Align: ui.Start, Padding: 10}, func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Start).Children(func() {
			ui.Column(c).Width(232).Gap(6).Children(func() {
				ui.TextField(c, &f.pickerQuery, i18n.T("aichat.chat.searchModel"),
					i18n.T("aichat.chat.searchModel")).FillWidth()
				ui.Scroll(c).Height(270).Scrollbars().Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						entries := f.pickerEntries()
						if len(entries) == 0 {
							ui.Text(c, i18n.T("aichat.chat.noMatchModel")).FontSize(11).Muted().Pad(6)
						}
						for i, entry := range entries {
							cc := c.KeyInt(4100 + i)
							label := chooseName(entry.model.Name, entry.model.ID)
							if entry.provider.Name != "" {
								label += " · " + entry.provider.Name
							}
							btn := ui.Button(cc, label).Ghost().Small()
							if entry.provider.ID == f.providerID && entry.model.ID == f.modelID {
								btn = btn.Outline()
							}
							if btn.Clicked() {
								f.providerID = entry.provider.ID
								f.modelID = entry.model.ID
								f.syncThinkingDefaults()
								f.persistChatPrefs()
								f.invalidate()
							}
						}
					})
				})
			})
			ui.Divider(c)
			f.thinkingPanel(c)
		})
	})
}

// thinkingPanel 是模型浮层右侧的思考强度面板。
func (f *Feature) thinkingPanel(c ui.C) {
	i18n := f.deps.I18n
	_, m, ok := f.selected()
	ui.Column(c).Grow(1).Gap(6).Children(func() {
		if !ok {
			ui.Text(c, i18n.T("aichat.chat.noModelShort")).FontSize(11).Muted()
			return
		}
		ui.Text(c, m.ID).FontSize(10).Muted().Mono().Ellipsis()
		ui.Text(c, i18n.T("aichat.chat.thinking")).FontSize(12).Bold()

		t := m.Thinking
		if t != nil && !t.SupportsThinking() {
			ui.Wrap(c, i18n.T("aichat.chat.thinking.unsupported")).FontSize(10).Muted()
			return
		}

		ui.Switch(c, &f.thinkingOn, i18n.T("aichat.chat.thinking.enable"))

		options := core.DefaultThinkingEffortOptions
		if t != nil {
			options = t.Options()
		}
		chips := []string{""}
		chips = append(chips, options...)
		if f.thinkingEffort != "" && !containsString(options, f.thinkingEffort) {
			chips = append(chips, f.thinkingEffort)
		}
		for start := 0; start < len(chips); start += 4 {
			end := start + 4
			if end > len(chips) {
				end = len(chips)
			}
			ui.Row(c).FillWidth().Gap(4).Children(func() {
				for i, value := range chips[start:end] {
					cc := c.KeyInt(4300 + start + i)
					label := value
					if label == "" {
						label = i18n.T("aichat.chat.thinking.default")
					}
					btn := ui.Button(cc, label).Ghost().Small()
					if f.thinkingEffort == value {
						btn = btn.Outline()
					}
					if btn.Clicked() {
						f.thinkingEffort = value
						if value != "" {
							f.thinkingOn = true
						}
						f.invalidate()
					}
				}
			})
		}

		ui.Row(c).FillWidth().Gap(4).Items(ui.Center).Children(func() {
			ui.TextField(c, &f.thinkingCustom, i18n.T("aichat.chat.thinking.custom"),
				i18n.T("aichat.chat.thinking.custom")).Width(112)
			if ui.Button(c, i18n.T("aichat.chat.thinking.apply")).Small().Outline().Clicked() {
				if value := strings.TrimSpace(f.thinkingCustom); value != "" {
					f.thinkingEffort = value
					f.thinkingOn = true
					f.thinkingCustom = ""
					f.invalidate()
				}
			}
		})

		hint := i18n.T("aichat.chat.thinking.undeclared")
		if t != nil {
			if t.DefaultEnabled() {
				hint = i18n.T("aichat.chat.thinking.hintEnabled")
			} else {
				hint = i18n.T("aichat.chat.thinking.hintDisabled")
			}
			if t.Effort != "" {
				hint += " · " + i18n.Tf("aichat.chat.thinking.defaultEffort", "effort", t.Effort)
			}
			if t.BudgetTokens > 0 {
				hint += " · " + i18n.Tf("aichat.chat.thinking.budget", "n", strconv.Itoa(t.BudgetTokens))
			}
		}
		ui.Wrap(c, hint).FontSize(10).Muted()
	})
}

// syncThinkingDefaults 在切换模型时把思考开关与力度重置为该模型配置的默认值。
func (f *Feature) syncThinkingDefaults() {
	_, m, ok := f.selected()
	f.thinkingCustom = ""
	if !ok || (m.Thinking != nil && !m.Thinking.SupportsThinking()) {
		f.thinkingOn = false
		f.thinkingEffort = ""
		return
	}
	f.thinkingOn = m.Thinking != nil && m.Thinking.DefaultEnabled()
	f.thinkingEffort = ""
}

// resolveThinking 把当前界面选择解析成请求里的思考参数。
//
// 关闭思考 / 模型不支持 → 全空（不注入任何字段）；Anthropic 开启思考时保证有预算。
func (f *Feature) resolveThinking(p core.AIProvider, m core.AIModel) (effort string, budget int, summary string) {
	if !f.thinkingOn {
		return "", 0, ""
	}
	if m.Thinking != nil && !m.Thinking.SupportsThinking() {
		return "", 0, ""
	}
	effort = strings.TrimSpace(f.thinkingEffort)
	if effort == "" && m.Thinking != nil {
		// 手动打开 disabled 模型时也要落到配置里的默认力度。
		effort = strings.TrimSpace(m.Thinking.Effort)
	}
	if m.Thinking != nil {
		summary = m.Thinking.Summary
	}
	if p.Type == core.AIProtocolAnthropic {
		switch strings.ToLower(effort) {
		case "none", "off", "disabled":
			return "", 0, ""
		}
		if m.Thinking != nil {
			budget = m.Thinking.BudgetTokens
		}
		if budget <= 0 {
			budget = anthropicBudgetForEffort(effort)
		}
		return effort, budget, summary
	}
	return effort, 0, summary
}

// anthropicBudgetForEffort 按力度映射 Anthropic thinking.budget_tokens。
func anthropicBudgetForEffort(effort string) int {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal":
		return 1024
	case "low":
		return 2048
	case "medium":
		return 4096
	case "high":
		return 8192
	case "":
		return 4096
	default:
		return 8192
	}
}

// containsString 报告切片里是否有某个值（大小写不敏感）。
func containsString(list []string, value string) bool {
	for _, item := range list {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}

// formatInt 给整数加千分位。
func formatInt(n int) string {
	s := strconv.Itoa(n)
	negative := strings.HasPrefix(s, "-")
	if negative {
		s = s[1:]
	}
	var b strings.Builder
	if negative {
		b.WriteByte('-')
	}
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// errorDetail 从错误里提取 HTTP 状态码与响应体（用于错误卡）。
func errorDetail(err error) (code, body string) {
	var herr *aiagent.HTTPError
	if errors.As(err, &herr) {
		return strconv.Itoa(herr.StatusCode), herr.Body
	}
	return "", ""
}

// sendChat 发起一次聊天请求：带工具时走「模型→工具→模型」循环。
func (f *Feature) sendChat() {
	text := strings.TrimSpace(f.input)
	if text == "" || f.sending {
		return
	}
	p, m, ok := f.selected()
	if !ok {
		f.failText(f.deps.I18n.T("aichat.chat.noModel"))
		return
	}
	key, err := f.loadSecret(p)
	if err != nil {
		f.fail(err)
		return
	}
	if strings.TrimSpace(key) == "" && p.KeyRef != "" {
		f.failText(f.deps.I18n.T("aichat.chat.missingKey"))
		return
	}

	now := time.Now()
	userMsg := Message{ID: newID("m"), Role: roleUser, Content: text, At: now}
	assistMsg := Message{ID: newID("m"), Role: roleAssistant, Model: m.ID, At: now}
	// 先把会话准备好：没有当前会话就新建，首条用户消息顺手当标题。
	session := f.ensureSession()
	firstUser := true
	for _, msg := range f.messages {
		if msg.Role == roleUser {
			firstUser = false
			break
		}
	}
	if firstUser {
		if title := sessionTitleOf(text); title != "" {
			session.Title = title
		}
	}
	f.messages = append(f.messages, userMsg, assistMsg)
	// 历史必须在写入本轮消息之后取：chatMessages 会跳过空占位的助手消息与失败/停止的消息，
	// 因此本轮 user 一定在、占位 assistant 一定不在。先前取历史会让每次请求都带上上一轮，
	// 首条消息更是空 messages（服务端直接 400）。
	history := chatMessages(f.messages)
	f.input = ""
	f.sending = true
	f.runID++
	run := f.runID
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.msgList.ScrollToEnd()
	f.persistChatPrefs()
	// 立刻落盘一次：即使用户中途关窗口，提问也不会丢。
	f.persistSession()
	f.invalidate()

	toolset, executor := f.chatTools(p)
	effort, budget, summary := f.resolveThinking(p, m)
	req := aiagent.RunRequest{
		Provider:         p,
		APIKey:           key,
		Model:            m.ID,
		Messages:         history,
		Toolset:          toolset,
		ReasoningEffort:  effort,
		ThinkingBudget:   budget,
		ReasoningSummary: summary,
		Stream:           f.mode == core.AIChatModeSSE,
		MaxRounds:        f.deps.Cfg.AIChat.MCPMaxRounds,
		Confirm:          f.askToolConfirm,
		Executor:         executor,
		Hooks:            f.chatHooks(run, assistMsg.ID),
		Trace:            f.recordTrace,
	}
	go func() {
		result, chatErr := aiagent.Run(ctx, f.client(), req)
		f.post(func() {
			if run != f.runID {
				return
			}
			f.sending = false
			var usage *aiagent.TokenUsage
			if !result.Usage.IsZero() {
				u := result.Usage
				usage = &u
			}
			switch {
			case chatErr == nil:
				content := result.Text
				if result.Exceeded {
					content = joinHint(content, f.deps.I18n.T("aichat.chat.roundsExceeded"))
				}
				f.updateMessage(run, assistMsg.ID, content, result.Reasoning, usage, false, false, "", "")
			case ctx.Err() == context.Canceled:
				content := result.Text
				if strings.TrimSpace(content) == "" {
					content = f.deps.I18n.T("aichat.chat.stoppedEmpty")
				}
				f.updateMessage(run, assistMsg.ID, content, result.Reasoning, usage, false, true, "", "")
			default:
				code, body := errorDetail(chatErr)
				text := kit.Humanize(chatErr)
				f.updateMessage(run, assistMsg.ID, text, result.Reasoning, usage, true, false, code, body)
			}
			f.msgList.ScrollToEnd()
			f.persistSession()
			f.invalidate()
		})
	}()
}

// joinHint 把提示追加到正文末尾（正文为空时只给提示）。
func joinHint(content, hint string) string {
	if strings.TrimSpace(content) == "" {
		return hint
	}
	return content + "\n\n" + hint
}

// chatHooks 把循环里的回调转成消息上的调用卡更新。
func (f *Feature) chatHooks(run int64, messageID string) aiagent.RunHooks {
	return aiagent.RunHooks{
		OnText: func(delta string) {
			f.post(func() {
				if run != f.runID {
					return
				}
				f.appendMessageText(messageID, delta)
				f.invalidate()
			})
		},
		OnReasoning: func(delta string) {
			f.post(func() {
				if run != f.runID {
					return
				}
				f.appendMessageReasoning(messageID, delta)
				f.invalidate()
			})
		},
		OnToolStart: func(call aiagent.ToolCall, tool aiagent.MCPTool) {
			f.post(func() {
				if run != f.runID {
					return
				}
				f.upsertCall(messageID, ToolActivity{
					ID:     call.ID,
					Name:   tool.Tool.Name,
					Server: tool.ServerName,
					Args:   string(call.Arguments),
					State:  CallRunning,
				})
				f.invalidate()
			})
		},
		OnToolEnd: func(record aiagent.CallRecord) {
			f.post(func() {
				if run != f.runID {
					return
				}
				state := CallDone
				switch {
				case record.Rejected:
					state = CallRefused
				case record.IsError || record.Err != "":
					state = CallFailed
				}
				text := record.Text
				if record.Err != "" {
					text = record.Err
				}
				f.upsertCall(messageID, ToolActivity{
					ID:      record.Call.ID,
					Name:    record.Tool.Tool.Name,
					Server:  record.Tool.ServerName,
					Args:    string(record.Call.Arguments),
					Text:    text,
					State:   state,
					Elapsed: record.Elapsed,
				})
				f.invalidate()
			})
		},
	}
}

// appendMessageText 追加一段助手正文。
func (f *Feature) appendMessageText(id, delta string) {
	for i := range f.messages {
		if f.messages[i].ID == id {
			f.messages[i].Content += delta
			return
		}
	}
}

// appendMessageReasoning 追加一段思考内容（与正文分开，界面上折叠展示）。
func (f *Feature) appendMessageReasoning(id, delta string) {
	for i := range f.messages {
		if f.messages[i].ID == id {
			f.messages[i].Reasoning += delta
			return
		}
	}
}

// upsertCall 按调用 ID 新增或更新一条调用卡。
func (f *Feature) upsertCall(messageID string, activity ToolActivity) {
	for i := range f.messages {
		if f.messages[i].ID != messageID {
			continue
		}
		for j := range f.messages[i].Calls {
			if f.messages[i].Calls[j].ID != activity.ID {
				continue
			}
			// 只覆盖非空字段：OnToolEnd 会带上完整信息，中途的更新不该把参数冲掉。
			current := f.messages[i].Calls[j]
			if activity.Name != "" {
				current.Name = activity.Name
			}
			if activity.Server != "" {
				current.Server = activity.Server
			}
			if activity.Args != "" {
				current.Args = activity.Args
			}
			if activity.Text != "" {
				current.Text = activity.Text
			}
			if activity.State != "" {
				current.State = activity.State
			}
			if activity.Elapsed > 0 {
				current.Elapsed = activity.Elapsed
			}
			f.messages[i].Calls[j] = current
			return
		}
		if activity.ID == "" {
			return
		}
		f.messages[i].Calls = append(f.messages[i].Calls, activity)
		return
	}
}

// toolCallRows 画工具调用卡：一行标题 + 一行参数/结果摘要。
func (f *Feature) toolCallRows(c ui.C, msg Message) {
	if len(msg.Calls) == 0 {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	for _, call := range msg.Calls {
		cc := c.Key("aichat.call." + call.ID)
		color := theme.MutedForeground
		status := i18n.T("aichat.chat.call.running")
		switch call.State {
		case CallDone:
			status = i18n.Tf("aichat.chat.call.done", "ms", strconv.FormatInt(call.Elapsed.Milliseconds(), 10))
			color = theme.Success
		case CallFailed:
			status = i18n.T("aichat.chat.call.failed")
			color = theme.Danger
		case CallRefused:
			status = i18n.T("aichat.chat.call.refused")
			color = theme.Warning
		}
		ui.Column(cc).FillWidth().Gap(2).Pad(8).Radius(8).Background(theme.Card).
			Border(1, theme.Border).Children(func() {
			ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Icon(cc, kit.IconNavMCP).Size(12, 12).Color(theme.Primary)
				ui.Text(cc, call.Name).FontSize(11).Bold().Ellipsis()
				if call.Server != "" {
					ui.Text(cc, call.Server).FontSize(9).Muted().Ellipsis()
				}
				ui.Spacer(cc).Grow(1)
				ui.Text(cc, status).FontSize(9).Color(color)
			})
			if args := compactOneLine(call.Args); args != "" {
				ui.Text(cc, args).FontSize(9).Muted().Mono().Ellipsis()
			}
			if preview := firstLines(call.Text, 3); preview != "" {
				// 结果预览可能含长串无空格文本：用 Wrap + 任意位置断行，避免撑宽聊天区。
				ui.Wrap(cc, preview).FontSize(10).Muted().
					OverflowWrap(ui.OverflowWrapAnywhere)
			}
		})
	}
}

// compactOneLine 把参数 JSON 压成一行预览。
func compactOneLine(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" || text == "{}" {
		return ""
	}
	text = strings.ReplaceAll(text, "\n", " ")
	if len(text) > 120 {
		return text[:120] + "…"
	}
	return text
}

// firstLines 取前 n 行做结果预览，过长时留省略号。
func firstLines(text string, n int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[:n]
		lines = append(lines, "…")
	}
	out := strings.Join(lines, "\n")
	if len(out) > 400 {
		out = out[:400] + "…"
	}
	return out
}

// stopChat 取消正在生成的请求。
func (f *Feature) stopChat() {
	if f.cancel != nil {
		f.cancel()
	}
}

// abortRun 取消在途发送并让旧请求的回调失效、立即释放 sending。
//
// 用于切换/新建/清空会话：旧请求的 post 回调都带着 runID 校验，runID 递增后
// 迟到结果一律丢弃，不会写进新载入的工作副本。
func (f *Feature) abortRun() {
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	if f.sending {
		// 本轮的空占位助手消息标记为已停止，重新打开旧会话时不显示空白气泡。
		for i := len(f.messages) - 1; i >= 0; i-- {
			if f.messages[i].Role == roleAssistant {
				if strings.TrimSpace(f.messages[i].Content) == "" && !f.messages[i].Error {
					f.messages[i].Stopped = true
				}
				break
			}
		}
		f.sending = false
		f.runID++
	}
}

// clearChat 清空当前会话（会话本身保留，标题不变）。
func (f *Feature) clearChat() {
	f.abortRun()
	f.messages = nil
	f.mdStates = map[string]*mdview.State{}
	f.reasonOpen = map[string]bool{}
	f.msgMenuOpen = map[string]bool{}
	f.resetMessageList()
	f.persistSession()
	f.invalidate()
}

// updateMessage 按 ID 更新助手消息；run 不匹配时忽略。
//
// reasoning 与 usage 一并覆盖：流式增量可能因为节流丢帧，最终结果才是权威值。
func (f *Feature) updateMessage(run int64, id, content, reasoning string, usage *aiagent.TokenUsage, isErr, stopped bool, errorCode, errorBody string) {
	if run != f.runID {
		return
	}
	for i := range f.messages {
		if f.messages[i].ID != id {
			continue
		}
		f.messages[i].Content = content
		if strings.TrimSpace(reasoning) != "" {
			f.messages[i].Reasoning = reasoning
		}
		if usage != nil && !usage.IsZero() {
			u := *usage
			f.messages[i].Usage = &u
		}
		f.messages[i].Error = isErr
		f.messages[i].Stopped = stopped
		f.messages[i].ErrorCode = errorCode
		f.messages[i].ErrorBody = errorBody
		return
	}
}

// persistChatPrefs 记住聊天选择（不再包含温度）。
func (f *Feature) persistChatPrefs() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	cfg.AIChat.LastProviderID = f.providerID
	cfg.AIChat.LastModelID = f.modelID
	cfg.AIChat.Mode = f.mode
	if err := f.saveConfig(); err != nil {
		f.fail(err)
	}
}

// failText 用一条本地化文案设置错误。
func (f *Feature) failText(text string) {
	f.err = text
	f.invalidate()
}
