//go:build visual

package notes

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 目检缩略导航的渲染：编辑与预览各截一张到 build/minimap-*.png。
func TestRenderMinimap(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write("long.md", longNote()); err != nil {
		t.Fatal(err)
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{Store: store, I18n: i18n})
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{Theme: &theme, View: feature.View})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "notes", Width: 1080, Height: 680}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(name string) {
		img, err := session.Image()
		if err != nil {
			t.Fatalf("截图失败: %v", err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	// 编辑模式：光标移到开头。
	feature.cur().editor.MoveTo(0, false)
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	save("minimap-edit.png")

	// 预览模式。
	if err := session.ClickLabel(i18n.T("notes.modePreview")); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	save("minimap-preview.png")
}
