package app

import "testing"

func TestTrayIconIsTemplate(t *testing.T) {
	icon := trayIcon()
	if !icon.Template {
		t.Fatal("normal tray icon should be a template icon")
	}
	if icon.Size != 32 || len(icon.RGBA) != 32*32*4 {
		t.Fatalf("normal icon = %d/%d", icon.Size, len(icon.RGBA))
	}
}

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
	// 墨迹外仍应透明，避免整块底色。
	corner := 0
	if icon.RGBA[corner+3] != 0 {
		t.Fatalf("top-left should stay transparent, alpha = %d", icon.RGBA[corner+3])
	}
}

// TestTrayIconPixelShape 守住托盘图标的像素骨架：斜开的箱盖、方箱描边、挖空的屏幕。
//
// 这三处是「一眼能认出是同一个图标」的关键，改绘制代码时别把它们改没了。
func TestTrayIconPixelShape(t *testing.T) {
	icon := trayIcon()
	alpha := func(x, y int) uint8 {
		return icon.RGBA[(y*32+x)*4+3]
	}

	// 屏幕中心镂空（模板图标里透明 = 洞）。
	if alpha(16, 18) != 0 {
		t.Fatalf("屏幕中心应该是镂空的，alpha = %d", alpha(16, 18))
	}
	// 箱体左边框实心。
	if alpha(5, 18) == 0 {
		t.Fatal("箱体左边框应该是实心的")
	}
	// 箱体右边框实心。
	if alpha(26, 18) == 0 {
		t.Fatal("箱体右边框应该是实心的")
	}
	// 盖子：顶行窄、底行宽，中间要连成实心。
	if alpha(16, 2) == 0 {
		t.Fatal("箱盖顶部应该是实心的")
	}
	if alpha(10, 6) == 0 || alpha(23, 6) == 0 {
		t.Fatal("箱盖底行应该比顶行宽")
	}
	// 盖子与箱体之间要留空，否则糊成一坨。
	if alpha(16, 7) != 0 {
		t.Fatalf("盖子与箱体之间应该留空，alpha = %d", alpha(16, 7))
	}
}
