package mcpkit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestDetectModernErrorDoesNotDowngrade 现代服务器用可识别的 JSON-RPC 错误拒绝探测时，
// 不该直接当成老 SSE 服务器：同一条 URL 上改走握手代（Streamable HTTP 的另一代）。
func TestDetectModernErrorDoesNotDowngrade(t *testing.T) {
	var getCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			getCount.Add(1)
			http.Error(w, "should not be reached", http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var request rpcRequest
		_ = json.Unmarshal(body, &request)
		switch request.Method {
		case "server/discover":
			w.WriteHeader(http.StatusBadRequest)
			writeRPCError(w, request.ID, -32022, "unsupported protocol version",
				map[string]any{"supported": []string{"2025-11-25"}})
		case "initialize":
			writeJSON(w, request.ID, map[string]any{
				"protocolVersion": versionHandshake,
				"serverInfo":      map[string]string{"name": "hc", "version": "1"},
			})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer server.Close()

	client := NewClient(Config{URL: server.URL, Transport: TransportAuto, Timeout: 5}, "test", nil)
	session, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if session.Era != EraHandshake {
		t.Fatalf("Era = %q, want handshake（不该降级成旧版 SSE）", session.Era)
	}
	if getCount.Load() != 0 {
		t.Fatalf("探测过程中发起了 %d 次 GET，说明错误地试了旧版 SSE", getCount.Load())
	}
}

// TestDetectUpgradesModernVersion 服务器报 -32022 并列出更新的现代版本时，换版本重试。
func TestDetectUpgradesModernVersion(t *testing.T) {
	const newer = "2026-09-01"
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		body, _ := io.ReadAll(r.Body)
		var request rpcRequest
		_ = json.Unmarshal(body, &request)
		if got := r.Header.Get(headerProtocol); got != newer {
			w.WriteHeader(http.StatusBadRequest)
			writeRPCError(w, request.ID, -32022, "unsupported protocol version",
				map[string]any{"supported": []string{newer}})
			return
		}
		writeJSON(w, request.ID, map[string]any{
			"supportedVersions": []string{newer},
			"_meta": map[string]any{
				"io.modelcontextprotocol/serverInfo": map[string]string{"name": "newer", "version": "2"},
			},
		})
	}))
	defer server.Close()

	client := NewClient(Config{URL: server.URL, Transport: TransportAuto, Timeout: 5}, "test", nil)
	session, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if session.Era != EraModern || session.ProtocolVersion != newer {
		t.Fatalf("session = %+v, want modern/%s", session, newer)
	}
	if posts.Load() != 2 {
		t.Fatalf("探测次数 = %d, want 2（先失败后换版本）", posts.Load())
	}
}

func TestPickVersions(t *testing.T) {
	if got := pickModern([]string{"2025-06-18", "2026-07-28", "2026-09-01"}); got != "2026-07-28" {
		t.Fatalf("pickModern = %q", got)
	}
	if got := pickModern([]string{"2025-06-18"}); got != "" {
		t.Fatalf("没有现代版本时应返回空: %q", got)
	}
	if got := pickLegacy([]string{"2025-03-26", "2025-11-25", "2026-07-28"}); got != "2025-11-25" {
		t.Fatalf("pickLegacy = %q", got)
	}
}
