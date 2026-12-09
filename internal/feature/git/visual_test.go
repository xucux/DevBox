//go:build visual

// Git 与 SSH 页的目检截图：四个 tab 的表单、密钥列表、Host 编辑器与备份列表。
//
//	go test -tags visual -count=1 ./internal/feature/git -run TestRender -v
package git

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/kit/backup"
)

const sampleSSHConfigForRender = `# 全局
ServerAliveInterval 60

# GitHub 个人
Host github.com
    HostName github.com
    User git
    IdentityFile ~/.ssh/id_ed25519_github
    IdentitiesOnly yes
    PreferredAuthentications publickey

Host work
    HostName git.company.com
    User git
    Port 2222
    IdentityFile ~/.ssh/id_work
`

func TestRenderGitPage(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}

	gitconfigPath := filepath.Join(home, ".gitconfig")
	gitconfig := "[user]\n\tname = Ada\n\temail = ada@example.com\n[core]\n\tautocrlf = input\n"
	if err := os.WriteFile(gitconfigPath, []byte(gitconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	sshConfigPath := filepath.Join(sshDir, "config")
	if err := os.WriteFile(sshConfigPath, []byte(sampleSSHConfigForRender), 0o600); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(sshDir, "id_ed25519_github")
	if err := os.WriteFile(private, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nxxx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(private+".pub", []byte("ssh-ed25519 AAAA ada@example\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	origin := "file:" + filepath.ToSlash(gitconfigPath)
	listOutput := strings.Join([]string{
		origin + "\tuser.name=Ada",
		origin + "\tuser.email=ada@example.com",
		origin + "\tcore.autocrlf=input",
	}, "\n")
	runner := &fakeRunner{
		look: map[string]string{"git": "git", "ssh": "ssh", "ssh-keygen": "ssh-keygen", "ssh-add": "ssh-add"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			joined := strings.Join(args, " ")
			switch {
			case name == "git" && strings.HasPrefix(joined, "config --global --list"):
				return Result{Stdout: listOutput}, nil
			case name == "ssh-add" && joined == "-l":
				return Result{Stdout: "256 SHA256:abc123 ada@example (ED25519)\n"}, nil
			case name == "ssh-keygen" && strings.HasPrefix(joined, "-l"):
				return Result{Stdout: "256 SHA256:abc123 ada@example (ED25519)\n"}, nil
			}
			return Result{}, nil
		},
	}

	store := backup.Open(filepath.Join(home, "backups"))
	if _, err := store.Save("sshconfig", "edit ssh config", sshConfigPath); err != nil {
		t.Fatal(err)
	}

	feature := New(Deps{
		I18n: i18n, Backups: store, HomeDir: home, Runner: runner, Invalidate: func() {},
	})
	feature.loadNow()
	if len(feature.keys) != 1 || len(feature.ssh.Blocks) != 2 {
		t.Fatalf("load failed: keys=%d blocks=%d", len(feature.keys), len(feature.ssh.Blocks))
	}

	theme := kit.Build(kit.ThemeDeepSeek, true)
	cases := []struct {
		name string
		tab  int
		file string
		text string
	}{
		{"git", tabGit, "git.png", "user.name"},
		{"keys", tabKeys, "git-keys.png", "快速生成"},
		{"ssh", tabSSH, "git-ssh.png", "一键配置"},
		{"quick", tabKeys, "git-quick.png", "快速生成 SSH 密钥"},
		{"batch", tabSSH, "git-batch.png", "一键配置 SSH"},
		{"alias", tabSSH, "git-alias.png", "别名替换"},
		{"backups", tabBackups, "git-backups.png", "恢复"},
		{"private", tabKeys, "git-key-private.png", "私钥是敏感信息"},
	}
	for _, tc := range cases {
		feature.tab = tc.tab
		feature.quickOpen = tc.name == "quick"
		feature.batchOpen = tc.name == "batch"
		feature.aliasOpen = tc.name == "alias"
		if tc.name == "private" {
			feature.viewPrivateKey(feature.keys[0])
		} else {
			feature.privOpen = false
		}
		if tc.name == "alias" {
			feature.sshSelected = 1
			feature.sshDraft = feature.ssh.Blocks[1].Draft()
			feature.aliasInput = "git remote add origin https://github.com/group/project.git"
		} else {
			feature.aliasInput = ""
		}
		page := ui.NewPage(ui.PageConfig{
			View:  func(c ui.C) { ui.Column(c).Width(1100).FillHeight().Children(func() { feature.View(c) }) },
			Theme: &theme,
		})
		cfg := ui.Configure(page, app.Config{Title: "git", Width: 1100, Height: 680})
		session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := session.Wait(300 * time.Millisecond); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !session.HasText(tc.text) {
			t.Errorf("%s: page does not show %q", tc.name, tc.text)
		}
		dir := filepath.Join("..", "..", "..", "build")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		img, err := session.Image()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		path := filepath.Join(dir, tc.file)
		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := png.Encode(file, img); err != nil {
			file.Close()
			t.Fatalf("%s: %v", tc.name, err)
		}
		file.Close()
		session.Close()
		t.Logf("%s 截图已写入 %s", tc.name, path)
	}
}
