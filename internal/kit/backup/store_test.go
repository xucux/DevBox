package backup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveListRestore(t *testing.T) {
	root := t.TempDir()
	work := t.TempDir()
	src := filepath.Join(work, "config")
	if err := os.WriteFile(src, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := Open(root)
	entry, err := store.Save("sshconfig", "edit host", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(entry.Files) != 1 || entry.Files[0].Source == "" {
		t.Fatalf("entry = %+v", entry)
	}

	// 改掉原文件，恢复后应回到旧内容。
	if err := os.WriteFile(src, []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := store.List("sshconfig")
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if err := store.Restore(list[0]); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "old\n" {
		t.Fatalf("restored = %q", raw)
	}
}

func TestSaveRejectsMissingAndDirs(t *testing.T) {
	store := Open(t.TempDir())
	if _, err := store.Save("git", "x", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing file should fail")
	}
	if _, err := store.Save("git", "x", t.TempDir()); err == nil {
		t.Fatal("directory should fail")
	}
}

func TestPruneKeepsNewest(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := Open(root)
	store.Keep = 2
	for i := 0; i < 3; i++ {
		if _, err := store.Save("git", "edit", src); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.List("git")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("kept %d entries, want 2", len(list))
	}
}

func TestListAllKinds(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := Open(root)
	if _, err := store.Save("git", "a", src); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save("ssh", "b", src); err != nil {
		t.Fatal(err)
	}
	list, err := store.List("")
	if err != nil || len(list) != 2 {
		t.Fatalf("List all = %+v, %v", list, err)
	}
}
