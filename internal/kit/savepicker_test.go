package kit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 保存选择器：空名校验、自动补扩展名、同名文件二次确认后覆盖。
func TestSavePickerConfirmFlow(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "report.md")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	var saved string
	OpenSavePicker(SaveFilePickerOptions{
		Title:            "导出",
		SuggestedName:    "report",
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
	waitSaveEntries(t, 1)

	// 空文件名：拒绝并给出提示，不关闭弹窗。
	savePicker.mu.Lock()
	savePicker.saveName = "  "
	savePicker.mu.Unlock()
	savePicker.confirm()
	savePicker.mu.Lock()
	notice := savePicker.notice
	open := savePicker.open
	savePicker.mu.Unlock()
	if saved != "" || !open || notice != savePicker.labels.EmptyName {
		t.Fatalf("空名校验失败: saved=%q open=%v notice=%q", saved, open, notice)
	}

	// 自动补扩展名 + 同名文件：第一次只提示，不回调。
	savePicker.mu.Lock()
	savePicker.saveName = "report"
	savePicker.mu.Unlock()
	savePicker.confirm()
	savePicker.mu.Lock()
	notice = savePicker.notice
	open = savePicker.open
	savePicker.mu.Unlock()
	if saved != "" || !open || notice != savePicker.labels.Overwrite {
		t.Fatalf("覆盖确认失败: saved=%q open=%v notice=%q", saved, open, notice)
	}

	// 再点一次：覆盖并回调，路径自动带 .md。
	savePicker.confirm()
	if saved != existing {
		t.Fatalf("saved = %q, want %q", saved, existing)
	}

	// 新文件名：一次确认直接回调。
	saved = ""
	OpenSavePicker(SaveFilePickerOptions{
		Title: "导出", SuggestedName: "fresh", InitialDir: dir,
		DefaultExtension: "md", OnSave: func(path string) { saved = path },
	})
	waitSaveEntries(t, 1)
	savePicker.confirm()
	if saved != filepath.Join(dir, "fresh.md") {
		t.Fatalf("新文件保存路径 = %q", saved)
	}
}

// 保存模式下点文件行：把文件名填进输入框，并撤销之前的覆盖确认。
func TestSavePickerPickTargetAndOverwriteReset(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	OpenSavePicker(SaveFilePickerOptions{
		Title: "导出", SuggestedName: "a.md", InitialDir: dir,
		DefaultExtension: "md", OnSave: func(string) {},
	})
	defer func() {
		savePicker.mu.Lock()
		savePicker.open = false
		savePicker.onSave = nil
		savePicker.mu.Unlock()
	}()
	waitSaveEntries(t, 1)
	savePicker.confirm() // 第一次：提示覆盖
	savePicker.mu.Lock()
	hadNotice := savePicker.notice != ""
	savePicker.mu.Unlock()
	if !hadNotice {
		t.Fatal("同名文件应先提示覆盖")
	}
	savePicker.pickSaveTarget(pickerEntry{Name: "a.md", Path: filepath.Join(dir, "a.md")})
	savePicker.mu.Lock()
	name, notice, overwrite := savePicker.saveName, savePicker.notice, savePicker.overwritePath
	savePicker.mu.Unlock()
	if name != "a.md" || notice != "" || overwrite != "" {
		t.Fatalf("点行后状态 = name:%q notice:%q overwrite:%q", name, notice, overwrite)
	}
}

func TestSavePickerPathTraversal(t *testing.T) {
	dir := t.TempDir()
	var saved string
	OpenSavePicker(SaveFilePickerOptions{
		Title: "导出", SuggestedName: "x", InitialDir: dir,
		DefaultExtension: "txt", OnSave: func(path string) { saved = path },
	})
	defer func() {
		savePicker.mu.Lock()
		savePicker.open = false
		savePicker.onSave = nil
		savePicker.mu.Unlock()
	}()
	waitSaveEntries(t, 0)
	savePicker.mu.Lock()
	savePicker.saveName = "../../escape"
	savePicker.mu.Unlock()
	savePicker.confirm()
	if saved == "" {
		t.Fatal("应保存到当前目录内的文件名")
	}
	if filepath.Dir(saved) != dir || strings.Contains(filepath.Base(saved), "..") {
		t.Fatalf("路径越界: %q", saved)
	}
}

func waitSaveEntries(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		savePicker.mu.Lock()
		ready := len(savePicker.entries) == want && !savePicker.loading
		savePicker.mu.Unlock()
		if ready {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	savePicker.mu.Lock()
	defer savePicker.mu.Unlock()
	t.Fatalf("save entries = %+v", savePicker.entries)
}
