package lanchat

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
)

func TestRenderAvatarCrop(t *testing.T) {
	// 400×200：左半红、右半蓝，验证居中裁剪与缩放取景。
	src := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			c := color.RGBA{R: 220, A: 255}
			if x >= 200 {
				c = color.RGBA{B: 220, A: 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	// zoom=1 时裁剪边长 = 短边 200，居中覆盖 x∈[100,300]。
	img := renderAvatarCrop(src, 1, 200, 100, 64, false)
	if img == nil || img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Fatalf("crop = %v", img)
	}
	// 最左列落在红色区，最右列落在蓝色区。
	if c := img.NRGBAAt(0, 32); c.R < 180 || c.B > 60 {
		t.Fatalf("left pixel = %+v, want red", c)
	}
	if c := img.NRGBAAt(63, 32); c.B < 180 || c.R > 60 {
		t.Fatalf("right pixel = %+v, want blue", c)
	}
	// zoom=2 时裁剪边长 100，居中覆盖 x∈[150,250]，两侧像素应都是红/蓝边界更靠内。
	zoomed := renderAvatarCrop(src, 2, 200, 100, 64, false)
	if c := zoomed.NRGBAAt(0, 32); c.R < 180 {
		t.Fatalf("zoomed left pixel = %+v", c)
	}
	// 中心点越界会被夹回图内（不出现空白）。
	clamped := renderAvatarCrop(src, 1, -9999, 9999, 16, false)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			if a := clamped.NRGBAAt(x, y).A; a != 255 {
				t.Fatalf("clamped pixel (%d,%d) alpha=%d", x, y, a)
			}
		}
	}
}

func TestAvatarEditorDragAndZoom(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for i := range src.Pix {
		src.Pix[i] = 0x80
	}
	ed := newAvatarEditor(src, avatarEditorTargetPersonal, "")
	ed.viewRect = gfx.Rect{X: 0, Y: 0, Width: 300, Height: 300}
	// 1× 时方形图铺满取景框，无处可平移；先滚轮放大再拖拽。
	ed.scroll(gfx.ScrollEvent{DeltaY: -120})
	if ed.zoom <= 1 {
		t.Fatalf("scroll up should zoom in, zoom=%v", ed.zoom)
	}
	if ed.slider.Value <= 1 {
		t.Fatalf("slider value not synced: %v", ed.slider.Value)
	}
	beforeX := ed.cx
	ed.pointer(gfx.PointerEvent{Kind: gfx.PointerDown, Button: gfx.PointerButtonPrimary, X: 150, Y: 150})
	ed.pointer(gfx.PointerEvent{Kind: gfx.PointerMove, Captured: true, X: 100, Y: 150})
	if ed.cx <= beforeX {
		t.Fatalf("drag left should move crop center right: before=%v after=%v", beforeX, ed.cx)
	}
	ed.pointer(gfx.PointerEvent{Kind: gfx.PointerUp, X: 100, Y: 150})
	ed.reset()
	if ed.zoom != 1 || ed.cx != 200 || ed.cy != 200 {
		t.Fatalf("reset = zoom %v center (%v,%v)", ed.zoom, ed.cx, ed.cy)
	}
}

func TestGroupAvatarCustomValue(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for i := range src.Pix {
		src.Pix[i] = 0xAA
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	value := groupAvatarImageValue(buf.Bytes())
	if !strings.HasPrefix(value, groupAvatarImagePrefix) {
		t.Fatalf("value prefix = %q", value[:8])
	}
	if data, ok := decodeGroupAvatarImage(value); !ok || len(data) != buf.Len() {
		t.Fatalf("decode custom avatar ok=%v len=%d", ok, len(data))
	}
	if got, ok := normalizeGroupAvatar(value); !ok || got != value {
		t.Fatal("normalize should accept custom avatar")
	}
	for _, valid := range []string{"", "ocean", "slate", " cat "} {
		if _, ok := normalizeGroupAvatar(valid); !ok {
			t.Fatalf("normalize rejected %q", valid)
		}
	}
	for _, invalid := range []string{"img:not-base64!!", "img:" + strings.Repeat("A", 32), "random-string", "img:"} {
		if _, ok := normalizeGroupAvatar(invalid); ok {
			t.Fatalf("normalize accepted invalid %q", invalid)
		}
	}

	// 群操作校验：合法自定义图片通过，非法值被拒。
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner, Group: Group{ID: "g-avatar", Name: "头像群", Members: []string{owner}}}); got.ID == "" {
		t.Fatal("create group failed")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpAvatar, Actor: owner, Group: Group{ID: "g-avatar", Avatar: value}}); got.Avatar != value {
		t.Fatal("valid custom avatar rejected")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpAvatar, Actor: owner, Group: Group{ID: "g-avatar", Avatar: "img:bad"}}); got.ID != "" {
		t.Fatal("invalid avatar value should be rejected")
	}
	// 位图渲染：预设与自定义图片都能出图。
	bitmap := feature.groupAvatarBitmap(Group{Avatar: value}, 48, false)
	if bitmap == nil || bitmap.Width != 48 || bitmap.Height != 48 {
		t.Fatalf("custom avatar bitmap = %+v", bitmap)
	}
	if feature.groupAvatarBitmap(Group{Avatar: "img:bad"}, 48, false) != nil {
		t.Fatal("invalid avatar should not render")
	}
	if feature.groupAvatarBitmap(Group{Avatar: "ocean"}, 48, true) == nil {
		t.Fatal("preset avatar should render in dark variant")
	}
}
