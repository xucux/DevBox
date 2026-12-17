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

func saveVisual(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Skipf("无离屏渲染器: %v", err)
	}
	file, err := os.Create(filepath.Join(dir, name))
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

func openVisualSession(t *testing.T, f *Feature, width, height int) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(float32(width)).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "aichat-redesign", Width: width, Height: height}), nil, headless.Options{Scale: 1})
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
	return session
}

// 新聊天页基线：用量行、错误卡、模型选择 + 思考强度浮层。
func TestRenderChatRedesign(t *testing.T) {
	f, _ := redesignFeature(t)
	f.providerID, f.modelID = "p1", "chat-high"
	f.syncThinkingDefaults()
	f.ensureSession()
	f.messages = []Message{
		{ID: "u1", Role: roleUser, Content: "你好"},
		{ID: "a1", Role: roleAssistant, Content: "你好！有什么我可以帮你的吗？", Model: "chat-high",
			Reasoning: "先礼貌回应，再问需求。",
			Usage:     &aiagent.TokenUsage{PromptTokens: 101, CompletionTokens: 98, TotalTokens: 199}},
		{ID: "a2", Role: roleAssistant, Content: "错误码: 404", Error: true, ErrorCode: "404",
			ErrorBody: `{"error":"model not found","success":false}`},
	}
	f.resetMessageList()

	session := openVisualSession(t, f, 1180, 760)
	if !session.HasText("调用失败") || !session.HasText("199") {
		t.Fatal("聊天页重构元素未渲染")
	}
	saveVisual(t, session, "aichat-chat-redesign.png")

	if err := session.ClickLabel("Chat High"); err != nil {
		t.Fatalf("打开模型浮层失败: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("思考强度") || !session.HasText("开启思考") {
		t.Fatal("思考强度面板未渲染")
	}
	saveVisual(t, session, "aichat-model-picker.png")
}

// 模型弹窗基线：思考配置 JSON 与示例按钮。
func TestRenderModelThinkingDialog(t *testing.T) {
	f, _ := redesignFeature(t)
	f.tab = tabProviders
	f.selID = "p1"
	f.syncForm()
	f.openModelDialog(0)
	session := openVisualSession(t, f, 1180, 760)
	if !session.HasText("思考配置（JSON）") || !session.HasText("默认开启") {
		t.Fatal("模型思考弹窗未渲染")
	}
	saveVisual(t, session, "aichat-model-thinking.png")
}

// 机器人页基线：分组卡片与示例提示词菜单。
func TestRenderBotsRedesign(t *testing.T) {
	f, _ := redesignFeature(t)
	f.deps.Cfg.AIChat.Bots = []core.AIBot{{
		ID: "bot_1", Name: "小助手", Avatar: "🤖", Enabled: true,
		ProviderID: "p1", ModelID: "chat-high",
		Persona:      "humorous",
		SystemPrompt: aiagent.BotPromptSample(),
		Triggers:     []string{core.BotTriggerMention, core.BotTriggerKeyword},
		Keywords:     []string{"报错", "帮我看看"},
		ContextTurns: 12, CooldownS: 5, PerMinute: 6, ReplyMaxRunes: 400,
	}}
	f.tab = tabBots
	f.botSelID = "bot_1"
	f.syncBotForm()
	session := openVisualSession(t, f, 1180, 900)
	if !session.HasText("基本信息") || !session.HasText("本地试聊") {
		t.Fatal("机器人页未渲染")
	}
	saveVisual(t, session, "aichat-bots-redesign.png")
}
