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
)

// 一屏里同时出现「折叠态」与「展开态」的思考块，作为这条需求的视觉基线。
func TestRenderChatReasoning(t *testing.T) {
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
		Models:  []core.AIModel{{ID: "deepseek-reasoner", Name: "DeepSeek Reasoner", Stream: true}},
	}}
	f := New(Deps{
		I18n:         i18n,
		Cfg:          cfg,
		SaveConfig:   func() error { return nil },
		LoadSecret:   func(string, string) ([]byte, error) { return nil, nil },
		StoreSecret:  func(string, string, []byte) error { return nil },
		DeleteSecret: func(string, string) error { return nil },
	})
	f.loaded = true
	f.load()
	f.tab = tabChat
	f.messages = []Message{
		{ID: "m1", Role: roleUser, Content: "用一句话解释闭包，并给个 Go 例子。"},
		{ID: "m2", Role: roleAssistant,
			Reasoning: "用户要两件事：一句话定义 + Go 例子。定义要短，例子要能直接跑。",
			Content:   "闭包是「函数 + 它捕获的外部变量」的整体。\n\n```go\nfunc counter() func() int {\n\tn := 0\n\treturn func() int { n++; return n }\n}\n```"},
		{ID: "m3", Role: roleAssistant,
			Reasoning: "先确认「捕获」是引用而不是拷贝；再补一句常见误区：循环变量在 1.22 前后行为不同，别把旧结论当通用规则。",
			Content:   "补充一句：《Go 1.22 起 for 循环变量每轮独立，之前共享同一个变量》——这是闭包最常见的踩坑点。"},
	}
	// 第三条展开，第一条收起：一屏同时看到两种状态。
	f.reasonOpen["m3"] = true
	f.resetMessageList()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "chat-reasoning", Width: 1180, Height: 760}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("思考过程") {
		t.Fatal("思考折叠头未渲染")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "aichat-reasoning.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
