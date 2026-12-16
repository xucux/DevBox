package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractPicksVersionAndBothLanguages(t *testing.T) {
	raw := []byte(`{"versions":[
		{"version":"0.2.1","notes":"## 本次更新\n\n- 新版本","notes_en":"## What's new\n\n- New release"},
		{"version":"0.2.0","notes":"## 本次更新\n\n- 旧版本"}
	]}`)
	body, err := extract(raw, "0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	want := "## 本次更新\n\n- 新版本\n\n---\n\n## What's new\n\n- New release\n"
	if body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	if strings.Contains(body, "旧版本") {
		t.Fatal("不应混入其它版本的说明")
	}
}

func TestExtractWithoutEnglish(t *testing.T) {
	raw := []byte(`{"versions":[{"version":"0.2.0","notes":"## 本次更新\n\n- 说明","notes_en":"  "}]}`)
	body, err := extract(raw, "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if body != "## 本次更新\n\n- 说明\n" {
		t.Fatalf("body = %q", body)
	}
	if strings.Contains(body, "---") {
		t.Fatal("没有英文说明时不应出现分隔线")
	}
}

func TestExtractRejectsMissingOrEmpty(t *testing.T) {
	cases := map[string]string{
		"缺版本":     `{"versions":[{"version":"0.2.0","notes":"x"}]}`,
		"notes 空": `{"versions":[{"version":"0.2.1","notes":"  "}]}`,
		"非法JSON":  `{`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := extract([]byte(raw), "0.2.1"); err == nil {
				t.Fatal("应当报错")
			}
		})
	}
}

func TestRunWritesFile(t *testing.T) {
	dir := t.TempDir()
	historyPath := filepath.Join(dir, "ver-history.json")
	outPath := filepath.Join(dir, "release-body.md")
	history := `{"versions":[{"version":"0.2.1","notes":"## 本次更新\n\n- 一条说明"}]}`
	if err := os.WriteFile(historyPath, []byte(history), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(historyPath, "0.2.1", outPath); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "## 本次更新\n\n- 一条说明\n" {
		t.Fatalf("body = %q", raw)
	}
}
