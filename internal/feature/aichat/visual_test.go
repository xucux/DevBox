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
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("发送") {
		t.Fatal("聊天页未渲染")
	}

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

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "aichat-mcp.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
}
