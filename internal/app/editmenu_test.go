package app

import (
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// TestEditMenuLabelsLocalized 守住「右键菜单不该是英文」这条：
// 聊天消息区、笔记预览的文本选择都靠 PageConfig.EditMenu 拿词表。
func TestEditMenuLabelsLocalized(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	labels := editMenuLabels(i18n)
	if labels == nil {
		t.Fatal("中文环境下应给出编辑菜单词表")
	}
	want := map[string]string{
		"剪切": labels.Cut,
		"复制": labels.Copy,
		"粘贴": labels.Paste,
		"全选": labels.SelectAll,
	}
	for expected, got := range want {
		if got != expected {
			t.Fatalf("菜单词 = %q，想要 %q", got, expected)
		}
	}
	if editMenuLabels(nil) != nil {
		t.Fatal("没有 i18n 时应交回 nil，让框架用默认词")
	}
}
