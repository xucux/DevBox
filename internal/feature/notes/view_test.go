package notes

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 按最小窗口扣除主导航后的内容宽度，验证键盘输入、搜索行命中和长标题下的工具栏。
func TestCompactNotesWorkspace(t *testing.T) {
	for _, lang := range kit.Langs() {
		t.Run(string(lang), func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			store, err := NewStore(t.TempDir())
			must(err)
			i18n, err := kit.NewI18n(lang)
			must(err)
			cfg := core.Default()
			f := New(Deps{Store: store, I18n: i18n, Cfg: cfg})
			theme := kit.Build(kit.ThemeDeepSeek, lang == kit.LangZH)
			page := ui.NewPage(ui.PageConfig{Theme: &theme, View: f.View})
			s, err := headless.Open(ui.Configure(page, app.Config{Width: 707, Height: 519}), nil, headless.Options{Strict: true})
			must(err)
			t.Cleanup(s.Close)
			if !s.HasText(i18n.T("notes.empty")) || s.HasText(i18n.T("notes.saved")) {
				t.Fatal("空目录只提示创建或导入笔记")
			}
			must(s.ClickLabel(i18n.T("notes.newNote")))
			if f.active == "" {
				t.Fatal("空态按钮没有创建笔记")
			}

			const rel = "docs/API reference with a long file name to check the toolbar width.md"
			must(store.Write(rel, "# API\n\nRelease checklist"))
			f.OnShow()
			must(s.Frame())
			must(s.ClickLabel(i18n.T("notes.search")))
			must(s.Type("unmatched"))
			if !s.HasText(i18n.T("notes.noMatch")) {
				t.Fatal("无匹配时缺少提示")
			}
			must(s.ClickLabel(i18n.T("notes.clearSearch")))
			if f.query != "" || !s.HasText("docs") {
				t.Fatal("清空搜索后应恢复目录树")
			}
			must(s.Type("checklist"))
			hit, ok := s.Hit("API")
			if !ok || !s.HasText("release") {
				t.Fatal("清空后应能继续输入并搜索正文")
			}
			// 点击命中摘要的位置，验证摘要和标题共用一个命中区域。
			b := hit.Bounds
			must(s.Click(b.X+b.Width/2, b.Y+b.Height-12))
			if f.active != rel {
				t.Fatal("点击摘要未打开对应笔记")
			}
			if preview, ok := s.Hit(i18n.T("notes.modePreview")); !ok || preview.Bounds.X+preview.Bounds.Width > 707 {
				t.Fatal("长文件名挤出了工具栏的预览按钮")
			}
			must(s.ClickLabel(i18n.T("notes.modeSplit")))
			must(s.ClickLabel(i18n.T("notes.modePreview")))
			if cfg.Notes.View != "preview" || f.active != rel {
				t.Fatal("窄窗下切换模式应保留活动笔记并保存视图偏好")
			}
		})
	}
}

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
	f.open("待办.md")
	s := f.cur()
	if s == nil {
		t.Fatal("打开笔记应建立编辑会话")
	}
	if err := s.editor.ReplaceRanges([]text.Replacement{{
		Range: text.Range{Start: 0, End: s.editor.RuneCount()},
		Text:  "# 购物清单\n\n牛奶、鸡蛋、路由器\n",
	}}); err != nil {
		t.Fatal(err)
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

// 目录树：目录行、折叠跳过子树、展开后子目录与笔记按深度缩进出现。
func TestBuildTree(t *testing.T) {
	root := t.TempDir()
	store, _ := NewStore(root)
	for rel, body := range map[string]string{
		"a.md":       "# 根笔记\n",
		"工作/b.md":    "# 部署\n",
		"工作/子级/c.md": "# 子级\n",
		"归档/d.md":    "# 归档\n",
	} {
		if err := store.Write(rel, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateGroup("空目录"); err != nil {
		t.Fatal(err)
	}

	i18n, _ := kit.NewI18n(kit.LangZH)
	f := New(Deps{Store: store, I18n: i18n})
	f.notes, _ = store.List()

	// 全收起：只有顶层目录行（含空目录）+ 根笔记。
	rows := f.buildTree()
	folders := 0
	notes := 0
	for _, r := range rows {
		if r.folder {
			folders++
		} else {
			notes++
		}
	}
	if folders != 3 { // 工作 / 归档 / 空目录
		t.Fatalf("顶层目录应有 3 个，得到 %d: %+v", folders, rows)
	}
	if notes != 1 {
		t.Fatalf("根笔记应只有 1 条，得到 %d", notes)
	}

	// 展开「工作」：子级目录与 b.md 出现。
	f.treeExpanded["工作"] = true
	rows = f.buildTree()
	depths := map[string]int{}
	for _, r := range rows {
		depths[r.label] = r.depth
	}
	if depths["子级"] != 1 || depths["部署"] != 1 {
		t.Fatalf("展开后应有子级行: %v", depths)
	}

	// 父目录收起后，子目录的展开状态不再显示。
	delete(f.treeExpanded, "工作")
	f.treeExpanded["工作/子级"] = true
	rows = f.buildTree()
	for _, r := range rows {
		if r.label == "子级笔记" || r.label == "子级" {
			t.Fatalf("父目录收起后不应出现子级行: %+v", rows)
		}
	}
}

// 目录改名/移动后，展开态与 active 都要迁到新路径。
func TestRemapAfterGroupMove(t *testing.T) {
	root := t.TempDir()
	store, _ := NewStore(root)
	if err := store.Write("旧目录/a.md", "# A\n"); err != nil {
		t.Fatal(err)
	}
	i18n, _ := kit.NewI18n(kit.LangZH)
	f := New(Deps{Store: store, I18n: i18n})
	f.notes, _ = store.List()
	f.treeExpanded = map[string]bool{"旧目录": true, "旧目录/子": true}
	f.active = "旧目录/a.md"

	f.remapAfterGroupMove("旧目录", "新目录")
	if f.active != "新目录/a.md" {
		t.Fatalf("active 应跟随新路径: %q", f.active)
	}
	if !f.treeExpanded["新目录"] || !f.treeExpanded["新目录/子"] {
		t.Fatalf("展开态应迁移: %v", f.treeExpanded)
	}
	if f.treeExpanded["旧目录"] {
		t.Fatal("旧路径的展开态应清除")
	}
}
