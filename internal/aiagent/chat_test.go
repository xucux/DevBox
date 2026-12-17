package aiagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
)

func openaiProvider(url string) core.AIProvider {
	return core.AIProvider{
		ID:      "p",
		Slug:    "p",
		Name:    "P",
		Type:    core.AIProtocolOpenAI,
		BaseURL: url,
		Headers: map[string]string{"X-Extra": "1"},
		Body:    map[string]any{"top_p": 0.9},
	}
}

func TestChatOpenAINonStream(t *testing.T) {
	var gotPath, gotAuth, gotExtra string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotExtra = r.Header.Get("X-Extra")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"你好"}}]}`)
	}))
	defer server.Close()

	got, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		Stream:   false,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "你好" {
		t.Fatalf("回复 = %q", got)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("路径 = %q", gotPath)
	}
	if gotAuth != "Bearer sk-1" || gotExtra != "1" {
		t.Fatalf("请求头不对: auth=%q extra=%q", gotAuth, gotExtra)
	}
	if gotBody["model"] != "m1" || gotBody["stream"] != false || gotBody["top_p"] != 0.9 {
		t.Fatalf("请求体不对: %+v", gotBody)
	}
	if _, ok := gotBody["temperature"]; ok {
		t.Fatalf("请求体不该再携带 temperature: %+v", gotBody)
	}
}

func TestChatOpenAIStreamAcrossChunks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			"data: {\"choi",
			"ces\":[{\"delta\":{\"content\":\"你\"}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\n",
			"data: [DONE]\n\n",
		}
		for _, chunk := range chunks {
			_, _ = io.WriteString(w, chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer server.Close()

	var deltas []string
	got, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		Stream:   true,
	}, func(delta string) { deltas = append(deltas, delta) })
	if err != nil {
		t.Fatal(err)
	}
	if got != "你好" || strings.Join(deltas, "") != "你好" {
		t.Fatalf("流式结果不对: got=%q deltas=%v", got, deltas)
	}
}

func TestChatAnthropicStream(t *testing.T) {
	var gotAPIKey, gotVersion, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAPIKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: content_block_delta\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n")
		_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()

	p := core.AIProvider{ID: "p", Slug: "p", Type: core.AIProtocolAnthropic, BaseURL: server.URL}
	got, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: p,
		APIKey:   "ant-1",
		Model:    "claude",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		Stream:   true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "hi" {
		t.Fatalf("回复 = %q", got)
	}
	if gotAPIKey != "ant-1" || gotVersion != "2023-06-01" || gotPath != "/v1/messages" {
		t.Fatalf("Anthropic 请求不对: key=%q version=%q path=%q", gotAPIKey, gotVersion, gotPath)
	}
}

func TestChatHTTPErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer server.Close()

	_, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "bad",
		Model:    "m1",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid api key") {
		t.Fatalf("应带服务端原文: %v", err)
	}
}

func TestChatEndpointRules(t *testing.T) {
	cases := []struct {
		name string
		p    core.AIProvider
		want string
	}{
		{"openai-base", core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: "https://api.deepseek.com/"}, "https://api.deepseek.com/v1/chat/completions"},
		{"openai-v1", core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: "https://x/v1"}, "https://x/v1/chat/completions"},
		{"openai-full", core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: "https://x/custom/chat/completions"}, "https://x/custom/chat/completions"},
		{"openai-raw", core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: "https://x/api", UseRawBaseURL: true}, "https://x/api/chat/completions"},
		{"anthropic", core.AIProvider{Type: core.AIProtocolAnthropic, BaseURL: "https://api.anthropic.com"}, "https://api.anthropic.com/v1/messages"},
	}
	for _, tc := range cases {
		if got := chatEndpoint(tc.p); got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestChatStopCanceled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		cancel()
	}()
	_, err := Chat(ctx, server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk",
		Model:    "m",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		Stream:   true,
	}, nil)
	if err == nil {
		t.Fatal("取消后应返回错误")
	}
}

// 系统提示词的位置两家不同：OpenAI 是 messages[0]，Anthropic 是顶层字段。
// 混在 messages 里发给 Anthropic 会被当普通 user 内容，机器人的人设就形同虚设。
func TestSystemPromptPlacement(t *testing.T) {
	openai := buildPayload(ChatRequest{
		Provider: core.AIProvider{Type: core.AIProtocolOpenAI},
		Model:    "gpt",
		System:   "你是群里的助手",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
	})
	messages, _ := openai["messages"].([]map[string]any)
	if len(messages) != 2 || messages[0]["role"] != "system" || messages[0]["content"] != "你是群里的助手" {
		t.Fatalf("OpenAI 系统提示词位置不对: %+v", messages)
	}

	anthropic := buildPayload(ChatRequest{
		Provider: core.AIProvider{Type: core.AIProtocolAnthropic},
		Model:    "claude",
		System:   "你是群里的助手",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
	})
	if anthropic["system"] != "你是群里的助手" {
		t.Fatalf("Anthropic 应放在顶层 system: %+v", anthropic)
	}
	messages, _ = anthropic["messages"].([]map[string]any)
	if len(messages) != 1 || messages[0]["role"] != "user" {
		t.Fatalf("Anthropic 的 messages 不该混入 system: %+v", messages)
	}

	// 空系统提示词不产生空 system 消息。
	empty := buildPayload(ChatRequest{
		Provider: core.AIProvider{Type: core.AIProtocolOpenAI},
		Model:    "gpt",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
	})
	if messages, _ := empty["messages"].([]map[string]any); len(messages) != 1 {
		t.Fatalf("空系统提示词不该加消息: %+v", messages)
	}
}
