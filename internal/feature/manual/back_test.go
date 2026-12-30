package manual

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 速查手册收进工具箱后，页内提供「返回工具箱」入口；点它触发装配层注入的 Back。
func TestBackToToolsButton(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	backed := 0
	f := New(Deps{
		I18n:       i18n,
		DataDir:    t.TempDir(),
		Cfg:        core.Default(),
		SaveConfig: func() error { return nil },
		Back:       func() { backed++ },
	})
	theme := kit.Build(kit.ThemeMono, false)
	page := ui.NewPage(ui.PageConfig{Theme: &theme, View: func(c ui.C) {
		ui.Column(c).Fill().Children(func() { f.View(c) })
	}})
	cfg := ui.Configure(page, app.Config{Title: "manual", Width: 1040, Height: 660})
	s, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	if err := s.ClickLabel("返回工具箱"); err != nil {
		t.Fatalf("找不到返回工具箱按钮: %v", err)
	}
	if backed != 1 {
		t.Fatalf("返回按钮应触发 Back 回调，得到 %d 次", backed)
	}
}
