package aiagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

// 消息角色。
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	// RoleTool 是「工具执行结果」这条回填消息。OpenAI 用小写 tool；
	// Anthropic 没有独立角色，回填时会被合并成一条 user 消息（见 anthropicMessages）。
	RoleTool = "tool"
)

// ChatMessage 是发给供应商的一条消息。
//
// 纯文本对话只填 Role/Content；带工具时助手消息另带 ToolCalls，工具结果消息带 ToolCallID。
type ChatMessage struct {
	Role       string
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
	IsError    bool
}

// ChatRequest 是一次对话请求。
type ChatRequest struct {
	Provider core.AIProvider
	APIKey   string
	Model    string
	Messages []ChatMessage
	// System 是系统提示词。两家位置不同：OpenAI 是 messages[0]，Anthropic 是顶层 system 字段，
	// 混在 messages 里发给 Anthropic 会被当成普通 user 内容（模型不会当它是约束）。
	System    string
	Stream    bool
	MaxTokens int
	// ReasoningEffort 是本轮思考力度；空串表示不注入任何力度字段（Chat/Responses）。
	// 取值不限于 low/medium/high/none，自定义字符串原样下发。
	ReasoningEffort string
	// ThinkingBudget 仅 Anthropic 用：>0 时注入 thinking.budget_tokens；
	// 为 0 时按 ReasoningEffort 走固定映射（minimal 1024 / low 2048 / medium 4096 / high 8192）。
	ThinkingBudget int
	// ReasoningSummary 仅 Responses 用：reasoning.summary；空则 "auto"。
	ReasoningSummary string
	// Tools 非空时请求会带上 tools 与 tool_choice:auto；Tools 为空则不带。
	Tools []ToolDef
	// Trace 非空时记录每次 HTTP 交换（请求与响应明文）；由调用方决定怎么存。
	Trace func(TraceEntry)
}

// TokenUsage 是一次回复的 token 用量（三种协议统一后的字段）。
type TokenUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
}

// IsZero 报告是否完全没拿到用量。
func (u TokenUsage) IsZero() bool {
	return u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0
}

// normalize 补齐合计：有些协议只给输入 / 输出。
func (u TokenUsage) normalize() TokenUsage {
	if u.TotalTokens == 0 && (u.PromptTokens > 0 || u.CompletionTokens > 0) {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	return u
}

// merge 把新一轮的用量累加到已有值上（同一字段只覆盖非零）。
func (u *TokenUsage) merge(next TokenUsage) {
	if next.PromptTokens > 0 {
		u.PromptTokens = next.PromptTokens
	}
	if next.CompletionTokens > 0 {
		u.CompletionTokens = next.CompletionTokens
	}
	if next.TotalTokens > 0 {
		u.TotalTokens = next.TotalTokens
	}
}

// HTTPError 是供应商返回的非 2xx 错误：界面用状态码与响应体渲染错误卡。
type HTTPError struct {
	StatusCode int
	Status     string
	Body       string
	Message    string
}

func (e *HTTPError) Error() string {
	message := e.Message
	if message == "" {
		message = e.Status
	}
	return fmt.Sprintf("%s: %s", e.Status, message)
}

// Turn 是模型的一次完整回复（可能是纯文本，也可能带着要调用的工具）。
type Turn struct {
	Text string
	// Reasoning 是模型的思考内容（DeepSeek 的 reasoning_content、Anthropic 的 thinking 块）。
	// 它只给界面展示，**永远不拼进 Text**：群聊机器人只用 Text，才不会把推理发进群里。
	Reasoning string
	ToolCalls []ToolCall
	Usage     TokenUsage
}

// TurnHooks 是流式过程中的回调；都在调用方 goroutine 上执行。
type TurnHooks struct {
	OnDelta func(string)
	// OnReasoning 收到一段思考增量；供应商不给思考内容时永远不会被调用。
	OnReasoning func(string)
}

// Chat 调用供应商并返回完整回复；流式模式下每收到一段增量就调用 onDelta。
//
// 这是「无工具」的兼容入口：翻译与连接测试都走它。带工具的循环在 Run 里。
func Chat(ctx context.Context, client *http.Client, req ChatRequest, onDelta func(string)) (string, error) {
	req.Tools = nil
	turn, err := runTurn(ctx, client, req, TurnHooks{OnDelta: onDelta})
	return turn.Text, err
}

// TestConnection 用一次极短的非流式请求验证供应商可用。
func TestConnection(ctx context.Context, client *http.Client, p core.AIProvider, key, model string) error {
	_, err := Chat(ctx, client, ChatRequest{
		Provider:  p,
		APIKey:    key,
		Model:     model,
		Messages:  []ChatMessage{{Role: RoleUser, Content: "ping"}},
		MaxTokens: 8,
		Stream:    false,
	}, nil)
	return err
}

// DefaultThinkingRequest 从模型思考配置解析「默认本轮思考参数」。
//
// 用于没有思考面板的调用方（机器人、测试等）：enabled 才注入；disabled / unsupported 不注入。
func DefaultThinkingRequest(m core.AIModel) (effort string, budget int, summary string) {
	t := m.Thinking
	if t == nil || t.Type != "enabled" {
		return "", 0, ""
	}
	return strings.TrimSpace(t.Effort), t.BudgetTokens, t.Summary
}

// runTurn 发一次请求并解析回复（含工具调用）。
func runTurn(ctx context.Context, client *http.Client, req ChatRequest, hooks TurnHooks) (Turn, error) {
	if strings.TrimSpace(req.Provider.BaseURL) == "" {
		return Turn{}, fmt.Errorf("供应商未配置 Base URL")
	}
	if strings.TrimSpace(req.Model) == "" {
		return Turn{}, fmt.Errorf("未选择模型")
	}
	if client == nil {
		client = http.DefaultClient
	}

	payload := buildPayload(req)
	endpoint := chatEndpoint(req.Provider)
	resp, err := postPayload(ctx, client, endpoint, req, payload)
	if err != nil {
		return Turn{}, err
	}
	// 部分兼容网关不认 stream_options：仅对 Chat 协议的 400 自动去掉重试一次。
	if req.Stream && req.Provider.Type == core.AIProtocolOpenAIChat && resp.StatusCode == http.StatusBadRequest {
		herr := parseHTTPError(resp)
		if retryableStreamOptions(herr) {
			delete(payload, "stream_options")
			resp, err = postPayload(ctx, client, endpoint, req, payload)
			if err != nil {
				return Turn{}, err
			}
		} else {
			return Turn{}, herr
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Turn{}, parseHTTPError(resp)
	}

	switch req.Provider.Type {
	case core.AIProtocolOpenAIResponses:
		if req.Stream {
			return readStream(resp.Body, req.Provider.Type, hooks)
		}
		return readResponsesOnce(resp.Body)
	default:
		if req.Stream {
			return readStream(resp.Body, req.Provider.Type, hooks)
		}
		return readOnce(resp.Body, req.Provider.Type)
	}
}

// postPayload 序列化并发出一次 POST 请求。
func postPayload(ctx context.Context, client *http.Client, endpoint string, req ChatRequest, payload map[string]any) (*http.Response, error) {
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if req.Provider.Type == core.AIProtocolAnthropic {
		httpReq.Header.Set("anthropic-version", anthropicVersion)
	}
	applyAuth(httpReq, req.Provider, req.APIKey)
	for k, v := range req.Provider.Headers {
		if strings.TrimSpace(k) != "" {
			httpReq.Header.Set(k, v)
		}
	}
	started := time.Now()
	traceURL := ""
	trace := req.Trace
	if trace != nil {
		traceURL = mcpkit.RedactURL(endpoint)
		// 只记 URL 与明文请求体；Authorization / x-api-key 头不进日志。
		trace(TraceEntry{
			At:     started,
			Dir:    TraceRequest,
			Method: http.MethodPost,
			URL:    traceURL,
			Bytes:  len(rawBody),
			Body:   TraceRequestBody(rawBody),
		})
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		if trace != nil {
			trace(TraceEntry{
				At:        started,
				Dir:       TraceResponse,
				Method:    http.MethodPost,
				URL:       traceURL,
				ElapsedMS: time.Since(started).Milliseconds(),
				Err:       err.Error(),
			})
		}
		return nil, fmt.Errorf("网络请求失败: %w", err)
	}
	if trace != nil {
		status := resp.StatusCode
		resp.Body = newTraceBody(resp.Body, func(head string, total int) {
			trace(TraceEntry{
				At:        started,
				Dir:       TraceResponse,
				Method:    http.MethodPost,
				URL:       traceURL,
				Status:    status,
				ElapsedMS: time.Since(started).Milliseconds(),
				Bytes:     total,
				Body:      TraceResponseBody(head, total),
			})
		})
	}
	return resp, nil
}

// retryableStreamOptions 报告这个 400 是否是因为网关不认 stream_options。
func retryableStreamOptions(herr *HTTPError) bool {
	if herr == nil || herr.StatusCode != http.StatusBadRequest {
		return false
	}
	text := strings.ToLower(herr.Message + " " + herr.Body)
	return strings.Contains(text, "stream_options") ||
		strings.Contains(text, "unrecognized request argument") ||
		strings.Contains(text, "unknown field") ||
		strings.Contains(text, "extra inputs")
}

// chatEndpoint 拼接对话接口地址。
//
// UseRawBaseURL 为真时只补 endpoint；否则补 /v1。Base URL 已带 /v1 或完整
// endpoint 时不再重复拼接，兼容用户直接把文档里的完整地址粘进来。
func chatEndpoint(p core.AIProvider) string {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	path := "/chat/completions"
	switch p.Type {
	case core.AIProtocolAnthropic:
		path = "/messages"
	case core.AIProtocolOpenAIResponses:
		path = "/responses"
	}
	if strings.HasSuffix(base, path) {
		return base
	}
	// 用户把另一种协议的完整端点粘进来时，替换掉最后那段端点路径。
	for _, suffix := range []string{"/chat/completions", "/messages", "/responses"} {
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimSuffix(base, suffix)
			break
		}
	}
	if !p.UseRawBaseURL && !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base + path
}

// applyAuth 按协议族设置认证头。
func applyAuth(req *http.Request, p core.AIProvider, key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	if p.Type == core.AIProtocolAnthropic {
		req.Header.Set("x-api-key", key)
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
}

// toolsSupported 报告这个协议族能不能带 tools（三种协议都支持）。
func toolsSupported(p core.AIProvider) bool {
	switch p.Type {
	case core.AIProtocolOpenAIChat, core.AIProtocolOpenAIResponses, core.AIProtocolAnthropic:
		return true
	}
	return false
}

// buildPayload 组装请求体；供应商附加 body 最后合并，允许覆盖默认字段。
func buildPayload(req ChatRequest) map[string]any {
	if req.Provider.Type == core.AIProtocolOpenAIResponses {
		return buildResponsesPayload(req)
	}
	var messages any
	if req.Provider.Type == core.AIProtocolAnthropic {
		messages = anthropicMessages(req.Messages)
	} else {
		messages = openAIMessages(req.Messages)
		if system := strings.TrimSpace(req.System); system != "" {
			messages = append([]map[string]any{{"role": "system", "content": system}}, messages.([]map[string]any)...)
		}
	}
	payload := map[string]any{
		"model":    req.Model,
		"messages": messages,
		"stream":   req.Stream,
	}
	if req.Provider.Type == core.AIProtocolAnthropic {
		if system := strings.TrimSpace(req.System); system != "" {
			payload["system"] = system
		}
		maxTokens := req.MaxTokens
		if maxTokens <= 0 {
			maxTokens = 4096
		}
		if budget := anthropicThinkingBudget(req); budget > 0 {
			payload["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
			// Anthropic 要求 max_tokens 大于 budget_tokens，否则直接 400。
			if maxTokens <= budget {
				maxTokens = budget + 1024
			}
		}
		payload["max_tokens"] = maxTokens
	} else {
		if req.MaxTokens > 0 {
			payload["max_tokens"] = req.MaxTokens
		}
		if effort := strings.TrimSpace(req.ReasoningEffort); effort != "" {
			payload["reasoning_effort"] = effort
		}
		if req.Stream {
			// 流式用量在最后一帧的 usage 里；有的网关不认这个字段，runTurn 遇 400 会去掉重试。
			payload["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	if len(req.Tools) > 0 && toolsSupported(req.Provider) {
		if req.Provider.Type == core.AIProtocolAnthropic {
			payload["tools"] = anthropicTools(req.Tools)
		} else {
			payload["tools"] = openAITools(req.Tools)
			payload["tool_choice"] = "auto"
		}
	}
	for k, v := range req.Provider.Body {
		if strings.TrimSpace(k) != "" {
			payload[k] = v
		}
	}
	return payload
}

// anthropicThinkingBudget 计算本轮 Anthropic 的 thinking.budget_tokens；0 表示不注入 thinking。
func anthropicThinkingBudget(req ChatRequest) int {
	effort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	if effort == "none" || effort == "off" || effort == "disabled" {
		return 0
	}
	if req.ThinkingBudget > 0 {
		if req.ThinkingBudget < 1024 {
			return 1024
		}
		return req.ThinkingBudget
	}
	switch effort {
	case "":
		return 0
	case "minimal":
		return 1024
	case "low":
		return 2048
	case "medium":
		return 4096
	case "high":
		return 8192
	default:
		return 8192
	}
}

// openAIMessages 是最直白的一一映射：工具结果就是一条 role=tool 的消息。
func openAIMessages(messages []ChatMessage) []map[string]any {
	out := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		item := map[string]any{"role": m.Role, "content": m.Content}
		switch m.Role {
		case RoleAssistant:
			if len(m.ToolCalls) > 0 {
				calls := make([]map[string]any, 0, len(m.ToolCalls))
				for _, call := range m.ToolCalls {
					args := strings.TrimSpace(string(call.Arguments))
					if args == "" {
						args = "{}"
					}
					calls = append(calls, map[string]any{
						"id":   call.ID,
						"type": "function",
						"function": map[string]any{
							"name":      call.Name,
							"arguments": args,
						},
					})
				}
				item["tool_calls"] = calls
				if strings.TrimSpace(m.Content) == "" {
					item["content"] = nil
				}
			}
		case RoleTool:
			item["tool_call_id"] = m.ToolCallID
		}
		out = append(out, item)
	}
	return out
}

// anthropicMessages 把同构消息转成 Anthropic 的 content block 形式。
//
// 两个硬约束：
//   - 助手调工具要写成 content 里的 tool_use 块，input 是对象不是字符串；
//   - 工具结果必须放在**一条 user 消息**里（连续的 tool 消息要合并），否则 400。
func anthropicMessages(messages []ChatMessage) []map[string]any {
	out := make([]map[string]any, 0, len(messages))
	var pending []map[string]any // 待合并的 tool_result 块
	flush := func() {
		if len(pending) == 0 {
			return
		}
		out = append(out, map[string]any{"role": "user", "content": pending})
		pending = nil
	}
	for _, m := range messages {
		switch m.Role {
		case RoleTool:
			block := map[string]any{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     []map[string]any{{"type": "text", "text": m.Content}},
			}
			if m.IsError {
				block["is_error"] = true
			}
			pending = append(pending, block)
		case RoleAssistant:
			blocks := make([]map[string]any, 0, len(m.ToolCalls)+1)
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, call := range m.ToolCalls {
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    call.ID,
					"name":  call.Name,
					"input": argumentsObject(call.Arguments),
				})
			}
			flush()
			out = append(out, map[string]any{"role": "assistant", "content": blocks})
		default:
			flush()
			out = append(out, map[string]any{"role": "user", "content": m.Content})
		}
	}
	flush()
	return out
}

// argumentsObject 把模型给的参数字符串转成对象；坏 JSON 也照样发出去，
// 让服务端给出明确的参数错误，而不是在客户端静默改写成空对象。
func argumentsObject(raw json.RawMessage) any {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return map[string]any{}
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return map[string]any{"_raw": text}
	}
	return value
}

// openAITools 是 OpenAI 的函数式工具声明。
func openAITools(defs []ToolDef) []map[string]any {
	out := make([]map[string]any, 0, len(defs))
	for _, def := range defs {
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        def.Name,
				"description": def.Description,
				"parameters":  schemaObject(def.Schema),
			},
		})
	}
	return out
}

// anthropicTools 是 Anthropic 的工具声明（input_schema 而不是 parameters）。
func anthropicTools(defs []ToolDef) []map[string]any {
	out := make([]map[string]any, 0, len(defs))
	for _, def := range defs {
		out = append(out, map[string]any{
			"name":         def.Name,
			"description":  def.Description,
			"input_schema": schemaObject(def.Schema),
		})
	}
	return out
}

// schemaObject 把 schema 还原成对象；解析不了就给一个空 object schema。
func schemaObject(raw json.RawMessage) any {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return value
}

// responseError 把非 2xx 响应转成带服务端原文的错误（保留结构化字段供界面画错误卡）。
func responseError(resp *http.Response) error {
	return parseHTTPError(resp)
}

// parseHTTPError 读取响应体并解析 error.message；Body 截断到 4KB 供错误卡显示。
func parseHTTPError(resp *http.Response) *HTTPError {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	text := strings.TrimSpace(string(raw))
	message := text
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &parsed) == nil && strings.TrimSpace(parsed.Error.Message) != "" {
		message = parsed.Error.Message
	}
	if message == "" {
		message = resp.Status
	}
	body := text
	if runes := []rune(body); len(runes) > 4096 {
		body = string(runes[:4096]) + "…"
	}
	return &HTTPError{StatusCode: resp.StatusCode, Status: resp.Status, Body: body, Message: message}
}

// readOnce 解析非流式响应。
func readOnce(body io.Reader, protocol string) (Turn, error) {
	raw, err := io.ReadAll(io.LimitReader(body, 32<<20))
	if err != nil {
		return Turn{}, fmt.Errorf("读取响应失败: %w", err)
	}
	if protocol == core.AIProtocolAnthropic {
		var chunk struct {
			Content []struct {
				Type     string          `json:"type"`
				Text     string          `json:"text"`
				Thinking string          `json:"thinking"`
				ID       string          `json:"id"`
				Name     string          `json:"name"`
				Input    json.RawMessage `json:"input"`
			} `json:"content"`
			Usage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &chunk); err != nil {
			return Turn{}, fmt.Errorf("解析响应失败: %w", err)
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return Turn{}, fmt.Errorf("%s", chunk.Error.Message)
		}
		var turn Turn
		var text, thinking strings.Builder
		for _, part := range chunk.Content {
			switch part.Type {
			case "text":
				text.WriteString(part.Text)
			case "thinking":
				thinking.WriteString(part.Thinking)
			case "tool_use":
				args := part.Input
				if len(bytes.TrimSpace(args)) == 0 {
					args = json.RawMessage(`{}`)
				}
				turn.ToolCalls = append(turn.ToolCalls, ToolCall{ID: part.ID, Name: part.Name, Arguments: args})
			}
		}
		turn.Text = text.String()
		turn.Reasoning = thinking.String()
		turn.Usage = TokenUsage{
			PromptTokens:     chunk.Usage.InputTokens,
			CompletionTokens: chunk.Usage.OutputTokens,
			TotalTokens:      chunk.Usage.InputTokens + chunk.Usage.OutputTokens,
		}.normalize()
		// 协议字段之外，正文里也可能内联 <think…>…</think…>。
		turn.Text, turn.Reasoning = splitInlineThink(turn.Text, turn.Reasoning)
		return turn, nil
	}

	var chunk struct {
		Choices []struct {
			Message struct {
				Content          string          `json:"content"`
				ReasoningContent json.RawMessage `json:"reasoning_content"`
				Reasoning        json.RawMessage `json:"reasoning"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return Turn{}, fmt.Errorf("解析响应失败: %w", err)
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return Turn{}, fmt.Errorf("%s", chunk.Error.Message)
	}
	if len(chunk.Choices) == 0 {
		return Turn{}, fmt.Errorf("响应里没有 choices")
	}
	var turn Turn
	choice := chunk.Choices[0]
	turn.Text = choice.Message.Content
	if turn.Text == "" {
		turn.Text = choice.Text
	}
	turn.Reasoning = rawText(choice.Message.ReasoningContent)
	if turn.Reasoning == "" {
		turn.Reasoning = rawText(choice.Message.Reasoning)
	}
	if chunk.Usage != nil {
		turn.Usage = TokenUsage{
			PromptTokens:     chunk.Usage.PromptTokens,
			CompletionTokens: chunk.Usage.CompletionTokens,
			TotalTokens:      chunk.Usage.TotalTokens,
		}.normalize()
	}
	// 协议字段之外，正文里也可能内联 <think…>…</think…>。
	turn.Text, turn.Reasoning = splitInlineThink(turn.Text, turn.Reasoning)
	for _, call := range choice.Message.ToolCalls {
		args := json.RawMessage(strings.TrimSpace(call.Function.Arguments))
		if len(args) == 0 {
			args = json.RawMessage(`{}`)
		}
		turn.ToolCalls = append(turn.ToolCalls, ToolCall{ID: call.ID, Name: call.Function.Name, Arguments: args})
	}
	return turn, nil
}

// readStream 逐行解析 SSE。
//
// 不假设 chunk 边界：bufio.Scanner 按行切分，空行结束一个事件；
// 一个事件里多条 data 行按行拼接（SSE 规范）。
func readStream(body io.Reader, protocol string, hooks TurnHooks) (Turn, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)

	state := newStreamState(protocol, hooks)
	var (
		event string
		data  []string
	)
	emit := func() error {
		if len(data) == 0 {
			event = ""
			return nil
		}
		payload := strings.Join(data, "\n")
		eventName := event
		event, data = "", nil
		return handleStreamEvent(payload, eventName, state)
	}

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if err := emit(); err != nil {
				if err == errStreamDone {
					return state.turn(), nil
				}
				return state.turn(), err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			data = append(data, value)
		}
	}
	if err := scanner.Err(); err != nil {
		return state.turn(), fmt.Errorf("读取流式响应失败: %w", err)
	}
	if err := emit(); err != nil && err != errStreamDone {
		return state.turn(), err
	}
	return state.turn(), nil
}

// errStreamDone 是 SSE 的结束标记（内部使用，不返回给调用方）。
var errStreamDone = fmt.Errorf("stream done")

// streamState 累积一次流式回复：正文增量 + 工具调用的分片。
//
// 工具调用必须按 index 累积：一个 chunk 可能只带 index 和半个 arguments，
// 也可能一次带多个工具的片段（OpenAI 按 delta.tool_calls[].index，
// Anthropic 按 content_block 的 index + input_json_delta）。
type streamState struct {
	protocol string
	onDelta  func(string)
	onReason func(string)
	text     strings.Builder
	reason   strings.Builder
	// think 负责把正文里内联的 <think…>…</think…> 拆到思考里（部分供应商不走协议字段）。
	think   inlineThink
	order   []int
	byIndex map[int]*flowCall
	usage   TokenUsage
}

// flowCall 是一个正在累积的工具调用。
type flowCall struct {
	call ToolCall
	args strings.Builder
}

func newStreamState(protocol string, hooks TurnHooks) *streamState {
	return &streamState{
		protocol: protocol,
		onDelta:  hooks.OnDelta,
		onReason: hooks.OnReasoning,
		byIndex:  map[int]*flowCall{},
	}
}

// addReasoning 累积一段思考增量并回调；思考与正文走两条独立通道。
func (s *streamState) addReasoning(delta string) {
	if delta == "" {
		return
	}
	s.reason.WriteString(delta)
	if s.onReason != nil {
		s.onReason(delta)
	}
}

// addText 累积一段正文增量，同时把内联思考块拆到思考通道。
func (s *streamState) addText(delta string) {
	if delta == "" {
		return
	}
	text, think := s.think.Feed(delta)
	if text != "" {
		s.text.WriteString(text)
		if s.onDelta != nil {
			s.onDelta(text)
		}
	}
	s.addReasoning(think)
}

// slot 按 index 取（或建）一个工具调用槽。
func (s *streamState) slot(index int) *flowCall {
	if call, ok := s.byIndex[index]; ok {
		return call
	}
	call := &flowCall{}
	s.byIndex[index] = call
	s.order = append(s.order, index)
	return call
}

// turn 汇总成一次完整回复；参数为空的调用补 {}，避免下游把空串当坏 JSON。
func (s *streamState) turn() Turn {
	restText, restThink := s.think.Finish()
	out := Turn{Text: s.text.String() + restText, Reasoning: s.reason.String() + restThink, Usage: s.usage.normalize()}
	sort.Ints(s.order)
	for _, index := range s.order {
		call := s.byIndex[index]
		args := strings.TrimSpace(call.args.String())
		if args == "" {
			args = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: call.call.ID, Name: call.call.Name, Arguments: json.RawMessage(args)})
	}
	return out
}

// setUsage 记录流式里拿到的用量（合并：message_start 给输入，message_delta 给输出）。
func (s *streamState) setUsage(usage TokenUsage) {
	s.usage.merge(usage)
}

// handleStreamEvent 处理一个 SSE 事件。
func handleStreamEvent(payload, event string, state *streamState) error {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil
	}
	if payload == "[DONE]" {
		return errStreamDone
	}
	switch state.protocol {
	case core.AIProtocolAnthropic:
		return handleAnthropicEvent(payload, state)
	case core.AIProtocolOpenAIResponses:
		return handleResponsesEvent(payload, event, state)
	default:
		return handleOpenAIEvent(payload, state)
	}
}

// handleAnthropicEvent 处理 content_block_start / content_block_delta / message_delta。
func handleAnthropicEvent(payload string, state *streamState) error {
	var chunk struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
		Message struct {
			Usage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
		return nil
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return fmt.Errorf("%s", chunk.Error.Message)
	}
	switch chunk.Type {
	case "message_start":
		state.setUsage(TokenUsage{
			PromptTokens:     chunk.Message.Usage.InputTokens,
			CompletionTokens: chunk.Message.Usage.OutputTokens,
		})
	case "content_block_start":
		if chunk.ContentBlock.Type == "tool_use" {
			slot := state.slot(chunk.Index)
			slot.call.ID = chunk.ContentBlock.ID
			slot.call.Name = chunk.ContentBlock.Name
		}
	case "content_block_delta":
		switch chunk.Delta.Type {
		case "input_json_delta":
			if slot, ok := state.byIndex[chunk.Index]; ok {
				slot.args.WriteString(chunk.Delta.PartialJSON)
			}
		case "thinking_delta":
			// 扩展思考：推理过程单独累计，不混进正文。
			state.addReasoning(chunk.Delta.Thinking)
		case "signature_delta":
			// 思考块的签名，界面上没有可展示内容。
		default:
			// 老版本没有 delta.type，正文直接在 delta.text 里。
			state.addText(chunk.Delta.Text)
		}
	case "message_delta":
		if chunk.Usage != nil {
			state.setUsage(TokenUsage{
				PromptTokens:     chunk.Usage.InputTokens,
				CompletionTokens: chunk.Usage.OutputTokens,
			})
		}
	}
	return nil
}

// handleOpenAIEvent 处理 OpenAI 的 delta.content 与 delta.tool_calls。
func handleOpenAIEvent(payload string, state *streamState) error {
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
				// 思考内容各家字段名不同（DeepSeek 用 reasoning_content，OpenRouter 一类用 reasoning），
				// 少数网关还会把它写成对象/数组——用 RawMessage 收，解不成字符串就跳过，
				// 否则一条 chunk 解析失败会把正文也丢掉。
				ReasoningContent json.RawMessage `json:"reasoning_content"`
				Reasoning        json.RawMessage `json:"reasoning"`
				ToolCalls        []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
		// 少数供应商会发 ping/注释类事件，解析不了就跳过。
		return nil
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return fmt.Errorf("%s", chunk.Error.Message)
	}
	if chunk.Usage != nil {
		state.setUsage(TokenUsage{
			PromptTokens:     chunk.Usage.PromptTokens,
			CompletionTokens: chunk.Usage.CompletionTokens,
			TotalTokens:      chunk.Usage.TotalTokens,
		})
	}
	if len(chunk.Choices) == 0 {
		return nil
	}
	delta := chunk.Choices[0].Delta
	// 两个字段同时出现的供应商极少：优先 reasoning_content，避免同一段思考被记两遍。
	if text := rawText(delta.ReasoningContent); text != "" {
		state.addReasoning(text)
	} else {
		state.addReasoning(rawText(delta.Reasoning))
	}
	state.addText(delta.Content)
	for _, part := range delta.ToolCalls {
		slot := state.slot(part.Index)
		if part.ID != "" {
			slot.call.ID = part.ID
		}
		if part.Function.Name != "" {
			slot.call.Name = part.Function.Name
		}
		slot.args.WriteString(part.Function.Arguments)
	}
	return nil
}

// rawText 把 JSON 字符串字段解成文本；对象、数组、null 一律当「没有」。
//
// 思考字段必须扛得住这种形态差异：解不出来只丢思考，不能让整条 chunk 解析失败，
// 否则正文也会跟着消失（用户看到的是「模型没说话」）。
func rawText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return ""
	}
	return text
}
