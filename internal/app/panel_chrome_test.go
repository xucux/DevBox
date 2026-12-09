package app

import (
	"testing"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
)

// 面板曾经在右上角露出「最小化/最大化/关闭」三颗按钮（Viva 在自定义标题栏下自绘）。
// 这里直接看像素：右上角条带里不允许出现与背景明显不同的颜色。
func TestPanelHasNoWindowButtons(t *testing.T) {
	const width, height = 340, 200

	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Text(c, "panel").Pad(12)
	}})
	cfg := ui.Configure(page, panelWindowConfig(core.MiniPanelConfig{
		Opacity: 1, Width: width, Height: height, AlwaysOnTop: true,
	}))

	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	bounds := img.Bounds()

	// 背景取左上角正文之外的空白处。
	bg := img.RGBAAt(bounds.Min.X+200, bounds.Min.Y+height/2)
	for y := bounds.Min.Y; y < bounds.Min.Y+28; y++ {
		for x := bounds.Max.X - 200; x < bounds.Max.X; x++ {
			p := img.RGBAAt(x, y)
			if diff(p.R, bg.R) > 8 || diff(p.G, bg.G) > 8 || diff(p.B, bg.B) > 8 {
				t.Fatalf("右上角 (%d,%d) 仍有窗口按钮像素: %v vs 背景 %v", x, y, p, bg)
			}
		}
	}
}

// 对照组：默认 TitlebarHeight（28）下三颗按钮确实会被画出来。
// 它证明上面的断言不是「永远通过」；如果哪天 Viva 不再自绘按钮，这条会失败，
// 那时就可以删掉 TitlebarHeight/WindowControls 的临时手段。
func TestWindowButtonsVisibleWithDefaultTitlebar(t *testing.T) {
	const width, height = 340, 200
	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Text(c, "panel").Pad(12)
	}})
	cfg := ui.Configure(page, vivaapp.Config{
		Title: "control", Width: width, Height: height,
		WindowMode: vivaapp.WindowCustomTitlebar,
	})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	bounds := img.Bounds()
	bg := img.RGBAAt(bounds.Min.X+200, bounds.Min.Y+height/2)

	found := false
	for y := bounds.Min.Y; y < bounds.Min.Y+28 && !found; y++ {
		for x := bounds.Max.X - 200; x < bounds.Max.X; x++ {
			p := img.RGBAAt(x, y)
			if diff(p.R, bg.R) > 8 || diff(p.G, bg.G) > 8 || diff(p.B, bg.B) > 8 {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatal("默认标题栏下没找到按钮像素——说明 Viva 行为变了，可评估移除隐藏手段")
	}
}

func diff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
