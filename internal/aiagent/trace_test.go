package aiagent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// traceCollector 收集 Chat/Run 回调的追踪条目。
type traceCollector struct {
	entries []TraceEntry
}

func (c *traceCollector) add(entry TraceEntry) { c.entries = append(c.entries, entry) }

// 流式（SSE）请求要留下请求体明文与原始事件流明文，且 API Key 不进入日志。
func TestChatTraceRecordsRequestAndSSEResponse(t *testing.T) {
	const sse = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: [DONE]\n\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("路径 = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse)
	}))
	defer server.Close()

	collector := &traceCollector{}
	got, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-secret-key",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "你好"}},
		Stream:   true,
		Trace:    collector.add,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "hi" {
		t.Fatalf("回复 = %q", got)
	}
	if len(collector.entries) != 2 {
		t.Fatalf("应记请求+响应 2 条，实际 %d: %+v", len(collector.entries), collector.entries)
	}
	req, resp := collector.entries[0], collector.entries[1]
	if req.Dir != TraceRequest || req.Method != http.MethodPost || !strings.Contains(req.URL, "/v1/chat/completions") {
		t.Fatalf("请求条目不对: %+v", req)
	}
	if !strings.Contains(req.Body, `"messages"`) || !strings.Contains(req.Body, "你好") {
		t.Fatalf("请求体缺少消息明文: %q", req.Body)
	}
	if strings.Contains(req.Body, "sk-secret-key") || strings.Contains(req.Body, "sk-secret-key") {
		t.Fatalf("API Key 不该进追踪日志: %q", req.Body)
	}
	if resp.Dir != TraceResponse || resp.Status != http.StatusOK || resp.Dir == req.Dir {
		t.Fatalf("响应条目不对: %+v", resp)
	}
	if !strings.Contains(resp.Body, `data: {"choices"`) || !strings.Contains(resp.Body, "[DONE]") {
		t.Fatalf("SSE 响应明文缺失: %q", resp.Body)
	}
	if resp.Bytes != len(sse) {
		t.Fatalf("响应字节数 = %d，want %d", resp.Bytes, len(sse))
	}
	if resp.URL != req.URL {
		t.Fatalf("响应条目 URL 应与请求一致: %q vs %q", resp.URL, req.URL)
	}
}

// 超长 content 要截断并标注省略字数；超长响应体整体截断并标注原始字节数；正常回复不受影响。
func TestChatTraceClipsLongContentAndResponse(t *testing.T) {
	longContent := strings.Repeat("很长的内容", 500) // 2500 字
	padding := strings.Repeat("x", 40<<10)      // 40KB 响应体
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"padding":"`+padding+`"}`)
	}))
	defer server.Close()

	collector := &traceCollector{}
	got, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-key",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: longContent}},
		Stream:   false,
		Trace:    collector.add,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "ok" {
		t.Fatalf("回复 = %q", got)
	}
	if len(collector.entries) != 2 {
		t.Fatalf("应记 2 条，实际 %d", len(collector.entries))
	}
	reqBody, respBody := collector.entries[0].Body, collector.entries[1].Body
	if !strings.Contains(reqBody, "很长的内容") {
		t.Fatal("请求体应保留 content 开头")
	}
	if !strings.Contains(reqBody, "省略 1700 字") {
		t.Fatalf("超长 content 应标注省略字数，实际: %.300s", reqBody)
	}
	if len(reqBody) > 16<<10+200 {
		t.Fatalf("请求体应被整体限长，实际 %d 字节", len(reqBody))
	}
	if !strings.Contains(respBody, "已截断，原始") {
		t.Fatalf("超长响应应标注截断，实际: %.200s", respBody)
	}
	if len(respBody) > (16<<10)+200 {
		t.Fatalf("响应体应被限长，实际 %d 字节", len(respBody))
	}
	if collector.entries[1].Bytes != len(`{"choices":[{"message":{"content":"ok"}}],"padding":"`)+len(padding)+2 {
		t.Fatalf("响应总字节数不对: %d", collector.entries[1].Bytes)
	}
}

// 非 2xx 响应也要记录状态码与响应体明文（错误卡看不到完整 body 时以此排查）。
func TestChatTraceRecordsErrorResponse(t *testing.T) {
	body := `{"error":{"message":"messages must be a non-empty list. (parameter=messages)","type":"BadRequestError","param":"messages","code":400}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()

	collector := &traceCollector{}
	_, err := Chat(context.Background(), server.Client(), ChatRequest{
		Provider: openaiProvider(server.URL),
		APIKey:   "sk-key",
		Model:    "m1",
		Messages: []ChatMessage{{Role: RoleUser, Content: "你好"}},
		Trace:    collector.add,
	}, nil)
	var herr *HTTPError
	if !errors.As(err, &herr) || herr.StatusCode != http.StatusBadRequest {
		t.Fatalf("应返回 400 HTTPError，实际 %v", err)
	}
	if len(collector.entries) != 2 {
		t.Fatalf("错误响应也应记 2 条，实际 %d", len(collector.entries))
	}
	resp := collector.entries[1]
	if resp.Status != http.StatusBadRequest || !strings.Contains(resp.Body, "messages must be a non-empty list") {
		t.Fatalf("错误响应条目不对: %+v", resp)
	}
}
