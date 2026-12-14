package aiagent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

// 模型侧名字必须落在 ^[a-zA-Z0-9_-]{1,64}$，且能从名字反查回工具。
func TestExposeName(t *testing.T) {
	cases := []struct{ slug, tool string }{
		{"files", "read_file"},
		{"我的文件", "读取.文件"},
		{"a", strings.Repeat("very-long-tool-name-", 6)},
		{"server/with:odd.chars", "x"},
	}
	seen := map[string]bool{}
	for _, item := range cases {
		name := exposeName(item.slug, item.tool)
		if len([]rune(name)) > exposedMaxRunes {
			t.Fatalf("名字超过 64 字符: %q (%d)", name, len([]rune(name)))
		}
		for _, r := range name {
			ok := r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
			if !ok {
				t.Fatalf("名字含非法字符 %q: %q", r, name)
			}
		}
		if seen[name] {
			t.Fatalf("不同工具生成了同一个名字: %q", name)
		}
		seen[name] = true
	}
	if name := exposeName("files", "read_file"); name != "mcp__files__read_file" {
		t.Fatalf("常规名字不该变形: %q", name)
	}
}

// 工具集要按 Enabled / ToolAllow / ToolDeny 过滤，并且跳过「目录里没有工具」的服务器。
func TestBuildToolsetFilters(t *testing.T) {
	catalog := OpenCatalog("")
	catalog.store("s1", CatalogEntry{Tools: []mcpkit.Tool{{Name: "read"}, {Name: "write"}}})
	catalog.store("s2", CatalogEntry{Tools: []mcpkit.Tool{{Name: "search"}}})
	catalog.store("s3", CatalogEntry{})

	servers := []core.MCPServer{
		{ID: "s1", Name: "files", URL: "http://x", Enabled: true, ToolDeny: []string{"write"}},
		{ID: "s2", Name: "web", URL: "http://y", Enabled: false},
		{ID: "s3", Name: "empty", URL: "http://z", Enabled: true},
	}
	set := BuildToolset(servers, catalog)
	if set.Len() != 1 {
		t.Fatalf("只应带 http://x 的 read：%+v", set.Tools)
	}
	if _, ok := set.Lookup(set.Tools[0].Exposed); !ok {
		t.Fatal("反查表缺条目")
	}
	if set.Tools[0].ServerID != "s1" || set.Tools[0].Tool.Name != "read" {
		t.Fatalf("过滤结果不对：%+v", set.Tools[0])
	}

	// 白名单优先：ToolAllow 非空时只带白名单里的。
	servers[0].ToolAllow = []string{"write"}
	set = BuildToolset(servers, catalog)
	if set.Len() != 1 || set.Tools[0].Tool.Name != "write" {
		t.Fatalf("白名单没生效：%+v", set.Tools)
	}
}

// 工具数量多时不能挤爆上下文：Defs 只带名字/描述/schema，且 schema 里的 $schema 要剥掉。
func TestToolsetDefsShape(t *testing.T) {
	catalog := OpenCatalog("")
	catalog.store("s1", CatalogEntry{Tools: []mcpkit.Tool{{
		Name:        "read",
		Description: "Read a file",
		InputSchema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"path":{"type":"string"}}}`),
	}}})
	set := BuildToolset([]core.MCPServer{{ID: "s1", Name: "files", URL: "http://x", Enabled: true}}, catalog)
	defs := set.Defs()
	if len(defs) != 1 {
		t.Fatalf("defs = %d", len(defs))
	}
	if strings.Contains(string(defs[0].Schema), "$schema") {
		t.Fatalf("$schema 应被剥掉：%s", defs[0].Schema)
	}
	if !strings.Contains(defs[0].Description, "files") {
		t.Fatalf("描述应带上服务器名便于模型区分：%q", defs[0].Description)
	}
}

// 结果转文本：图片只留占位、结构化内容压成 JSON、超长截断并标注。
func TestResultText(t *testing.T) {
	result := mcpkit.CallResult{
		Content: []mcpkit.ContentBlock{
			{Type: "text", Text: "hello"},
			{Type: "image", MIMEType: "image/png", Data: strings.Repeat("A", 4096)},
			{Type: "resource", Resource: &mcpkit.ResourceRef{URI: "file:///a.txt", Text: "inner"}},
		},
		Structured: json.RawMessage(`{"a": 1}`),
	}
	text := ResultText(result, 0)
	if !strings.Contains(text, "hello") || !strings.Contains(text, "[图片 image/png 4 KB]") {
		t.Fatalf("文本/图片块转换不对：%q", text)
	}
	if !strings.Contains(text, "file:///a.txt") || !strings.Contains(text, `{"a":1}`) {
		t.Fatalf("资源/结构化内容没带上：%q", text)
	}

	long := mcpkit.CallResult{Content: []mcpkit.ContentBlock{{Type: "text", Text: strings.Repeat("x", 500)}}}
	truncated := ResultText(long, 100)
	if !strings.Contains(truncated, "已截断") || !strings.Contains(truncated, "500") {
		t.Fatalf("截断标注缺失：%q", truncated)
	}
	if got := ResultText(mcpkit.CallResult{}, 0); got == "" {
		t.Fatal("空结果也要给模型一句话")
	}
}
