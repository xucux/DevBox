package git

import (
	"os"
	"strings"
	"testing"
)

const sampleSSHConfig = `# 全局默认
ServerAliveInterval 60
Host github.com
    HostName github.com
    User git
    IdentityFile ~/.ssh/id_ed25519_github
    # 工作账号
    IdentitiesOnly yes
    PreferredAuthentications publickey
    SendEnv LANG LC_*

Host work
  HostName git.company.com
  User git
  Port 2222
  IdentityFile "~/.ssh/id_work"
`

func TestParseSSHConfigFidelity(t *testing.T) {
	cfg, err := loadSSHConfigFromString(t, sampleSSHConfig)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Render() != sampleSSHConfig {
		t.Fatalf("render changed the text:\n--- got ---\n%s\n--- want ---\n%s", cfg.Render(), sampleSSHConfig)
	}
	if len(cfg.Blocks) != 2 {
		t.Fatalf("blocks = %d", len(cfg.Blocks))
	}
	if cfg.Blocks[0].HostName != "github.com" || cfg.Blocks[0].User != "git" {
		t.Fatalf("block0 = %+v", cfg.Blocks[0])
	}
	if !cfg.Blocks[0].IdentitiesOnly {
		t.Fatal("IdentitiesOnly not parsed")
	}
	if cfg.Blocks[1].Port != "2222" || cfg.Blocks[1].IdentityFile != "~/.ssh/id_work" {
		t.Fatalf("block1 = %+v", cfg.Blocks[1])
	}
}

func TestParseSSHConfigCRLF(t *testing.T) {
	raw := "Host a\r\n    HostName a.example\r\n"
	cfg, err := loadSSHConfigFromString(t, raw)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EOL != "\r\n" {
		t.Fatalf("EOL = %q", cfg.EOL)
	}
	if cfg.Render() != raw {
		t.Fatalf("CRLF render = %q", cfg.Render())
	}
}

func TestApplyDraftPreservesUnknownOptions(t *testing.T) {
	cfg, err := loadSSHConfigFromString(t, sampleSSHConfig)
	if err != nil {
		t.Fatal(err)
	}
	draft := cfg.Blocks[0].Draft()
	draft.HostName = "ssh.github.com"
	draft.Port = "443"

	lines := ApplyDraft(cfg.Blocks[0].Raw, draft)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "HostName ssh.github.com") {
		t.Fatalf("hostname not updated:\n%s", joined)
	}
	if !strings.Contains(joined, "Port 443") {
		t.Fatalf("port not added:\n%s", joined)
	}
	if !strings.Contains(joined, "SendEnv LANG LC_*") {
		t.Fatalf("unknown option lost:\n%s", joined)
	}
	if strings.Contains(joined, "# 全局默认") {
		// 全局注释属于 Preamble，不应被搬进块里。
		t.Fatalf("block should not include preamble comment:\n%s", joined)
	}
}

func TestApplyDraftComment(t *testing.T) {
	cfg, err := loadSSHConfigFromString(t, "Host a\n    # old note\n    HostName a.example\n")
	if err != nil {
		t.Fatal(err)
	}
	draft := cfg.Blocks[0].Draft()
	draft.Comment = "new note"
	joined := strings.Join(ApplyDraft(cfg.Blocks[0].Raw, draft), "\n")
	if !strings.Contains(joined, "# new note") || strings.Contains(joined, "# old note") {
		t.Fatalf("comment not replaced:\n%s", joined)
	}
}

func TestNewBlockLines(t *testing.T) {
	lines := newBlockLines(sshDraft{
		Host: "github", HostName: "github.com", User: "git",
		IdentityFile: "~/.ssh/id_ed25519", IdentitiesOnly: true,
		PreferredAuth: "publickey", Comment: "个人账号",
	})
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"# 个人账号", "Host github", "HostName github.com", "User git", "IdentityFile ~/.ssh/id_ed25519", "IdentitiesOnly yes"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q:\n%s", want, joined)
		}
	}
}

func TestHasInclude(t *testing.T) {
	cfg, err := loadSSHConfigFromString(t, "Include ~/.ssh/config.d/*\nHost a\n    HostName a.example\n")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HasInclude() {
		t.Fatal("Include not detected")
	}
}

func loadSSHConfigFromString(t *testing.T, raw string) (*sshConfig, error) {
	t.Helper()
	path := t.TempDir() + "/config"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	return loadSSHConfig(path)
}
