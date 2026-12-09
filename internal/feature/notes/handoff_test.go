package notes

import (
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
)

// 便签「转笔记」走 handoff：验证标题成为文件名、正文带标题前缀。
func TestReceiveCreatesNote(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{Store: store, I18n: i18n, Cfg: core.Default()})
	handoff.Register("notes", f)

	if err := handoff.Send("notes", handoff.Payload{
		Kind:  "markdown",
		Title: "周三前定轮询间隔",
		Text:  "周三前把剪贴板监控的轮询间隔定下来",
	}); err != nil {
		t.Fatal(err)
	}

	list, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("应新建 1 篇笔记，得到 %d", len(list))
	}
	if list[0].Rel != "周三前定轮询间隔.md" {
		t.Fatalf("文件名应取自标题，得到 %q", list[0].Rel)
	}
	content, _, err := store.Read(list[0].Rel)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(content, "# 周三前定轮询间隔") {
		t.Fatalf("正文应带标题前缀: %q", content)
	}
	if f.active != list[0].Rel {
		t.Fatalf("转完应打开新笔记，active=%q", f.active)
	}
}

// 同名标题不能覆盖已有文件。
func TestCreateWithTitleAvoidsOverwrite(t *testing.T) {
	store, _ := NewStore(t.TempDir())
	first, err := store.CreateWithTitle("重名", "一")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateWithTitle("重名", "二")
	if err != nil {
		t.Fatal(err)
	}
	if first.Rel == second.Rel {
		t.Fatalf("重名标题覆盖了已有文件: %q", first.Rel)
	}
}
