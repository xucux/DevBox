package tools

import (
	"slices"
	"testing"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/kit"
)

// 工具箱首页卡片右键菜单：按当前固定状态显示「固定到标题栏 / 从标题栏取消固定」，
// 点击后把工具 ID 回传给装配层（外壳），且不改当前页。
func TestToolCardContextMenuPins(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	pinned := map[string]bool{}
	var calls []string
	f := New(Deps{
		I18n:      i18n,
		Pinned:    func(id string) bool { return pinned[id] },
		TogglePin: func(id string) { calls = append(calls, id); pinned[id] = !pinned[id] },
	})
	s := openToolPage(t, f, kit.ThemeMono, false, 900, 760)
	label := i18n.T("tools.tool.encoding")
	hit, ok := s.Hit(label)
	if !ok {
		t.Fatalf("首页找不到工具卡片 %q", label)
	}
	b := hit.Bounds
	if err := s.Driver().ClickButton(b.X+b.Width/2, b.Y+b.Height/2, gfx.PointerButtonSecondary); err != nil {
		t.Fatal(err)
	}
	if err := s.ClickLabel(i18n.T("tools.pin")); err != nil {
		t.Fatalf("右键菜单里没有「固定到标题栏」：%v", err)
	}
	if !slices.Equal(calls, []string{"encoding"}) {
		t.Fatalf("固定回调 = %v，想要 [encoding]", calls)
	}
	if f.active != toolHome {
		t.Fatalf("右键固定不应打开工具：active=%q", f.active)
	}

	// 已固定后（外壳此时会重绘）右键菜单文案翻转，再点即取消固定。
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	hit, ok = s.Hit(label)
	if !ok {
		t.Fatalf("固定后首页找不到工具卡片 %q", label)
	}
	b = hit.Bounds
	if err := s.Driver().ClickButton(b.X+b.Width/2, b.Y+b.Height/2, gfx.PointerButtonSecondary); err != nil {
		t.Fatal(err)
	}
	if err := s.ClickLabel(i18n.T("tools.unpin")); err != nil {
		t.Fatalf("已固定卡片的右键菜单应显示「从标题栏取消固定」：%v", err)
	}
	if !slices.Equal(calls, []string{"encoding", "encoding"}) || pinned["encoding"] {
		t.Fatalf("取消固定失败：calls=%v pinned=%v", calls, pinned["encoding"])
	}
}
