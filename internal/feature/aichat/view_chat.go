package aichat

import (
	"context"
	"strconv"
	"strings"
	"time"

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

	ui.Row(c).FillWidth().PadX(kit.PagePad).PadTop(kit.PagePad).PadBottom(6).Gap(8).Items(ui.Center).Children(func() {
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
		ui.TextField(c, &f.tempText, i18n.T("aichat.chat.temperature"), "").Width(96)
		if f.sending {
			if ui.Button(c, i18n.T("aichat.chat.stop")).DestructiveOutline().Clicked() {
				f.stopChat()
			}
		} else if ui.Button(c, i18n.T("aichat.chat.clear")).Outline().Clicked() {
			f.clearChat()
		}
	})

	if len(f.messages) == 0 {
		ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.chat.empty")).FontSize(13).Muted().Pad(24)
		})
	} else {
		ui.List(c, &f.msgList, len(f.messages), func(row ui.ListRow) {
			f.messageRow(row)
		}).Grow(1).FillWidth()
	}

	ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(10).Gap(8).Background(c.Theme().Muted).Children(func() {
		ui.TextArea(c, &f.input, i18n.T("aichat.chat.input"), i18n.T("aichat.chat.placeholder")).
			FillWidth().Height(86)
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			hint := i18n.Tf("aichat.chat.modelHint", "provider", p.Name)
			if n := aiagent.CountTools(cfg.MCP.Servers, f.deps.Catalog); n > 0 && !cfg.AIChat.MCPDisabled {
				hint += " · " + i18n.Tf("aichat.chat.toolsOn", "n", strconv.Itoa(n))
			}
			ui.Text(c, hint).FontSize(10).Muted().Grow(1).Ellipsis()
			if f.sending {
				ui.Spinner(c)
			}
			if ui.Button(c, i18n.T("aichat.chat.send")).Loading(f.sending).
				Disabled(len(modelIDs) == 0).Clicked() {
				f.sendChat()
			}
		})
	})
	// Ctrl+Enter 发送、Esc 停止。
	if ui.Shortcut(c, ui.Primary, "enter") && !f.sending {
		f.sendChat()
	}
	if f.sending && ui.Shortcut(c, 0, "escape") {
		f.stopChat()
	}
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
	f.messages = append(f.messages, userMsg, assistMsg)
	f.input = ""
	f.sending = true
	f.runID++
	run := f.runID
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.msgList.ScrollToEnd()
	f.persistChatPrefs()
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
				f.updateMessage(run, assistMsg.ID, content, false, false)
			case ctx.Err() == context.Canceled:
				content := result.Text
				if strings.TrimSpace(content) == "" {
					content = f.deps.I18n.T("aichat.chat.stoppedEmpty")
				}
				f.updateMessage(run, assistMsg.ID, content, false, true)
			default:
				text := kit.Humanize(chatErr)
				f.updateMessage(run, assistMsg.ID, text, true, false)
				f.err = text
			}
			f.msgList.ScrollToEnd()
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

// chatTools 按配置准备这次请求的工具集与执行器。
//
// 不带工具的情况都要给出「为什么没带」的可见理由，否则用户只会觉得功能坏了：
// 没启用服务器、供应商是 custom、或者用户关了开关。
func (f *Feature) chatTools(p core.AIProvider) (aiagent.Toolset, aiagent.ToolExecutor) {
	cfg := f.deps.Cfg
	if cfg == nil || cfg.AIChat.MCPDisabled || f.deps.Catalog == nil {
		return aiagent.Toolset{}, nil
	}
	if p.Type != core.AIProtocolOpenAI && p.Type != core.AIProtocolAnthropic {
		return aiagent.Toolset{}, nil
	}
	set := aiagent.BuildToolset(cfg.MCP.Servers, f.deps.Catalog)
	if set.Len() == 0 {
		return set, nil
	}
	return set, aiagent.NewMCPExecutor(cfg.MCP.Servers, f.mcpHeadersFor, f.deps.AppVersion, nil)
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

// clearChat 清空会话。
func (f *Feature) clearChat() {
	if f.sending {
		f.stopChat()
	}
	f.messages = nil
	f.mdStates = map[string]*mdview.State{}
	f.resetMessageList()
	f.invalidate()
}

// updateMessage 按 ID 更新助手消息；run 不匹配时忽略。
func (f *Feature) updateMessage(run int64, id, content string, isErr, stopped bool) {
	if run != f.runID {
		return
	}
	for i := range f.messages {
		if f.messages[i].ID != id {
			continue
		}
		f.messages[i].Content = content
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
