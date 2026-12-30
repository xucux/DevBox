package tools

import (
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// 速查手册收进工具箱：目录里有卡片，点击卡片与 OpenTool 都走 OpenPage 跳到 manual 页，
// 不切工具箱内部 active；没注入跳转（测试）时 OpenTool 返回 false 且不改 active。
func TestManualCardRoutesToManualPage(t *testing.T) {
	f := newTestFeature(t)
	var opened []string
	f.deps.OpenPage = func(id string) { opened = append(opened, id) }

	var entry kit.ToolEntry
	found := false
	for _, e := range f.ToolEntries() {
		if e.ID == "manual" {
			entry, found = e, true
		}
	}
	if !found {
		t.Fatal("工具箱目录缺少速查手册入口")
	}
	if entry.Icon.ViewBox == 0 || entry.Title != f.deps.I18n.T("nav.manual") || entry.Desc == "" {
		t.Fatalf("速查手册条目信息不完整: %+v", entry)
	}

	if !f.OpenTool("manual") || len(opened) != 1 || opened[0] != "manual" {
		t.Fatalf("OpenTool(manual) 应经 OpenPage 跳转: opened=%v", opened)
	}
	if f.active != toolHome {
		t.Fatalf("跳转型入口不应改工具箱 active: %q", f.active)
	}

	// 首页点卡片同样跳转。
	s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 1400)
	if err := s.ClickLabel(entry.Title); err != nil {
		t.Fatalf("点击速查手册卡片失败: %v", err)
	}
	if len(opened) != 2 || opened[1] != "manual" || f.active != toolHome {
		t.Fatalf("点击卡片应跳到 manual: opened=%v active=%q", opened, f.active)
	}

	// 装配层未注入跳转时：OpenTool 返回 false、不改 active。
	f.deps.OpenPage = nil
	f.active = toolCalc
	if f.OpenTool("manual") || f.active != toolCalc {
		t.Fatal("未注入跳转时 OpenTool(manual) 应返回 false 且不改 active")
	}
}
