package aichat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// openChatSession 渲染聊天页（无网络、无窗口）。
func openChatSession(t *testing.T, f *Feature, height int) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "chat-sessions", Width: 1180, Height: height}), nil, headless.Options{Scale: 1})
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
	return session
}

// 左栏会话列表要画出来；删除当前会话后，那一行消失且落到上一条。
func TestSessionSidebarRendersAndDeletes(t *testing.T) {
	f, _ := sessionTestFeature(t)
	first := f.ensureSession()
	first.Title = "第一条会话"
	f.messages = []Message{{ID: "m1", Role: roleUser, Content: "你好"}}
	f.persistSession()

	f.newSession()
	second := f.sessions[0]
	second.Title = "第二条会话"
	f.messages = []Message{{ID: "m2", Role: roleUser, Content: "再来一句"}}
	f.persistSession()
	if len(f.sessions) != 2 {
		t.Fatalf("应有 2 条会话，实际 %d", len(f.sessions))
	}

	session := openChatSession(t, f, 760)
	if !session.HasText("会话") {
		t.Fatal("左栏标题未渲染")
	}
	for _, title := range []string{"第一条会话", "第二条会话"} {
		if !session.HasText(title) {
			t.Fatalf("会话行未渲染：%q", title)
		}
	}
	// 操作栏挪到底部后，这一行仍要有发送与模式选择。
	if !session.HasText("发送") || !session.HasText("SSE") {
		t.Fatal("底部操作行未渲染")
	}

	f.deleteSession(second.ID)
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(120 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if session.HasText("第二条会话") {
		t.Fatal("删除后该会话行应消失")
	}
	if !session.HasText("第一条会话") {
		t.Fatal("应落到剩下的那条会话")
	}
}
