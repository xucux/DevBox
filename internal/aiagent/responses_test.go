package aiagent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
)

func responsesProvider(url string) core.AIProvider {
	return core.AIProvider{
		ID:      "p2",
		Slug:    "p2",
		Name:    "P2",
		Type:    core.AIProtocolOpenAIResponses,
		BaseURL: url,
	}
}

// 三种协议的端点与认证头。
func TestChatEndpointsByProtocol(t *testing.T) {
	cases := []struct {
		name     string
		provider core.AIProvider
		wantPath string
	}{
		{"openai-chat-base", core.AIProvider{Type: core.AIProtocolOpenAIChat, BaseURL: "https://api.deepseek.com/"}, "https://api.deepseek.com/v1/chat/completions"},
		{"openai-chat-v1", core.AIProvider{Type: core.AIProtocolOpenAIChat, BaseURL: "https://x/v1"}, "https://x/v1/chat/completions"},
		{"openai-responses", core.AIProvider{Type: core.AIProtocolOpenAIResponses, BaseURL: "https://api.openai.com"}, "https://api.openai.com/v1/responses"},
		{"openai-responses-pasted-chat", core.AIProvider{Type: core.AIProtocolOpenAIResponses, BaseURL: "https://x/v1/chat/completions"}, "https://x/v1/responses"},
		{"openai-responses-full", core.AIProvider{Type: core.AIProtocolOpenAIResponses, BaseURL: "https://x/custom/responses"}, "https://x/custom/responses"},
		{"anthropic", core.AIProvider{Type: core.AIProtocolAnthropic, BaseURL: "https://api.anthropic.com"}, "https://api.anthropic.com/v1/messages"},
		{"legacy-openai", core.AIProvider{Type: "openai", BaseURL: "https://x"}, "https://x/v1/chat/completions"},
		{"legacy-custom", core.AIProvider{Type: "custom", BaseURL: "https://x"}, "https://x/v1/chat/completions"},
	}
	for _, tc := range cases {
		if got := chatEndpoint(tc.provider); got != tc.wantPath {
			t.Errorf("%s: 端点 = %q，期望 %q", tc.name, got, tc.wantPath)
		}
	}
}

// 思考参数按协议注入；关闭时不注入任何字段；温度彻底不再发送。
func TestThinkingInjectionByProtocol(t *testing.T) {
	base := ChatRequest{Model: "m", Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}}}

	// Chat Completions：reasoning_effort + stream_options；不带 temperature。
	chatReq := base
	chatReq.Provider = core.AIProvider{Type: core.AIProtocolOpenAIChat}
	chatReq.Stream = true
	chatReq.ReasoningEffort = "high"
	chat := buildPayload(chatReq)
	if chat["reasoning_effort"] != "high" {
		t.Fatalf("chat 应注入 reasoning_effort: %+v", chat)
	}
	if _, ok := chat["temperature"]; ok {
		t.Fatalf("chat 不该携带 temperature: %+v", chat)
	}
	opts, _ := chat["stream_options"].(map[string]any)
	if opts["include_usage"] != true {
		t.Fatalf("流式应请求 include_usage: %+v", opts)
	}
	chatReq.ReasoningEffort = ""
	if _, ok := buildPayload(chatReq)["reasoning_effort"]; ok {
		t.Fatal("力度为空时不该注入 reasoning_effort")
	}

	// Responses：instructions 顶层、input 数组、reasoning.effort/summary。
	respReq := base
	respReq.Provider = core.AIProvider{Type: core.AIProtocolOpenAIResponses}
	respReq.System = "你是助手"
	respReq.ReasoningEffort = "medium"
	resp := buildPayload(respReq)
	if resp["instructions"] != "你是助手" {
		t.Fatalf("Responses 系统提示应在 instructions: %+v", resp)
	}
	reasoning, _ := resp["reasoning"].(map[string]any)
	if reasoning["effort"] != "medium" || reasoning["summary"] != "auto" {
		t.Fatalf("Responses reasoning 注入不对: %+v", reasoning)
	}
	if _, ok := resp["messages"]; ok {
		t.Fatal("Responses 不该使用 messages 字段")
	}

	// Anthropic：thinking.budget_tokens，且 max_tokens 必须大于预算。
	anthReq := base
	anthReq.Provider = core.AIProvider{Type: core.AIProtocolAnthropic}
	anthReq.ReasoningEffort = "high"
	anth := buildPayload(anthReq)
	thinking, _ := anth["thinking"].(map[string]any)
	if thinking["type"] != "enabled" || thinking["budget_tokens"] != 8192 {
		t.Fatalf("Anthropic thinking 注入不对: %+v", thinking)
	}
	if anth["max_tokens"] != 9216 {
		t.Fatalf("max_tokens 应大于 budget_tokens: %+v", anth)
	}
	anthReq.ThinkingBudget = 12000
	anth = buildPayload(anthReq)
	if thinking, _ := anth["thinking"].(map[string]any); thinking["budget_tokens"] != 12000 {
		t.Fatalf("应优先使用配置预算: %+v", thinking)
	}
	if anth["max_tokens"] != 13024 {
		t.Fatalf("max_tokens 应跟随预算上调: %+v", anth["max_tokens"])
	}
	anthReq.ReasoningEffort = "none"
	if _, ok := buildPayload(anthReq)["thinking"]; ok {
		t.Fatal("力度为 none 时不该注入 thinking")
	}
	anthReq.ReasoningEffort = ""
	anthReq.ThinkingBudget = 0
	if _, ok := buildPayload(anthReq)["thinking"]; ok {
		t.Fatal("未开启思考时不该注入 thinking")
	}
}

// Responses 非流式：output 里的 reasoning / message / function_call 与 usage。
func TestResponsesNonStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("路径 = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-r" {
			t.Errorf("认证头 = %q", r.Header.Get("Authorization"))
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["reasoning"].(map[string]any)["effort"] != "high" {
			t.Errorf("请求未带 reasoning.effort: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"output":[
				{"type":"reasoning","summary":[{"type":"summary_text","text":"先想一下"}]},
				{"type":"message","content":[{"type":"output_text","text":"答案"}]},
				{"type":"function_call","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"a\"}"}
			],
			"usage":{"input_tokens":12,"output_tokens":5,"total_tokens":17}
		}`)
	}))
	defer server.Close()

	turn, err := runTurn(context.Background(), server.Client(), ChatRequest{
		Provider:        responsesProvider(server.URL),
		APIKey:          "sk-r",
		Model:           "gpt-5",
		Messages:        []ChatMessage{{Role: RoleUser, Content: "hi"}},
		ReasoningEffort: "high",
	}, TurnHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "答案" || turn.Reasoning != "先想一下" {
		t.Fatalf("正文/思考解析不对: %+v", turn)
	}
	if len(turn.ToolCalls) != 1 || turn.ToolCalls[0].ID != "call_1" || turn.ToolCalls[0].Name != "read_file" {
		t.Fatalf("工具调用解析不对: %+v", turn.ToolCalls)
	}
	if turn.Usage.PromptTokens != 12 || turn.Usage.CompletionTokens != 5 || turn.Usage.TotalTokens != 17 {
		t.Fatalf("用量解析不对: %+v", turn.Usage)
	}
}

// Responses 流式：文本 / 思考增量、工具参数分片、completed 用量、工具结果回填。
func TestResponsesStreamAndTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["instructions"] != "sys" {
			t.Errorf("instructions 不对: %+v", body)
		}
		if _, ok := body["temperature"]; ok {
			t.Error("Responses 不该带 temperature")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			"event: response.reasoning_summary_text.delta\ndata: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"思\"}\n\n",
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"你\"}\n\n",
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"好\"}\n\n",
			"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"type\":\"function_call\",\"id\":\"fc_1\",\"call_id\":\"call_9\",\"name\":\"list_ports\",\"arguments\":\"\"}}\n\n",
			"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"output_index\":1,\"delta\":\"{\\\"limit\\\":\"}\n\n",
			"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"output_index\":1,\"delta\":\"5}\"}\n\n",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":20,\"output_tokens\":8,\"total_tokens\":28}}}\n\n",
		} {
			_, _ = io.WriteString(w, event)
		}
	}))
	defer server.Close()

	var textDeltas, reasonDeltas []string
	turn, err := runTurn(context.Background(), server.Client(), ChatRequest{
		Provider: responsesProvider(server.URL),
		APIKey:   "k",
		Model:    "gpt-5",
		System:   "sys",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
	}, TurnHooks{
		OnDelta:     func(d string) { textDeltas = append(textDeltas, d) },
		OnReasoning: func(d string) { reasonDeltas = append(reasonDeltas, d) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "你好" || strings.Join(textDeltas, "") != "你好" {
		t.Fatalf("流式正文不对: %q / %v", turn.Text, textDeltas)
	}
	if turn.Reasoning != "思" || strings.Join(reasonDeltas, "") != "思" {
		t.Fatalf("流式思考不对: %q / %v", turn.Reasoning, reasonDeltas)
	}
	if len(turn.ToolCalls) != 1 || turn.ToolCalls[0].ID != "call_9" || turn.ToolCalls[0].Name != "list_ports" ||
		string(turn.ToolCalls[0].Arguments) != `{"limit":5}` {
		t.Fatalf("流式工具参数不对: %+v", turn.ToolCalls)
	}
	if turn.Usage.PromptTokens != 20 || turn.Usage.CompletionTokens != 8 || turn.Usage.TotalTokens != 28 {
		t.Fatalf("流式用量不对: %+v", turn.Usage)
	}
}

// Responses 工具结果 / 历史工具调用要按 input 项回填。
func TestResponsesInputRoundTrip(t *testing.T) {
	payload := buildResponsesPayload(ChatRequest{
		Provider: responsesProvider("https://x"),
		Model:    "gpt-5",
		Messages: []ChatMessage{
			{Role: RoleUser, Content: "读文件"},
			{Role: RoleAssistant, Content: "", ToolCalls: []ToolCall{{ID: "call_1", Name: "read_file", Arguments: []byte(`{"path":"a"}`)}}},
			{Role: RoleTool, Content: "hello", ToolCallID: "call_1"},
		},
		Tools: []ToolDef{{Name: "read_file", Description: "read", Schema: json.RawMessage(`{"type":"object"}`)}},
	})
	items, _ := payload["input"].([]map[string]any)
	if len(items) != 3 {
		t.Fatalf("input 项数不对: %+v", items)
	}
	if items[1]["type"] != "function_call" || items[1]["call_id"] != "call_1" || items[1]["arguments"] != `{"path":"a"}` {
		t.Fatalf("function_call 项不对: %+v", items[1])
	}
	if items[2]["type"] != "function_call_output" || items[2]["call_id"] != "call_1" || items[2]["output"] != "hello" {
		t.Fatalf("function_call_output 项不对: %+v", items[2])
	}
	tools, _ := payload["tools"].([]map[string]any)
	if len(tools) != 1 || tools[0]["type"] != "function" || tools[0]["name"] != "read_file" {
		t.Fatalf("扁平工具声明不对: %+v", tools)
	}
}

// 流式 usage 也要填充到 Turn.Usage（Chat Completions 与 Anthropic）。
func TestStreamUsageParsed(t *testing.T) {
	chat := newStreamState(core.AIProtocolOpenAIChat, TurnHooks{})
	if err := handleStreamEvent(`{"choices":[{"delta":{"content":"hi"}}]}`, "", chat); err != nil {
		t.Fatal(err)
	}
	if err := handleStreamEvent(`{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`, "", chat); err != nil {
		t.Fatal(err)
	}
	if turn := chat.turn(); turn.Usage.PromptTokens != 7 || turn.Usage.CompletionTokens != 3 || turn.Usage.TotalTokens != 10 {
		t.Fatalf("Chat 流式用量不对: %+v", turn.Usage)
	}

	anth := newStreamState(core.AIProtocolAnthropic, TurnHooks{})
	_ = handleStreamEvent(`{"type":"message_start","message":{"usage":{"input_tokens":11,"output_tokens":0}}}`, "", anth)
	_ = handleStreamEvent(`{"type":"message_delta","usage":{"output_tokens":4}}`, "", anth)
	if turn := anth.turn(); turn.Usage.PromptTokens != 11 || turn.Usage.CompletionTokens != 4 || turn.Usage.TotalTokens != 15 {
		t.Fatalf("Anthropic 流式用量不对: %+v", turn.Usage)
	}
}

// 不认 stream_options 的网关：400 时自动去掉重试一次。
func TestStreamOptionsRetryOn400(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, ok := body["stream_options"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Unrecognized request argument: stream_options"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	turn, err := runTurn(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "k",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
	}, TurnHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "ok" || attempts != 2 {
		t.Fatalf("重试失败: text=%q attempts=%d", turn.Text, attempts)
	}
}

// HTTP 错误保留状态码与响应体，供错误卡直接展示。
func TestHTTPErrorExposesStatusAndBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer server.Close()

	_, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "k",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
	}, nil)
	var herr *HTTPError
	if !errors.As(err, &herr) {
		t.Fatalf("应返回 *HTTPError: %v", err)
	}
	if herr.StatusCode != 401 || herr.Body != `{"error":{"message":"invalid api key"}}` {
		t.Fatalf("错误详情不对: %+v", herr)
	}
}
