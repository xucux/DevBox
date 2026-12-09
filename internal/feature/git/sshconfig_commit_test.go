package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/kit/backup"
)

func newTestFeature(t *testing.T, home string, runner Runner) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{
		I18n:    i18n,
		Backups: backup.Open(filepath.Join(home, "backups")),
		HomeDir: home,
		Runner:  runner,
	})
	f.loadNow()
	return f
}

func writeSSHFixture(t *testing.T, home, content string) string {
	t.Helper()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSaveSSHAppliesDraftAndKeepsUnknown(t *testing.T) {
	home := t.TempDir()
	path := writeSSHFixture(t, home, sampleSSHConfig)
	runner := &fakeRunner{
		look: map[string]string{"ssh": "ssh"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			return Result{}, nil
		},
	}
	f := newTestFeature(t, home, runner)
	if f.sshSelected != 0 {
		t.Fatalf("selected = %d", f.sshSelected)
	}
	f.sshDraft.HostName = "ssh.github.com"
	f.saveSSH()
	if f.err != "" {
		t.Fatalf("save failed: %s", f.err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "HostName ssh.github.com") {
		t.Fatalf("hostname not written:\n%s", text)
	}
	if !strings.Contains(text, "SendEnv LANG LC_*") {
		t.Fatalf("unknown option lost:\n%s", text)
	}
}

func TestSaveSSHRollsBackWhenValidationFails(t *testing.T) {
	home := t.TempDir()
	old := sampleSSHConfig
	path := writeSSHFixture(t, home, old)
	runner := &fakeRunner{
		look: map[string]string{"ssh": "ssh"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			return Result{Code: 1, Stderr: "bad config"}, nil
		},
	}
	f := newTestFeature(t, home, runner)
	f.sshDraft.HostName = "broken.example"
	f.saveSSH()

	if f.err == "" {
		t.Fatal("expected a validation error")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != old {
		t.Fatalf("file was not rolled back:\n%s", raw)
	}
}
