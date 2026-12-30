package tools

import (
	"image"
	"image/color"
	"testing"
)

func TestClampCropRect(t *testing.T) {
	// 超出右下边界：平移回图内，尺寸不变。
	got := clampCropRect(cropRect{X: 900, Y: 800, W: 300, H: 200}, 1000, 1000, 16)
	if got != (cropRect{X: 700, Y: 800, W: 300, H: 200}) {
		t.Fatalf("越界夹紧 = %+v", got)
	}
	// 小于最小边：扩到最小边。
	got = clampCropRect(cropRect{X: 10, Y: 10, W: 4, H: 2}, 1000, 1000, 16)
	if got != (cropRect{X: 10, Y: 10, W: 16, H: 16}) {
		t.Fatalf("最小边 = %+v", got)
	}
	// 比图片还大：缩到图片尺寸。
	got = clampCropRect(cropRect{X: -5, Y: -5, W: 5000, H: 5000}, 400, 300, 16)
	if got != (cropRect{X: 0, Y: 0, W: 400, H: 300}) {
		t.Fatalf("超图 = %+v", got)
	}
	// 负坐标归零。
	got = clampCropRect(cropRect{X: -20, Y: -10, W: 100, H: 100}, 400, 300, 16)
	if got != (cropRect{X: 0, Y: 0, W: 100, H: 100}) {
		t.Fatalf("负坐标 = %+v", got)
	}
}

func TestCropAspectRatio(t *testing.T) {
	if _, ok := cropAspectRatio(cropAspectFree, 100, 50); ok {
		t.Fatal("自由比例不应锁定")
	}
	if r, ok := cropAspectRatio(cropAspectOriginal, 1600, 900); !ok || !nearFloat(r, 16.0/9.0) {
		t.Fatalf("原图比例 = %v, %v", r, ok)
	}
	if r, ok := cropAspectRatio(cropAspect916, 100, 100); !ok || !nearFloat(r, 9.0/16.0) {
		t.Fatalf("9:16 = %v, %v", r, ok)
	}
}

func nearFloat(a, b float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < 1e-9
}

func TestCropResizeFree(t *testing.T) {
	base := cropRect{X: 100, Y: 100, W: 200, H: 200}
	// 拖右下角到 (500,450)。
	got := cropResize(base, cropHandleSE, 500, 450, 0, false, 1000, 1000, 16)
	if got != (cropRect{X: 100, Y: 100, W: 400, H: 350}) {
		t.Fatalf("SE 自由 = %+v", got)
	}
	// 拖右边到 600：只动右边界。
	got = cropResize(base, cropHandleE, 600, 0, 0, false, 1000, 1000, 16)
	if got != (cropRect{X: 100, Y: 100, W: 500, H: 200}) {
		t.Fatalf("E 自由 = %+v", got)
	}
	// 拖左边越过右边界：夹到最小边，不翻转。
	got = cropResize(base, cropHandleW, 900, 0, 0, false, 1000, 1000, 16)
	if got.W != 16 || got.X != base.X+base.W-16 {
		t.Fatalf("W 越界 = %+v", got)
	}
	// 拖出图外：夹在图片内。
	got = cropResize(base, cropHandleSE, 5000, 5000, 0, false, 1000, 1000, 16)
	if got.X+got.W != 1000 || got.Y+got.H != 1000 {
		t.Fatalf("SE 出界 = %+v", got)
	}
}

func TestCropResizeLockedCorner(t *testing.T) {
	base := cropRect{X: 100, Y: 100, W: 200, H: 200}
	// 1:1，右下角拖到 (500,300)：取较大边 400。
	got := cropResize(base, cropHandleSE, 500, 300, 1, true, 1000, 1000, 16)
	if got != (cropRect{X: 100, Y: 100, W: 400, H: 400}) {
		t.Fatalf("SE 锁比例 = %+v", got)
	}
	// 拖到远超图片：夹到图片内并保持 1:1。
	got = cropResize(base, cropHandleSE, 5000, 5000, 1, true, 1000, 1000, 16)
	if got.W != got.H || got.X+got.W > 1000 || got.Y+got.H > 1000 {
		t.Fatalf("SE 出界锁比例 = %+v", got)
	}
	// 左上角拖到图外负坐标：锚点 (300,300)，受左上可用空间限制缩到 300 并贴边。
	got = cropResize(base, cropHandleNW, -100, -50, 1, true, 1000, 1000, 16)
	if got != (cropRect{X: 0, Y: 0, W: 300, H: 300}) {
		t.Fatalf("NW 出界锁比例 = %+v", got)
	}
}

func TestCropResizeLockedEdge(t *testing.T) {
	base := cropRect{X: 100, Y: 100, W: 200, H: 200}
	// 4:3，拖右边到 700：宽 600，高 450，垂直中心保持后夹进图片。
	got := cropResize(base, cropHandleE, 700, 0, 4.0/3.0, true, 1000, 1000, 16)
	if !nearFloat(float64(got.W)/float64(got.H), 4.0/3.0) {
		t.Fatalf("E 锁比例 = %+v", got)
	}
	if got.X != 100 || got.W != 600 || got.H != 450 {
		t.Fatalf("E 锁比例尺寸 = %+v", got)
	}
	if got.Y < 0 || got.Y+got.H > 1000 {
		t.Fatalf("E 锁比例越界 = %+v", got)
	}
	// 拖下边：宽高比保持 4:3。
	got = cropResize(base, cropHandleS, 0, 400, 4.0/3.0, true, 1000, 1000, 16)
	if !nearFloat(float64(got.W)/float64(got.H), 4.0/3.0) {
		t.Fatalf("S 锁比例 = %+v", got)
	}
}

func TestCropNewRect(t *testing.T) {
	got := cropNewRect(100, 100, 300, 200, 0, false, 1000, 1000, 16)
	if got != (cropRect{X: 100, Y: 100, W: 200, H: 100}) {
		t.Fatalf("自由新建 = %+v", got)
	}
	got = cropNewRect(100, 100, 300, 200, 1, true, 1000, 1000, 16)
	if got != (cropRect{X: 100, Y: 100, W: 200, H: 200}) {
		t.Fatalf("1:1 新建 = %+v", got)
	}
	// 反向拖动（向左上）：从起点朝左下方向展开并夹在图片内。
	got = cropNewRect(100, 100, 50, 300, 1, true, 1000, 1000, 16)
	if got.W != got.H {
		t.Fatalf("反向锁比例 = %+v", got)
	}
	if got.X < 0 || got.Y < 0 || got.X+got.W > 1000 || got.Y+got.H > 1000 {
		t.Fatalf("反向锁比例越界 = %+v", got)
	}
	// 很小的拖动：至少最小边。
	got = cropNewRect(100, 100, 102, 101, 0, false, 1000, 1000, 16)
	if got.W < 16 || got.H < 16 {
		t.Fatalf("最小边 = %+v", got)
	}
}

func TestResizeBilinearRect(t *testing.T) {
	// 8×8：左半红、右半蓝。
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			if x < 4 {
				src.Set(x, y, color.RGBA{R: 255, A: 255})
			} else {
				src.Set(x, y, color.RGBA{B: 255, A: 255})
			}
		}
	}
	// 只取右半区放大到 4×8：应全蓝。
	out := resizeBilinearRect(src, 4, 0, 4, 8, 4, 8)
	if out.Bounds().Dx() != 4 || out.Bounds().Dy() != 8 {
		t.Fatalf("尺寸 = %v", out.Bounds())
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 4; x++ {
			c := out.RGBAAt(x, y)
			if c.B < 240 || c.R > 15 {
				t.Fatalf("右半区像素 (%d,%d) = %v", x, y, c)
			}
		}
	}
	// 只取左半区：应全红。
	out = resizeBilinearRect(src, 0, 0, 4, 8, 4, 8)
	for y := 0; y < 8; y++ {
		for x := 0; x < 4; x++ {
			c := out.RGBAAt(x, y)
			if c.R < 240 || c.B > 15 {
				t.Fatalf("左半区像素 (%d,%d) = %v", x, y, c)
			}
		}
	}
	// 整图缩到 2×2：左列红、右列蓝。
	out = resizeBilinearRect(src, 0, 0, 8, 8, 2, 2)
	if out.RGBAAt(0, 0).R < 200 || out.RGBAAt(1, 0).B < 200 {
		t.Fatalf("整图缩放颜色 = %v / %v", out.RGBAAt(0, 0), out.RGBAAt(1, 0))
	}
	// 越界区域被夹在源图内，不 panic。
	out = resizeBilinearRect(src, -10, -10, 100, 100, 4, 4)
	if out.Bounds().Dx() != 4 || out.Bounds().Dy() != 4 {
		t.Fatalf("越界区域输出尺寸 = %v", out.Bounds())
	}
}

func TestCropDialogAspectAndFields(t *testing.T) {
	d := &imgCropDialog{srcW: 1080, srcH: 2160, x: 0, y: 0, w: 1080, h: 2160}
	d.aspect = cropAspect11
	d.onAspectChanged()
	if d.w != d.h {
		t.Fatalf("1:1 选区 = %+v", d.rect())
	}
	if d.w != 1080 || d.x != 0 || d.y != 540 {
		t.Fatalf("1:1 居中裁剪 = %+v", d.rect())
	}

	// 4:3 锁定下改宽为 800：高联动为 600。
	d.aspect = cropAspect43
	d.applyTextField(cropFieldW) // 文本为空 → 无效，不变
	d.syncTexts()
	d.wText = "800"
	if !d.applyTextField(cropFieldW) {
		t.Fatal("合法宽度应当生效")
	}
	if d.w != 800 || d.h != 600 {
		t.Fatalf("4:3 联动 = %+v", d.rect())
	}
	if d.hText != "600" {
		t.Fatalf("高字段未回写: %q", d.hText)
	}

	// 输入超大宽度：夹到图片可容纳范围且保持 4:3。
	d.wText = "99999"
	d.applyTextField(cropFieldW)
	if d.w != 1080 || d.h != 810 {
		t.Fatalf("超大宽度夹紧 = %+v", d.rect())
	}

	// X 输入负数：夹回 0。
	d.xText = "-50"
	d.applyTextField(cropFieldX)
	if d.x != 0 {
		t.Fatalf("X 负数未夹紧: %d", d.x)
	}
}

func TestCropFlowOnState(t *testing.T) {
	f := &Feature{}
	f.edit = imgEditState{
		srcW: 1080, srcH: 2160, widthText: "540", heightText: "500",
		keepRatio: true, format: 0, quality: 85,
	}
	// 打开弹窗默认整图。
	f.openImgCropDialog()
	d := &f.edit.cropDialog
	if !d.open || d.x != 0 || d.y != 0 || d.w != 1080 || d.h != 2160 || d.aspect != cropAspectFree {
		t.Fatalf("打开弹窗状态 = %+v", d)
	}
	if d.wText != "1080" || d.hText != "2160" {
		t.Fatalf("初始文本 = %q/%q", d.wText, d.hText)
	}

	// 设置选区并应用。
	d.x, d.y, d.w, d.h = 10, 20, 300, 200
	f.applyCropDialog()
	if d.open {
		t.Fatal("应用后弹窗应关闭")
	}
	if !f.edit.cropped || f.edit.cropX != 10 || f.edit.cropY != 20 || f.edit.cropW != 300 || f.edit.cropH != 200 {
		t.Fatalf("裁剪状态 = %+v", f.edit)
	}
	if f.edit.effW() != 300 || f.edit.effH() != 200 {
		t.Fatalf("工作尺寸 = %dx%d", f.edit.effW(), f.edit.effH())
	}
	if f.edit.widthText != "300" || f.edit.heightText != "200" {
		t.Fatalf("宽高文本 = %s/%s", f.edit.widthText, f.edit.heightText)
	}
	if f.edit.outBytes != nil || f.edit.outPreview != nil {
		t.Fatal("应用裁剪后应清空旧输出")
	}

	// 等比例模式下按裁剪后的 300×200 推导高度。
	f.edit.widthText = "150"
	if h := f.imgComputedHeight(); h != 100 {
		t.Fatalf("等比例推导高度 = %d", h)
	}
	// 预设百分比按工作尺寸计算。
	f.applyEditScale(50)
	if f.edit.widthText != "150" || f.edit.heightText != "100" {
		t.Fatalf("预设百分比 = %s/%s", f.edit.widthText, f.edit.heightText)
	}

	// 再次打开弹窗：以已有裁剪为初始选区。
	f.openImgCropDialog()
	if d.x != 10 || d.y != 20 || d.w != 300 || d.h != 200 {
		t.Fatalf("重开弹窗初始选区 = %+v", d.rect())
	}
	// 取消（关闭弹窗）不应改动主状态。
	d.x = 0
	d.open = false
	if f.edit.cropW != 300 {
		t.Fatal("取消不应改动已应用的裁剪")
	}

	// 清除裁剪恢复整图尺寸。
	f.edit.outBytes = []byte{1}
	f.clearEditCrop()
	if f.edit.cropped || f.edit.effW() != 1080 || f.edit.effH() != 2160 {
		t.Fatalf("清除裁剪后 = %+v", f.edit)
	}
	if f.edit.widthText != "1080" || f.edit.heightText != "2160" || f.edit.outBytes != nil {
		t.Fatalf("清除裁剪后文本/输出 = %s/%s/%v", f.edit.widthText, f.edit.heightText, f.edit.outBytes)
	}
}

func TestApplyCropWholeImageClearsCrop(t *testing.T) {
	f := &Feature{}
	f.edit = imgEditState{srcW: 400, srcH: 300, widthText: "200", heightText: "150", keepRatio: true}
	f.openImgCropDialog()
	// 初始选区就是整图，直接应用 → 不产生裁剪。
	f.applyCropDialog()
	if f.edit.cropped {
		t.Fatalf("整图选区不应标记裁剪: %+v", f.edit)
	}
	if f.edit.widthText != "400" || f.edit.heightText != "300" {
		t.Fatalf("整图应用后文本 = %s/%s", f.edit.widthText, f.edit.heightText)
	}
}
