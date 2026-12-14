package aiagent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
)

// OpenAI 族的流式思考（reasoning_content）必须与正文分开：
// 正文进 Text / OnText，思考进 Reasoning / OnReasoning，互不串线。
func TestReasoningSeparatedFromTextOpenAIStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			`data: {"choices":[{"delta":{"reasoning_content":"先想"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"reasoning_content":"一下"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":"答案"}}]}` + "\n\n",
			"data: [DONE]\n\n",
		} {
			_, _ = io.WriteString(w, chunk)
		}
	}))
	defer server.Close()

	var textDeltas, reasonDeltas []string
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
		Hooks: RunHooks{
			OnText:      func(delta string) { textDeltas = append(textDeltas, delta) },
			OnReasoning: func(delta string) { reasonDeltas = append(reasonDeltas, delta) },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "答案" || strings.Join(textDeltas, "") != "答案" {
		t.Fatalf("正文不该混进思考: text=%q deltas=%v", result.Text, textDeltas)
	}
	if result.Reasoning != "先想一下" || strings.Join(reasonDeltas, "") != "先想一下" {
		t.Fatalf("思考内容不对: reasoning=%q deltas=%v", result.Reasoning, reasonDeltas)
	}
}

// 非流式同样分开（群聊机器人走的就是这条路径）。
func TestReasoningSeparatedFromTextOpenAINonStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"答案","reasoning_content":"内部推理"}}]}`)
	}))
	defer server.Close()

	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "答案" {
		t.Fatalf("正文 = %q", result.Text)
	}
	if result.Reasoning != "内部推理" {
		t.Fatalf("思考内容 = %q", result.Reasoning)
	}
}

// 少数网关把 reasoning 写成对象：思考解不出来无所谓，但正文不能跟着丢。
func TestReasoningNonStringShapeKeepsText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"reasoning":{"type":"think"},"content":"正文"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "正文" || result.Reasoning != "" {
		t.Fatalf("对象形态的 reasoning 应被忽略: text=%q reasoning=%q", result.Text, result.Reasoning)
	}
}

// Anthropic 的扩展思考：thinking_delta 进思考，text_delta 进正文。
func TestReasoningSeparatedFromTextAnthropicStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"推理\"}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"signature_delta\",\"signature\":\"sig\"}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"正文\"}}\n\n",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		} {
			_, _ = io.WriteString(w, chunk)
		}
	}))
	defer server.Close()

	p := core.AIProvider{ID: "p", Slug: "p", Type: core.AIProtocolAnthropic, BaseURL: server.URL}
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: p,
		APIKey:   "ant-1",
		Model:    "claude",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "正文" || result.Reasoning != "推理" {
		t.Fatalf("Anthropic 思考/正文串线: text=%q reasoning=%q", result.Text, result.Reasoning)
	}
}

// 有的供应商把思考写在正文里（腾讯混元 `<think:xxxx>…</think:xxxx>`），
// 非流式也要拆开，不能原样输出给用户。
func TestInlineThinkTagNonStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"好的<think:6124c78e>先分析一下</think:6124c78e>这是答案"}}]}`)
	}))
	defer server.Close()

	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "好的这是答案" {
		t.Fatalf("正文不该带内联思考: %q", result.Text)
	}
	if result.Reasoning != "先分析一下" {
		t.Fatalf("内联思考没拆出来: %q", result.Reasoning)
	}
}

// 流式里标签会被切在两条 chunk 之间（`<thi` + `nk>`），也必须完整识别。
func TestInlineThinkTagStreamAcrossChunks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			`data: {"choices":[{"delta":{"content":"前言<thi"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":"nk:ab12>想一"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":"下</thi"}}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":"nk:ab12>答案"}}]}` + "\n\n",
			"data: [DONE]\n\n",
		} {
			_, _ = io.WriteString(w, chunk)
		}
	}))
	defer server.Close()

	var textDeltas, reasonDeltas []string
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
		Hooks: RunHooks{
			OnText:      func(delta string) { textDeltas = append(textDeltas, delta) },
			OnReasoning: func(delta string) { reasonDeltas = append(reasonDeltas, delta) },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "前言答案" || strings.Join(textDeltas, "") != "前言答案" {
		t.Fatalf("流式正文串了思考: text=%q deltas=%v", result.Text, textDeltas)
	}
	if result.Reasoning != "想一下" || strings.Join(reasonDeltas, "") != "想一下" {
		t.Fatalf("流式思考没拆出来: reasoning=%q deltas=%v", result.Reasoning, reasonDeltas)
	}
}

// 标签没闭合时不能吞字符：残留的半个标签按正文还回去。
func TestInlineThinkUnclosedTagKeptAsText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"答案<think"}}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
		Stream:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "答案<think" {
		t.Fatalf("未闭合的标签不该丢字符: %q", result.Text)
	}
}

// 群聊机器人只发正文：供应商返回思考时，回复文本里不该出现思考。
func TestBotReplyDropsReasoning(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"群里的回答","reasoning_content":"内部推理"}}]}`)
	}))
	defer server.Close()

	result, err := GenerateBotReply(context.Background(), server.Client(), BotReplyRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-1",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "群里的回答" {
		t.Fatalf("群聊回复只该有正文，实际 %q", result.Text)
	}
	if strings.Contains(result.Text, "内部推理") {
		t.Fatal("思考内容漏进了群聊正文")
	}
}
