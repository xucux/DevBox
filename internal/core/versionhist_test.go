package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadVersionHistory 校验内嵌的版本历史可解析、有内容且版本号不重复。
func TestLoadVersionHistory(t *testing.T) {
	entries, err := LoadVersionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("版本历史为空，ver-history.json 至少要有一条记录")
	}

	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Version == "" {
			t.Fatal("版本历史存在缺少 version 的条目")
		}
		if strings.TrimSpace(entry.Notes) == "" {
			t.Fatalf("版本 %s 没有更新说明", entry.Version)
		}
		if seen[entry.Version] {
			t.Fatalf("版本 %s 在 ver-history.json 中重复", entry.Version)
		}
		seen[entry.Version] = true
	}
}

// TestVersionHistoryMatchesManifest 要求最新一条记录与 viva.toml 的版本一致：
// 发版时改了清单却忘了补更新记录，会让「关于」页一直停在旧版本。
func TestVersionHistoryMatchesManifest(t *testing.T) {
	entries, err := LoadVersionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("版本历史为空")
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "viva.toml"))
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "version") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 && strings.TrimSpace(parts[0]) == "version" {
				want = strings.Trim(strings.TrimSpace(parts[1]), "\"")
				break
			}
		}
	}
	if want == "" {
		t.Fatal("读不到 viva.toml 的 [app] version")
	}
	if got := entries[0].Version; got != want {
		t.Fatalf("最新版本记录是 %s，但 viva.toml 是 %s；发版时请在 ver-history.json 最前面补一条", got, want)
	}
}
