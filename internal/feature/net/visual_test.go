//go:build visual

// 端口与路由页的截图巡检：
//
//	go test -tags visual -count=1 ./internal/feature/net -run TestRender -v
//
// 输出到 build/：net-ports.png、net-routes.png。数据来自真机，只用于目检布局。
package net

import (
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// shot 把当前帧写成 PNG。
func shot(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("截图已写入 %s", path)
}

// TestRenderNet 渲染端口表与路由表。
func TestRenderNet(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	theme := kit.Build(kit.ThemeDeepSeek, true)
	feature := New(Deps{I18n: i18n})
	feature.refreshPorts()

	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "net", Width: 1100, Height: 700})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	shot(t, session, "net-ports.png")

	// 端口远多于一屏：表格必须能滚（正 DeltaY 向下）。表格在 ScrollArea 里，
	// 滚动归外层区域，用「这一帧画出的文本」判断可见行是否换了。
	before := session.Texts()
	if err := session.Scroll(gfx.ScrollEvent{X: 550, Y: 400, DeltaY: 240}); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if after := session.Texts(); reflect.DeepEqual(before, after) {
		t.Fatalf("端口表没有滚动（共 %d 行）", len(feature.ports))
	}
	if err := session.Scroll(gfx.ScrollEvent{X: 550, Y: 400, DeltaY: -240}); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	// 切到路由 tab：改 model 后必须显式要求重绘，否则截到的还是上一帧。
	feature.tab = tabRoutes
	feature.refreshRoutes()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "net-routes.png")
}
