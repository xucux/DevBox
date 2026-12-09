package env

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSplitAndJoinPathList(t *testing.T) {
	raw := `C:\Tools;; "C:\Program Files\Git\bin" ;C:\Tools`
	got := splitPathList(raw, ";")
	want := []string{`C:\Tools`, `C:\Program Files\Git\bin`, `C:\Tools`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitPathList = %#v, want %#v", got, want)
	}
	if joined := joinPathList(got, ";"); joined != `C:\Tools;C:\Program Files\Git\bin;C:\Tools` {
		t.Fatalf("joinPathList = %q", joined)
	}
}

func TestDedupePathList(t *testing.T) {
	got := dedupePathList([]string{`C:\Tools`, `c:\tools`, `C:\Other`, `C:\Tools`}, true)
	want := []string{`C:\Tools`, `C:\Other`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dedupePathList = %#v, want %#v", got, want)
	}
}

func TestDiffEntries(t *testing.T) {
	old := []string{`C:\A`, `C:\B`}
	next := []string{`C:\A`, `C:\C`}
	added, removed := diffEntries(old, next, true)
	if !reflect.DeepEqual(added, []string{`C:\C`}) {
		t.Fatalf("added = %#v", added)
	}
	if !reflect.DeepEqual(removed, []string{`C:\B`}) {
		t.Fatalf("removed = %#v", removed)
	}
}

func TestContainsEntry(t *testing.T) {
	if !containsEntry([]string{`C:\Tools`}, `c:\tools`, true) {
		t.Fatal("case-insensitive match failed")
	}
	if containsEntry([]string{`C:\Tools`}, `c:\tools`, false) {
		t.Fatal("case-sensitive mode should not match")
	}
}

func TestPathEntryExists(t *testing.T) {
	dir := t.TempDir()
	if !pathEntryExists(dir) {
		t.Fatal("existing dir reported missing")
	}
	if pathEntryExists(filepath.Join(dir, "nope")) {
		t.Fatal("missing path reported present")
	}
	if pathEntryExists("") {
		t.Fatal("empty path should be invalid")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatal(err)
	}
}
