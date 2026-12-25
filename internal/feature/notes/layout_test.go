package notes

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 列表标题改用文件名；文章目录默认折叠、点击覆盖展开、点击条目移动光标；
// 右键菜单出现导出笔记。
func TestNotesOutlineAndExportMenu(t *testing.T) {
	for _, lang := range kit.Langs() {
		t.Run(string(lang), func(t *testing.T) {
			store, err := NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			content := "# 大标题\n\n正文\n\n## 二级标题\n\n更多正文\n"
			if err := store.Write("guide.md", content); err != nil {
				t.Fatal(err)
			}
			i18n, err := kit.NewI18n(lang)
			if err != nil {
				t.Fatal(err)
			}
			cfg := core.Default()
			f := New(Deps{Store: store, I18n: i18n, Cfg: cfg})
			theme := kit.Build(kit.ThemeDeepSeek, lang == kit.LangZH)
			page := ui.NewPage(ui.PageConfig{Theme: &theme, View: f.View})
			s, err := headless.Open(ui.Configure(page, app.Config{Width: 980, Height: 640}), nil, headless.Options{Strict: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			if err := s.Frame(); err != nil {
				t.Fatal(err)
			}
			if f.active != "guide.md" {
				t.Fatalf("active = %q", f.active)
			}
			if _, ok := s.Hit("guide"); !ok {
				t.Fatal("列表应显示文件名 guide 而不是正文大标题")
			}
			if _, ok := s.Hit("大标题"); ok {
				t.Fatal("列表不应显示正文首个大标题")
			}

			// 文章目录默认折叠。
			if f.tocOpen {
				t.Fatal("文章目录默认应折叠")
			}
			if err := s.ClickLabel(i18n.T("notes.toc")); err != nil {
				t.Fatal(err)
			}
			if !f.tocOpen || !s.HasText("二级标题") {
				t.Fatal("点击文章目录应展开并显示标题")
			}
			if err := s.ClickLabel("二级标题"); err != nil {
				t.Fatal(err)
			}
			wantCaret := utf8RuneCount("# 大标题\n\n正文\n\n")
			if got := f.cur().editor.Caret(); got != wantCaret {
				t.Fatalf("点击目录条目后光标 = %d, want %d", got, wantCaret)
			}
			if err := s.ClickLabel(i18n.T("notes.toc")); err != nil {
				t.Fatal(err)
			}
			if f.tocOpen {
				t.Fatal("再次点击应收起文章目录")
			}

			// 右键菜单出现导出笔记。
			if err := s.RightClickLabel("guide"); err != nil {
				t.Fatal(err)
			}
			if err := s.Frame(); err != nil {
				t.Fatal(err)
			}
			if !s.HasText(i18n.T("notes.exportNote")) {
				t.Fatal("笔记右键菜单缺少导出笔记")
			}
		})
	}
}

func utf8RuneCount(s string) int { return len([]rune(s)) }

// 拖拽中间分栏改变目录栏宽度并写回配置；导出内容优先取当前草稿。
func TestNotesSplitDragAndExportContent(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write("a.md", "# A\n\n原始\n"); err != nil {
		t.Fatal(err)
	}
	if err := store.Write("b.md", "# B\n\n磁盘内容\n"); err != nil {
		t.Fatal(err)
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	f := New(Deps{Store: store, I18n: i18n, Cfg: cfg})
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{Theme: &theme, View: f.View})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 980, Height: 640}), nil, headless.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	if f.split.Pos != defaultListWidth {
		t.Fatalf("默认目录栏宽度 = %v", f.split.Pos)
	}
	start := f.split.Pos
	if err := s.Press(start, 300); err != nil {
		t.Fatal(err)
	}
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := s.Move(start+60, 300); err != nil {
		t.Fatal(err)
	}
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(start+60, 300); err != nil {
		t.Fatal(err)
	}
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	if f.split.Pos < start+40 {
		t.Fatalf("拖拽后目录栏宽度 = %v，应明显变宽", f.split.Pos)
	}
	if cfg.Notes.ListWidth != f.split.Pos {
		t.Fatalf("宽度未写回配置: cfg=%v pos=%v", cfg.Notes.ListWidth, f.split.Pos)
	}

	// 当前笔记草稿未保存时导出内容取草稿；其他笔记取磁盘。
	f.cur().field.SetText("# A\n\n草稿修改\n")
	got, err := f.exportContent("a.md")
	if err != nil || got != "# A\n\n草稿修改\n" {
		t.Fatalf("当前笔记导出内容 = %q, %v", got, err)
	}
	got, err = f.exportContent("b.md")
	if err != nil || got != "# B\n\n磁盘内容\n" {
		t.Fatalf("其他笔记导出内容 = %q, %v", got, err)
	}
}

// 顶栏顺序：历史快照紧挨保存图标右侧，在自动保存胶囊之前。
func TestHistoryButtonRightOfSave(t *testing.T) {
	f, _, _, _ := newNotesFeature(t, map[string]string{"a.md": "# A\n\n正文\n"})
	s := openNotesSession(t, f, 1080, 680)
	// 保存按钮未改动时是禁用态，先改成脏草稿让它可命中。
	replaceDraft(t, f, "a.md", "# A\n\n改了一行\n")
	mustNoErr(t, s.Frame())
	bounds := func(key string) gfx.Rect {
		t.Helper()
		hit, ok := s.Hit(f.deps.I18n.T(key))
		if !ok {
			t.Fatalf("顶栏找不到 %q", key)
		}
		return hit.Bounds
	}
	save := bounds("notes.save")
	history := bounds("notes.history")
	auto := bounds("notes.autoSave")
	if history.X < save.X+save.Width {
		t.Fatalf("历史快照应在保存图标右侧: save=%+v history=%+v", save, history)
	}
	if auto.X < history.X+history.Width {
		t.Fatalf("自动保存应在历史快照右侧: history=%+v auto=%+v", history, auto)
	}
}
