package aichat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 思考内容默认折叠：头行（「思考过程」）画出来，正文先不渲染；点一下才展开。
//
// 双击语义之外的坑在这条里：折叠行是 Row + HitWith，不是 Button，
// 点不开就说明 Hit 没挂上（或 Clicked 被存到下一帧才读）。
func TestChatReasoningFoldedByDefault(t *testing.T) {
	f := newProviderTestFeature(t)
	f.tab = tabChat
	f.messages = []Message{{
		ID: "m2", Role: roleAssistant,
		Content:   "这是答案。",
		Reasoning: "先拆需求，再给结论。",
	}}
	f.resetMessageList()

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "chat-reasoning", Width: 1180, Height: 760}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("思考过程") {
		t.Fatal("折叠头应默认显示")
	}
	if f.mdStates["m2.reason"] != nil {
		t.Fatal("默认折叠时不该渲染思考正文")
	}

	if err := session.ClickLabel("思考过程"); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !f.reasonOpen["m2"] {
		t.Fatal("点击头行应展开思考内容")
	}
	state := f.mdStates["m2.reason"]
	if state == nil {
		t.Fatal("展开后应渲染思考正文")
	}
	if state.Source != "先拆需求，再给结论。" {
		t.Fatalf("思考正文 = %q", state.Source)
	}
}

// 思考内容只用于展示：发给模型的历史里只有正文。
func TestChatMessagesExcludeReasoning(t *testing.T) {
	out := chatMessages([]Message{{ID: "m", Role: roleAssistant, Content: "正文", Reasoning: "内部推理"}})
	if len(out) != 1 || out[0].Content != "正文" {
		t.Fatalf("历史消息不该带思考: %+v", out)
	}
}
