package env

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveHostsWritesSnapshotAndFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	old := "127.0.0.1 localhost\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(dir, "backups"))
	f := testFeature(t, newFakeStore(), backups)
	f.hostsPath = path
	f.hostsOriginal = old
	f.hostsText = old + "10.0.0.8 dev.local\n"
	f.hostsWritable = true

	f.saveHosts()
	if f.err != "" {
		t.Fatalf("saveHosts failed: %s", f.err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != f.hostsText {
		t.Fatalf("file = %q, want %q", raw, f.hostsText)
	}
	if f.hostsOriginal != f.hostsText {
		t.Fatalf("original was not updated: %q", f.hostsOriginal)
	}

	list, err := backups.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(list))
	}
	if list[0].Scope != "hosts" || list[0].Variable != "hosts" || list[0].FilePath != path {
		t.Fatalf("snapshot = %+v", list[0])
	}
}

func TestSaveHostsRefusesReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	old := "127.0.0.1 localhost\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(dir, "backups"))
	f := testFeature(t, newFakeStore(), backups)
	f.hostsPath = path
	f.hostsOriginal = old
	f.hostsText = old + "10.0.0.8 dev.local\n"
	f.hostsWritable = false

	f.saveHosts()
	if f.err == "" {
		t.Fatal("expected a permission error")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != old {
		t.Fatalf("file changed despite read-only: %q", raw)
	}
	list, _ := backups.List()
	if len(list) != 0 {
		t.Fatalf("snapshot should not be written: %+v", list)
	}
}

func TestSaveHostsWithoutChangesIsNoop(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	old := "127.0.0.1 localhost\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(dir, "backups"))
	f := testFeature(t, newFakeStore(), backups)
	f.hostsPath = path
	f.hostsOriginal = old
	f.hostsText = old
	f.hostsWritable = true

	f.saveHosts()
	if f.err != "" {
		t.Fatalf("unexpected error: %s", f.err)
	}
	list, _ := backups.List()
	if len(list) != 0 {
		t.Fatalf("snapshot should not be written: %+v", list)
	}
}

func TestApplySnapshotRestoresHosts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("new content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Snapshot{
		Scope: "hosts", Variable: "hosts", FilePath: path,
		OldValue: "old content\n", NewValue: "new content\n",
	}
	if err := ApplySnapshot(s, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "old content\n" {
		t.Fatalf("restored = %q", raw)
	}
}

func TestHostsFilePath(t *testing.T) {
	path := hostsFilePath()
	if path == "" || !filepath.IsAbs(path) {
		t.Fatalf("hostsFilePath = %q", path)
	}
	if runtime.GOOS == "linux" && path != "/etc/hosts" {
		t.Fatalf("linux hosts path = %q", path)
	}
}
