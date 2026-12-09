package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseKeygenLine(t *testing.T) {
	bits, fp, comment, typ := parseKeygenLine("256 SHA256:abc123 ada@example (ED25519)")
	if bits != 256 || fp != "SHA256:abc123" || comment != "ada@example" || typ != "ED25519" {
		t.Fatalf("parse = %d %q %q %q", bits, fp, comment, typ)
	}
	bits, fp, comment, typ = parseKeygenLine("4096 SHA256:def work key (RSA)")
	if bits != 4096 || fp != "SHA256:def" || comment != "work key" || typ != "RSA" {
		t.Fatalf("parse = %d %q %q %q", bits, fp, comment, typ)
	}
}

func TestParsePublicKey(t *testing.T) {
	typ, comment := parsePublicKey("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5 ada@example")
	if typ != "ssh-ed25519" || comment != "ada@example" {
		t.Fatalf("parse = %q %q", typ, comment)
	}
}

func TestExcludedSSHFiles(t *testing.T) {
	for _, name := range []string{"known_hosts", "known_hosts.old", "authorized_keys", "id_ed25519.pub", "config"} {
		if !isExcludedSSHFile(name) {
			t.Fatalf("%s should be excluded", name)
		}
	}
	if isExcludedSSHFile("id_ed25519") {
		t.Fatal("private key should not be excluded")
	}
}

func TestLooksLikePrivateKey(t *testing.T) {
	dir := t.TempDir()
	byName := filepath.Join(dir, "id_rsa")
	if err := os.WriteFile(byName, []byte("whatever"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !looksLikePrivateKey(byName, "id_rsa") {
		t.Fatal("id_* should be treated as a key")
	}

	byContent := filepath.Join(dir, "github")
	content := "-----BEGIN OPENSSH PRIVATE KEY-----\nxxx\n-----END OPENSSH PRIVATE KEY-----\n"
	if err := os.WriteFile(byContent, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !looksLikePrivateKey(byContent, "github") {
		t.Fatal("PEM content should be treated as a key")
	}

	notKey := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notKey, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if looksLikePrivateKey(notKey, "notes.txt") {
		t.Fatal("plain text should not be a key")
	}
}

func TestValidateKeyName(t *testing.T) {
	for _, name := range []string{"", ".", "..", `a/b`, `a\b`, "a:b"} {
		if err := validateKeyName(name); err == nil {
			t.Fatalf("%q should be rejected", name)
		}
	}
	for _, name := range []string{"id_ed25519_github", "work_key", "key.pem"} {
		if err := validateKeyName(name); err != nil {
			t.Fatalf("%q rejected: %v", name, err)
		}
	}
}
