package aiagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

// 工具循环的默认上限与结果体积上限（计划 §6.5/§6.6）。
const (
	DefaultMaxRounds      = 6
	DefaultToolResultMax  = 16 << 10
	DefaultRunResultMax   = 64 << 10
	toolCallTimeoutSecond = 30
)

// 机器人侧用更小的预算：群里一次工具调用刷出 64 KB 文本会把上下文顶爆（P6 使用）。
const (
	BotMaxRounds     = 3
	BotToolResultMax = 8 << 10
)

// ToolExecutor 执行一次工具调用。
//
// 返回值是「回填给模型的文本」而不是原始结构：模型只认文本，
// 而把 content 数组/图片块转成文本的规则必须统一（见 ResultText）。
type ToolExecutor interface {
	Call(ctx context.Context, tool MCPTool, args json.RawMessage) (text string, isError bool, err error)
	Close()
}

// RunRequest 是一次带工具的对话。
type RunRequest struct {
	Provider core.AIProvider
	APIKey   string
	Model    string
	Messages []ChatMessage
	// System 是系统提示词（机器人的人设）；位置差异由协议层处理。
	System    string
	Toolset   Toolset
	Stream    bool
	MaxTokens int
	// 思考参数：由调用方按模型思考配置解析后传入（空 / 0 表示不注入）。
	ReasoningEffort  string
	ThinkingBudget   int
	ReasoningSummary string
	// MaxRounds 是「模型→工具」循环上限；0 表示用默认 6。
	MaxRounds int
	// Confirm 为 nil 表示自动执行；返回 false 表示这一轮拒绝（结果回填「用户拒绝」）。
	Confirm func(ctx context.Context, call ToolCall, tool MCPTool) bool
	// Executor 为 nil 时只发工具声明、不执行（用于「只让模型看看有哪些工具」的场景）。
	Executor ToolExecutor
	Hooks    RunHooks
	// Trace 非空时记录每次模型 HTTP 交换（工具循环每一轮都记）。
	Trace func(TraceEntry)
}

// RunHooks 是循环过程中的回调；都在调用方 goroutine 上执行。
type RunHooks struct {
	OnText      func(delta string)
	OnReasoning func(delta string)
	OnToolStart func(call ToolCall, tool MCPTool)
	OnToolEnd   func(record CallRecord)
	OnRound     func(round int)
}

// CallRecord 是一次工具调用的完整记录。
type CallRecord struct {
	Call     ToolCall
	Tool     MCPTool
	Text     string
	IsError  bool
	Err      string
	Elapsed  time.Duration
	Rejected bool
}

// RunResult 是整轮对话的结果。
type RunResult struct {
	Text string
	// Reasoning 是整轮累积的思考内容；只给界面展示，不回填给模型、不进群聊正文。
	Reasoning string
	// Rounds 是实际发起的模型轮数（1 = 没调工具）。
	Rounds int
	Calls  []CallRecord
	// Usage 是整轮（可能多轮工具）累计的 token 用量。
	Usage TokenUsage
	// Exceeded 表示达到了工具轮数上限而被截断。
	Exceeded bool
}

// Run 跑完「模型 → 工具 → 模型」直到模型给出最终回答。
//
// 错误处理原则：工具失败不终止整轮（把错误回填给模型让它换路），
// 只有网络/协议错误与用户取消才整体返回错误。
func Run(ctx context.Context, client *http.Client, req RunRequest) (RunResult, error) {
	maxRounds := req.MaxRounds
	if maxRounds <= 0 {
		maxRounds = DefaultMaxRounds
	}
	messages := append([]ChatMessage(nil), req.Messages...)
	result := RunResult{}
	if req.Executor != nil {
		defer req.Executor.Close()
	}
	defs := req.Toolset.Defs()
	totalBudget := DefaultRunResultMax
	failures := 0

	for round := 0; ; round++ {
		if round > 0 && req.Hooks.OnRound != nil {
			req.Hooks.OnRound(round)
		}
		turn, err := runTurn(ctx, client, ChatRequest{
			Provider:         req.Provider,
			APIKey:           req.APIKey,
			Model:            req.Model,
			Messages:         messages,
			System:           req.System,
			Stream:           req.Stream,
			MaxTokens:        req.MaxTokens,
			ReasoningEffort:  req.ReasoningEffort,
			ThinkingBudget:   req.ThinkingBudget,
			ReasoningSummary: req.ReasoningSummary,
			Tools:            defs,
			Trace:            req.Trace,
		}, TurnHooks{OnDelta: req.Hooks.OnText, OnReasoning: req.Hooks.OnReasoning})
		if err != nil {
			return result, err
		}
		result.Rounds++
		result.Text = joinText(result.Text, turn.Text)
		result.Reasoning = joinText(result.Reasoning, turn.Reasoning)
		result.Usage = TokenUsage{
			PromptTokens:     result.Usage.PromptTokens + turn.Usage.PromptTokens,
			CompletionTokens: result.Usage.CompletionTokens + turn.Usage.CompletionTokens,
			TotalTokens:      result.Usage.TotalTokens + turn.Usage.TotalTokens,
		}.normalize()
		if len(turn.ToolCalls) == 0 {
			return result, nil
		}
		if round >= maxRounds {
			// 到上限：已有的正文留下，标记截断，让界面提示「还能继续调」。
			result.Exceeded = true
			return result, nil
		}
		messages = append(messages, ChatMessage{
			Role:      RoleAssistant,
			Content:   turn.Text,
			ToolCalls: turn.ToolCalls,
		})
		for _, call := range turn.ToolCalls {
			record := req.executeOne(ctx, call, totalBudget)
			result.Calls = append(result.Calls, record)
			if record.Err != "" && !record.Rejected {
				failures++
			}
			text := record.Text
			if record.Err != "" {
				text = record.Err
			}
			messages = append(messages, ChatMessage{
				Role:       RoleTool,
				Content:    text,
				ToolCallID: call.ID,
				IsError:    record.IsError || record.Err != "",
			})
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			// 连续失败说明这台服务器/这个工具已经不可用，继续让模型重试只是烧 token。
			if failures >= 3 {
				result.Exceeded = true
				return result, nil
			}
		}
	}
}

// executeOne 执行（或拒绝）一次工具调用，并保证一定返回给模型一段可读文本。
func (req RunRequest) executeOne(ctx context.Context, call ToolCall, budget int) CallRecord {
	record := CallRecord{Call: call}
	tool, ok := req.Toolset.Lookup(call.Name)
	if !ok {
		record.Err = "模型请求了未知工具 " + call.Name + "（可能服务器已停用或工具被移除）"
		record.IsError = true
		return record
	}
	record.Tool = tool
	if req.Confirm != nil && !req.Confirm(ctx, call, tool) {
		record.Rejected = true
		record.IsError = true
		record.Text = "用户拒绝了这次工具调用。"
		return record
	}
	if req.Executor == nil {
		record.Err = "没有可用的工具执行器"
		record.IsError = true
		return record
	}
	if req.Hooks.OnToolStart != nil {
		req.Hooks.OnToolStart(call, tool)
	}
	started := time.Now()
	text, isError, err := req.Executor.Call(ctx, tool, call.Arguments)
	record.Elapsed = time.Since(started)
	switch {
	case err != nil && ctx.Err() != nil:
		record.Err = "已取消"
		record.IsError = true
	case err != nil:
		record.Err = "工具执行失败：" + err.Error()
		record.IsError = true
	case isError:
		record.Text = "ERROR: " + text
		record.IsError = true
	default:
		record.Text = text
	}
	if len(record.Text) > budget && budget > 0 {
		record.Text = truncateText(record.Text, budget)
	}
	if req.Hooks.OnToolEnd != nil {
		req.Hooks.OnToolEnd(record)
	}
	return record
}

// joinText 拼接多轮正文：流式增量已经逐段显示过，这里只保证最终内容不丢。
func joinText(acc, next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return acc
	}
	if strings.TrimSpace(acc) == "" {
		return next
	}
	return acc + "\n\n" + next
}

// truncateText 截断并标注原始长度（模型需要知道「后面还有」才可能换个方式取）。
func truncateText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "\n…（已截断，原始 " + strconv.Itoa(len(text)) + " 字节）"
}

// ResultText 把一次 MCP 调用结果转成给模型看的文本（计划 §6.6）。
//
// 图片不内联 base64：几十 KB 会让上下文直接爆掉，而模型对占位符也能给出合理回应。
func ResultText(result mcpkit.CallResult, limit int) string {
	if limit <= 0 {
		limit = DefaultToolResultMax
	}
	parts := make([]string, 0, len(result.Content)+1)
	for _, block := range result.Content {
		switch {
		case block.Type == "text" && block.Text != "":
			parts = append(parts, block.Text)
		case block.Type == "image":
			parts = append(parts, fmt.Sprintf("[图片 %s %s]", block.MIMEType, humanSize(len(block.Data))))
		case block.Resource != nil:
			line := "[资源 " + block.Resource.URI + "]"
			if block.Resource.Text != "" {
				line += "\n" + block.Resource.Text
			}
			parts = append(parts, line)
		case block.URI != "":
			parts = append(parts, "[资源 "+block.URI+"]")
		case block.Type != "":
			parts = append(parts, "["+block.Type+" 块]")
		}
	}
	if len(result.Structured) > 0 && string(result.Structured) != "null" {
		parts = append(parts, compactJSON(result.Structured))
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		if result.IsError {
			return "工具返回了错误，但没有给出原因。"
		}
		return "（工具没有返回内容）"
	}
	return truncateText(text, limit)
}

// compactJSON 把 structuredContent 压成单行 JSON；压缩失败就原样给。
func compactJSON(raw json.RawMessage) string {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	compact, err := json.Marshal(value)
	if err != nil {
		return string(raw)
	}
	return string(compact)
}

// humanSize 是人话的字节数（图片占位用）。
func humanSize(n int) string {
	switch {
	case n >= 1<<20:
		return strconv.Itoa(n/(1<<20)) + " MB"
	case n >= 1<<10:
		return strconv.Itoa(n/(1<<10)) + " KB"
	}
	return strconv.Itoa(n) + " B"
}

// MCPExecutor 是 ToolExecutor 的 MCP 实现。
//
// 一次「对话」内按服务器懒连接并复用：多轮工具调用不该每轮重新握手；
// 整轮结束由 Run 调 Close 统一断开，避免连接泄漏。
type MCPExecutor struct {
	appVersion string
	resolve    func(core.MCPServer) []mcpkit.Header
	logf       func(mcpkit.LogEntry)
	servers    map[string]core.MCPServer
	resultMax  int

	mu    sync.Mutex
	conns map[string]*mcpkit.Client
}

// NewMCPExecutor 构造执行器。resolve 负责把配置里的请求头补上密钥链里的真值。
func NewMCPExecutor(servers []core.MCPServer, resolve func(core.MCPServer) []mcpkit.Header, appVersion string, logf func(mcpkit.LogEntry)) *MCPExecutor {
	byID := make(map[string]core.MCPServer, len(servers))
	for _, server := range servers {
		byID[server.ID] = server
	}
	return &MCPExecutor{
		appVersion: appVersion,
		resolve:    resolve,
		logf:       logf,
		servers:    byID,
		resultMax:  DefaultToolResultMax,
		conns:      map[string]*mcpkit.Client{},
	}
}

// SetResultMax 调整单次工具结果的上限（机器人侧用更小的值）。
func (e *MCPExecutor) SetResultMax(limit int) {
	if e == nil || limit <= 0 {
		return
	}
	e.resultMax = limit
}

// Call 执行一次工具调用。
func (e *MCPExecutor) Call(ctx context.Context, tool MCPTool, args json.RawMessage) (string, bool, error) {
	client, err := e.conn(ctx, tool.ServerID)
	if err != nil {
		return "", true, err
	}
	timeout := toolCallTimeoutSecond
	if server, ok := e.servers[tool.ServerID]; ok && server.TimeoutS > 0 {
		timeout = server.TimeoutS
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	result, err := client.CallTool(ctx, tool.Tool.Name, args)
	if err != nil {
		return "", true, err
	}
	return ResultText(result, e.resultMax), result.IsError, nil
}

// conn 懒连接一台服务器；同一轮对话内复用同一条会话。
func (e *MCPExecutor) conn(ctx context.Context, serverID string) (*mcpkit.Client, error) {
	e.mu.Lock()
	if client, ok := e.conns[serverID]; ok {
		e.mu.Unlock()
		return client, nil
	}
	e.mu.Unlock()

	server, ok := e.servers[serverID]
	if !ok {
		return nil, fmt.Errorf("服务器 %s 不在本次可用的列表里", serverID)
	}
	cfg := mcpkit.Config{
		URL:       strings.TrimSpace(server.URL),
		Transport: transportKind(server.Transport),
		Timeout:   server.TimeoutS,
	}
	if e.resolve != nil {
		cfg.Headers = e.resolve(server)
	}
	client := mcpkit.NewClient(cfg, e.appVersion, e.logf)
	if _, err := client.Connect(ctx); err != nil {
		client.Close()
		return nil, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	// 并发进来时保留先连上的那条，后到的直接关掉，避免同一服务器两条会话。
	if existing, ok := e.conns[serverID]; ok {
		client.Close()
		return existing, nil
	}
	e.conns[serverID] = client
	return client, nil
}

// Close 断开所有懒连接。
func (e *MCPExecutor) Close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	conns := e.conns
	e.conns = map[string]*mcpkit.Client{}
	e.mu.Unlock()
	for _, client := range conns {
		client.Close()
	}
}
