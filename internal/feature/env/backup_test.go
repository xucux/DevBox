package env

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

func TestBackupSaveListAndPrune(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "env")
	store := OpenBackups(dir)
	store.keep = 2

	base := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := store.Save(Snapshot{
			Time:     base.Add(time.Duration(i) * time.Second),
			Scope:    "user",
			Variable: "JAVA_HOME",
			OldValue: "old",
			NewValue: "new",
		}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("kept %d snapshots, want 2", len(list))
	}
	if !list[0].Time.Equal(base.Add(2 * time.Second)) {
		t.Fatalf("newest first: got %v", list[0].Time)
	}
}

func TestApplySnapshotEnv(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "env")
	backups := OpenBackups(dir)
	store := newFakeStore()
	store.mustSet(platform.EnvUser, "JAVA_HOME", "new", false)

	snap, err := backups.Save(Snapshot{
		Scope:    "user",
		Variable: "JAVA_HOME",
		OldValue: "old",
		NewValue: "new",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplySnapshot(snap, store); err != nil {
		t.Fatal(err)
	}
	v, _ := store.Read(platform.EnvUser, "JAVA_HOME")
	if v.Value != "old" {
		t.Fatalf("restored value = %q", v.Value)
	}
}

func TestApplySnapshotEnvMissingDeletes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "env")
	backups := OpenBackups(dir)
	store := newFakeStore()
	store.mustSet(platform.EnvUser, "PNPM_HOME", "filled", false)

	snap, err := backups.Save(Snapshot{
		Scope:      "user",
		Variable:   "PNPM_HOME",
		OldMissing: true,
		NewValue:   "filled",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplySnapshot(snap, store); err != nil {
		t.Fatal(err)
	}
	v, _ := store.Read(platform.EnvUser, "PNPM_HOME")
	if !v.Missing {
		t.Fatalf("expected the variable to be deleted, got %+v", v)
	}
}

func TestApplySnapshotNpmrcMissingDeletes(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".npmrc")
	if err := os.WriteFile(path, []byte("prefix=/new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(t.TempDir(), "env"))
	snap, err := backups.Save(Snapshot{
		Scope:      "npmrc",
		Variable:   "npmrc",
		FilePath:   path,
		OldMissing: true,
		NewValue:   "prefix=/new\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplySnapshot(snap, newFakeStore()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf(".npmrc should be removed, stat err = %v", err)
	}
}

func TestApplySnapshotNpmrc(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".npmrc")
	if err := os.WriteFile(path, []byte("prefix=/new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(t.TempDir(), "env"))
	snap, err := backups.Save(Snapshot{
		Scope:    "npmrc",
		Variable: "npmrc",
		FilePath: path,
		OldValue: "prefix=/old\n",
		NewValue: "prefix=/new\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplySnapshot(snap, newFakeStore()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "prefix=/old\n" {
		t.Fatalf("restored .npmrc = %q", raw)
	}
}
