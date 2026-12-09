//go:build visual

// 自绘文件选择器的目检与点击链路。
//
//	go test -tags visual -count=1 ./internal/kit -run TestFilePicker -v
package kit

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

func TestFilePickerModalPicksFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "pick.png")
	if err := os.WriteFile(target, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("txt"), 0o644); err != nil {
		t.Fatal(err)
	}

	var picked string
	OpenFilePicker(FilePickerOptions{
		InitialDir: dir,
		Patterns:   []string{"*.png"},
		OnPick:     func(path string) { picked = path },
	})
	defer func() {
		filePicker.mu.Lock()
		filePicker.open = false
		filePicker.onPick = nil
		filePicker.mu.Unlock()
	}()

	theme := Build(ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  FilePickerModal,
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "picker", Width: 820, Height: 600})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	for i := 0; i < 20; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if session.HasText("pick.png") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !session.HasText("pick.png") {
		t.Fatal("文件列表里没有 pick.png")
	}
	if session.HasText("skip.txt") {
		t.Fatal("txt 文件不应出现在过滤结果里")
	}
	if err := session.ClickLabel("pick.png"); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("打开"); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if picked != target {
		t.Fatalf("picked = %q, want %q", picked, target)
	}
}

func TestFilePickerPreviewAndMultiSelect(t *testing.T) {
	dir := t.TempDir()
	code := filepath.Join(dir, "main.go")
	if err := os.WriteFile(code, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(target, []byte("hello preview\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var picked []string
	OpenFilePicker(FilePickerOptions{
		InitialDir: dir,
		Multiple:   true,
		MaxCount:   10,
		OnPickMany: func(paths []string) { picked = paths },
	})
	defer func() {
		filePicker.mu.Lock()
		filePicker.open = false
		filePicker.onPickMany = nil
		filePicker.mu.Unlock()
	}()

	theme := Build(ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: FilePickerModal, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "picker", Width: 1000, Height: 640})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	for i := 0; i < 20; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if session.HasText("main.go") && session.HasText("notes.txt") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := session.ClickLabel("预览"); err != nil {
		t.Fatal(err)
	}
	loaded := false
	for i := 0; i < 30; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		filePicker.mu.Lock()
		preview := filePicker.preview
		filePicker.mu.Unlock()
		if preview.View != nil || preview.Err != "" {
			loaded = true
			if preview.Err != "" || len(preview.Lines) == 0 {
				t.Fatalf("preview = %+v", preview)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !loaded {
		t.Fatal("文本预览没有加载")
	}
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("文件选择器预览布局不干净: %v", err)
	}

	if err := session.ClickLabel("关闭预览"); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	if err := session.ClickLabel("main.go"); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("notes.txt"); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("打开"); err != nil {
		t.Fatal(err)
	}
	if len(picked) != 2 {
		t.Fatalf("picked = %+v", picked)
	}
}
