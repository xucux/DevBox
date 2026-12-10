package notes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 全文搜索：正文命中（标题不含关键词）也要过滤出来，且摘要行带上命中上下文。
func TestFilteredContentSearch(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write("部署手册.md", "# 部署\n\n轮询间隔要设成 500 毫秒。\n"); err != nil {
		t.Fatal(err)
	}
	if err := store.Write("待办.md", "# 购物清单\n\n牛奶、鸡蛋\n"); err != nil {
		t.Fatal(err)
	}

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{Store: store, I18n: i18n, Cfg: core.Default()})
	f.notes, _ = store.List()
	f.refreshIndex() // 无 application → 同步补索引

	if len(f.index) != 2 {
		t.Fatalf("索引应有 2 条，得到 %d", len(f.index))
	}

	f.query = "轮询间隔"
	got := f.filtered()
	if len(got) != 1 || got[0].Rel != "部署手册.md" {
		t.Fatalf("正文应命中部署手册，得到 %v", got)
	}
	snippet := f.contentSnippet("部署手册.md", "轮询间隔")
	if !strings.Contains(snippet, "轮询间隔") {
		t.Fatalf("摘要应包含命中词: %q", snippet)
	}
	if strings.ContainsAny(snippet, "\n\r") {
		t.Fatalf("摘要应折成单行: %q", snippet)
	}

	// flush 落盘后索引要跟着当前草稿走，不需要重读磁盘。
	// openedAt/openedSize 与磁盘现状对齐，绕开外部修改冲突检测。
	f.active = "待办.md"
	f.saved = "# 购物清单\n\n牛奶、鸡蛋\n"
	f.draft = "# 购物清单\n\n牛奶、鸡蛋、路由器\n"
	if info, err := os.Stat(filepath.Join(root, "待办.md")); err == nil {
		f.openedAt = info.ModTime()
		f.openedSize = info.Size()
	}
	f.flush()
	f.query = "路由器"
	if got := f.filtered(); len(got) != 1 || got[0].Rel != "待办.md" {
		t.Fatalf("保存后的新词应能命中: %v", got)
	}
}

// 视图模式与目录栏显隐的界面记忆要写回配置。
func TestViewPrefsPersist(t *testing.T) {
	root := t.TempDir()
	store, _ := NewStore(root)
	i18n, _ := kit.NewI18n(kit.LangZH)
	cfg := core.Default()
	saved := 0
	f := New(Deps{Store: store, I18n: i18n, Cfg: cfg, SaveConfig: func() error {
		saved++
		return nil
	}})

	f.viewMode = viewSplit
	f.listHidden = true
	f.persistViewPrefs()
	if cfg.Notes.View != "split" || !cfg.Notes.HideList {
		t.Fatalf("配置未写入: view=%q hideList=%v", cfg.Notes.View, cfg.Notes.HideList)
	}
	if saved != 1 {
		t.Fatalf("应落盘一次，实际 %d 次", saved)
	}

	// 没有变化不再写盘。
	f.persistViewPrefs()
	if saved != 1 {
		t.Fatalf("无变化不应重复落盘，实际 %d 次", saved)
	}
}

// bootstrap 恢复上次的模式与目录栏状态。
func TestBootstrapRestoresViewPrefs(t *testing.T) {
	root := t.TempDir()
	store, _ := NewStore(root)
	if err := store.Write("a.md", "# A\n"); err != nil {
		t.Fatal(err)
	}
	i18n, _ := kit.NewI18n(kit.LangZH)
	cfg := core.Default()
	cfg.Notes.View = "preview"
	cfg.Notes.HideList = true
	cfg.Notes.LastOpened = "a.md"

	f := New(Deps{Store: store, I18n: i18n, Cfg: cfg})
	f.bootstrap()
	if f.viewMode != viewPreview {
		t.Fatalf("应恢复预览模式，得到 %d", f.viewMode)
	}
	if !f.listHidden {
		t.Fatal("应恢复目录栏隐藏状态")
	}
	if f.active != "a.md" {
		t.Fatalf("应恢复上次打开的笔记，得到 %q", f.active)
	}
}
