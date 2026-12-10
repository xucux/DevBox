package notes

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "notes")
	s, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func TestCreateReadWrite(t *testing.T) {
	s, root := newStore(t)

	note, err := s.Create("work")
	if err != nil {
		t.Fatal(err)
	}
	if note.Group != "work" {
		t.Fatalf("新笔记应在 work 分组，得到 %q", note.Group)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(note.Rel))); err != nil {
		t.Fatalf("文件未创建: %v", err)
	}

	content := "# 设计约定\n\n- 参数用 camelCase\n"
	if err := s.Write(note.Rel, content); err != nil {
		t.Fatal(err)
	}

	got, info, err := s.Read(note.Rel)
	if err != nil {
		t.Fatal(err)
	}
	if got != content {
		t.Fatalf("回读内容不一致:\n%q", got)
	}
	if info.Size() == 0 {
		t.Fatal("文件大小不应为 0")
	}
}

func TestListTitlesAndGroups(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Write("work/api.md", "# API 约定\n\n正文\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("草稿.md", "随手记一行\n"); err != nil {
		t.Fatal(err)
	}

	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("应有 2 篇，得到 %d", len(list))
	}
	// 排序：分组在前（空串 group 最先），所以「根目录」的草稿排第一。
	if list[0].Rel != "草稿.md" || list[0].Title != "随手记一行" {
		t.Fatalf("根目录笔记标题解析不对: %+v", list[0])
	}
	if list[1].Title != "API 约定" || list[1].Group != "work" {
		t.Fatalf("分组/标题解析不对: %+v", list[1])
	}
}

func TestPathTraversalRejected(t *testing.T) {
	s, _ := newStore(t)
	for _, bad := range []string{"../evil.md", "a/../../evil.md", "/abs.md"} {
		if _, err := s.path(bad); err == nil {
			t.Fatalf("路径 %q 应被拒绝", bad)
		}
	}
}

func TestRename(t *testing.T) {
	s, root := newStore(t)
	if err := s.Write("old.md", "# 旧标题\n正文\n"); err != nil {
		t.Fatal(err)
	}

	note, err := s.Rename("old.md", "新名字.md")
	if err != nil {
		t.Fatal(err)
	}
	if note.Rel != "新名字.md" {
		t.Fatalf("重命名后路径 = %q", note.Rel)
	}
	raw, err := os.ReadFile(filepath.Join(root, "新名字.md"))
	if err != nil {
		t.Fatalf("新文件不存在: %v", err)
	}
	if !strings.Contains(string(raw), "正文") {
		t.Fatalf("正文丢了: %q", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "old.md")); !os.IsNotExist(err) {
		t.Fatal("旧文件应已不存在")
	}

	// 分组内重命名不移动目录。
	if err := s.Write("work/api.md", "# API\n"); err != nil {
		t.Fatal(err)
	}
	grouped, err := s.Rename("work/api.md", "接口约定")
	if err != nil {
		t.Fatal(err)
	}
	if grouped.Rel != "work/接口约定.md" || grouped.Group != "work" {
		t.Fatalf("分组内重命名不对: %+v", grouped)
	}

	// 重名自动加序号，不覆盖已有文件。
	if err := s.Write("a.md", "A"); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("b.md", "B"); err != nil {
		t.Fatal(err)
	}
	renamed, err := s.Rename("b.md", "a")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Rel != "a-2.md" {
		t.Fatalf("重名应变成 a-2.md，得到 %q", renamed.Rel)
	}
	if got, _, _ := s.Read("a.md"); got != "A" {
		t.Fatalf("已有文件被覆盖: %q", got)
	}

	// 空文件名被拒绝。
	if _, err := s.Rename("a.md", "   "); err == nil {
		t.Fatal("空文件名应报错")
	}
}

func TestDeleteMovesToBackup(t *testing.T) {
	s, root := newStore(t)
	if err := s.Write("tmp.md", "内容"); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backups")

	if err := s.Delete("tmp.md", backup); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "tmp.md")); !os.IsNotExist(err) {
		t.Fatal("原文件应已移走")
	}
	found := false
	_ = filepath.WalkDir(backup, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), "tmp.md") {
			found = true
		}
		return nil
	})
	if !found {
		t.Fatal("备份目录里找不到被删的笔记")
	}
}

func TestWriteIsAtomic(t *testing.T) {
	s, root := newStore(t)
	if err := s.Write("a.md", "第一版"); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("a.md", "第二版"); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Read("a.md")
	if err != nil {
		t.Fatal(err)
	}
	if got != "第二版" {
		t.Fatalf("内容 = %q", got)
	}
	// 临时文件不应残留。
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

func TestNormalizeCRLF(t *testing.T) {
	s, _ := newStore(t)
	path := filepath.Join(s.Root(), "win.md")
	if err := os.WriteFile(path, []byte("# 标题\r\n正文\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Read("win.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "\r") {
		t.Fatalf("CRLF 未归一化: %q", got)
	}
}

func TestImport(t *testing.T) {
	s, _ := newStore(t)
	src := t.TempDir()

	if err := os.WriteFile(filepath.Join(src, "发布清单.md"), []byte("# 发布\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "发布清单.md"), []byte("# 发布\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "old.MARKDOWN"), []byte("# 旧格式\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "not-md.txt"), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(src, "huge.md")
	if err := os.WriteFile(big, bytes.Repeat([]byte("#"), MaxNoteBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := s.Import([]string{
		filepath.Join(src, "发布清单.md"),
		filepath.Join(src, "发布清单.md"), // 同一个文件导两次 → 重名加序号
		filepath.Join(src, "old.MARKDOWN"),
		filepath.Join(src, "not-md.txt"),
		big,
	})
	if err == nil {
		t.Fatal("部分失败应返回合并错误")
	}
	if !strings.Contains(err.Error(), "not-md.txt") || !strings.Contains(err.Error(), "huge.md") {
		t.Fatalf("错误应点名失败文件: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("应成功导入 3 篇，得到 %d", len(got))
	}
	rels := map[string]bool{}
	for _, n := range got {
		rels[n.Rel] = true
	}
	want := []string{"发布清单.md", "发布清单-2.md", "old.md"}
	for _, rel := range want {
		if !rels[rel] {
			t.Fatalf("缺少 %s，实际 %v", rel, rels)
		}
	}
	for _, rel := range want {
		if _, _, err := s.Read(rel); err != nil {
			t.Fatalf("导入的 %s 读不回来: %v", rel, err)
		}
	}
}

func TestExportZip(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Create("work"); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("work/plan.md", "# 计划\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("root.md", "# 根\n"); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "notes.zip")
	if err := s.ExportZip(dest); err != nil {
		t.Fatal(err)
	}
	file, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	got := map[string]string{}
	for _, f := range file.File {
		if f.Name == "work/plan.md" || f.Name == "root.md" {
			r, _ := f.Open()
			body, _ := io.ReadAll(r)
			r.Close()
			got[f.Name] = string(body)
		}
	}
	if got["root.md"] != "# 根\n" || got["work/plan.md"] != "# 计划\n" {
		t.Fatalf("zip 内容不符: %v", got)
	}
}

func TestSearchBody(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Write("a.md", "# A\r\n内容正文\r\n"); err != nil {
		t.Fatal(err)
	}
	body := s.SearchBody("a.md")
	if strings.Contains(body, "\r") || !strings.Contains(body, "内容正文") {
		t.Fatalf("SearchBody 应返回归一化正文: %q", body)
	}
	if s.SearchBody("不存在.md") != "" {
		t.Fatal("读不到应返回空串")
	}
}
