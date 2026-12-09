//go:build visual

package recommend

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

func TestRenderRecommendPage(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	feature := New(Deps{I18n: i18n, CacheDir: t.TempDir(), Cfg: cfg, SaveConfig: func() error { return nil }})
	feature.loaded = true
	feature.load()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1040).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfgUI := ui.Configure(page, app.Config{Title: "recommend", Width: 1040, Height: 700})
	session, err := headless.Open(cfgUI, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// 首屏只声明可见范围，断言用排在最前面的条目；列表变长后原锚点会落到首屏之外。
	if !session.HasText("Motty") {
		t.Error("recommended software not rendered")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "recommend.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
}
