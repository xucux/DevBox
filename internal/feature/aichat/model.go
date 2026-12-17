// Package aichat 是 AI 助手页：供应商配置、聊天与快速翻译。
//
// 供应商密钥只进系统密钥链；配置里只留 KeyRef（见 core.AIChatConfig）。
package aichat

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
)

// 页面子 tab。
const (
	tabChat = iota
	tabTranslate
	tabProviders
	tabMCP
	tabBots
)

// secretService 是系统密钥链里的服务名；account 使用供应商的 KeyRef（默认 slug）。
const secretService = "DevBox AIChat"

// 消息角色。
const (
	roleUser      = "user"
	roleAssistant = "assistant"
)

// Message 是一条会话消息；随会话记录落到 aichat/sessions.jsonl（不进备份）。
type Message struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	// Content 是正文；Reasoning 是模型思考内容，界面上默认折叠。
	// 思考只用于展示：既不会随历史回填给模型，也不会进群聊正文。
	Content   string `json:"content"`
	Reasoning string `json:"reasoning,omitempty"`
	// Calls 是这一条回复里发生过的工具调用（按发生顺序），界面上画成调用卡。
	Calls []ToolActivity `json:"calls,omitempty"`
	// Usage 是这条回复的 token 用量；老会话没有该字段时按空显示。
	Usage *aiagent.TokenUsage `json:"usage,omitempty"`
	// Model 是生成这条回复的模型 ID（显示在用量行括号里）。
	Model string `json:"model,omitempty"`
	// ErrorCode / ErrorBody 是供应商返回非 2xx 时的状态码与响应体，供错误卡展示。
	ErrorCode string `json:"errorCode,omitempty"`
	ErrorBody string `json:"errorBody,omitempty"`
	// Error 表示这条助手消息是一次失败；Stopped 表示用户中途停止。
	Error   bool      `json:"error,omitempty"`
	Stopped bool      `json:"stopped,omitempty"`
	At      time.Time `json:"at,omitempty"`
}

// 工具调用的展示状态。
const (
	CallRunning = "running"
	CallDone    = "done"
	CallFailed  = "failed"
	CallRefused = "refused"
)

// ToolActivity 是一次工具调用在界面上的快照。
type ToolActivity struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Server  string        `json:"server,omitempty"`
	Args    string        `json:"args,omitempty"`
	Text    string        `json:"text,omitempty"`
	State   string        `json:"state,omitempty"`
	Elapsed time.Duration `json:"elapsed,omitempty"`
}

// findBot 按 ID 找机器人，返回下标；找不到返回 -1。
func findBot(cfg *core.Config, id string) int {
	if cfg == nil || id == "" {
		return -1
	}
	for idx := range cfg.AIChat.Bots {
		if cfg.AIChat.Bots[idx].ID == id {
			return idx
		}
	}
	return -1
}

// botTriggerSummary 是一行触发摘要（列表与详情共用）。
func botTriggerSummary(bot core.AIBot) []string {
	labels := make([]string, 0, len(bot.Triggers))
	for _, trigger := range bot.Triggers {
		switch trigger {
		case core.BotTriggerAll:
			labels = append(labels, "每条消息")
		case core.BotTriggerKeyword:
			labels = append(labels, "关键词")
		case core.BotTriggerMention:
			labels = append(labels, "被 @")
		}
	}
	return labels
}

// findServer 按 ID 找 MCP 服务器，返回下标；找不到返回 -1。
func findServer(cfg *core.Config, id string) int {
	if cfg == nil || id == "" {
		return -1
	}
	for idx := range cfg.MCP.Servers {
		if cfg.MCP.Servers[idx].ID == id {
			return idx
		}
	}
	return -1
}

// mcpHasTool 报告某条工具是否被排除（ToolDeny 里出现即排除）。
func mcpHasTool(deny []string, name string) bool {
	for _, item := range deny {
		if item == name {
			return true
		}
	}
	return false
}

// newID 生成带前缀的本地唯一标识。
func newID(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(raw[:])
}

// keyAccount 返回供应商在密钥链里的条目名。
func keyAccount(p core.AIProvider) string {
	if account := strings.TrimSpace(p.KeyRef); account != "" {
		return account
	}
	return strings.TrimSpace(p.Slug)
}

// findProvider 按 ID 找供应商，返回配置切片下标；找不到返回 -1。
func findProvider(cfg *core.Config, id string) int {
	if cfg == nil || id == "" {
		return -1
	}
	for idx := range cfg.AIChat.Providers {
		if cfg.AIChat.Providers[idx].ID == id {
			return idx
		}
	}
	return -1
}

// findModel 在供应商里按模型 ID 找模型。
func findModel(p core.AIProvider, modelID string) (core.AIModel, bool) {
	for _, m := range p.Models {
		if m.ID == modelID {
			return m, true
		}
	}
	return core.AIModel{}, false
}

// firstModel 返回供应商的第一个模型。
func firstModel(p core.AIProvider) (core.AIModel, bool) {
	if len(p.Models) == 0 {
		return core.AIModel{}, false
	}
	return p.Models[0], true
}

// providerLabels 返回供应商下拉框的选项与对应 ID。
func providerLabels(providers []core.AIProvider) ([]string, []string) {
	labels := make([]string, 0, len(providers))
	ids := make([]string, 0, len(providers))
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		labels = append(labels, p.Name)
		ids = append(ids, p.ID)
	}
	return labels, ids
}

// modelLabels 返回某个供应商的模型下拉框选项与对应 ID。
func modelLabels(p core.AIProvider) ([]string, []string) {
	labels := make([]string, 0, len(p.Models))
	ids := make([]string, 0, len(p.Models))
	for _, m := range p.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = m.ID
		}
		labels = append(labels, name)
		ids = append(ids, m.ID)
	}
	return labels, ids
}

// indexOf 返回字符串在切片里的下标；找不到返回 0（下拉框的默认值）。
func indexOf(list []string, value string) int {
	for idx, v := range list {
		if v == value {
			return idx
		}
	}
	return 0
}

// chatMessages 把当前会话转换成请求消息；跳过失败的助手消息与空内容。
func chatMessages(messages []Message) []aiagent.ChatMessage {
	out := make([]aiagent.ChatMessage, 0, len(messages))
	for _, m := range messages {
		if m.Error || m.Stopped {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		out = append(out, aiagent.ChatMessage{Role: m.Role, Content: content})
	}
	return out
}

// defaultTargets 是快速翻译的常见目标语言。
func defaultTargets() []string { return []string{"中文", "English", "日本語"} }

// fillPrompt 把提示词里的 {target} / {text} 替换成实际内容。
func fillPrompt(prompt, target, text string) string {
	if strings.TrimSpace(prompt) == "" {
		prompt = core.DefaultTranslatePrompt
	}
	prompt = strings.ReplaceAll(prompt, "{target}", target)
	prompt = strings.ReplaceAll(prompt, "{text}", text)
	return prompt
}
