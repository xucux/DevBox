package tools

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

const (
	// imageFileLimit 是读入内存的图片上限：再大就不适合塞进文本框。
	imageFileLimit = 8 << 20
	// previewPixelLimit 是预览位图的像素上限，超过时按整数步长降采样。
	previewPixelLimit = 4_000_000
	// imageB64PreviewLimit 是界面上展示 Base64 的字符上限。
	//
	// 完整 Base64 留在状态里给「复制」用；文本编辑器只显示开头一小段，
	// 否则一张普通照片的几 MB 单行字符串会让排版卡住几十秒甚至被系统杀掉
	// （fixdoc/2026-12-06-图片Base64选择后卡死.md）。
	imageB64PreviewLimit = 8 * 1024
	// imageDecodePixelLimit 是完整解码的像素上限：像素再多就先拒绝，
	// 避免 image.Decode 申请几百 MB 后进程被系统杀掉。
	imageDecodePixelLimit = 24_000_000
)

// imageState 是图片 Base64 工具的状态。
type imageState struct {
	path        string
	dataURI     string
	raw         string
	dataPreview string
	pasted      string
	bitmap      *gfx.Bitmap
	info        string
	err         string
}

// imageBody 是图片 Base64 的界面；编码工具箱的「图片」标签也复用它。
func (f *Feature) imageBody(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.image.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.image.pick")).Clicked() {
			f.pickImage(c)
		}
		ui.TextField(c, &f.image.path, "", i18n.T("tools.image.path")).FillWidth().Grow(1)
		if ui.Button(c, i18n.T("tools.image.copyDataURI")).Outline().Small().Clicked() {
			f.copyText(f.image.dataURI, &f.image.err)
		}
		if ui.Button(c, i18n.T("tools.image.copyRaw")).Outline().Small().Clicked() {
			f.copyText(f.image.raw, &f.image.err)
		}
	})

	ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.image.base64")).FontSize(11).Muted()
			ui.TextArea(c, &f.image.dataPreview, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if len(f.image.dataURI) > imageB64PreviewLimit {
				ui.Text(c, i18n.Tf("tools.image.truncated", "n", humanBytes(imageB64PreviewLimit))).
					FontSize(10).Muted()
			}

			ui.Text(c, i18n.T("tools.image.previewHint")).FontSize(11).Muted()
			ui.TextArea(c, &f.image.pasted, "", i18n.T("tools.image.previewPlaceholder")).
				FillWidth().Height(88).Mono()
			if ui.Button(c, i18n.T("tools.image.preview")).Outline().Small().Clicked() {
				f.runImagePreview()
			}
		})

		ui.Column(c).Width(250).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.image.preview")).FontSize(11).Muted()
			if f.image.bitmap != nil {
				ui.Image(c, *f.image.bitmap).Size(230, 230)
				ui.Text(c, f.image.info).FontSize(10).Muted()
				return
			}
			ui.Text(c, i18n.T("tools.image.empty")).FontSize(11).Muted()
		})
	})
}

// pickImage 打开自绘文件选择器。
func (f *Feature) pickImage(c ui.C) {
	_ = c
	kit.OpenImagePicker(kit.ImagePickerOptions{
		Title: f.deps.I18n.T("tools.image.pick"),
		OnPick: func(path string) {
			if path == "" {
				f.image.err = f.deps.I18n.T("tools.image.readFailed") + ": 空路径"
				f.invalidate()
				return
			}
			// 选中后立刻显示路径，解码在后台继续。
			f.image.path = path
			f.image.err = ""
			f.invalidate()
			f.readImageFile(path)
		},
	})
}

// readImageFile 在后台读文件并解码预览。
func (f *Feature) readImageFile(path string) {
	if path == "" {
		return
	}
	go func() {
		info, err := os.Stat(path)
		if err == nil && info.Size() > imageFileLimit {
			f.post(func() {
				f.image.err = f.deps.I18n.T("tools.image.tooLarge")
				f.invalidate()
			})
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			f.post(func() {
				f.image.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.image.readFailed"), err)
				f.invalidate()
			})
			return
		}
		bitmap, format, err := decodeImageBytes(data, previewPixelLimit)
		if err != nil {
			f.post(func() {
				f.image.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.image.decodeFailed"), err)
				f.invalidate()
			})
			return
		}
		f.post(func() {
			f.setImageResult(data, format, bitmap)
			f.invalidate()
		})
	}()
}

// runImagePreview 解码粘贴的 Base64 并预览。
func (f *Feature) runImagePreview() {
	data, err := decodeDataURI(f.image.pasted)
	if err != nil {
		f.image.bitmap = nil
		f.image.info = ""
		f.image.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.image.decodeFailed"), err)
		f.invalidate()
		return
	}
	bitmap, format, err := decodeImageBytes(data, previewPixelLimit)
	if err != nil {
		f.image.bitmap = nil
		f.image.info = ""
		f.image.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.image.decodeFailed"), err)
		f.invalidate()
		return
	}
	f.setImageResult(data, format, bitmap)
	f.invalidate()
}

// setImageResult 保存完整 Base64 与解码后的预览；界面只显示截断后的前缀。
func (f *Feature) setImageResult(data []byte, format string, bitmap *gfx.Bitmap) {
	f.image.raw = base64.StdEncoding.EncodeToString(data)
	f.image.dataURI = "data:image/" + format + ";base64," + f.image.raw
	f.image.dataPreview = f.image.dataURI
	if len(f.image.dataPreview) > imageB64PreviewLimit {
		f.image.dataPreview = f.image.dataPreview[:imageB64PreviewLimit]
	}
	f.image.bitmap = bitmap
	f.image.info = fmt.Sprintf("%s · %d×%d · Base64 %s",
		format, bitmap.Width, bitmap.Height, humanBytes(int64(len(f.image.dataURI))))
	f.image.err = ""
}

// decodeDataURI 去掉 data URI 前缀与空白后解码。
func decodeDataURI(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "data:") {
		if i := strings.IndexByte(s, ','); i >= 0 {
			s = s[i+1:]
		}
	}
	clean := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	if clean == "" {
		return nil, errors.New("输入为空")
	}
	data, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("不是合法的 Base64: %w", err)
	}
	return data, nil
}

// decodeImageBytes 解码图片并生成预览位图。
func decodeImageBytes(data []byte, maxPixels int) (*gfx.Bitmap, string, error) {
	// 先用 DecodeConfig 挡住超大图：image.Decode 会一次性分配整幅像素。
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("无法识别图片格式: %w", err)
	}
	if cfg.Width*cfg.Height > imageDecodePixelLimit {
		return nil, "", errors.New("图片像素过多，请先压缩或换一张小图")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("无法识别图片格式: %w", err)
	}
	bitmap := bitmapFromImage(img, maxPixels)
	if bitmap == nil {
		return nil, "", errors.New("图片尺寸无效")
	}
	return bitmap, format, nil
}

// bitmapFromImage 把任意 image.Image 转成 gfx.Bitmap（预乘 BGRA、首行在上）。
//
// maxPixels > 0 时按整数步长降采样，避免大图占满内存。
func bitmapFromImage(img image.Image, maxPixels int) *gfx.Bitmap {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	step := 1
	if maxPixels > 0 {
		for (w/step)*(h/step) > maxPixels {
			step++
		}
	}
	ow, oh := max(w/step, 1), max(h/step, 1)
	pix := make([]byte, ow*oh*4)
	for y := 0; y < oh; y++ {
		sy := bounds.Min.Y + y*step
		for x := 0; x < ow; x++ {
			r, g, b, a := img.At(bounds.Min.X+x*step, sy).RGBA() // RGBA() 已是预乘值
			i := (y*ow + x) * 4
			pix[i+0] = byte(b >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(r >> 8)
			pix[i+3] = byte(a >> 8)
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: ow, Height: oh, Stride: ow * 4}
}
