package aiagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
)

// writeFile 是测试里写一个小文件的小工具。
func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

// stubModernServer 是一个最小的 2026-07-28 服务器：够 client 走完 server/discover + tools/list。
func stubModernServer(t *testing.T) *httptest.Server {
	t.Helper()
	const version = "2026-07-28"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		if got := r.Header.Get("MCP-Protocol-Version"); got != version {
			t.Errorf("MCP-Protocol-Version = %q", got)
		}
		reply := func(result any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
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
				{"name": "write_file", "description": "Write a file"},
				{"name": "read_file", "description": "Read a file"},
			}})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": request.ID,
				"error": map[string]any{"code": -32601, "message": "nope"},
			})
		}
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

// Refresh 要能拉全工具并落盘；重开目录还在，Forget 能清掉。
func TestCatalogRefreshAndPersist(t *testing.T) {
	server := stubModernServer(t)
	path := filepath.Join(t.TempDir(), "mcp", "catalog.json")
	catalog := OpenCatalog(path)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entry, err := catalog.Refresh(ctx, core.MCPServer{ID: "s1", URL: server.URL, Transport: "auto", TimeoutS: 5}, nil, "test")
	if err != nil {
		t.Fatalf("刷新失败: %v", err)
	}
	if len(entry.Tools) != 2 || entry.Tools[0].Name != "read_file" {
		t.Fatalf("工具应拉全并按名字排序: %+v", entry.Tools)
	}
	if entry.ServerName != "stub" || entry.Protocol != "modern" {
		t.Fatalf("会话信息没记下来: %+v", entry)
	}

	reopened := OpenCatalog(path)
	if got := reopened.Count("s1"); got != 2 {
		t.Fatalf("重开目录后工具数 = %d, want 2", got)
	}

	reopened.Forget("s1")
	if got := OpenCatalog(path).Count("s1"); got != 0 {
		t.Fatalf("Forget 后仍读到 %d 个工具", got)
	}
}

// 连不上也要记一条错误：界面要显示原因，而且不该让下次重试才发现它坏了。
func TestCatalogRefreshRecordsFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	catalog := OpenCatalog(path)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 127.0.0.1:1 基本必然拒绝连接；不同系统下也可能是超时，但一定是 error。
	_, err := catalog.Refresh(ctx, core.MCPServer{ID: "bad", URL: "http://127.0.0.1:1/mcp", TimeoutS: 5}, nil, "test")
	if err == nil {
		t.Fatal("连不上应当返回错误")
	}
	entry, ok := OpenCatalog(path).Entry("bad")
	if !ok {
		t.Fatal("失败结论也要落盘")
	}
	if strings.TrimSpace(entry.Error) == "" {
		t.Fatalf("失败原因没记下来: %+v", entry)
	}
	if len(entry.Tools) != 0 {
		t.Fatalf("失败时不该有工具: %+v", entry.Tools)
	}
}

// 损坏的目录文件按空目录处理（它是缓存，不是真相）。
func TestOpenCatalogToleratesBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := writeFile(path, "{ not json"); err != nil {
		t.Fatal(err)
	}
	catalog := OpenCatalog(path)
	if catalog.Count("anything") != 0 {
		t.Fatal("损坏文件应视为空目录")
	}
}
