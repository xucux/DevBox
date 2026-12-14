package aichat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 密钥输入框默认打码，切到「显示明文」后画出来的是原文。
//
// 单测 TestProviderKeyVisibilityKeepsText 只证明状态没丢；这条看真正画出来的
// 文字，守的是「Secure 每帧按 keyVisible 重设」这条路径——若把 Secure 写成
// 声明期的一次性选项，打码不会跟着切换。
func TestProviderKeySecureHidesText(t *testing.T) {
	f := newProviderTestFeature(t)
	f.tab = tabProviders
	f.setKeyText("sk-plain-123")

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "provider-key", Width: 1180, Height: 760}), nil, headless.Options{Scale: 1})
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
	if session.HasText("sk-plain-123") {
		t.Fatal("默认应打码，不该画出明文")
	}

	f.toggleKeyVisible()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("sk-plain-123") {
		t.Fatal("切到显示明文后应画出原文")
	}
}
