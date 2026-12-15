//go:build visual

// 内置保存选择器的目检：目录浏览 + 底部文件名输入框 + 保存 / 取消。
//
//	go test -ldflags=-linkmode=external -tags visual -count=1 ./internal/kit -run TestSavePickerVisual -v
package kit

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

func TestSavePickerVisual(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"report.md", "notes.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}

	var saved string
	OpenSavePicker(SaveFilePickerOptions{
		Title:            "导出当前笔记",
		SuggestedName:    "report.md",
		InitialDir:       dir,
		DefaultExtension: "md",
		OnSave:           func(path string) { saved = path },
	})
	defer func() {
		savePicker.mu.Lock()
		savePicker.open = false
		savePicker.onSave = nil
		savePicker.mu.Unlock()
	}()

	theme := Build(ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{View: SaveFilePickerModal, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "save", Width: 900, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	for i := 0; i < 30; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if session.HasText("report.md") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("保存选择器布局不干净: %v", err)
	}
	// 第一次保存：同名文件已存在 → 只提示覆盖。
	if err := session.ClickLabel("保存"); err != nil {
		t.Fatalf("点不到保存按钮: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("同名文件已存在") {
		t.Fatalf("缺少覆盖提示: %v", session.Texts())
	}
	if saved != "" {
		t.Fatalf("第一次点击不应直接覆盖: %q", saved)
	}
	if img, err := session.Image(); err == nil {
		outDir := filepath.Join("..", "..", "build")
		_ = os.MkdirAll(outDir, 0o755)
		if f, err := os.Create(filepath.Join(outDir, "picker-save.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
	// 第二次保存：确认覆盖。
	if err := session.ClickLabel("保存"); err != nil {
		t.Fatal(err)
	}
	if saved != filepath.Join(dir, "report.md") {
		t.Fatalf("保存路径 = %q", saved)
	}
}
