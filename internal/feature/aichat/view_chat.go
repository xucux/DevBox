package aichat

import (
	"context"
	"strconv"
	"strings"
	"sync"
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
			ui.Text(c, i18n.Tf("aichat.chat.modelHint", "provider", p.Name)).FontSize(10).Muted().Grow(1).Ellipsis()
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

// sendChat 发起一次聊天请求。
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

	req := aiagent.ChatRequest{
		Provider:    p,
		APIKey:      key,
		Model:       m.ID,
		Messages:    history,
		Temperature: temp,
		Stream:      f.mode == core.AIChatModeSSE,
	}
	go func() {
		var (
			mu      sync.Mutex
			buf     strings.Builder
			last    time.Time
			partial string
		)
		onDelta := func(delta string) {
			mu.Lock()
			buf.WriteString(delta)
			partial = buf.String()
			mu.Unlock()
			if time.Since(last) < 40*time.Millisecond {
				return
			}
			last = time.Now()
			f.post(func() { f.updateMessage(run, assistMsg.ID, partial, false, false) })
		}
		result, chatErr := aiagent.Chat(ctx, f.client(), req, onDelta)
		f.post(func() {
			if run != f.runID {
				return
			}
			f.sending = false
			switch {
			case chatErr == nil:
				f.updateMessage(run, assistMsg.ID, result, false, false)
			case ctx.Err() == context.Canceled:
				if strings.TrimSpace(result) == "" {
					result = f.deps.I18n.T("aichat.chat.stoppedEmpty")
				}
				f.updateMessage(run, assistMsg.ID, result, false, true)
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
