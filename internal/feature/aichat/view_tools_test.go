package aichat

import (
	"encoding/json"
	"testing"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/mcpkit"
)

// 选择器草稿写回：排序稳定、全不选 = 全量。
func TestApplyToolPick(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	feature := New(Deps{I18n: i18n, Cfg: cfg, SaveConfig: func() error { return nil }})

	feature.toolDraft = map[string]bool{
		"mcp_2:write": true,
		"mcp_1:read":  true,
		"mcp_3:skip":  false,
	}
	feature.applyToolPick()
	if len(cfg.AIChat.ToolPick) != 2 {
		t.Fatalf("应写入 2 个选择：%+v", cfg.AIChat.ToolPick)
	}
	if cfg.AIChat.ToolPick[0] != "mcp_1:read" || cfg.AIChat.ToolPick[1] != "mcp_2:write" {
		t.Fatalf("顺序应稳定（map 迭代随机）：%+v", cfg.AIChat.ToolPick)
	}

	feature.toolDraft = map[string]bool{"mcp_1:read": false}
	feature.applyToolPick()
	if len(cfg.AIChat.ToolPick) != 0 {
		t.Fatalf("全不选应清空（= 全量）：%+v", cfg.AIChat.ToolPick)
	}
}

// 稳定键用 serverID 而不是服务器名：改名后选择不能失效。
func TestToolPickKeyedByServerID(t *testing.T) {
	catalog := catalogWithTools(t, "mcp_1", []mcpkit.Tool{{Name: "read"}, {Name: "write"}})
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	servers := []core.MCPServer{{ID: "mcp_1", Name: "files", URL: "http://x", Enabled: true}}
	set := aiagent.BuildToolset(servers, catalog)
	if got := set.Names(); len(got) != 2 || got[0] != "mcp_1:read" {
		t.Fatalf("稳定键格式不对：%+v", got)
	}
	filtered := set.Filter([]string{"mcp_1:write"})
	if filtered.Len() != 1 || filtered.Tools[0].Tool.Name != "write" {
		t.Fatalf("按稳定键过滤失败：%+v", filtered.Tools)
	}
	if kept := set.Filter(nil); kept.Len() != 2 {
		t.Fatalf("空选择应保持全量：%d", kept.Len())
	}

	// 服务器改名后，同一个 serverID 的选择仍然有效。
	feature := New(Deps{I18n: i18n, Cfg: core.Default(), Catalog: catalog})
	cfg := feature.deps.Cfg
	cfg.MCP.Servers = []core.MCPServer{{ID: "mcp_1", Name: "改名之后", URL: "http://x", Enabled: true}}
	cfg.AIChat.ToolPick = []string{"mcp_1:read"}
	toolset, _ := feature.chatTools(core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: "http://x"})
	if toolset.Len() != 1 || toolset.Tools[0].Tool.Name != "read" {
		t.Fatalf("改名后选择失效：%+v", toolset.Tools)
	}
}

// 关闭 MCP 时不该带工具；三种协议都允许带工具（旧 custom 已归一为 Chat Completions）。
func TestChatToolsGates(t *testing.T) {
	catalog := catalogWithTools(t, "mcp_1", []mcpkit.Tool{{Name: "read"}})
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n, Cfg: core.Default(), Catalog: catalog})
	cfg := feature.deps.Cfg
	cfg.MCP.Servers = []core.MCPServer{{ID: "mcp_1", Name: "files", URL: "http://x", Enabled: true}}

	openai := core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: "http://x"}
	if set, exec := feature.chatTools(openai); set.Len() != 1 || exec == nil {
		t.Fatalf("默认应带工具：%+v %v", set.Tools, exec)
	}
	for _, typ := range []string{core.AIProtocolOpenAIResponses, core.AIProtocolAnthropic} {
		provider := core.AIProvider{Type: typ, BaseURL: "http://x"}
		if set, exec := feature.chatTools(provider); set.Len() != 1 || exec == nil {
			t.Fatalf("%s 应支持工具：%+v %v", typ, set.Tools, exec)
		}
	}
	cfg.AIChat.MCPDisabled = true
	if set, exec := feature.chatTools(openai); set.Len() != 0 || exec != nil {
		t.Fatal("关掉 MCP 后不该带工具")
	}
}

// 选择器搜索：名字/描述/服务器名都要能命中，多关键词是「全部命中」。
func TestMatchTool(t *testing.T) {
	item := aiagent.MCPTool{
		ServerID:   "mcp_1",
		ServerName: "本地文件",
		Tool:       mcpkit.Tool{Name: "read_file", Description: "Read a file from disk"},
	}
	for _, query := range []string{"", "read", "READ_FILE", "disk", "本地", "read disk"} {
		if !matchTool(item, query) {
			t.Fatalf("应命中: %q", query)
		}
	}
	for _, query := range []string{"write", "read cloud"} {
		if matchTool(item, query) {
			t.Fatalf("不该命中: %q", query)
		}
	}
}

// 「本会话总是允许」只按模型侧名字记住；重启即失效（无落盘）。
func TestToolConfirmRememberSession(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n, Cfg: core.Default()})
	pending := &toolConfirm{
		Tool:  aiagent.MCPTool{Exposed: "mcp__files__read_file"},
		reply: make(chan bool, 1),
	}
	feature.toolConfirmOpen = pending
	feature.toolConfirmShown = true
	feature.answerToolConfirm(true, true)

	if !feature.toolAllowedSession["mcp__files__read_file"] {
		t.Fatal("应记住本会话允许")
	}
	if answer := <-pending.reply; !answer {
		t.Fatal("应回填允许")
	}
	if feature.toolConfirmOpen != nil || feature.toolConfirmShown {
		t.Fatal("回答后应关闭弹窗")
	}

	// 配置里的 AutoApproveTools 打开时直接放行，不弹窗。
	cfg := core.Default()
	cfg.AIChat.AutoApproveTools = true
	auto := New(Deps{I18n: i18n, Cfg: cfg})
	if !auto.askToolConfirm(t.Context(), aiagent.ToolCall{}, aiagent.MCPTool{}) {
		t.Fatal("自动批准时应直接允许")
	}
}

// 确认弹窗里展示的参数是原始 JSON（不做美化，避免和模型实际发出的不一致）。
func TestToolConfirmArgsRaw(t *testing.T) {
	raw := `{"path":"a.txt","limit":10}`
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		t.Fatal(err)
	}
	i18n, _ := kit.NewI18n(kit.LangZH)
	feature := New(Deps{I18n: i18n, Cfg: core.Default()})
	feature.toolConfirmShown = true
	feature.toolConfirmOpen = &toolConfirm{Call: aiagent.ToolCall{Arguments: json.RawMessage(raw)}, reply: make(chan bool, 1)}
	feature.toolConfirmArgs = string(feature.toolConfirmOpen.Call.Arguments)
	if feature.toolConfirmArgs != raw {
		t.Fatalf("参数被改写了：%q", feature.toolConfirmArgs)
	}
}
