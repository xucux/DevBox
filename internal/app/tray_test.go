package app

import (
	"testing"

	vivaapp "github.com/vivaui/viva/app"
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
