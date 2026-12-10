package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRunInjectsNotesAndSigns(t *testing.T) {
	dir := t.TempDir()
	feedPath := filepath.Join(dir, "latest.json")
	historyPath := filepath.Join(dir, "ver-history.json")
	keyPath := filepath.Join(dir, "update.key")

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(priv)), 0o600); err != nil {
		t.Fatal(err)
	}
	feedJSON := `{"schema":1,"app":"dev.xucux.devbox","channel":"beta","latest":{"version":"0.1.4","date":"2026-12-10T00:00:00Z","assets":[]}}`
	if err := os.WriteFile(feedPath, []byte(feedJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	historyJSON := `{"versions":[{"version":"0.1.4","notes":"### 新增\n\n- 一条说明","notes_en":"### Added\n\n- A note"}]}`
	if err := os.WriteFile(historyPath, []byte(historyJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := run(feedPath, historyPath, "0.1.4", keyPath); err != nil {
		t.Fatal(err)
	}

	rawFeed, err := os.ReadFile(feedPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc feed
	if err := json.Unmarshal(rawFeed, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Latest.Description != "### 新增\n\n- 一条说明" {
		t.Fatalf("description = %q", doc.Latest.Description)
	}
	if doc.Latest.DescriptionEN != "### Added\n\n- A note" {
		t.Fatalf("description_en = %q", doc.Latest.DescriptionEN)
	}

	rawSignature, err := os.ReadFile(feedPath + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	signature, err := base64.StdEncoding.DecodeString(string(rawSignature))
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(pub, rawFeed, signature) {
		t.Fatal("重新签名后校验失败")
	}
}

func TestRunRejectsMissingHistory(t *testing.T) {
	dir := t.TempDir()
	feedPath := filepath.Join(dir, "latest.json")
	historyPath := filepath.Join(dir, "ver-history.json")
	keyPath := filepath.Join(dir, "update.key")

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(priv)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(feedPath, []byte(`{"schema":1,"app":"dev.xucux.devbox","channel":"beta","latest":{"version":"0.1.4","assets":[]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(historyPath, []byte(`{"versions":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := run(feedPath, historyPath, "0.1.4", keyPath); err == nil {
		t.Fatal("缺少版本记录时应当报错")
	}
}
