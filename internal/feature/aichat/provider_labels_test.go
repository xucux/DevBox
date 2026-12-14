package aichat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 供应商详情的每个输入框都要有画出来的标题。
//
// Viva 的 TextField/TextArea 的 Label 只进无障碍树、不画在界面上；只传 placeholder
// 时，输入框一填就没有任何可辨识的文字——「备注 / 请求头 / 额外请求体」三个框
// 曾经就是这样，用户只能靠猜（见 fixdoc/2026-12-14-供应商输入框缺少标题.md）。
func TestProviderFieldsHaveVisibleLabels(t *testing.T) {
	f := newProviderTestFeature(t)
	f.tab = tabProviders

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "provider-labels", Width: 1180, Height: 900}), nil, headless.Options{Scale: 1})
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

	for _, label := range []string{
		"显示名称", "标识（slug）", "Base URL", "API Key",
		"备注", "附加请求头（JSON）", "附加请求体（JSON）",
	} {
		if !session.HasText(label) {
			t.Fatalf("输入框缺少可见标题：%q", label)
		}
	}
}
