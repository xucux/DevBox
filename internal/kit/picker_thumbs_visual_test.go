//go:build visual

package kit

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

// 临时用例：图片选择器的缩略图轨道与右侧大图预览。
func TestImagePickerThumbRail(t *testing.T) {
	dir := t.TempDir()
	colors := []color.NRGBA{
		{0xE8, 0x6A, 0x3C, 0xFF}, {0x2B, 0x72, 0xC4, 0xFF}, {0x2F, 0x8F, 0x53, 0xFF},
		{0x7A, 0x4C, 0xC4, 0xFF}, {0xD0, 0x3A, 0x63, 0xFF}, {0x1F, 0x9E, 0x8F, 0xFF},
	}
	for i, c := range colors {
		img := image.NewNRGBA(image.Rect(0, 0, 320, 200))
		for y := 0; y < 200; y++ {
			for x := 0; x < 320; x++ {
				shade := uint8(float64(x+y) / 6)
				img.SetNRGBA(x, y, color.NRGBA{c.R, c.G, c.B, 255})
				if shade%3 == 0 {
					img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
				}
			}
		}
		name := filepath.Join(dir, "shot-"+string(rune('a'+i))+".png")
		f, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}

	OpenImagePicker(ImagePickerOptions{InitialDir: dir, OnPick: func(string) {}})
	defer func() {
		imagePicker.mu.Lock()
		imagePicker.open = false
		imagePicker.onPick = nil
		imagePicker.mu.Unlock()
	}()

	theme := Build(ThemeMint, false)
	page := ui.NewPage(ui.PageConfig{View: ImagePickerModal, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "picker", Width: 900, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	for i := 0; i < 30; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if session.HasText("shot-a.png") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// 缩略图轨道开关只在列表视图出现：先切到列表，再打开轨道。
	if err := session.ClickLabel("列表"); err != nil {
		t.Fatalf("点不到列表视图切换: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("缩略图"); err != nil {
		t.Fatalf("点不到缩略图开关: %v", err)
	}
	// 等缩略图后台解码完成。
	for i := 0; i < 40; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		imagePicker.thumbMu.Lock()
		ready := len(imagePicker.thumbSet)
		imagePicker.thumbMu.Unlock()
		if ready >= len(colors) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := session.ClickLabel("缩略图 shot-c.png"); err != nil {
		t.Fatalf("点不到缩略图: %v", err)
	}
	for i := 0; i < 40; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		imagePicker.mu.Lock()
		preview := imagePicker.preview
		imagePicker.mu.Unlock()
		if preview.Bitmap != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	imagePicker.mu.Lock()
	preview := imagePicker.preview
	imagePicker.mu.Unlock()
	if !preview.Open {
		t.Fatal("点缩略图应当直接打开大图预览")
	}
	if preview.Name != "shot-c.png" {
		t.Fatalf("预览打开了 %q，期望点中的 shot-c.png", preview.Name)
	}
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("布局不干净: %v", err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join("..", "..", "build")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(outDir, "picker-thumbs.png"))
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, img)
	_ = f.Close()
}
