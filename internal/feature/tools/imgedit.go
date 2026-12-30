package tools

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

const (
	// imgEditFileLimit 是源文件上限（40 MB）。
	imgEditFileLimit = 40 << 20
	// imgEditPixelLimit 是源/输出像素上限（24 MP）。
	imgEditPixelLimit = 24_000_000
)

// imgEditState 是图片压缩/改尺寸工具的状态。
type imgEditState struct {
	path    string
	data    []byte
	srcW    int
	srcH    int
	srcSize int
	preview *gfx.Bitmap

	widthText  string
	heightText string
	keepRatio  bool

	format  int // 0 JPEG，1 PNG
	quality int

	outBytes   []byte
	outPreview *gfx.Bitmap
	outW       int
	outH       int

	// 非破坏式裁剪：源图像素选区；cropped 为 false 时等同于整图。
	cropped bool
	cropX   int
	cropY   int
	cropW   int
	cropH   int
	// cropDialog 是裁剪弹窗状态（仅在打开期间有效）。
	cropDialog imgCropDialog

	busy bool
	err  string
}

// effW / effH 返回当前工作尺寸（有裁剪时为裁剪后尺寸，否则为原图尺寸）。
func (s *imgEditState) effW() int {
	if s.cropped {
		return s.cropW
	}
	return s.srcW
}

func (s *imgEditState) effH() int {
	if s.cropped {
		return s.cropH
	}
	return s.srcH
}

// resetCrop 清除裁剪状态（重新选图或清除裁剪时调用）。
func (s *imgEditState) resetCrop() {
	s.cropped = false
	s.cropX, s.cropY, s.cropW, s.cropH = 0, 0, 0, 0
}

// clearOutput 清空上一次生成的输出，避免尺寸/裁剪变了还保存旧结果。
func (s *imgEditState) clearOutput() {
	s.outBytes = nil
	s.outPreview = nil
	s.outW, s.outH = 0, 0
}

// imgEditView 是图片压缩/尺寸调整页。
func (f *Feature) imgEditView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.edit.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.imgedit.pick")).Clicked() {
			f.pickEditImage(c)
		}
		ui.TextField(c, &f.edit.path, "", i18n.T("tools.image.path")).FillWidth().Grow(1)
		if ui.Button(c, i18n.T("tools.imgedit.generate")).
			Loading(f.edit.busy).Disabled(f.edit.busy || len(f.edit.data) == 0).Clicked() {
			f.runImgEdit()
		}
		if ui.Button(c, i18n.T("tools.imgedit.save")).
			Disabled(f.edit.outBytes == nil).Clicked() {
			f.saveEditedImage()
		}
	})

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.imgedit.format")).FontSize(11).Muted()
		ui.Choice(c, &f.edit.format, []int{0, 1}, func(v int) string {
			if v == 1 {
				return "PNG"
			}
			return "JPEG"
		})
		if f.edit.format == 0 {
			ui.Text(c, i18n.T("tools.imgedit.quality")).FontSize(11).Muted()
			ui.Select(c, &f.edit.quality, []int{60, 75, 85, 92, 100}, intLabel)
		}
		ui.Spacer(c)
		ui.Text(c, i18n.T("tools.imgedit.preset")).FontSize(11).Muted()
		for _, pct := range []int{25, 50, 75, 100} {
			if ui.Button(c, fmt.Sprintf("%d%%", pct)).Outline().Small().Clicked() {
				f.applyEditScale(pct)
			}
		}
	})

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Checkbox(c, &f.edit.keepRatio, i18n.T("tools.imgedit.keepRatio"))
		ui.Text(c, i18n.T("tools.imgedit.width")).FontSize(11).Muted()
		ui.TextField(c, &f.edit.widthText, "", "宽").Width(80).Mono()
		if f.edit.keepRatio {
			if h := f.imgComputedHeight(); h > 0 {
				ui.Text(c, fmt.Sprintf("%s %d", i18n.T("tools.imgedit.height"), h)).
					FontSize(11).Muted()
			}
		} else {
			ui.Text(c, i18n.T("tools.imgedit.height")).FontSize(11).Muted()
			ui.TextField(c, &f.edit.heightText, "", "高").Width(80).Mono()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.imgedit.crop")).Outline().Small().
			Disabled(f.edit.srcW == 0).Clicked() {
			f.openImgCropDialog()
		}
		if f.edit.cropped {
			ui.Text(c, i18n.Tf("tools.imgedit.cropTag",
				"w", strconv.Itoa(f.edit.cropW), "h", strconv.Itoa(f.edit.cropH))).
				FontSize(11).Muted()
			if ui.Button(c, i18n.T("tools.imgedit.cropClear")).Ghost().Small().Clicked() {
				f.clearEditCrop()
			}
		}
	})

	ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
		ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
			ui.Text(c, i18n.T("tools.imgedit.original")).FontSize(11).Muted()
			if f.edit.preview != nil {
				w, h := fitBox(f.edit.preview.Width, f.edit.preview.Height, 300, 210)
				ui.Image(c, *f.edit.preview).Size(w, h)
			} else {
				ui.Text(c, i18n.T("tools.imgedit.empty")).FontSize(11).Muted()
			}
			ui.Text(c, f.edit.srcInfo(i18n)).FontSize(10).Muted()
		})
		ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
			ui.Text(c, i18n.T("tools.imgedit.output")).FontSize(11).Muted()
			if f.edit.outPreview != nil {
				w, h := fitBox(f.edit.outPreview.Width, f.edit.outPreview.Height, 300, 210)
				ui.Image(c, *f.edit.outPreview).Size(w, h)
			} else {
				ui.Text(c, i18n.T("tools.imgedit.noOutput")).FontSize(11).Muted()
			}
			ui.Text(c, f.edit.outInfo()).FontSize(10).Muted()
		})
	})

	// 裁剪弹窗（仅在打开时渲染）。
	f.imgCropDialog(c)
}

// srcInfo 是原图的尺寸与大小；有裁剪时同时给出裁剪后的尺寸。
func (s *imgEditState) srcInfo(i18n *kit.I18n) string {
	if s.srcW == 0 {
		return ""
	}
	size := humanBytes(int64(s.srcSize))
	if s.cropped {
		return i18n.Tf("tools.imgedit.cropSrc",
			"orig", fmt.Sprintf("%d×%d", s.srcW, s.srcH),
			"crop", fmt.Sprintf("%d×%d", s.cropW, s.cropH),
			"size", size)
	}
	return fmt.Sprintf("%d×%d · %s", s.srcW, s.srcH, size)
}

// outInfo 是输出图的尺寸与大小。
func (s *imgEditState) outInfo() string {
	if len(s.outBytes) == 0 {
		return ""
	}
	return fmt.Sprintf("%d×%d · %s", s.outW, s.outH, humanBytes(int64(len(s.outBytes))))
}

// pickEditImage 选择图片并读取（解码在后台）。
func (f *Feature) pickEditImage(c ui.C) {
	_ = c
	kit.OpenImagePicker(kit.ImagePickerOptions{
		Title: f.deps.I18n.T("tools.imgedit.pick"),
		OnPick: func(path string) {
			if path == "" {
				f.edit.err = f.deps.I18n.T("tools.imgedit.readFailed") + ": 空路径"
				f.invalidate()
				return
			}
			// 选中后立刻显示路径，解码在后台继续。
			f.edit.path = path
			f.edit.err = ""
			f.invalidate()
			f.loadEditImage(path)
		},
	})
}

// loadEditImage 后台读取、检查尺寸并生成预览。
func (f *Feature) loadEditImage(path string) {
	if path == "" {
		return
	}
	go func() {
		info, err := os.Stat(path)
		if err != nil {
			f.post(func() {
				f.edit.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.imgedit.readFailed"), err)
				f.invalidate()
			})
			return
		}
		if info.Size() > imgEditFileLimit {
			f.post(func() {
				f.edit.err = f.deps.I18n.T("tools.imgedit.tooLarge")
				f.invalidate()
			})
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			f.post(func() {
				f.edit.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.imgedit.readFailed"), err)
				f.invalidate()
			})
			return
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			f.post(func() {
				f.edit.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.imgedit.decodeFailed"), err)
				f.invalidate()
			})
			return
		}
		if cfg.Width*cfg.Height > imgEditPixelLimit {
			f.post(func() {
				f.edit.err = f.deps.I18n.T("tools.imgedit.tooManyPixels")
				f.invalidate()
			})
			return
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			f.post(func() {
				f.edit.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.imgedit.decodeFailed"), err)
				f.invalidate()
			})
			return
		}
		preview := bitmapFromImage(img, previewPixelLimit)
		f.post(func() {
			f.edit.path = path
			f.edit.data = data
			f.edit.srcW = cfg.Width
			f.edit.srcH = cfg.Height
			f.edit.srcSize = len(data)
			f.edit.preview = preview
			f.edit.widthText = strconv.Itoa(cfg.Width)
			f.edit.heightText = strconv.Itoa(cfg.Height)
			f.edit.resetCrop()
			f.edit.cropDialog.open = false
			f.edit.outBytes = nil
			f.edit.outPreview = nil
			f.edit.outW, f.edit.outH = 0, 0
			f.edit.err = ""
			f.invalidate()
		})
	}()
}

// applyEditScale 按预设百分比设置目标尺寸（以裁剪后的工作尺寸为基准）。
func (f *Feature) applyEditScale(pct int) {
	if f.edit.srcW == 0 {
		return
	}
	w := max(f.edit.effW()*pct/100, 1)
	h := max(f.edit.effH()*pct/100, 1)
	f.edit.widthText = strconv.Itoa(w)
	f.edit.heightText = strconv.Itoa(h)
	f.invalidate()
}

// imgComputedHeight 在等比例模式下由宽度推高度（以裁剪后的工作尺寸为基准）。
func (f *Feature) imgComputedHeight() int {
	if f.edit.srcW == 0 {
		return 0
	}
	w, err := strconv.Atoi(strings.TrimSpace(f.edit.widthText))
	if err != nil || w <= 0 {
		return 0
	}
	return max(int(math.Round(float64(w)*float64(f.edit.effH())/float64(f.edit.effW()))), 1)
}

// imgTargetSize 读取并校验目标尺寸。
func (f *Feature) imgTargetSize() (int, int, error) {
	if f.edit.srcW == 0 {
		return 0, 0, errors.New("请先选择图片")
	}
	w, err := strconv.Atoi(strings.TrimSpace(f.edit.widthText))
	if err != nil || w <= 0 {
		return 0, 0, errors.New("宽度必须是正整数")
	}
	h := 0
	if f.edit.keepRatio {
		h = f.imgComputedHeight()
	} else {
		h, err = strconv.Atoi(strings.TrimSpace(f.edit.heightText))
		if err != nil || h <= 0 {
			return 0, 0, errors.New("高度必须是正整数")
		}
	}
	if w > 10000 || h > 10000 {
		return 0, 0, errors.New("目标尺寸过大（单边最多 10000）")
	}
	if w*h > imgEditPixelLimit {
		return 0, 0, errors.New("目标像素超过上限（24 MP）")
	}
	return w, h, nil
}

// runImgEdit 后台解码、缩放并编码，结果回窗口线程。
func (f *Feature) runImgEdit() {
	if f.edit.busy {
		return
	}
	w, h, err := f.imgTargetSize()
	if err != nil {
		f.edit.err = err.Error()
		f.invalidate()
		return
	}
	data := f.edit.data
	format := f.edit.format
	quality := f.edit.quality
	// 裁剪区域快照：与源图坐标系一致，解码前固定下来，避免后台期间状态变化。
	sx, sy, sw, sh := 0, 0, f.edit.srcW, f.edit.srcH
	if f.edit.cropped {
		sx, sy, sw, sh = f.edit.cropX, f.edit.cropY, f.edit.cropW, f.edit.cropH
	}
	f.edit.busy = true
	f.edit.err = ""
	f.invalidate()

	go func() {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			f.post(func() {
				f.edit.busy = false
				f.edit.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.imgedit.decodeFailed"), err)
				f.invalidate()
			})
			return
		}
		resized := resizeBilinearRect(img, sx, sy, sw, sh, w, h)
		encoded, err := encodeEditedImage(resized, format, quality)
		if err != nil {
			f.post(func() {
				f.edit.busy = false
				f.edit.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.imgedit.encodeFailed"), err)
				f.invalidate()
			})
			return
		}
		preview := bitmapFromImage(resized, previewPixelLimit)
		f.post(func() {
			f.edit.busy = false
			f.edit.outBytes = encoded
			f.edit.outPreview = preview
			f.edit.outW, f.edit.outH = w, h
			f.edit.err = ""
			f.invalidate()
		})
	}()
}

// saveEditedImage 打开系统保存对话框并写入已编码的数据。
func (f *Feature) saveEditedImage() {
	i18n := f.deps.I18n
	if len(f.edit.outBytes) == 0 {
		f.edit.err = i18n.T("tools.imgedit.noOutput")
		f.invalidate()
		return
	}
	ext := "png"
	if f.edit.format == 0 {
		ext = "jpg"
	}
	path, err := vivaapp.SaveFile(vivaapp.SaveFileOptions{
		Title:            i18n.T("tools.imgedit.save"),
		SuggestedName:    suggestImageName(f.edit.path, ext),
		DefaultExtension: ext,
		Filters:          []vivaapp.FileFilter{{Name: strings.ToUpper(ext), Pattern: "*." + ext}},
	})
	if err != nil {
		if errors.Is(err, vivaapp.ErrCanceled) {
			return
		}
		f.edit.err = fmt.Sprintf("%s: %v", i18n.T("tools.imgedit.saveFailed"), err)
		f.invalidate()
		return
	}
	if err := os.WriteFile(path, f.edit.outBytes, 0o644); err != nil {
		f.edit.err = fmt.Sprintf("%s: %v", i18n.T("tools.imgedit.saveFailed"), err)
		f.invalidate()
		return
	}
	f.edit.err = ""
	f.toaster.Show(i18n.T("tools.imgedit.saved"), "", ui.ToastSuccess)
	f.invalidate()
}

// suggestImageName 在原名后加 -out 并换扩展名。
func suggestImageName(path, ext string) string {
	base := filepath.Base(path)
	if base == "." || base == "" {
		return "image-out." + ext
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return stem + "-out." + ext
}

// resizeBilinear 双线性缩放整图；保留给旧调用与测试。
func resizeBilinear(src image.Image, w, h int) *image.RGBA {
	bounds := src.Bounds()
	return resizeBilinearRect(src, 0, 0, bounds.Dx(), bounds.Dy(), w, h)
}

// resizeBilinearRect 从源图的 (sx,sy,sw,sh) 区域双线性重采样到 w×h：
// 裁剪 + 缩放一次完成，避免两级重采样二次模糊。源先转成 RGBA 再按字节采样。
func resizeBilinearRect(src image.Image, sx, sy, sw, sh, w, h int) *image.RGBA {
	bounds := src.Bounds()
	flat := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(flat, flat.Bounds(), src, bounds.Min, draw.Src)
	fw, fh := flat.Bounds().Dx(), flat.Bounds().Dy()
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	// 区域夹在源图内，保证至少 1×1。
	if sx < 0 {
		sx = 0
	}
	if sy < 0 {
		sy = 0
	}
	if sx >= fw {
		sx = fw - 1
	}
	if sy >= fh {
		sy = fh - 1
	}
	if sw < 1 {
		sw = 1
	}
	if sh < 1 {
		sh = 1
	}
	if sx+sw > fw {
		sw = fw - sx
	}
	if sy+sh > fh {
		sh = fh - sy
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xEnd := sx + sw - 1
	yEnd := sy + sh - 1

	for y := 0; y < h; y++ {
		fy := float64(sy) + (float64(y)+0.5)*float64(sh)/float64(h) - 0.5
		y0 := int(math.Floor(fy))
		dy := fy - float64(y0)
		if y0 < sy {
			y0, dy = sy, 0
		}
		if y0 >= sy+sh {
			y0, dy = yEnd, 0
		}
		y1 := min(y0+1, yEnd)
		for x := 0; x < w; x++ {
			fx := float64(sx) + (float64(x)+0.5)*float64(sw)/float64(w) - 0.5
			x0 := int(math.Floor(fx))
			dx := fx - float64(x0)
			if x0 < sx {
				x0, dx = sx, 0
			}
			if x0 >= sx+sw {
				x0, dx = xEnd, 0
			}
			x1 := min(x0+1, xEnd)

			p00 := (y0*flat.Stride + x0*4)
			p10 := (y0*flat.Stride + x1*4)
			p01 := (y1*flat.Stride + x0*4)
			p11 := (y1*flat.Stride + x1*4)
			di := y*dst.Stride + x*4
			for ch := 0; ch < 4; ch++ {
				top := float64(flat.Pix[p00+ch])*(1-dx) + float64(flat.Pix[p10+ch])*dx
				bottom := float64(flat.Pix[p01+ch])*(1-dx) + float64(flat.Pix[p11+ch])*dx
				dst.Pix[di+ch] = uint8(top*(1-dy) + bottom*dy + 0.5)
			}
		}
	}
	return dst
}

// encodeEditedImage 按格式与质量编码。
func encodeEditedImage(img image.Image, format, quality int) ([]byte, error) {
	var buf bytes.Buffer
	var err error
	if format == 0 {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: min(max(quality, 1), 100)})
	} else {
		err = png.Encode(&buf, img)
	}
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fitBox 计算等比缩放后的显示尺寸。
func fitBox(w, h, maxW, maxH int) (float32, float32) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	scale := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	if scale <= 0 {
		return 1, 1
	}
	return max(float32(float64(w)*scale), 1), max(float32(float64(h)*scale), 1)
}

// humanBytes 把字节数转成人话。
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
