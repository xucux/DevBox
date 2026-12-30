package tools

import (
	"strconv"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/kit"
)

// TestImgCropDialogInteraction 走一遍裁剪弹窗的真实交互：
// 点「裁剪…」打开 → 抓起右下角手柄拖小选区 → 点「应用裁剪」→ 主界面尺寸更新 → 清除裁剪恢复。
func TestImgCropDialogInteraction(t *testing.T) {
	f := newTestFeature(t)
	f.active = toolImgEdit
	f.edit = imgEditState{
		path: "sample.jpg", data: []byte{1},
		srcW: 1080, srcH: 2160, srcSize: 190_000,
		widthText: "540", heightText: "500", keepRatio: true, format: 0, quality: 85,
		preview: &gfx.Bitmap{Pix: make([]byte, 32*64*4), Width: 32, Height: 64, Stride: 32 * 4},
	}
	s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 900)
	i18n := f.deps.I18n

	if err := s.ClickLabel(i18n.T("tools.imgedit.crop")); err != nil {
		t.Fatalf("点裁剪按钮失败: %v", err)
	}
	if err := s.Wait(120 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	d := &f.edit.cropDialog
	if !d.open {
		t.Fatal("点击裁剪按钮后弹窗未打开")
	}
	if d.imgRect.Width <= 0 || d.cropView.Width <= 0 {
		t.Fatalf("取景视口未完成布局: imgRect=%+v cropView=%+v", d.imgRect, d.cropView)
	}

	// 抓右下角手柄，向图内 60% 处拖动：选区应随之缩小。
	hx, hy := cropHandlePoint(d.cropView, cropHandleSE)
	tx := d.imgRect.X + d.imgRect.Width*0.6
	ty := d.imgRect.Y + d.imgRect.Height*0.6
	if err := s.Move(hx, hy); err != nil {
		t.Fatal(err)
	}
	if err := s.Press(hx, hy); err != nil {
		t.Fatal(err)
	}
	if err := s.Move(tx, ty); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(tx, ty); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(120 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d.w >= 1080 || d.h >= 2160 {
		t.Fatalf("拖动手柄后选区未缩小: %dx%d @ (%d,%d)", d.w, d.h, d.x, d.y)
	}
	if d.w < 600 || d.w > 720 || d.h < 1180 || d.h > 1420 {
		t.Fatalf("选区尺寸偏离预期（约 648×1296）: %dx%d", d.w, d.h)
	}
	if d.x != 0 || d.y != 0 {
		t.Fatalf("从左上手柄锚定拖动不应移动原点: (%d,%d)", d.x, d.y)
	}

	// 应用裁剪：写回状态、尺寸文本更新、弹窗关闭。
	if err := s.ClickLabel(i18n.T("tools.imgedit.cropApply")); err != nil {
		t.Fatalf("点应用裁剪失败: %v", err)
	}
	if err := s.Wait(120 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d.open {
		t.Fatal("应用后弹窗应关闭")
	}
	if !f.edit.cropped || f.edit.cropW != d.w || f.edit.cropH != d.h {
		t.Fatalf("裁剪未写回状态: %+v (dialog %dx%d)", f.edit, d.w, d.h)
	}
	if f.edit.widthText != strconv.Itoa(d.w) || f.edit.heightText != strconv.Itoa(d.h) {
		t.Fatalf("应用后宽高文本 = %s×%s，想要 %dx%d", f.edit.widthText, f.edit.heightText, d.w, d.h)
	}
	if !s.HasText(i18n.Tf("tools.imgedit.cropTag", "w", strconv.Itoa(d.w), "h", strconv.Itoa(d.h))) {
		t.Fatal("主界面未显示裁剪状态标签")
	}

	// 清除裁剪：恢复整图尺寸。
	if err := s.ClickLabel(i18n.T("tools.imgedit.cropClear")); err != nil {
		t.Fatalf("点清除裁剪失败: %v", err)
	}
	if err := s.Wait(120 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.edit.cropped {
		t.Fatal("清除裁剪后仍标记为已裁剪")
	}
	if f.edit.widthText != "1080" || f.edit.heightText != "2160" {
		t.Fatalf("清除裁剪后宽高文本 = %s×%s", f.edit.widthText, f.edit.heightText)
	}
}
