package app

import (
	"strings"
	"testing"

	vivaapp "github.com/vivaui/viva/app"

	"github.com/xucux/devbox/internal/kit"
)

// 托盘图标必须是主 logo 的彩色缩略版：模板（Template=true）会被系统整块染色，
// 任务栏上就变成灰色小图标——这是这次要修掉的原始现象。
func TestTrayIconIsColorLogo(t *testing.T) {
	icon := trayIcon()
	if icon.Template {
		t.Fatal("托盘图标不能是模板图标，否则会被系统染成灰色")
	}
	if icon.Size != 32 || len(icon.RGBA) != 32*32*4 {
		t.Fatalf("normal icon = %d/%d", icon.Size, len(icon.RGBA))
	}
	// 图标中心是蓝色的箱子正面，要有颜色而不是灰阶。
	if alphaAt(icon, 16, 18) == 0 {
		t.Fatal("图标中心应当不透明")
	}
	if isGray(icon, 16, 18) {
		t.Fatal("图标中心应当是彩色的（品牌蓝），不能是灰阶")
	}
	// 圆角外仍是透明：整块铺底色会让任务栏上出现一个方块。
	if alphaAt(icon, 0, 0) != 0 {
		t.Fatal("左上角应当保持透明（圆角裁切）")
	}
}

// 未读图标 = logo + 右上角红点，红点不能被 logo 吃掉。
func TestTrayUnreadIconPaintsRedDot(t *testing.T) {
	icon := trayUnreadIcon()
	if icon.Template {
		t.Fatal("unread icon must keep colors, so Template must be false")
	}
	if icon.Size != 32 || len(icon.RGBA) != 32*32*4 {
		t.Fatalf("unread icon = %d/%d", icon.Size, len(icon.RGBA))
	}

	// 红点中心在 (23, 9)。
	idx := (9*32 + 23) * 4
	r, g, b, a := icon.RGBA[idx], icon.RGBA[idx+1], icon.RGBA[idx+2], icon.RGBA[idx+3]
	if !(r > 180 && g < 120 && b < 120 && a == 255) {
		t.Fatalf("center pixel = rgba(%d,%d,%d,%d), want a red dot", r, g, b, a)
	}
}

// 缩略图必须是 logo 的等比缩小：要同时找到品牌蓝底与屏幕里的薄荷绿像素。
func TestTrayLogoKeepsBrandColors(t *testing.T) {
	icon := trayIcon()
	hasBlue, hasMint := false, false
	for i := 0; i < len(icon.RGBA); i += 4 {
		r, g, b, a := icon.RGBA[i], icon.RGBA[i+1], icon.RGBA[i+2], icon.RGBA[i+3]
		if a == 0 {
			continue
		}
		if b > 150 && int(b) > int(r)+40 && int(b) > int(g)+20 {
			hasBlue = true
		}
		if g > 150 && int(g) > int(r)+40 && b > 100 {
			hasMint = true
		}
	}
	if !hasBlue {
		t.Fatal("托盘图标里找不到品牌蓝")
	}
	if !hasMint {
		t.Fatal("托盘图标里找不到屏幕的薄荷绿")
	}
}

// alphaAt / isGray 是测试里的像素读取小工具。
func alphaAt(icon vivaapp.StatusIcon, x, y int) uint8 {
	return icon.RGBA[(y*icon.Size+x)*4+3]
}

func isGray(icon vivaapp.StatusIcon, x, y int) bool {
	idx := (y*icon.Size + x) * 4
	r, g, b := int(icon.RGBA[idx]), int(icon.RGBA[idx+1]), int(icon.RGBA[idx+2])
	return max(r, max(g, b))-min(r, min(g, b)) <= 6
}

// 托盘菜单：新增的「检查更新」「开源地址」要出现、要能真的调到注入的动作，
// 且「退出」永远是最后一项（分隔线之后）。原生菜单点不到，所以只测条目与动作。
func TestTrayMenuItemsAndActions(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	var toggled, checked, opened int
	deps := trayDeps{
		I18n:        i18n,
		TogglePanel: func() { toggled++ },
		CheckUpdate: func() { checked++ },
		OpenRepo:    func() { opened++ },
	}

	var tooltip string
	items := buildTrayMenu(deps, 0, func(value string) { tooltip = value })
	if tooltip != "DevBox" {
		t.Fatalf("无未读时托盘提示应为 DevBox，实际 %q", tooltip)
	}

	byID := map[string]vivaapp.MenuItem{}
	for idx, item := range items {
		if item.ID != "" {
			byID[item.ID] = item
		}
		if item.Title == "" && !item.Separator {
			t.Fatalf("第 %d 项既无标题也不是分隔线", idx)
		}
	}
	for _, id := range []string{"tray.show", "tray.hide", "tray.mini", "tray.check-update", "tray.repo", "tray.quit"} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("托盘菜单缺少 %q（现有条目：%v）", id, items)
		}
	}
	last := items[len(items)-1]
	if last.ID != "tray.quit" {
		t.Fatalf("最后一项应当是退出，实际 %+v", last)
	}

	byID["tray.mini"].OnSelect()
	byID["tray.check-update"].OnSelect()
	byID["tray.repo"].OnSelect()
	if toggled != 1 || checked != 1 || opened != 1 {
		t.Fatalf("动作没调对：mini=%d check=%d repo=%d", toggled, checked, opened)
	}

	// 有未读时多一条「局域网聊天 · n 条未读」，提示也带上条数。
	withUnread := buildTrayMenu(trayDeps{
		I18n:     i18n,
		Unread:   func() int { return 3 },
		OpenChat: func() {},
	}, 3, func(value string) { tooltip = value })
	found := false
	for _, item := range withUnread {
		if item.ID == "tray.lanchat-unread" {
			found = true
		}
	}
	if !found {
		t.Fatalf("有未读时缺少聊天引导项：%v", withUnread)
	}
	if !strings.Contains(tooltip, "3") {
		t.Fatalf("未读提示应当带条数，实际 %q", tooltip)
	}

	// 两条可选动作都没注入时不留空分隔线（测试/降级路径）。
	plain := buildTrayMenu(trayDeps{I18n: i18n}, 0, nil)
	separators := 0
	for _, item := range plain {
		if item.Separator {
			separators++
		}
	}
	if separators != 1 {
		t.Fatalf("没有可选动作时应当只剩退出前的分隔线，实际 %d 条", separators)
	}
}
