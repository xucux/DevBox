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

// 会话记录的视觉基线：左栏三条会话（含删除按钮）+ 底部一行「选择栏 + 发送」。
func TestRenderChatSessions(t *testing.T) {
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
	f := New(Deps{
		I18n:       i18n,
		Cfg:        cfg,
		SaveConfig: func() error { return nil },
		Paths:      core.Paths{Root: t.TempDir()},
	})
	f.loaded = true
	f.load()
	f.tab = tabChat

	// 三段会话，最近的在最前并被激活。
	f.sessions = []*ChatSession{
		{ID: "s1", Title: "Go 泛型什么时候用", UpdatedAt: time.Now().Add(-1 * time.Minute)},
		{ID: "s2", Title: "把这段 SQL 改成窗口函数", UpdatedAt: time.Now().Add(-2 * time.Hour)},
		{ID: "s3", Title: "局域网聊天为什么连不上", UpdatedAt: time.Now().Add(-26 * time.Hour)},
	}
	f.sessionID = "s1"
	f.messages = []Message{
		{ID: "m1", Role: roleUser, Content: "Go 泛型什么时候用比较合适？", At: time.Now()},
		{ID: "m2", Role: roleAssistant, Content: "容器类工具优先：写一次能给多种类型用的集合、缓存、管道时值得上泛型；\n只服务一种类型、或者逻辑里大量类型断言时，不如直接写具体类型。", At: time.Now()},
	}
	f.resetMessageList()
	f.resetSessionList()
	// 让激活的会话里也带上这两条消息，左栏条数才是真实的。
	f.persistSession()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "chat-sessions", Width: 1180, Height: 760}), nil, headless.Options{Scale: 1})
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
	if !session.HasText("会话") || !session.HasText("Go 泛型什么时候用") {
		t.Fatal("会话栏未渲染")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "aichat-sessions.png"))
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
