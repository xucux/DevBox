//go:build visual

package aichat

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/mcpkit"
)

func TestRenderAIChatPages(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID:      "p1",
		Slug:    "deepseek",
		Name:    "DeepSeek",
		Type:    core.AIProtocolOpenAI,
		BaseURL: "https://api.deepseek.com",
		KeyRef:  "deepseek",
		Enabled: true,
		Models:  []core.AIModel{{ID: "deepseek-chat", Name: "DeepSeek Chat", Stream: true, ContextMax: 65536}},
	}}
	cfg.AIChat.Bots = []core.AIBot{{
		ID: "bot_1", Name: "小盒", Avatar: "🤖", Enabled: true,
		ProviderID: "p1", ModelID: "deepseek-chat", Temperature: 0.7,
		Triggers:     []string{core.BotTriggerMention, core.BotTriggerKeyword},
		Keywords:     []string{"帮助", "报错"},
		SystemPrompt: "你是群里的助手，回答简短。",
		ContextTurns: 12, CooldownS: 5, PerMinute: 6, ReplyMaxRunes: 400,
	}}
	cfg.MCP.Servers = []core.MCPServer{{
		ID:          "mcp_1",
		Name:        "本地文件",
		URL:         "http://127.0.0.1:8931/mcp",
		Transport:   "auto",
		TimeoutS:    30,
		Enabled:     true,
		ToolCount:   2,
		Headers:     []core.MCPHeader{{Name: "Authorization"}},
		LastChecked: time.Now(),
		ServerName:  "files",
	}}
	feature := New(Deps{
		I18n: i18n,
		Cfg:  cfg,
		Catalog: catalogWithTools(t, "mcp_1", []mcpkit.Tool{
			{Name: "read_file", Description: "Read a file from disk"},
			{Name: "write_file", Description: "Write a file"},
		}),
		SaveConfig:   func() error { return nil },
		LoadSecret:   func(string, string) ([]byte, error) { return nil, nil },
		StoreSecret:  func(string, string, []byte) error { return nil },
		DeleteSecret: func(string, string) error { return nil },
	})
	feature.loaded = true
	feature.load()
	feature.selID = "p1"
	feature.syncForm()
	feature.tab = tabProviders

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfgUI := ui.Configure(page, app.Config{Title: "aichat", Width: 1180, Height: 760})
	session, err := headless.Open(cfgUI, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("供应商详情") {
		t.Fatal("供应商详情未渲染")
	}

	feature.tab = tabChat
	// 一屏里同时看「用户提问 + 工具调用卡 + 助手正文」，这是 P2 最主要的观感。
	feature.messages = []Message{
		{ID: "m1", Role: roleUser, Content: "帮我读一下 D:////a.txt"},
		{ID: "m2", Role: roleAssistant, Content: "文件里是 hello。", Calls: []ToolActivity{{
			ID: "c1", Name: "read_file", Server: "本地文件",
			Args:    `{"path":"D:////a.txt"}`,
			Text:    "hello",
			State:   CallDone,
			Elapsed: 182 * time.Millisecond,
		}}},
	}
	feature.resetMessageList()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("发送") {
		t.Fatal("聊天页未渲染")
	}
	if !session.HasText("read_file") || !session.HasText("完成 182ms") {
		t.Fatal("工具调用卡未渲染")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 聊天页（含工具调用卡）先落一张：这是 P2 的主场景。
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-chat.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}

	// 工具选择器：搜索框 + 按服务器分组 + 勾选。
	feature.openToolPicker(aiagent.BuildToolset(cfg.MCP.Servers, feature.deps.Catalog))
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("选择工具") || !session.HasText("read_file") {
		t.Fatal("工具选择器未渲染")
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-toolpick.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}
	feature.toolPickOpen = false

	// 调用前确认弹窗。
	feature.toolConfirmOpen = &toolConfirm{
		Call:  aiagent.ToolCall{ID: "c1", Arguments: []byte(`{"path":"D:////a.txt"}`)},
		Tool:  aiagent.MCPTool{Exposed: "mcp__files__read_file", ServerName: "本地文件", Tool: mcpkit.Tool{Name: "read_file"}},
		reply: make(chan bool, 1),
	}
	feature.toolConfirmShown = true
	feature.toolConfirmArgs = `{"path":"D:////a.txt"}`
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("允许一次") {
		t.Fatal("确认弹窗未渲染")
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-toolconfirm.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}
	feature.toolConfirmShown = false
	feature.toolConfirmOpen = nil

	feature.tab = tabMCP
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("服务器详情") {
		t.Fatal("MCP 服务页未渲染")
	}
	if !session.HasText("read_file") {
		t.Fatal("工具清单未渲染")
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-mcp.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}

	feature.tab = tabBots
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"基本信息", "本地试聊", "保存"} {
		if !session.HasText(text) {
			t.Fatalf("机器人页缺少：%s", text)
		}
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-bots.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}

	// 空态：左栏只有 280 宽，长句必须折行、不能横着跑出面板。
	cfg.MCP.Servers = nil
	feature.mcpSelID = ""
	feature.tab = tabMCP
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("还没有 MCP 服务器") {
		t.Fatal("MCP 空态未渲染")
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-mcp-empty.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}

}
