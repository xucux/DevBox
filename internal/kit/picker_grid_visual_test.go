//go:build visual

// 图片选择器网格视图与文件选择器新三栏布局的目检。
//
//	go test -ldflags=-linkmode=external -tags visual -count=1 ./internal/kit -run TestPickerRedesign -v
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

func writePickerTestImage(t *testing.T, path string, c color.NRGBA, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{c.R, c.G, c.B, 255})
			if (x+y)%9 == 0 {
				img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

func TestPickerRedesignImageGrid(t *testing.T) {
	dir := t.TempDir()
	colors := []color.NRGBA{
		{0x3B, 0x5B, 0xFF, 0xFF}, {0xFF, 0x8A, 0x5B, 0xFF}, {0x0E, 0xA5, 0xA4, 0xFF},
		{0x15, 0x80, 0x3D, 0xFF}, {0x7C, 0x3A, 0xED, 0xFF}, {0x33, 0x41, 0x55, 0xFF},
		{0xF5, 0x9E, 0x0B, 0xFF}, {0x08, 0x91, 0xB2, 0xFF}, {0xE1, 0x1D, 0x48, 0xFF},
		{0x1E, 0x3A, 0x8A, 0xFF}, {0x05, 0x96, 0x69, 0xFF}, {0x6D, 0x28, 0xD9, 0xFF},
	}
	for i, c := range colors {
		writePickerTestImage(t, filepath.Join(dir, "shot-"+string(rune('a'+i))+".png"), c, 320, 200)
	}
	if err := os.Mkdir(filepath.Join(dir, "子目录"), 0o755); err != nil {
		t.Fatal(err)
	}

	var picked []string
	OpenImagePicker(ImagePickerOptions{
		InitialDir: dir,
		Multiple:   true,
		MaxCount:   10,
		OnPickMany: func(paths []string) { picked = paths },
	})
	defer func() {
		imagePicker.mu.Lock()
		imagePicker.open = false
		imagePicker.onPickMany = nil
		imagePicker.mu.Unlock()
	}()

	theme := Build(ThemeDeepSeek, true)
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
	if err := session.ClickLabel("shot-a.png"); err != nil {
		t.Fatalf("点不到 shot-a.png: %v", err)
	}
	if err := session.ClickLabel("shot-b.png"); err != nil {
		t.Fatalf("点不到 shot-b.png: %v", err)
	}
	if err := session.ClickLabel("shot-d.png"); err != nil {
		t.Fatalf("点不到 shot-d.png: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("网格布局不干净: %v", err)
	}
	if !session.HasText("打开 3 个") {
		t.Errorf("底部主按钮应显示数量: %v", session.Texts())
	}
	if err := session.ClickLabel("打开 3 个"); err != nil {
		t.Fatalf("点不到打开按钮: %v", err)
	}
	if len(picked) != 3 {
		t.Fatalf("picked = %+v", picked)
	}
	if filepath.Base(picked[0]) != "shot-a.png" || filepath.Base(picked[1]) != "shot-b.png" || filepath.Base(picked[2]) != "shot-d.png" {
		t.Fatalf("多选顺序不对: %+v", picked)
	}
	// 重新打开用于截图。
	OpenImagePicker(ImagePickerOptions{InitialDir: dir, Multiple: true, MaxCount: 10})
	for i := 0; i < 30; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if session.HasText("shot-a.png") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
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
	_ = session.ClickLabel("shot-a.png")
	_ = session.ClickLabel("shot-b.png")
	_ = session.ClickLabel("shot-d.png")
	_ = session.Wait(400 * time.Millisecond)
	if img, err := session.Image(); err == nil {
		outDir := filepath.Join("..", "..", "build")
		_ = os.MkdirAll(outDir, 0o755)
		if f, err := os.Create(filepath.Join(outDir, "picker-grid.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
}

// TestPickerRedesignFileList 目检文件选择器的三栏布局、筛选与多选芯片。
func TestPickerRedesignFileList(t *testing.T) {
	dir := t.TempDir()
	writePickerTestImage(t, filepath.Join(dir, "lanchat-rich.png"), color.NRGBA{0x4A, 0x67, 0xF4, 0xFF}, 640, 360)
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "设计说明.md"), []byte("# 设计说明\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "素材整理"), 0o755); err != nil {
		t.Fatal(err)
	}

	OpenFilePicker(FilePickerOptions{
		InitialDir: dir,
		Multiple:   true,
		MaxCount:   10,
		OnPickMany: func([]string) {},
	})
	defer func() {
		filePicker.mu.Lock()
		filePicker.open = false
		filePicker.onPickMany = nil
		filePicker.mu.Unlock()
	}()

	theme := Build(ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{View: FilePickerModal, Theme: &theme})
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
		if session.HasText("main.go") && session.HasText("设计说明.md") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := session.ClickLabel("lanchat-rich.png"); err != nil {
		t.Fatalf("点不到图片行: %v", err)
	}
	if err := session.ClickLabel("设计说明.md"); err != nil {
		t.Fatalf("点不到 Markdown 行: %v", err)
	}
	if err := session.ClickLabel("预览"); err != nil {
		t.Fatalf("点不到预览按钮: %v", err)
	}
	for i := 0; i < 30; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		filePicker.mu.Lock()
		preview := filePicker.preview
		filePicker.mu.Unlock()
		if !preview.Loading && preview.Path != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("文件选择器布局不干净: %v", err)
	}
	if !session.HasText("详细信息") {
		t.Errorf("预览区应显示详细信息: %v", session.Texts())
	}
	if img, err := session.Image(); err == nil {
		outDir := filepath.Join("..", "..", "build")
		_ = os.MkdirAll(outDir, 0o755)
		if f, err := os.Create(filepath.Join(outDir, "picker-filelist.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
	// 类型快筛：点「代码」后列表只剩文件夹与 main.go（共 2 项）。
	if err := session.ClickLabel("代码"); err != nil {
		t.Fatalf("点不到代码快筛: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("2 项") {
		t.Errorf("代码快筛后应只剩 2 项: %v", session.Texts())
	}
	if !session.HasText("main.go") {
		t.Errorf("代码快筛后应保留 main.go")
	}
}
