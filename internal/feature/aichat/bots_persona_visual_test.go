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
)

// 机器人详情的视觉基线：上下文 500 条、冷却不限、角色性格与示例提示词都要在同一屏里。
func TestRenderBotPersonaSettings(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "deepseek", Name: "DeepSeek", Type: core.AIProtocolOpenAI,
		BaseURL: "https://api.deepseek.com", KeyRef: "deepseek", Enabled: true,
		Models: []core.AIModel{{ID: "deepseek-chat", Name: "DeepSeek Chat", Stream: true}},
	}}
	cfg.AIChat.Bots = []core.AIBot{{
		ID: "bot_1", Name: "小盒", Avatar: "🦊", Enabled: true,
		ProviderID: "p1", ModelID: "deepseek-chat", Temperature: 0.7,
		Persona:      aiagent.PersonaHumorous,
		SystemPrompt: aiagent.BotPromptSample(),
		Triggers:     []string{core.BotTriggerMention, core.BotTriggerKeyword},
		Keywords:     []string{"报错", "帮助"},
		ContextTurns: 500, CooldownS: 0, PerMinute: 20, ReplyMaxRunes: 400,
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
	f.tab = tabBots
	f.botSelID = "bot_1"
	f.syncBotForm()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "bot-persona", Width: 1180, Height: 760}), nil, headless.Options{Scale: 1})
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
	if !session.HasText("角色性格") || !session.HasText("填入示例") {
		t.Fatal("角色性格或示例提示词入口未渲染")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "aichat-bot-persona.png"))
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
