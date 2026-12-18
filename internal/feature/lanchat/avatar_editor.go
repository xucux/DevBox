package lanchat

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 头像编辑弹窗：选图之后先裁剪/缩放/预览，确认后才落成 256×256 PNG。
//
// 取景框固定 300×300，视口里始终显示「裁剪方块」对应的画面：
// 拖拽平移改变中心点，滑杆/滚轮改变缩放（1×–4×），中心点始终被夹在
// 图片范围内，不会露出空白。预览用与正式输出同一条渲染路径（renderAvatarCrop），
// 所见即所得。

const (
	avatarEditorMaxZoom = 4.0
	avatarEditorView    = 300
	avatarSourceMaxDim  = 1024 // 源图先缩到 ≤1024：256 输出 + 4× 放大也够用，且避免大图占内存
)

// avatarEditorTargetPersonal / Group 区分确认后写个人头像还是群头像。
const (
	avatarEditorTargetPersonal = "personal"
	avatarEditorTargetGroup    = "group"
)

type avatarEditor struct {
	src       *image.RGBA
	srcBMP    *gfx.Bitmap
	srcW      int
	srcH      int
	target    string
	groupConv string

	zoom float64
	cx   float64 // 裁剪中心（源图像素坐标）
	cy   float64

	slider       ui.SliderState
	preview      *gfx.Bitmap // 112px 主预览
	previewSmall *gfx.Bitmap // 40px 小尺寸预览

	handlers ui.Handlers
	viewRect gfx.Rect

	dragging bool
	dragX    float32
	dragY    float32
	dragCX   float64
	dragCY   float64
}

// loadAvatarSource 读取并解码图片，压到 ≤1024 的 RGBA 便于后续采样。
func loadAvatarSource(path string) (*image.RGBA, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取头像失败: %w", err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("头像格式不支持: %w", err)
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("头像尺寸无效")
	}
	if width <= avatarSourceMaxDim && height <= avatarSourceMaxDim {
		return resizeBilinear(img, width, height), nil
	}
	if width >= height {
		return resizeBilinear(img, avatarSourceMaxDim, max(height*avatarSourceMaxDim/width, 1)), nil
	}
	return resizeBilinear(img, max(width*avatarSourceMaxDim/height, 1), avatarSourceMaxDim), nil
}

func newAvatarEditor(src *image.RGBA, target, groupConv string) *avatarEditor {
	bounds := src.Bounds()
	ed := &avatarEditor{
		src:       src,
		srcBMP:    bitmapFromImage(src, max(bounds.Dx(), bounds.Dy())),
		srcW:      bounds.Dx(),
		srcH:      bounds.Dy(),
		target:    target,
		groupConv: groupConv,
		zoom:      1,
	}
	ed.cx = float64(ed.srcW) / 2
	ed.cy = float64(ed.srcH) / 2
	ed.slider.Value = 1
	ed.handlers = ui.Handlers{Pointer: ed.pointer, Scroll: ed.scroll}
	ed.refreshPreview()
	return ed
}

// cropSide 返回当前缩放下裁剪方块对应的源图边长。
func (ed *avatarEditor) cropSide() float64 {
	return float64(min(ed.srcW, ed.srcH)) / ed.zoom
}

func (ed *avatarEditor) clampCenter() {
	half := ed.cropSide() / 2
	ed.cx = clampFloat(ed.cx, half, float64(ed.srcW)-half)
	ed.cy = clampFloat(ed.cy, half, float64(ed.srcH)-half)
}

func (ed *avatarEditor) setZoom(zoom float64) {
	ed.zoom = clampFloat(zoom, 1, avatarEditorMaxZoom)
	ed.slider.Value = float32(ed.zoom)
	ed.clampCenter()
	ed.refreshPreview()
}

func (ed *avatarEditor) reset() {
	ed.zoom = 1
	ed.cx = float64(ed.srcW) / 2
	ed.cy = float64(ed.srcH) / 2
	ed.slider.Value = 1
	ed.clampCenter()
	ed.refreshPreview()
}

func (ed *avatarEditor) refreshPreview() {
	if ed.src == nil {
		return
	}
	if img := renderAvatarCrop(ed.src, ed.zoom, ed.cx, ed.cy, 112, true); img != nil {
		ed.preview = bitmapFromImage(img, 112)
	}
	if img := renderAvatarCrop(ed.src, ed.zoom, ed.cx, ed.cy, 40, true); img != nil {
		ed.previewSmall = bitmapFromImage(img, 40)
	}
}

func clampFloat(v, lo, hi float64) float64 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// renderAvatarCrop 从源图按取景参数双线性采样出 size×size 的方形头像。
func renderAvatarCrop(src *image.RGBA, zoom, cx, cy float64, size int, rounded bool) *image.NRGBA {
	if src == nil || size <= 0 {
		return nil
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	if zoom < 1 {
		zoom = 1
	}
	side := math.Min(float64(w), float64(h)) / zoom
	half := side / 2
	cx = clampFloat(cx, half, float64(w)-half)
	cy = clampFloat(cy, half, float64(h)-half)
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		sy := cy - half + (float64(y)+0.5)*side/float64(size) - 0.5
		for x := 0; x < size; x++ {
			sx := cx - half + (float64(x)+0.5)*side/float64(size) - 0.5
			out.SetNRGBA(x, y, sampleRGBA(src, sx, sy))
		}
	}
	if rounded {
		roundCorners(out, float64(size)*0.22)
	}
	return out
}

// sampleRGBA 在 RGBA 源图上做双线性采样（越界夹到边缘）。
func sampleRGBA(src *image.RGBA, x, y float64) color.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x > float64(w-1) {
		x = float64(w - 1)
	}
	if y > float64(h-1) {
		y = float64(h - 1)
	}
	x0 := int(math.Floor(x))
	y0 := int(math.Floor(y))
	x1 := min(x0+1, w-1)
	y1 := min(y0+1, h-1)
	dx := x - float64(x0)
	dy := y - float64(y0)
	at := func(px, py int) (float64, float64, float64, float64) {
		i := src.PixOffset(b.Min.X+px, b.Min.Y+py)
		return float64(src.Pix[i]), float64(src.Pix[i+1]), float64(src.Pix[i+2]), float64(src.Pix[i+3])
	}
	r00, g00, b00, a00 := at(x0, y0)
	r10, g10, b10, a10 := at(x1, y0)
	r01, g01, b01, a01 := at(x0, y1)
	r11, g11, b11, a11 := at(x1, y1)
	mix := func(p00, p10, p01, p11 float64) uint8 {
		top := p00*(1-dx) + p10*dx
		bottom := p01*(1-dx) + p11*dx
		return uint8(top*(1-dy) + bottom*dy + 0.5)
	}
	return color.NRGBA{
		R: mix(r00, r10, r01, r11),
		G: mix(g00, g10, g01, g11),
		B: mix(b00, b10, b01, b11),
		A: mix(a00, a10, a01, a11),
	}
}

// draw 画取景视口：把源图按「裁剪方块填满视口」的比例缩放并裁剪到视口内。
func (ed *avatarEditor) draw(d *ui.DrawContext) {
	ed.viewRect = d.Rect
	theme := d.Theme
	d.Canvas.Rounded(d.Rect, 12, theme.Secondary)
	if ed.srcBMP == nil || ed.viewRect.Width <= 0 {
		return
	}
	side := ed.cropSide()
	scale := float64(d.Rect.Width) / side
	left := float64(d.Rect.X) + float64(d.Rect.Width)/2 - ed.cx*scale
	top := float64(d.Rect.Y) + float64(d.Rect.Height)/2 - ed.cy*scale
	source := gfx.Rect{X: 0, Y: 0, Width: float32(ed.srcBMP.Width), Height: float32(ed.srcBMP.Height)}
	target := gfx.Rect{X: float32(left), Y: float32(top), Width: float32(float64(ed.srcW) * scale), Height: float32(float64(ed.srcH) * scale)}
	d.Canvas.Clip(d.Rect)
	d.Canvas.DrawBitmapRegion(*ed.srcBMP, source, target)
	d.Canvas.Unclip()
	// 九宫格参考线（三等分）让取景更直观。
	guide := d.Fade(theme.Foreground).WithAlpha(0.22)
	for i := 1; i <= 2; i++ {
		x := d.Rect.X + d.Rect.Width*float32(i)/3
		y := d.Rect.Y + d.Rect.Height*float32(i)/3
		d.Canvas.Fill(gfx.Rect{X: x - 0.5, Y: d.Rect.Y, Width: 1, Height: d.Rect.Height}, guide)
		d.Canvas.Fill(gfx.Rect{X: d.Rect.X, Y: y - 0.5, Width: d.Rect.Width, Height: 1}, guide)
	}
	d.Canvas.RoundedOutline(d.Rect, 12, 1, d.Fade(theme.Border))
}

func (ed *avatarEditor) pointer(event gfx.PointerEvent) gfx.EventResult {
	r := ed.viewRect
	if r.Width <= 0 || r.Height <= 0 {
		return gfx.EventResult{}
	}
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		ed.dragging = true
		ed.dragX, ed.dragY = event.X, event.Y
		ed.dragCX, ed.dragCY = ed.cx, ed.cy
		return gfx.EventResult{Handled: true}
	case gfx.PointerMove:
		if !ed.dragging || !event.Captured {
			return gfx.EventResult{}
		}
		scale := float64(r.Width) / ed.cropSide()
		ed.cx = ed.dragCX - float64(event.X-ed.dragX)/scale
		ed.cy = ed.dragCY - float64(event.Y-ed.dragY)/scale
		ed.clampCenter()
		ed.refreshPreview()
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerUp:
		if !ed.dragging {
			return gfx.EventResult{}
		}
		ed.dragging = false
		return gfx.EventResult{Handled: true}
	}
	return gfx.EventResult{}
}

func (ed *avatarEditor) scroll(event gfx.ScrollEvent) gfx.EventResult {
	if event.DeltaY == 0 {
		return gfx.EventResult{}
	}
	ed.setZoom(ed.zoom * math.Exp(-float64(event.DeltaY)*0.0015))
	return gfx.EventResult{Handled: true, Repaint: true}
}

// openAvatarEditorFromPath 后台解码图片后弹出裁剪弹窗。
func (f *Feature) openAvatarEditorFromPath(path, target, groupConv string) {
	go func() {
		src, err := loadAvatarSource(path)
		f.post(func() {
			if err != nil {
				f.toastError(err.Error())
				f.invalidate()
				return
			}
			f.avatarEditor = newAvatarEditor(src, target, groupConv)
			f.avatarEditorOpen = true
			f.invalidate()
		})
	}()
}

// pickGroupAvatar 打开图片选择器，选完进入群头像裁剪弹窗。
func (f *Feature) pickGroupAvatar() {
	kit.OpenImagePicker(kit.ImagePickerOptions{
		Title: f.deps.I18n.T("lanchat.avatarPick"),
		OnPick: func(path string) {
			f.openAvatarEditorFromPath(path, avatarEditorTargetGroup, f.groupDialogConv)
		},
	})
}

// confirmAvatarEditor 把当前取景渲染成 256×256 PNG 并按目标保存。
func (f *Feature) confirmAvatarEditor() {
	ed := f.avatarEditor
	if ed == nil || ed.src == nil {
		f.avatarEditorOpen = false
		f.avatarEditor = nil
		return
	}
	img := renderAvatarCrop(ed.src, ed.zoom, ed.cx, ed.cy, avatarSize, false)
	if img == nil {
		f.toastError(f.deps.I18n.T("lanchat.avatar.decodeFailed"))
		f.invalidate()
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		f.toastError(fmt.Sprintf("%v", err))
		f.invalidate()
		return
	}
	target, groupConv := ed.target, ed.groupConv
	f.avatarEditorOpen = false
	f.avatarEditor = nil
	switch target {
	case avatarEditorTargetGroup:
		if !f.setGroupAvatarImage(groupConv, buf.Bytes()) {
			f.toastError(f.deps.I18n.T("lanchat.group.opNoResponse"))
		}
	default:
		f.applyAvatarPNG(buf.Bytes())
	}
	f.invalidate()
}

// avatarEditorDialog 是头像裁剪弹窗：左侧取景，右侧预览/缩放，底部取消/保存。
func (f *Feature) avatarEditorDialog(c ui.C) {
	if !f.avatarEditorOpen || f.avatarEditor == nil {
		return
	}
	ed := f.avatarEditor
	i18n := f.deps.I18n
	confirmLabel := i18n.T("lanchat.avatar.crop.confirm")
	if ed.target == avatarEditorTargetGroup {
		confirmLabel = i18n.T("lanchat.avatar.crop.confirmGroup")
	}
	ui.Modal(c, &f.avatarEditorOpen, i18n.T("lanchat.avatar.crop.title"),
		ui.ModalSpec{Width: 640, Height: 480},
		func() {
			ui.Row(c).Fill().Gap(16).Children(func() {
				ui.Column(c).Width(avatarEditorView).Gap(8).Children(func() {
					ui.Control(c, i18n.T("lanchat.avatar.crop.area"), &ed.handlers).
						Size(avatarEditorView, avatarEditorView).Draw(ed.draw)
					ui.Text(c, i18n.T("lanchat.avatar.crop.dragHint")).FontSize(10).Muted()
				})
				ui.Column(c).Grow(1).Basis(0).Gap(10).Children(func() {
					ui.Text(c, i18n.T("lanchat.avatar.crop.preview")).FontSize(11).Muted()
					ui.Row(c).Items(ui.Center).Gap(12).Children(func() {
						if ed.preview != nil {
							ui.Image(c, *ed.preview).Size(112, 112).Shrink(0)
						}
						ui.Column(c).Items(ui.Center).Gap(6).Children(func() {
							if ed.previewSmall != nil {
								ui.Image(c, *ed.previewSmall).Size(40, 40).Shrink(0)
							}
							ui.Text(c, i18n.T("lanchat.avatar.crop.small")).FontSize(9).Muted()
						})
					})
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Text(c, i18n.T("lanchat.avatar.crop.zoom")).FontSize(11).Muted()
						if ui.Slider(c, &ed.slider).Range(1, avatarEditorMaxZoom).Step(0.05).
							Label(i18n.T("lanchat.avatar.crop.zoom")).Changed() {
							ed.setZoom(float64(ed.slider.Value))
							f.invalidate()
						}
					})
					ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
						if ui.Button(c, i18n.T("lanchat.avatar.crop.reset")).Ghost().Small().Clicked() {
							ed.reset()
							f.invalidate()
						}
						ui.Spacer(c)
						ui.Text(c, fmt.Sprintf("%.1f×", ed.zoom)).FontSize(11).Muted()
					})
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.avatarEditorOpen = false
				f.avatarEditor = nil
				f.invalidate()
			}
			if ui.Button(c, confirmLabel).Clicked() {
				f.confirmAvatarEditor()
			}
		})
	// 通过 ×、Esc、遮罩关闭时释放源图。
	if !f.avatarEditorOpen {
		f.avatarEditor = nil
	}
}
