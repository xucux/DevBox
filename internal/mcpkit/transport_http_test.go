package mcpkit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// testCtx 给每个测试一个上限，避免探测路径写错时把整个 go test 挂住。
func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// logSink 收集 transport 的日志（可能在别的 goroutine 写）。
type logSink struct {
	mu      sync.Mutex
	entries []LogEntry
}

func (s *logSink) add(entry LogEntry) {
	s.mu.Lock()
	s.entries = append(s.entries, entry)
	s.mu.Unlock()
}

func (s *logSink) all() []LogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]LogEntry, len(s.entries))
	copy(out, s.entries)
	return out
}

// rpcRequest 是测试里读出来的请求帧。
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// writeJSON 回一个 JSON-RPC 结果。
func writeJSON(w http.ResponseWriter, id json.RawMessage, result any) {
	raw, _ := json.Marshal(result)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":` + string(raw) + `}`))
}

// writeRPCError 回一个 JSON-RPC 错误。
func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string, data any) {
	payload := map[string]any{"code": code, "message": message}
	if data != nil {
		payload["data"] = data
	}
	raw, _ := json.Marshal(payload)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(id) + `,"error":` + string(raw) + `}`))
}

// modernServer 是一个 2026-07-28 风格的服务器：每条请求自带版本头与 body._meta。
func modernServer(t *testing.T, sink *logSink) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request rpcRequest
		if err := json.Unmarshal(body, &request); err != nil {
			t.Errorf("请求不是 JSON-RPC: %v", err)
			http.Error(w, "bad", 400)
			return
		}
		if got := r.Header.Get("MCP-Protocol-Version"); got != versionModern {
			t.Errorf("MCP-Protocol-Version = %q, want %q", got, versionModern)
		}
		if got := r.Header.Get("Mcp-Method"); got != request.Method {
			t.Errorf("Mcp-Method = %q, want %q", got, request.Method)
		}
		var params struct {
			Meta map[string]any `json:"_meta"`
		}
		_ = json.Unmarshal(request.Params, &params)
		if params.Meta["io.modelcontextprotocol/protocolVersion"] != versionModern {
			t.Errorf("body _meta 版本 = %v, want %q", params.Meta["io.modelcontextprotocol/protocolVersion"], versionModern)
		}
		switch request.Method {
		case "server/discover":
			writeJSON(w, request.ID, map[string]any{
				"supportedVersions": []string{versionModern},
				"capabilities":      map[string]any{"tools": map[string]any{}},
				"_meta": map[string]any{
					"io.modelcontextprotocol/serverInfo": map[string]string{"name": "modern-test", "version": "1.2.3"},
				},
			})
		case "tools/list":
			writeJSON(w, request.ID, map[string]any{"tools": []map[string]any{{
				"name":        "echo",
				"description": "Echo the text",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"text": map[string]any{"type": "string"}},
					"required":   []string{"text"},
				},
			}}})
		case "tools/call":
			// 流式响应：先一条通知，后本次结果，然后关流。
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progress\":1}}\n\n")
			result, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "hello"}}})
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", string(request.ID), string(result))
		default:
			writeRPCError(w, request.ID, -32601, "method not found", nil)
		}
	})
	return httptest.NewServer(handler)
}

// handshakeServer 是一个 2025 风格的服务器：server/discover 404，initialize 下发 session。
func handshakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request rpcRequest
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, "bad", 400)
			return
		}
		if request.Method == "server/discover" {
			// 老服务器不认识现代探测：404 + 空体（规范里说的「非现代错误」）。
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch request.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-1")
			writeJSON(w, request.ID, map[string]any{
				"protocolVersion": versionHandshake,
				"capabilities":    map[string]any{"tools": map[string]any{}, "resources": map[string]any{}, "prompts": map[string]any{}},
				"serverInfo":      map[string]string{"name": "legacy-test", "version": "0.9"},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if got := r.Header.Get("Mcp-Session-Id"); got != "sess-1" {
				t.Errorf("tools/list 没带 session: %q", got)
			}
			if got := r.Header.Get("MCP-Protocol-Version"); got != versionHandshake {
				t.Errorf("tools/list 版本头 = %q, want %q", got, versionHandshake)
			}
			cursor := ""
			var params struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(request.Params, &params)
			cursor = params.Cursor
			if cursor == "" {
				writeJSON(w, request.ID, map[string]any{
					"tools":      []map[string]any{{"name": "first"}},
					"nextCursor": "p2",
				})
				return
			}
			writeJSON(w, request.ID, map[string]any{"tools": []map[string]any{{"name": "second"}}})
		case "tools/call":
			writeJSON(w, request.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
		case "resources/list":
			writeJSON(w, request.ID, map[string]any{"resources": []map[string]any{{"uri": "file:///a.txt", "name": "a.txt"}}})
		case "resources/read":
			writeJSON(w, request.ID, map[string]any{"contents": []map[string]any{{"uri": "file:///a.txt", "mimeType": "text/plain", "text": "content"}}})
		case "prompts/list":
			writeJSON(w, request.ID, map[string]any{"prompts": []map[string]any{{
				"name":      "greet",
				"arguments": []map[string]any{{"name": "who", "required": true}},
			}}})
		case "prompts/get":
			writeJSON(w, request.ID, map[string]any{
				"description": "greeting",
				"messages": []map[string]any{
					{"role": "user", "content": map[string]string{"type": "text", "text": "hello there"}},
				},
			})
		default:
			writeRPCError(w, request.ID, -32601, "method not found", nil)
		}
	})
	return httptest.NewServer(handler)
}

func TestConnectModern(t *testing.T) {
	sink := &logSink{}
	server := modernServer(t, sink)
	defer server.Close()

	client := NewClient(Config{URL: server.URL, Transport: TransportAuto, Timeout: 5}, "test", sink.add)
	session, err := client.Connect(testCtx(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if session.Era != EraModern {
		t.Fatalf("Era = %q, want %q", session.Era, EraModern)
	}
	if session.ServerName != "modern-test" || session.ProtocolVersion != versionModern {
		t.Fatalf("session = %+v", session)
	}

	tools, err := client.Tools(testCtx(t))
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %+v", tools)
	}

	result, err := client.CallTool(context.Background(), "echo", json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if result.Text() != "hello" {
		t.Fatalf("result text = %q", result.Text())
	}
	// 流里的通知要进日志，且日志里能看出这是一条通知而不是响应。
	var sawNotify bool
	for _, entry := range sink.all() {
		if entry.Dir == DirNotify && strings.Contains(entry.Payload, "notifications/progress") {
			sawNotify = true
		}
	}
	if !sawNotify {
		t.Fatal("流里的通知没有进日志")
	}
	client.Close()
}

func TestConnectHandshake(t *testing.T) {
	sink := &logSink{}
	server := handshakeServer(t)
	defer server.Close()

	client := NewClient(Config{URL: server.URL, Transport: TransportAuto, Timeout: 5}, "test", sink.add)
	session, err := client.Connect(testCtx(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if session.Era != EraHandshake {
		t.Fatalf("Era = %q, want %q", session.Era, EraHandshake)
	}
	if session.SessionID != "sess-1" {
		t.Fatalf("SessionID = %q", session.SessionID)
	}
	if !session.Has("resources") {
		t.Fatal("能力里应该有 resources")
	}

	tools, err := client.Tools(testCtx(t))
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	if len(tools) != 2 || tools[0].Name != "first" || tools[1].Name != "second" {
		t.Fatalf("分页没有拉全: %+v", tools)
	}

	resources, err := client.Resources(testCtx(t))
	if err != nil || len(resources) != 1 {
		t.Fatalf("Resources = %+v, err = %v", resources, err)
	}
	content, err := client.ReadResource(context.Background(), "file:///a.txt")
	if err != nil || content.Text != "content" {
		t.Fatalf("ReadResource = %+v, err = %v", content, err)
	}
	prompts, err := client.Prompts(testCtx(t))
	if err != nil || len(prompts) != 1 || prompts[0].Name != "greet" {
		t.Fatalf("Prompts = %+v, err = %v", prompts, err)
	}
	expanded, err := client.GetPrompt(context.Background(), "greet", map[string]string{"who": "dev"})
	if err != nil || len(expanded.Messages) != 1 || expanded.Messages[0].Text != "hello there" {
		t.Fatalf("GetPrompt = %+v, err = %v", expanded, err)
	}
	client.Close()
}

// legacySSEServer 是 2024-11-05 的旧版传输：GET 开流拿 endpoint，POST 送请求，结果从流里回。
func legacySSEServer(t *testing.T) *httptest.Server {
	t.Helper()
	// 一条会话只有一条 GET 流；POST 的响应都从这条流里推回去，所以通道是共享的。
	outbox := make(chan string, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		// 这条路径只做旧版 SSE 的 GET 流：POST 到此应明确失败，
		// 否则探测阶段会误以为拿到了一条「永不回结果的流」。
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flush", 500)
			return
		}
		fmt.Fprint(w, "event: endpoint\ndata: /messages?sessionId=abc\n\n")
		flusher.Flush()
		for {
			select {
			case message := <-outbox:
				fmt.Fprint(w, "event: message\ndata: "+message+"\n\n")
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request rpcRequest
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, "bad", 400)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		switch request.Method {
		case "initialize":
			outbox <- `{"jsonrpc":"2.0","id":` + string(request.ID) + `,"result":{"protocolVersion":"2024-11-05","serverInfo":{"name":"sse-test","version":"1"},"capabilities":{"tools":{}}}}`
		case "notifications/initialized":
			// 通知不需要回结果。
		case "tools/list":
			outbox <- `{"jsonrpc":"2.0","id":` + string(request.ID) + `,"result":{"tools":[{"name":"legacy"}]}}`
		default:
			outbox <- `{"jsonrpc":"2.0","id":` + string(request.ID) + `,"result":{}}`
		}
	})
	return httptest.NewServer(mux)
}

func TestConnectLegacySSE(t *testing.T) {
	server := legacySSEServer(t)
	defer server.Close()

	client := NewClient(Config{URL: server.URL + "/sse", Transport: TransportAuto, Timeout: 5}, "test", nil)
	session, err := client.Connect(testCtx(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if session.Era != EraSSE {
		t.Fatalf("Era = %q, want %q", session.Era, EraSSE)
	}
	tools, err := client.Tools(testCtx(t))
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "legacy" {
		t.Fatalf("tools = %+v", tools)
	}
	client.Close()
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		code     int
		status   int
		data     any
		contains string
	}{
		{name: "unauthorized", status: http.StatusUnauthorized},
		{name: "not-acceptable", status: http.StatusNotAcceptable},
		{name: "version", code: -32022, data: map[string]any{"supported": []string{"2026-07-28"}}, contains: "2026-07-28"},
		{name: "method", code: -32601},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var request rpcRequest
				_ = json.Unmarshal(body, &request)
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					return
				}
				writeRPCError(w, request.ID, tc.code, "nope", tc.data)
			}))
			defer server.Close()

			client := NewClient(Config{URL: server.URL, Transport: TransportStream, Timeout: 5}, "test", nil)
			_, err := client.Connect(testCtx(t))
			if err == nil {
				t.Fatal("期望连接失败")
			}
			message := HumanizeError(newTestI18n(t), err)
			if tc.contains != "" && !strings.Contains(message, tc.contains) {
				t.Fatalf("错误文案 = %q，应包含 %q", message, tc.contains)
			}
			if strings.Contains(message, "mcp.error.") {
				t.Fatalf("错误文案没有翻译：%q", message)
			}
		})
	}
}
