//go:build visual

// 头像编辑弹窗与预设选择弹窗目检：
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderAvatarEditor -v
package lanchat

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

func renderAvatarDialog(t *testing.T, name string, dark bool, view func(ui.C)) {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, dark)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().FillHeight().Background(c.Theme().Background).Children(func() {})
			view(c)
		},
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: name, Width: 900, Height: 600})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	defer session.Close()
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	shot(t, session, name)
}

func TestRenderAvatarEditor(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	src := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x * 255 / 640), G: uint8(y * 255 / 480), B: 160, A: 255})
		}
	}
	feature.avatarEditor = newAvatarEditor(src, avatarEditorTargetPersonal, "")
	feature.avatarEditorOpen = true
	renderAvatarDialog(t, "lanchat-avatar-editor.png", false, func(c ui.C) {
		feature.avatarEditorDialog(c)
	})
}

func TestRenderAvatarPresetPicker(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.avatarPickerOpen = true
	feature.avatarPickerCategory = "animal"
	feature.avatarPickerDark = true
	renderAvatarDialog(t, "lanchat-avatar-preset-picker.png", true, func(c ui.C) {
		feature.avatarPickerDialog(c)
	})
	feature.avatarPickerCategory = "classic"
	feature.avatarPickerDark = false
	renderAvatarDialog(t, "lanchat-avatar-preset-picker-classic.png", false, func(c ui.C) {
		feature.avatarPickerDialog(c)
	})
}
