//go:build visual

package tools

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

	"github.com/xucux/devbox/internal/kit"
)

// TestPickImageBase64 走一遍选择文件 → 读取 → 解码 → 重绘。
// 文件选择器已改为自绘，这里直接调用读取入口，避免依赖原生对话框模拟。
func TestPickImageBase64(t *testing.T) {
	path := writeSamplePNG(t)
	feature := New(Deps{I18n: mustI18n(t)})
	feature.active = toolImage
	session := openToolsSession(t, feature)
	_ = session
	feature.image.path = path
	feature.readImageFile(path)
	for i := 0; i < 40 && feature.image.bitmap == nil; i++ {
		time.Sleep(50 * time.Millisecond)
		if err := session.Wait(20 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	if feature.image.bitmap == nil {
		t.Fatalf("图片未解码，err=%s", feature.image.err)
	}
	if len(feature.image.raw) == 0 || len(feature.image.dataPreview) == 0 {
		t.Fatal("Base64 结果为空")
	}
	if len(feature.image.dataPreview) > imageB64PreviewLimit {
		t.Fatalf("预览长度 = %d，超过上限 %d", len(feature.image.dataPreview), imageB64PreviewLimit)
	}
}

// TestPickImageEdit 走一遍图片压缩页的选择文件与解码。
func TestPickImageEdit(t *testing.T) {
	path := writeSamplePNG(t)
	feature := New(Deps{I18n: mustI18n(t)})
	feature.active = toolImgEdit
	session := openToolsSession(t, feature)
	_ = session
	feature.edit.path = path
	feature.loadEditImage(path)
	for i := 0; i < 40 && feature.edit.srcW == 0; i++ {
		time.Sleep(50 * time.Millisecond)
		if err := session.Wait(20 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	if feature.edit.srcW == 0 || feature.edit.srcH == 0 {
		t.Fatalf("图片未解码，err=%s", feature.edit.err)
	}
	if feature.edit.widthText != "4" || feature.edit.heightText != "3" {
		t.Fatalf("默认尺寸 = %s×%s", feature.edit.widthText, feature.edit.heightText)
	}
}

// openToolsSession 打开工具页的无头窗口。
func openToolsSession(t *testing.T, feature *Feature) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1040).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfgUI := ui.Configure(page, app.Config{Title: "tools", Width: 1040, Height: 660})
	session, err := headless.Open(cfgUI, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	return session
}

// writeSamplePNG 写一张 4×3 的临时 PNG。
func writeSamplePNG(t *testing.T) string {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 4, 3))
	src.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	path := filepath.Join(t.TempDir(), "sample.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, src); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
