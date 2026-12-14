package aichat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/mcpkit"
)

// parseMCPServersJSON 要能吃 Claude Desktop / Cursor 的 mcpServers 片段，
// 同时把 stdio（带 command）条目挡在外面——本程序没有 stdio 传输。
func TestParseMCPServersJSON(t *testing.T) {
	text := `{"mcpServers":{
		"files":{"url":"http://127.0.0.1:8931/mcp","headers":{"Authorization":"Bearer abc"},"timeout":60},
		"remote":{"serverUrl":"https://example.com/mcp","type":"sse"},
		"local":{"command":"npx","args":["-y","some-server"]},
		"broken":{"args":[]}
	}}`
	servers, skipped, err := parseMCPServersJSON(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 2 {
		t.Fatalf("可导入 %d 个，want 2：%+v", len(servers), servers)
	}
	if skipped != 2 {
		t.Fatalf("跳过 %d 个，want 2（stdio + 无地址）", skipped)
	}
	// 名字按字典序稳定输出，界面顺序才不会每次导入都变。
	if servers[0].Name != "files" || servers[1].Name != "remote" {
		t.Fatalf("导入顺序不稳：%q, %q", servers[0].Name, servers[1].Name)
	}
	if servers[0].Headers[0].Name != "Authorization" {
		t.Fatalf("请求头丢了：%+v", servers[0].Headers)
	}
	if servers[1].Transport != "sse" || servers[1].URL != "https://example.com/mcp" {
		t.Fatalf("serverUrl/type 没映射上：%+v", servers[1])
	}
}

func TestParseMCPServersJSONRejectsGarbage(t *testing.T) {
	if _, _, err := parseMCPServersJSON("  "); err == nil {
		t.Fatal("空内容应当报错")
	}
	if _, _, err := parseMCPServersJSON("not json"); err == nil {
		t.Fatal("非 JSON 应当报错")
	}
	// 一层「名字 → 配置」的裸对象也认。
	servers, skipped, err := parseMCPServersJSON(`{"a":{"url":"http://x/mcp"}}`)
	if err != nil || len(servers) != 1 || skipped != 0 {
		t.Fatalf("裸对象解析失败: %v %d %d", err, len(servers), skipped)
	}
}

func TestFilterMCPTools(t *testing.T) {
	tools := []mcpToolRow{
		{Name: "read_file", Description: "Read a file from disk"},
		{Name: "write_file", Description: "Write a file"},
		{Name: "get_weather", Description: "Weather lookup"},
	}
	filtered, idx := filterMCPTools(tools, "FILE")
	if len(filtered) != 2 || idx[0] != 0 || idx[1] != 1 {
		t.Fatalf("大小写无关的名字匹配失败: %+v %v", filtered, idx)
	}
	filtered, idx = filterMCPTools(tools, "read disk")
	if len(filtered) != 1 || idx[0] != 0 {
		t.Fatalf("多关键词应全部命中（名字+描述一起搜）: %+v %v", filtered, idx)
	}
	if filtered, _ := filterMCPTools(tools, "nothing"); len(filtered) != 0 {
		t.Fatal("无匹配时应返回空")
	}
	if filtered, idx := filterMCPTools(tools, ""); len(filtered) != 3 || idx[2] != 2 {
		t.Fatal("空查询应返回全部且下标对齐")
	}
}

func TestDenyFromTools(t *testing.T) {
	deny := denyFromTools([]mcpToolRow{
		{Name: "a", Enabled: true},
		{Name: "b", Enabled: false},
		{Name: "c", Enabled: false},
	})
	if len(deny) != 2 || deny[0] != "b" || deny[1] != "c" {
		t.Fatalf("未勾选的工具应进 ToolDeny: %v", deny)
	}
	if got := denyFromTools(nil); got != nil {
		t.Fatalf("全选时 ToolDeny 应为空（= 全量），实际 %v", got)
	}
}

// 凭据头：界面上是打码占位，落盘只能是空值 + 密钥链里的真值。
func TestResolveMCPHeadersKeepsSecretsOutOfConfig(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{}
	feature := New(Deps{
		I18n: i18n,
		Cfg:  core.Default(),
		StoreSecret: func(_, account string, secret []byte) error {
			stored[account] = string(secret)
			return nil
		},
		LoadSecret: func(_, account string) ([]byte, error) {
			if value, ok := stored[account]; ok {
				return []byte(value), nil
			}
			return nil, nil
		},
	})

	headers := feature.resolveMCPHeaders("http://127.0.0.1:8931/mcp",
		"Authorization: Bearer abc123\nX-Trace: on")
	if len(headers) != 2 {
		t.Fatalf("头数量不对：%+v", headers)
	}
	if headers[0].Name != "Authorization" || headers[0].Value != "" {
		t.Fatalf("凭据头的明文不许进配置：%+v", headers[0])
	}
	if stored[core.MCPHeaderSecretAccount("http://127.0.0.1:8931/mcp", "Authorization")] != "Bearer abc123" {
		t.Fatalf("凭据没写进密钥链：%v", stored)
	}
	if headers[1].Value != "on" {
		t.Fatalf("普通头应原样保留：%+v", headers[1])
	}

	// 回填：凭据头显示打码，再保存时从密钥链取回真值（不覆盖成空）。
	text := formatMCPHeaderLines(headers)
	if !strings.Contains(text, mcpMaskedValue) {
		t.Fatalf("回填应显示打码占位：%q", text)
	}
	again := feature.resolveMCPHeaders("http://127.0.0.1:8931/mcp", text)
	if again[0].Value != "" {
		t.Fatalf("再保存时配置里仍应是空值：%+v", again[0])
	}
	if stored[core.MCPHeaderSecretAccount("http://127.0.0.1:8931/mcp", "Authorization")] != "Bearer abc123" {
		t.Fatal("再保存不应清掉已存凭据")
	}
}

// catalogWithTools 写一份工具目录文件再打开它：既测 OpenCatalog 的解析，
// 也让上层用例不必真的起一个 MCP server。
func catalogWithTools(t *testing.T, serverID string, tools []mcpkit.Tool) *aiagent.Catalog {
	t.Helper()
	path := filepath.Join(t.TempDir(), "catalog.json")
	payload := map[string]any{
		"version": 1,
		"servers": map[string]any{
			serverID: map[string]any{"fetchedAt": time.Now(), "tools": tools},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return aiagent.OpenCatalog(path)
}

// 工具口径：ToolDeny 是唯一真相，目录里的工具据此反推勾选状态。
func TestToolsForFormUsesDenyList(t *testing.T) {
	catalog := catalogWithTools(t, "srv_1", []mcpkit.Tool{{Name: "a"}, {Name: "b"}})
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n, Cfg: core.Default(), Catalog: catalog})
	rows := feature.toolsForForm(core.MCPServer{ID: "srv_1", ToolDeny: []string{"b"}})
	if len(rows) != 2 {
		t.Fatalf("工具数不对：%+v", rows)
	}
	if !rows[0].Enabled || rows[1].Enabled {
		t.Fatalf("ToolDeny 反推勾选失败：%+v", rows)
	}
	// 目录里没有的服务器不该凭空长出工具。
	if rows := feature.toolsForForm(core.MCPServer{ID: "nope"}); len(rows) != 0 {
		t.Fatalf("未知服务器不该有工具：%+v", rows)
	}
}
