package env

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadNpmrcKeepsOtherLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".npmrc")
	raw := "; comment\nprefix=/old\nregistry=https://registry.example\ncache = /cache\n"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	n, err := loadNpmrc(path)
	if err != nil {
		t.Fatal(err)
	}
	if n.Prefix != "/old" || n.Cache != "/cache" {
		t.Fatalf("parsed prefix/cache = %q/%q", n.Prefix, n.Cache)
	}

	n.Set("prefix", "/new")
	content := n.Content()
	for _, want := range []string{"; comment", "prefix=/new", "registry=https://registry.example", "cache = /cache"} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "prefix=/old") {
		t.Fatalf("old prefix still present:\n%s", content)
	}
}

func TestNpmrcSetEmptyRemovesLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".npmrc")
	if err := os.WriteFile(path, []byte("prefix=/old\ncache=/cache\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := loadNpmrc(path)
	if err != nil {
		t.Fatal(err)
	}
	n.Set("prefix", "  ")
	if strings.Contains(n.Content(), "prefix=") {
		t.Fatalf("empty value should remove the line:\n%s", n.Content())
	}
	if n.Prefix != "" {
		t.Fatalf("Prefix = %q", n.Prefix)
	}
}

func TestLoadNpmrcMissingFile(t *testing.T) {
	n, err := loadNpmrc(filepath.Join(t.TempDir(), ".npmrc"))
	if err != nil {
		t.Fatal(err)
	}
	if n.Prefix != "" || n.Cache != "" {
		t.Fatalf("missing file should be empty, got %+v", n)
	}
	n.Set("prefix", "/x")
	if got := n.Content(); got != "prefix=/x\n" {
		t.Fatalf("Content = %q", got)
	}
}
