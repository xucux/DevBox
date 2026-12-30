package process

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPickerStartDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := pickerStartDir(dir); got != dir {
		t.Fatalf("目录应从自身打开，得到 %q", got)
	}
	if got := pickerStartDir(file); got != dir {
		t.Fatalf("文件应从父目录打开，得到 %q", got)
	}
	if got := pickerStartDir(""); got != "" {
		t.Fatalf("空路径应返回空，得到 %q", got)
	}
	if got := pickerStartDir(filepath.Join(dir, "not-exist")); got != "" {
		t.Fatalf("不存在路径应返回空，得到 %q", got)
	}
}
