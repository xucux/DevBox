package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSSHKeysWithFakeRunner(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "id_ed25519_github")
	if err := os.WriteFile(private, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nxxx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(private+".pub", []byte("ssh-ed25519 AAAA ada@example\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		look: map[string]string{"ssh-keygen": "ssh-keygen", "ssh-add": "ssh-add"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			switch {
			case name == "ssh-add" && len(args) == 1 && args[0] == "-l":
				return Result{Stdout: "256 SHA256:abc123 ada@example (ED25519)\n"}, nil
			case name == "ssh-keygen" && len(args) >= 2 && args[0] == "-l":
				return Result{Stdout: "256 SHA256:abc123 ada@example (ED25519)\n"}, nil
			}
			return Result{}, nil
		},
	}

	keys, agent := loadSSHKeys(context.Background(), runner, dir)
	if len(keys) != 1 {
		t.Fatalf("keys = %+v", keys)
	}
	if !agent.Available {
		t.Fatalf("agent = %+v", agent)
	}
	key := keys[0]
	if key.Fingerprint != "SHA256:abc123" || key.Bits != 256 {
		t.Fatalf("key = %+v", key)
	}
	if !key.InAgent {
		t.Fatal("key should be marked as loaded in the agent")
	}
}

func TestLoadSSHKeysEncryptedWithoutPublic(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "id_rsa")
	content := "-----BEGIN RSA PRIVATE KEY-----\nxxx\n-----END RSA PRIVATE KEY-----\n"
	if err := os.WriteFile(private, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		look: map[string]string{"ssh-keygen": "ssh-keygen"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			// 空 passphrase 推导失败 → 判定带 passphrase。
			return Result{Code: 1, Stderr: "incorrect passphrase"}, nil
		},
	}

	keys, _ := loadSSHKeys(context.Background(), runner, dir)
	if len(keys) != 1 {
		t.Fatalf("keys = %+v", keys)
	}
	if !keys[0].Encrypted {
		t.Fatal("key should be marked encrypted")
	}
}

func TestGenerateSSHKeyRejectsTraversal(t *testing.T) {
	runner := &fakeRunner{look: map[string]string{"ssh-keygen": "ssh-keygen"}}
	err := generateSSHKey(context.Background(), runner, "ssh-keygen", t.TempDir(), `..\evil`, "ed25519", 0, "", "")
	if err == nil {
		t.Fatal("path traversal should be rejected")
	}
}
