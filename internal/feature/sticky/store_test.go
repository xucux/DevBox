package sticky

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stickies.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestAddSaveReload(t *testing.T) {
	s, path := openStore(t)
	n := s.Add()
	n.Text = "记一条"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	items := again.Items()
	if len(items) != 1 || items[0].Text != "记一条" {
		t.Fatalf("回读不一致: %+v", items)
	}
	if items[0].Color != "amber" {
		t.Fatalf("默认颜色应为 amber，得到 %q", items[0].Color)
	}
}

func TestPinnedFirstThenNewest(t *testing.T) {
	s, _ := openStore(t)
	a := s.Add()
	a.Text = "旧"
	b := s.Add()
	b.Text = "新"
	c := s.Add()
	c.Text = "置顶的老的"
	c.Pinned = true

	items := s.Items()
	if items[0].ID != c.ID {
		t.Fatalf("置顶应排第一，得到 %q", items[0].Text)
	}
	// 其余按 UpdatedAt 倒序：后加的更晚，所以 b 在 a 前。
	if items[1].ID != b.ID || items[2].ID != a.ID {
		t.Fatalf("未置顶排序不对: %q, %q", items[1].Text, items[2].Text)
	}
}

func TestRemove(t *testing.T) {
	s, _ := openStore(t)
	n := s.Add()
	s.Remove(n.ID)
	if s.Count() != 0 {
		t.Fatalf("删除后应为空，得到 %d", s.Count())
	}
}

func TestSaveKeepsBackup(t *testing.T) {
	s, path := openStore(t)
	n := s.Add()
	n.Text = "第一版"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	n.Text = "第二版"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	backup, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("应保留 .bak: %v", err)
	}
	if !strings.Contains(string(backup), "第一版") {
		t.Fatalf(".bak 应是上一版内容: %s", backup)
	}
}

func TestCorruptFileFallsBackWithCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stickies.json")
	if err := os.WriteFile(path, []byte("{ 这不是 json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err == nil {
		t.Fatal("损坏文件应报错")
	}
	if s == nil || s.Count() != 0 {
		t.Fatal("应回落空库")
	}
	if _, statErr := os.Stat(path + ".broken"); statErr != nil {
		t.Fatalf("未保留损坏副本: %v", statErr)
	}
}

func TestUnknownColorNormalized(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stickies.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"items":[{"id":"1","text":"x","color":"neon"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Items()[0].Color; got != "amber" {
		t.Fatalf("未知颜色应回落 amber，得到 %q", got)
	}
}

// storePath 供同包的其它测试读取落盘位置。
func storePath(s *Store, t *testing.T) string {
	t.Helper()
	if s == nil || s.path == "" {
		t.Fatal("store 没有路径")
	}
	return s.path
}
