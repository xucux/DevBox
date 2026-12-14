package aichat

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// chatView 声明聊天子页。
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

	p := f.providerAt(findProvider(cfg, f.providerID))
	_, modelIDs := modelLabels(p)
	if len(modelIDs) == 0 {
		f.modelID = ""
	} else if _, ok := findModel(p, f.modelID); !ok {
		f.modelID = modelIDs[0]
	}

	ui.Row(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Width(240).FillHeight().Children(func() {
			f.sessionPanel(c)
		})
		ui.Divider(c)
		ui.Column(c).Grow(1).FillHeight().Children(func() {
			if len(f.messages) == 0 {
				ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
					ui.Text(c, i18n.T("aichat.chat.empty")).FontSize(13).Muted().Pad(24)
				})
			} else {
				ui.List(c, &f.msgList, len(f.messages), func(row ui.ListRow) {
					f.messageRow(row)
				}).Grow(1).FillWidth()
			}
			f.chatComposer(c, modelIDs)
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
		if ui.Button(c, i18n.T("aichat.sess.new")).Small().Clicked() {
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

// chatComposer 是底部输入区：工具 chips + 输入框 + 一行「选择栏 + 发送」。
func (f *Feature) chatComposer(c ui.C, modelIDs []string) {
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(10).Gap(8).Background(c.Theme().Muted).Children(func() {
		f.toolChips(c)
		ui.TextArea(c, &f.input, i18n.T("aichat.chat.input"), i18n.T("aichat.chat.placeholder")).
			FillWidth().Height(86)
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			_, ids := providerLabels(cfg.AIChat.Providers)
			if picker := ui.Select(c, &f.providerID, ids, f.providerLabel); picker.Changed() {
				f.ensureChatSelection()
				f.persistChatPrefs()
			}
			if len(modelIDs) == 0 {
				ui.Text(c, i18n.T("aichat.chat.noModelShort")).FontSize(10).Muted()
			} else if picker := ui.Select(c, &f.modelID, modelIDs, f.modelLabel); picker.Changed() {
				f.persistChatPrefs()
			}
			modes := []string{core.AIChatModeSSE, core.AIChatModeHTTP}
			if ui.Choice(c, &f.mode, modes, func(m string) string {
				if m == core.AIChatModeHTTP {
					return i18n.T("aichat.chat.mode.http")
				}
				return i18n.T("aichat.chat.mode.sse")
			}).Changed() {
				f.persistChatPrefs()
			}
			f.toolPickerButton(c)
			ui.TextField(c, &f.tempText, i18n.T("aichat.chat.temperature"), "").Width(72)
			if f.sending {
				if ui.Button(c, i18n.T("aichat.chat.stop")).DestructiveOutline().Small().Clicked() {
					f.stopChat()
				}
			} else if ui.Button(c, i18n.T("aichat.chat.clear")).Outline().Small().Clicked() {
				f.clearChat()
			}
			ui.Spacer(c).Grow(1)
			if f.sending {
				ui.Spinner(c)
			}
			if ui.Button(c, i18n.T("aichat.chat.send")).Loading(f.sending).
				Disabled(len(modelIDs) == 0).Clicked() {
				f.sendChat()
			}
		})
	})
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

// providerLabel / modelLabel 是下拉框的显示名。
func (f *Feature) providerLabel(id string) string {
	if cfg := f.deps.Cfg; cfg != nil {
		if idx := findProvider(cfg, id); idx >= 0 {
			return cfg.AIChat.Providers[idx].Name
		}
	}
	return id
}

func (f *Feature) modelLabel(id string) string {
	if cfg := f.deps.Cfg; cfg != nil {
		if idx := findProvider(cfg, f.providerID); idx >= 0 {
			if m, ok := findModel(cfg.AIChat.Providers[idx], id); ok {
				if strings.TrimSpace(m.Name) != "" {
					return m.Name
				}
			}
		}
	}
	return id
}

// messageRow 声明一条消息。
func (f *Feature) messageRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.messages) {
		return
	}
	msg := f.messages[row.Index]
	i18n := f.deps.I18n
	theme := row.C.Theme()

	row.Element.PadX(kit.PagePad).PadY(8).FillWidth()
	row.Element.Children(func() {
		ui.Column(row.C).FillWidth().Gap(6).Pad(12).Radius(8).
			Background(theme.Card).Children(func() {
			role := i18n.T("aichat.chat.role.assistant")
			if msg.Role == roleUser {
				role = i18n.T("aichat.chat.role.user")
			}
			ui.Text(row.C, role).FontSize(10).Muted()
			f.toolCallRows(row.C, msg)
			if msg.Role == roleAssistant && strings.TrimSpace(msg.Reasoning) != "" {
				f.reasoningRows(row.C, msg)
			}
			if msg.Role == roleAssistant && !msg.Error {
				f.markdownRow(row.C, msg)
			} else {
				ui.Text(row.C, msg.Content).FontSize(13)
			}
			if msg.Stopped {
				ui.Text(row.C, i18n.T("aichat.chat.stopped")).FontSize(10).Muted()
			}
		})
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

// reasoningRows 在正文上方画「思考过程」折叠头：默认收起，点一下展开全文。
//
// 折叠只决定正文是否显示；生成过程中收起态也要有转圈，否则用户会以为卡住了。
func (f *Feature) reasoningRows(c ui.C, msg Message) {
	i18n := f.deps.I18n
	theme := c.Theme()
	open := f.reasonOpen[msg.ID]
	label := i18n.T("aichat.chat.reasoning")
	chars := i18n.Tf("aichat.chat.reasoning.chars", "n",
		strconv.Itoa(utf8.RuneCountInString(strings.TrimSpace(msg.Reasoning))))

	cc := c.Key("aichat.reason." + msg.ID)
	head := ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).PadY(3).PadX(4).Radius(6).
		HitWith(ui.ID(cc), label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
		Focus(ui.Look{}.Ring(1, theme.Ring)).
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
		ui.Text(cc, chars).FontSize(9).Muted()
		if f.sending && strings.TrimSpace(msg.Content) == "" {
			ui.Spacer(cc).Grow(1)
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
	temp, err := strconv.ParseFloat(strings.TrimSpace(f.tempText), 64)
	if err != nil || temp < 0 || temp > 2 {
		f.failText(f.deps.I18n.T("aichat.chat.badTemperature"))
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

	history := chatMessages(f.messages)
	now := time.Now()
	userMsg := Message{ID: newID("m"), Role: roleUser, Content: text, At: now}
	assistMsg := Message{ID: newID("m"), Role: roleAssistant, At: now}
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
	req := aiagent.RunRequest{
		Provider:    p,
		APIKey:      key,
		Model:       m.ID,
		Messages:    history,
		Toolset:     toolset,
		Temperature: temp,
		Stream:      f.mode == core.AIChatModeSSE,
		MaxRounds:   f.deps.Cfg.AIChat.MCPMaxRounds,
		Confirm:     f.askToolConfirm,
		Executor:    executor,
		Hooks:       f.chatHooks(run, assistMsg.ID),
	}
	go func() {
		result, chatErr := aiagent.Run(ctx, f.client(), req)
		f.post(func() {
			if run != f.runID {
				return
			}
			f.sending = false
			switch {
			case chatErr == nil:
				content := result.Text
				if result.Exceeded {
					content = joinHint(content, f.deps.I18n.T("aichat.chat.roundsExceeded"))
				}
				f.updateMessage(run, assistMsg.ID, content, result.Reasoning, false, false)
			case ctx.Err() == context.Canceled:
				content := result.Text
				if strings.TrimSpace(content) == "" {
					content = f.deps.I18n.T("aichat.chat.stoppedEmpty")
				}
				f.updateMessage(run, assistMsg.ID, content, result.Reasoning, false, true)
			default:
				text := kit.Humanize(chatErr)
				f.updateMessage(run, assistMsg.ID, text, result.Reasoning, true, false)
				f.err = text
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
			// 文本增量仍旧按节流回写，避免每 5 个字一次 Post。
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

// toolCallRows 在气泡里画工具调用卡：一行标题 + 一行参数/结果摘要。
func (f *Feature) toolCallRows(c ui.C, msg Message) {
	if len(msg.Calls) == 0 {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	for _, call := range msg.Calls {
		cc := c.Key("aichat.call." + call.ID)
		icon := "🔧"
		color := theme.Muted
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
		ui.Column(cc).FillWidth().Gap(2).Pad(8).Radius(6).Background(theme.Muted).Children(func() {
			ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(cc, icon).FontSize(10)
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
				ui.Text(cc, preview).FontSize(10).Muted()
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

// clearChat 清空当前会话（会话本身保留，标题不变）。
func (f *Feature) clearChat() {
	if f.sending {
		f.stopChat()
	}
	f.messages = nil
	f.mdStates = map[string]*mdview.State{}
	f.reasonOpen = map[string]bool{}
	f.resetMessageList()
	f.persistSession()
	f.invalidate()
}

// updateMessage 按 ID 更新助手消息；run 不匹配时忽略。
//
// reasoning 一并覆盖：流式增量可能因为节流丢帧，最终结果才是权威值。
func (f *Feature) updateMessage(run int64, id, content, reasoning string, isErr, stopped bool) {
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
		f.messages[i].Error = isErr
		f.messages[i].Stopped = stopped
		return
	}
}

// persistChatPrefs 记住聊天选择。
func (f *Feature) persistChatPrefs() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	cfg.AIChat.LastProviderID = f.providerID
	cfg.AIChat.LastModelID = f.modelID
	cfg.AIChat.Mode = f.mode
	if temp, err := strconv.ParseFloat(strings.TrimSpace(f.tempText), 64); err == nil && temp >= 0 && temp <= 2 {
		cfg.AIChat.Temperature = temp
	}
	if err := f.saveConfig(); err != nil {
		f.fail(err)
	}
}

// failText 用一条本地化文案设置错误。
func (f *Feature) failText(text string) {
	f.err = text
	f.invalidate()
}
