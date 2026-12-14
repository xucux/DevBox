// MCP 测试台目检用到的本地假服务器。
//
// 为什么这里另写一份：协议层的用例搬到 internal/mcpkit 后，那边的 fixture 是
// 包内 `_test.go`（未导出），跨包用不了；为了目检把 fixture 导出一个「只在测试里有意义」的 API
// 更脏，所以这里做一个最小实现——只要能吐出工具列表与一次调用结果即可。
package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/xucux/devbox/internal/mcpkit"
)

// stubLog 收集 transport 日志（可能在别的 goroutine 写）。
type stubLog struct {
	mu      sync.Mutex
	entries []mcpkit.LogEntry
}

func (s *stubLog) add(entry mcpkit.LogEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, entry)
}

// stubModernServer 是一个 2026-07-28 风格的服务器：server/discover + tools/list + tools/call。
func stubModernServer(t *testing.T, sink *stubLog) *httptest.Server {
	t.Helper()
	const version = "2026-07-28"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if got := r.Header.Get("MCP-Protocol-Version"); got != version {
			t.Errorf("MCP-Protocol-Version = %q, want %q", got, version)
		}
		reply := func(result any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      request.ID,
				"result":  result,
			})
		}
		switch request.Method {
		case "server/discover":
			reply(map[string]any{
				"supportedVersions": []string{version},
				"capabilities":      map[string]any{"tools": map[string]any{}},
				"_meta": map[string]any{
					"io.modelcontextprotocol/serverInfo": map[string]string{"name": "stub", "version": "1.0.0"},
				},
			})
		case "tools/list":
			reply(map[string]any{"tools": []map[string]any{
				{
					"name":        "echo",
					"description": "Echo the text",
					"inputSchema": map[string]any{
						"type":       "object",
						"properties": map[string]any{"text": map[string]any{"type": "string"}},
						"required":   []string{"text"},
					},
				},
				{
					"name":        "now",
					"description": "Current time",
					"inputSchema": map[string]any{"type": "object"},
				},
			}})
		case "tools/call":
			// 流式响应：先一条通知，后本次结果，然后关流。
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progress\":1}}\n\n")
			result, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "hello"}}})
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", string(request.ID), string(result))
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      request.ID,
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
		}
	})
	return httptest.NewServer(handler)
}

// stubHandshakeServer 是一个 2025 风格的服务器：server/discover 404，initialize 下发 session。
//
// 目检只需要一个「连得上」的 2025 server，这里不复刻完整协议细节。
func stubHandshakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if request.Method == "server/discover" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if request.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "stub-session")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      request.ID,
				"result": map[string]any{
					"protocolVersion": "2025-06-18",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]string{"name": "stub-handshake", "version": "0.9.0"},
				},
			})
			return
		}
		if request.Method == "tools/list" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      request.ID,
				"result": map[string]any{"tools": []map[string]any{{
					"name":        "echo",
					"description": "Echo the text",
					"inputSchema": map[string]any{"type": "object"},
				}}},
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      request.ID,
			"result":  map[string]any{},
		})
	})
	return httptest.NewServer(handler)
}
