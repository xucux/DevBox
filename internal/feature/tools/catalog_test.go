package tools

import (
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// 目录与直达接口是外壳标题栏/下拉菜单/命令面板的唯一入口：条目齐全、顺序与工具目录一致，
// OpenTool 命中即切页，未知 ID 不改当前页；切换语言后标题要重新取词。
func TestToolEntriesAndOpenTool(t *testing.T) {
	f := newTestFeature(t)
	entries := f.ToolEntries()
	if len(entries) != len(toolCatalog) {
		t.Fatalf("目录 %d 项，想要 %d 项", len(entries), len(toolCatalog))
	}
	for i, e := range entries {
		want := toolCatalog[i]
		if e.ID != string(want.id) || e.Title != f.deps.I18n.T(want.titleKey) || e.Group != f.deps.I18n.T(groupTitleKey(want.group)) {
			t.Fatalf("第 %d 项 = %+v，与 toolCatalog 第 %d 项不一致", i, e, i)
		}
		if e.Icon.ViewBox == 0 || e.Desc == "" {
			t.Fatalf("第 %d 项缺少图标或说明：%+v", i, e)
		}
	}

	if !f.OpenTool(string(toolCalc)) || f.active != toolCalc {
		t.Fatalf("OpenTool(calc) 后 active = %q", f.active)
	}
	if f.OpenTool("not-a-tool") || f.active != toolCalc {
		t.Fatalf("未知 ID 不该改动当前工具：active = %q", f.active)
	}

	zh := entries[0].Title
	f.deps.I18n.SetLang(kit.LangEN)
	en := f.ToolEntries()
	if en[0].Title == zh {
		t.Fatalf("切到英文后标题仍是 %q", en[0].Title)
	}
}
