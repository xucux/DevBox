package aiagent

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// OpenAI Responses API（/v1/responses）的请求组装与响应解析。
//
// 与 Chat Completions 的差异：
//   - 系统提示在顶层 instructions；
//   - 消息与工具调用统一进 input 数组：function_call / function_call_output 是独立输入项；
//   - 工具声明是扁平格式 {type:"function", name, description, parameters}；
//   - 思考参数是 reasoning: {effort, summary}；
//   - 流式事件以 response.* 命名，用量在 response.completed 里。

// buildResponsesPayload 组装 Responses 请求体。
func buildResponsesPayload(req ChatRequest) map[string]any {
	payload := map[string]any{
		"model":  req.Model,
		"input":  responsesInput(req.Messages),
		"stream": req.Stream,
	}
	if system := strings.TrimSpace(req.System); system != "" {
		payload["instructions"] = system
	}
	if req.MaxTokens > 0 {
		payload["max_output_tokens"] = req.MaxTokens
	}
	if effort := strings.TrimSpace(req.ReasoningEffort); effort != "" {
		reasoning := map[string]any{"effort": effort}
		if !strings.EqualFold(effort, "none") {
			summary := strings.TrimSpace(req.ReasoningSummary)
			if summary == "" {
				summary = "auto"
			}
			reasoning["summary"] = summary
		}
		payload["reasoning"] = reasoning
	}
	if len(req.Tools) > 0 {
		payload["tools"] = responsesTools(req.Tools)
		payload["tool_choice"] = "auto"
	}
	for k, v := range req.Provider.Body {
		if strings.TrimSpace(k) != "" {
			payload[k] = v
		}
	}
	return payload
}

// responsesInput 把同构消息转成 Responses 的 input 项。
func responsesInput(messages []ChatMessage) []map[string]any {
	out := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case RoleTool:
			out = append(out, map[string]any{
				"type":    "function_call_output",
				"call_id": m.ToolCallID,
				"output":  m.Content,
			})
		case RoleAssistant:
			if strings.TrimSpace(m.Content) != "" {
				out = append(out, map[string]any{"role": "assistant", "content": m.Content})
			}
			for _, call := range m.ToolCalls {
				args := strings.TrimSpace(string(call.Arguments))
				if args == "" {
					args = "{}"
				}
				out = append(out, map[string]any{
					"type":      "function_call",
					"call_id":   call.ID,
					"name":      call.Name,
					"arguments": args,
				})
			}
			if strings.TrimSpace(m.Content) == "" && len(m.ToolCalls) == 0 {
				out = append(out, map[string]any{"role": "assistant", "content": ""})
			}
		default:
			out = append(out, map[string]any{"role": m.Role, "content": m.Content})
		}
	}
	return out
}

// responsesTools 是 Responses 的扁平函数工具声明。
func responsesTools(defs []ToolDef) []map[string]any {
	out := make([]map[string]any, 0, len(defs))
	for _, def := range defs {
		out = append(out, map[string]any{
			"type":        "function",
			"name":        def.Name,
			"description": def.Description,
			"parameters":  schemaObject(def.Schema),
		})
	}
	return out
}

// responsesUsage 是 Responses 的 usage 对象。
type responsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

func (u *responsesUsage) tokenUsage() TokenUsage {
	if u == nil {
		return TokenUsage{}
	}
	return TokenUsage{
		PromptTokens:     u.InputTokens,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      u.TotalTokens,
	}.normalize()
}

// responsesItem 是 output 数组里的一项（只声明用到的字段）。
type responsesItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Summary []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary"`
}

// parseResponsesOutput 解析 output 数组里的正文、思考与工具调用。
func parseResponsesOutput(items []json.RawMessage) (text, reasoning string, calls []ToolCall) {
	var textBuf, reasonBuf strings.Builder
	for _, raw := range items {
		var item responsesItem
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		switch item.Type {
		case "message":
			for _, part := range item.Content {
				if part.Text != "" {
					textBuf.WriteString(part.Text)
				}
			}
		case "reasoning":
			for _, part := range item.Summary {
				if part.Text != "" {
					reasonBuf.WriteString(part.Text)
				}
			}
			for _, part := range item.Content {
				if part.Text != "" {
					reasonBuf.WriteString(part.Text)
				}
			}
		case "function_call":
			args := strings.TrimSpace(item.Arguments)
			if args == "" {
				args = "{}"
			}
			id := item.CallID
			if id == "" {
				id = item.ID
			}
			calls = append(calls, ToolCall{ID: id, Name: item.Name, Arguments: json.RawMessage(args)})
		}
	}
	return textBuf.String(), reasonBuf.String(), calls
}

// readResponsesOnce 解析非流式 Responses 响应。
func readResponsesOnce(body io.Reader) (Turn, error) {
	raw, err := io.ReadAll(io.LimitReader(body, 32<<20))
	if err != nil {
		return Turn{}, fmt.Errorf("读取响应失败: %w", err)
	}
	var chunk struct {
		Output []json.RawMessage `json:"output"`
		Usage  *responsesUsage   `json:"usage"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return Turn{}, fmt.Errorf("解析响应失败: %w", err)
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return Turn{}, fmt.Errorf("%s", chunk.Error.Message)
	}
	text, reasoning, calls := parseResponsesOutput(chunk.Output)
	text, reasoning = splitInlineThink(text, reasoning)
	return Turn{
		Text:      text,
		Reasoning: reasoning,
		ToolCalls: calls,
		Usage:     chunk.Usage.tokenUsage(),
	}, nil
}

// handleResponsesEvent 处理 Responses 的 SSE 事件。
func handleResponsesEvent(payload, event string, state *streamState) error {
	var ev struct {
		Type        string `json:"type"`
		Delta       string `json:"delta"`
		OutputIndex int    `json:"output_index"`
		Arguments   string `json:"arguments"`
		Item        *struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"item"`
		Response *struct {
			Output []json.RawMessage `json:"output"`
			Usage  *responsesUsage   `json:"usage"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"response"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(payload), &ev); err != nil {
		// 未知事件 / 心跳：容忍，不打断流。
		return nil
	}
	kind := strings.TrimSpace(ev.Type)
	if kind == "" {
		kind = strings.TrimSpace(event)
	}
	if ev.Error != nil && ev.Error.Message != "" {
		return fmt.Errorf("%s", ev.Error.Message)
	}
	if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
		return fmt.Errorf("%s", ev.Response.Error.Message)
	}
	switch kind {
	case "response.output_text.delta":
		state.addText(ev.Delta)
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning.delta":
		state.addReasoning(ev.Delta)
	case "response.output_item.added":
		if ev.Item != nil && ev.Item.Type == "function_call" {
			slot := state.slot(ev.OutputIndex)
			slot.call.ID = ev.Item.CallID
			if slot.call.ID == "" {
				slot.call.ID = ev.Item.ID
			}
			slot.call.Name = ev.Item.Name
			if strings.TrimSpace(ev.Item.Arguments) != "" {
				slot.args.WriteString(ev.Item.Arguments)
			}
		}
	case "response.function_call_arguments.delta":
		slot := state.slot(ev.OutputIndex)
		slot.args.WriteString(ev.Delta)
	case "response.function_call_arguments.done":
		if slot, ok := state.byIndex[ev.OutputIndex]; ok && strings.TrimSpace(slot.args.String()) == "" && strings.TrimSpace(ev.Arguments) != "" {
			slot.args.WriteString(ev.Arguments)
		}
	case "response.output_item.done":
		if ev.Item != nil && ev.Item.Type == "function_call" {
			slot := state.slot(ev.OutputIndex)
			if slot.call.ID == "" {
				slot.call.ID = ev.Item.CallID
				if slot.call.ID == "" {
					slot.call.ID = ev.Item.ID
				}
			}
			if slot.call.Name == "" {
				slot.call.Name = ev.Item.Name
			}
			if strings.TrimSpace(slot.args.String()) == "" && strings.TrimSpace(ev.Item.Arguments) != "" {
				slot.args.WriteString(ev.Item.Arguments)
			}
		}
	case "response.completed", "response.incomplete":
		if ev.Response != nil {
			state.setUsage(ev.Response.Usage.tokenUsage())
			// 兜底：有的中转只发 completed 里的完整 output，不发增量事件。
			if state.text.Len() == 0 && state.reason.Len() == 0 && len(state.order) == 0 && len(ev.Response.Output) > 0 {
				text, reasoning, calls := parseResponsesOutput(ev.Response.Output)
				state.addText(text)
				state.addReasoning(reasoning)
				for i, call := range calls {
					slot := state.slot(1000 + i)
					slot.call = call
					slot.args.WriteString(string(call.Arguments))
				}
			}
		}
	case "response.failed":
		if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
			return fmt.Errorf("%s", ev.Response.Error.Message)
		}
		if ev.Message != "" {
			return fmt.Errorf("%s", ev.Message)
		}
		return fmt.Errorf("Responses 请求失败")
	case "error":
		if ev.Message != "" {
			return fmt.Errorf("%s", ev.Message)
		}
		return fmt.Errorf("Responses 流式错误")
	}
	return nil
}
