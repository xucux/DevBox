//go:build visual

package tools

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

// TestCropDialogVisual 生成裁剪弹窗（暗色/亮色）截图，便于人工核对布局。
func TestCropDialogVisual(t *testing.T) {
	feature := New(Deps{I18n: mustI18n(t)})
	feature.active = toolImgEdit
	img := sampleCropImage(540, 900)
	feature.edit = imgEditState{
		path: "sample.png", data: []byte{1},
		srcW: 540, srcH: 900, srcSize: 128_000,
		widthText: "540", heightText: "900", keepRatio: true, format: 0, quality: 85,
		preview: bitmapFromImage(img, 4_000_000),
	}
	for _, tc := range []struct {
		name string
		dark bool
		w, h int
	}{
		{"dark", true, 900, 720},
		{"light", false, 900, 720},
	} {
		theme := kit.Build(kit.ThemeDeepSeek, tc.dark)
		page := ui.NewPage(ui.PageConfig{
			View:  func(c ui.C) { ui.Column(c).Width(900).FillHeight().Children(func() { feature.View(c) }) },
			Theme: &theme,
		})
		cfg := ui.Configure(page, app.Config{Title: "crop", Width: tc.w, Height: tc.h})
		s, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Wait(200 * time.Millisecond); err != nil {
			s.Close()
			t.Fatal(err)
		}
		feature.openImgCropDialog()
		s.Frame()
		if err := s.Wait(200 * time.Millisecond); err != nil {
			s.Close()
			t.Fatal(err)
		}
		// 把选区缩到中间一块，体现蒙层/手柄/预览。
		d := &feature.edit.cropDialog
		d.x, d.y, d.w, d.h = 70, 150, 400, 500
		d.aspect = cropAspectFree
		d.syncTexts()
		s.Frame()
		if err := s.Wait(200 * time.Millisecond); err != nil {
			s.Close()
			t.Fatal(err)
		}
		out := t.TempDir() + "/crop-dialog-" + tc.name + ".png"
		if err := s.Screenshot(out); err != nil {
			t.Logf("截图失败（可能无离屏渲染器）: %v", err)
		} else {
			t.Logf("screenshot: %s", out)
		}
		// 暗色截图额外保存到固定位置供人工查看。
		s.Close()
	}
}

// sampleCropImage 生成一张带渐变色块与圆形的示意图片。
func sampleCropImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		t := float32(y) / float32(h)
		for x := 0; x < w; x++ {
			s := float32(x) / float32(w)
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(40 + 180*t),
				G: uint8(80 + 90*s),
				B: uint8(180 - 110*t),
				A: 255,
			})
		}
	}
	// 几个色块/圆形作为裁剪参照。
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := float64(x-270), float64(y-450)
			if dx*dx+dy*dy < 110*110 {
				img.SetRGBA(x, y, color.RGBA{R: 245, G: 230, B: 200, A: 255})
			}
		}
	}
	for y := 60; y < 140; y++ {
		for x := 60; x < 200; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 235, G: 90, B: 80, A: 255})
		}
	}
	return img
}
