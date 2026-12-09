package clipboard

import (
	"os"
	"path/filepath"
	"testing"

	corestore "github.com/xucux/devbox/internal/core/store"
)

func openTestStore(t *testing.T, max int) (*Store, *corestore.DB) {
	t.Helper()
	db, err := corestore.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	s, err := Open(db, max)
	if err != nil {
		t.Fatalf("打开剪贴板历史失败: %v", err)
	}
	return s, db
}

func textItem(text string) Item {
	hash := hashBytes([]byte(text))
	return Item{Kind: KindText, Text: text, Preview: previewText(text), Hash: hash, Size: len(text)}
}

func TestUpsertDedupesAndMovesToTop(t *testing.T) {
	s, db := openTestStore(t, 100)
	defer db.Close()

	if _, added, err := s.Upsert(textItem("a")); err != nil || !added {
		t.Fatalf("首条 added=%v err=%v，想要 true/nil", added, err)
	}
	if _, added, err := s.Upsert(textItem("b")); err != nil || !added {
		t.Fatalf("第二条 added=%v err=%v，想要 true/nil", added, err)
	}

	stored, added, err := s.Upsert(textItem("a"))
	if err != nil {
		t.Fatalf("重复收录失败: %v", err)
	}
	if added {
		t.Fatalf("同内容重复复制不应新增条目")
	}
	if stored.Pinned {
		t.Fatalf("新条目不应是置顶")
	}
	if got := s.Count(); got != 2 {
		t.Fatalf("条目数 = %d，想要 2", got)
	}
	if top := s.Items()[0]; top.Text != "a" {
		t.Fatalf("首位 = %q，想要刚复制的 a", top.Text)
	}
}

func TestDedupeDoesNotEvictAtLimit(t *testing.T) {
	s, db := openTestStore(t, 1)
	defer db.Close()

	if _, _, err := s.Upsert(textItem("only")); err != nil {
		t.Fatalf("收录失败: %v", err)
	}
	// 到达上限后重复复制同一条：不应把唯一的条目淘汰掉，也不该新增。
	if _, added, err := s.Upsert(textItem("only")); err != nil || added {
		t.Fatalf("重复收录 added=%v err=%v", added, err)
	}
	if got := s.Count(); got != 1 {
		t.Fatalf("条目数 = %d，想要 1", got)
	}
	if s.Items()[0].Text != "only" {
		t.Fatalf("条目内容丢失: %+v", s.Items()[0])
	}
}

func TestDedupeKeepsPin(t *testing.T) {
	s, db := openTestStore(t, 100)
	defer db.Close()

	stored, _, err := s.Upsert(textItem("keep me"))
	if err != nil {
		t.Fatalf("收录失败: %v", err)
	}
	if err := s.SetPinned(stored.ID, true); err != nil {
		t.Fatalf("置顶失败: %v", err)
	}
	if _, _, err := s.Upsert(textItem("keep me")); err != nil {
		t.Fatalf("重复收录失败: %v", err)
	}
	if !s.Items()[0].Pinned {
		t.Fatalf("重复复制后置顶状态丢失")
	}
}

func TestEvictionSkipsPinned(t *testing.T) {
	s, db := openTestStore(t, 2)
	defer db.Close()

	first, _, _ := s.Upsert(textItem("first"))
	second, _, _ := s.Upsert(textItem("second"))
	_ = second
	if err := s.SetPinned(first.ID, true); err != nil {
		t.Fatalf("置顶失败: %v", err)
	}

	// 非置顶已有 1 条（second），再加 third、fourth 会各挤掉一个最旧的非置顶。
	if _, _, err := s.Upsert(textItem("third")); err != nil {
		t.Fatalf("收录 third 失败: %v", err)
	}
	if _, _, err := s.Upsert(textItem("fourth")); err != nil {
		t.Fatalf("收录 fourth 失败: %v", err)
	}

	// 置顶不占保留名额：1 条置顶 + 2 条非置顶 = 3 条，最旧的非置顶（second）被挤掉。
	items := s.Items()
	if len(items) != 3 {
		t.Fatalf("条目数 = %d，想要 3（置顶不占名额）", len(items))
	}
	if !items[0].Pinned || items[0].Text != "first" {
		t.Fatalf("置顶条目被淘汰了: %+v", items[0])
	}
	kept := map[string]bool{}
	for _, it := range items[1:] {
		kept[it.Text] = true
	}
	if !kept["third"] || !kept["fourth"] {
		t.Fatalf("保留的非置顶不对: %+v", kept)
	}
	if kept["second"] {
		t.Fatalf("最旧的非置顶 second 应被淘汰")
	}
}

func TestClearKeepsPinned(t *testing.T) {
	s, db := openTestStore(t, 100)
	defer db.Close()

	pinned, _, _ := s.Upsert(textItem("pinned"))
	if err := s.SetPinned(pinned.ID, true); err != nil {
		t.Fatalf("置顶失败: %v", err)
	}
	if _, _, err := s.Upsert(textItem("plain")); err != nil {
		t.Fatalf("收录失败: %v", err)
	}

	n, err := s.Clear()
	if err != nil {
		t.Fatalf("清空失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("清空条数 = %d，想要 1", n)
	}
	items := s.Items()
	if len(items) != 1 || items[0].Text != "pinned" {
		t.Fatalf("清空后剩余 = %+v，想要只剩置顶条目", items)
	}
}

func TestPersistReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.db")

	db, err := corestore.Open(path)
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	s, err := Open(db, 100)
	if err != nil {
		t.Fatalf("打开历史失败: %v", err)
	}
	if _, _, err := s.Upsert(textItem("survives restart")); err != nil {
		t.Fatalf("收录失败: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("关闭数据库失败: %v", err)
	}

	db2, err := corestore.Open(path)
	if err != nil {
		t.Fatalf("重新打开数据库失败: %v", err)
	}
	defer db2.Close()
	s2, err := Open(db2, 100)
	if err != nil {
		t.Fatalf("重新打开历史失败: %v", err)
	}
	if got := s2.Count(); got != 1 {
		t.Fatalf("重启后条目数 = %d，想要 1", got)
	}
	if s2.Items()[0].Text != "survives restart" {
		t.Fatalf("重启后内容丢失: %+v", s2.Items()[0])
	}
}

func TestSearchMatchesTextAndSource(t *testing.T) {
	s, db := openTestStore(t, 100)
	defer db.Close()

	it := textItem("hello world")
	it.Source = "chrome.exe"
	if _, _, err := s.Upsert(it); err != nil {
		t.Fatalf("收录失败: %v", err)
	}
	if _, _, err := s.Upsert(textItem("unrelated")); err != nil {
		t.Fatalf("收录失败: %v", err)
	}

	if got := len(s.Search("WORLD")); got != 1 {
		t.Fatalf("搜索 WORLD 命中 %d 条，想要 1", got)
	}
	if got := len(s.Search("chrome")); got != 1 {
		t.Fatalf("搜索 chrome 命中 %d 条，想要 1", got)
	}
	if got := len(s.Search("")); got != 2 {
		t.Fatalf("空查询应返回全部，得到 %d 条", got)
	}
}

func TestMemoryOnlyStore(t *testing.T) {
	s, err := Open(nil, 100)
	if err != nil {
		t.Fatalf("仅内存模式打开失败: %v", err)
	}
	if !s.MemoryOnly() {
		t.Fatalf("MemoryOnly 应为 true")
	}
	if _, _, err := s.Upsert(textItem("in memory")); err != nil {
		t.Fatalf("仅内存模式收录失败: %v", err)
	}
	if s.Count() != 1 {
		t.Fatalf("仅内存模式条目数 = %d", s.Count())
	}
}

func TestSetMaxTrimsOldestUnpinned(t *testing.T) {
	s, db := openTestStore(t, 100)
	defer db.Close()

	pinned, _, _ := s.Upsert(textItem("pinned"))
	if err := s.SetPinned(pinned.ID, true); err != nil {
		t.Fatalf("置顶失败: %v", err)
	}
	for _, text := range []string{"a", "b", "c"} {
		if _, _, err := s.Upsert(textItem(text)); err != nil {
			t.Fatalf("收录失败: %v", err)
		}
	}

	if err := s.SetMax(2); err != nil {
		t.Fatalf("调整上限失败: %v", err)
	}
	items := s.Items()
	if len(items) != 3 {
		t.Fatalf("1 置顶 + 2 非置顶 = 3 条，得到 %d", len(items))
	}
	if !items[0].Pinned {
		t.Fatalf("置顶条目被裁剪: %+v", items[0])
	}
	for _, it := range items[1:] {
		if it.Text == "a" {
			t.Fatalf("最旧的非置顶条目应被裁剪")
		}
	}
}

func TestPruneImagesKeepsReferenced(t *testing.T) {
	dir := t.TempDir()
	s, db := openTestStore(t, 100)
	defer db.Close()

	referenced := filepath.Join(dir, "kept.png")
	orphan := filepath.Join(dir, "orphan.png")
	for _, path := range []string{referenced, orphan} {
		if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Upsert(Item{
		Kind: KindImage, Preview: "PNG", Hash: hashBytes([]byte("img")),
		Path: referenced, Width: 10, Height: 10,
	}); err != nil {
		t.Fatalf("收录图片条目失败: %v", err)
	}

	removed, err := s.PruneImages(dir)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("应删除 1 个孤儿文件，得到 %d", removed)
	}
	if _, err := os.Stat(referenced); err != nil {
		t.Fatalf("被引用的图片被误删: %v", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("孤儿图片未被删除")
	}
}
