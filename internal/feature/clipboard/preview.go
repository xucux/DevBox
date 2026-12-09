package clipboard

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/imagepreview"
	"github.com/vivaui/viva/ui/textview"
)

// 预览的上限：文本只展示开头，图片过大时降采样。
//
// 文本预览是「看全貌」，不是「再存一份」：库里的 Item.Text 才是全文
// （已按 clipboard.maxTextKB 截断），复制仍走它。
const (
	previewByteLimit  = 128 << 10 // 文本预览最多读入 128KB
	previewLineLimit  = 4000      // 文本预览最多 4000 行
	previewPixelLimit = 12 << 20  // 位图像素上限，超出按整数步长降采样
	previewWidth      = 780       // 文本弹窗宽度
	previewHeight     = 520       // 文本弹窗高度
	previewImageW     = 720       // 图片弹窗里画布的最大宽
	previewImageH     = 480       // 图片弹窗里画布的最大高
	previewImageMinW  = 320       // 画布最小宽（窗口很窄时兜底）
	previewImageMinH  = 200       // 画布最小高（窗口很矮时兜底）
	// 画布之外，弹窗还要留给标题、缩放工具条与内边距的空间。
	previewImageChromeW = 260
	previewImageChromeH = 200
	previewTextLine     = 18 // 预览文本的行高
	previewTextSize     = 12 // 预览文本的字号
)

// previewStats 是预览弹窗顶部那一行统计。
type previewStats struct {
	Lines    int
	Chars    int
	CutBytes int // 因超过 previewByteLimit 未展示的字节数
	CutLines int // 因超过 previewLineLimit 未展示的行数
}

// openPreview 打开一条条目的预览。同一时刻只保留一个：先清旧态再开新态，
// 避免「切条目后旧图/旧文本还挂在弹窗上」。
func (f *Feature) openPreview(it *Item) {
	if it == nil {
		return
	}
	f.releasePreview()
	f.previewFor = it.ID

	if it.Kind == KindImage {
		f.previewBusy = true
		f.decodePreviewAsync(it)
		f.invalidate()
		return
	}

	f.previewLines, f.previewStat = buildPreview(it)
	f.previewView = &textview.View{}
	f.previewRev++
	f.previewOpen = true
	f.invalidate()
}

// releasePreview 关掉预览并释放解码后的位图（大图动辄几十 MB，不能挂着）。
func (f *Feature) releasePreview() {
	f.previewFor = ""
	f.previewOpen = false
	f.previewBusy = false
	f.previewLines = nil
	f.previewStat = previewStats{}
	f.previewBMP = nil
	f.previewView = nil
	f.previewImage.Close() // 未打开时是空操作
}

// decodePreviewAsync 在后台把原图 PNG 解码成整幅位图，回窗口线程再开弹窗。
//
// 解码必须离开窗口线程：4K 截图转一遍 BGRA 是几百毫秒级的活。
// 回写时用「代号 + 条目 ID」双校验，中途切条目或关窗的结果直接丢弃。
func (f *Feature) decodePreviewAsync(it *Item) {
	f.previewSeq++
	seq, id, path := f.previewSeq, it.ID, it.Path
	go func() {
		bmp := loadBitmap(path)
		f.post(func() {
			if f.previewSeq != seq || f.previewFor != id {
				return
			}
			f.previewBusy = false
			if bmp == nil {
				f.releasePreview()
				f.fail(fmt.Errorf("%s: %s", f.deps.I18n.T("clipboard.previewFailed"), path))
				return
			}
			f.thumbSeq++
			bmp.ID = f.thumbSeq
			f.previewBMP = bmp
			f.previewImage.Open()
			f.invalidate()
		})
	}()
}

// previewDialog 在页面末尾声明预览弹窗：图片走 imagepreview，文本/文件走自建 Modal。
func (f *Feature) previewDialog(c ui.C) {
	if f.previewFor == "" {
		return
	}
	it := f.deps.Store.Get(f.previewFor)
	if it == nil {
		// 预览期间条目被删/被清空：安静关掉，不报错。
		f.releasePreview()
		return
	}
	if it.Kind == KindImage {
		f.imagePreview(c, it)
		return
	}
	f.textPreview(c, it)
}

// imagePreview 声明图片预览：解码中先给一个带进度的占位弹窗，就绪后换成可缩放的原图。
func (f *Feature) imagePreview(c ui.C, it *Item) {
	i18n := f.deps.I18n
	if f.previewBusy {
		ui.Modal(c, &f.previewBusy, f.previewTitle(it), ui.ModalSpec{Width: 360, Height: 176},
			func() {
				ui.Row(c).Fill().Gap(10).Center().Children(func() {
					ui.Spinner(c)
					ui.Text(c, i18n.T("clipboard.previewLoading")).FontSize(12).Muted()
				})
			}, nil)
		if !f.previewBusy {
			// 加载期间被 Esc/点遮罩关掉：丢弃这次结果。
			f.releasePreview()
		}
		return
	}
	if f.previewBMP == nil {
		f.releasePreview()
		return
	}
	sizeW, sizeH := previewViewSize(c)
	f.previewImage.View(c, imagepreview.Spec{
		Bitmap: *f.previewBMP,
		Title:  f.previewTitle(it),
		Width:  sizeW,
		Height: sizeH,
		Labels: [4]string{
			i18n.T("clipboard.zoomOut"),
			i18n.T("clipboard.zoomIn"),
			i18n.T("clipboard.zoomFit"),
			i18n.T("clipboard.zoomActual"),
		},
	})
	if !f.previewImage.IsOpen() {
		f.releasePreview()
	}
}

// textPreview 声明文本/文件预览：等宽只读、自动换行、可框选复制。
func (f *Feature) textPreview(c ui.C, it *Item) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Modal(c, &f.previewOpen, f.previewTitle(it),
		ui.ModalSpec{Width: previewWidth, Height: previewHeight},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				f.previewHead(c, it)
				f.previewView.Declare(c, textview.Spec{
					Label:      i18n.T("clipboard.previewBody"),
					Source:     f.previewLines,
					Font:       gfx.TextStyle{Size: previewTextSize, Color: theme.Foreground, Mono: true},
					LineHeight: previewTextLine,
					PadX:       10,
					PadY:       8,
					Selection:  theme.Selection,
					Scroll:     true,
					Wrap:       true,
					Revision:   f.previewRev,
				}).FillWidth().Grow(1)
			})
		},
		func() {
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, i18n.T("clipboard.copy")).Outline().Clicked() {
					f.copyItem(it)
				}
				if ui.Button(c, i18n.T("clipboard.close")).Clicked() {
					f.previewOpen = false
				}
			})
		})

	if !f.previewOpen {
		f.releasePreview()
	}
}

// previewHead 是弹窗顶部一行：类型徽标 + 行数/字符数（+ 超长提示）。
func (f *Feature) previewHead(c ui.C, it *Item) {
	i18n := f.deps.I18n
	ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
		ui.Badge(c, i18n.T("clipboard.kind."+it.Kind))
		ui.Text(c, i18n.Tf("clipboard.previewStats",
			"lines", fmt.Sprintf("%d", f.previewStat.Lines),
			"chars", fmt.Sprintf("%d", f.previewStat.Chars))).FontSize(11).Muted()
		switch {
		case f.previewStat.CutBytes > 0:
			ui.Text(c, i18n.Tf("clipboard.previewCutBytes",
				"n", sizeText(f.previewStat.CutBytes))).FontSize(11).Muted()
		case f.previewStat.CutLines > 0:
			ui.Text(c, i18n.Tf("clipboard.previewCutLines",
				"n", fmt.Sprintf("%d", f.previewStat.CutLines))).FontSize(11).Muted()
		}
		ui.Spacer(c)
		if it.Size > 0 {
			ui.Text(c, sizeText(it.Size)).FontSize(11).Muted()
		}
	})
}

// previewTitle 是弹窗标题 / 无障碍名称：「预览 · 文本」。
func (f *Feature) previewTitle(it *Item) string {
	return f.deps.I18n.Tf("clipboard.previewTitle", "kind", f.deps.I18n.T("clipboard.kind."+it.Kind))
}

// previewViewSize 按页面可用空间收小图片画布。
//
// imagepreview 的画布是固定尺寸，弹窗高度 = 画布 + 标题/工具条（框架固定约 132）：
// 窗口最小 560 高时直接用 720×480 会把「适应/实际大小」那排按钮顶到窗外。
func previewViewSize(c ui.C) (float32, float32) {
	b := c.Bounds()
	w := min(float32(previewImageW), b.Width-previewImageChromeW)
	h := min(float32(previewImageH), b.Height-previewImageChromeH)
	return max(w, previewImageMinW), max(h, previewImageMinH)
}

// buildPreview 把条目正文切成预览用的行，并按上限截断。
//
// 文件条目没有正文，预览的是完整路径列表——列表里只显示文件名，路径只有这里能看到。
func buildPreview(it *Item) (textview.Strings, previewStats) {
	text := it.Text
	if it.Kind == KindFile {
		text = strings.Join(it.Files, "\n")
	}

	var stat previewStats
	if len(text) > previewByteLimit {
		stat.CutBytes = len(text) - previewByteLimit
		text, _ = truncateUTF8(text, previewByteLimit)
	}

	text = strings.ReplaceAll(text, "\r\n", "\n")
	// 末尾换行在多行文本里几乎总是「最后一行结束」，不必在统计里多算一行空行。
	text = strings.TrimSuffix(text, "\n")
	raw := strings.Split(text, "\n")
	if len(raw) > previewLineLimit {
		stat.CutLines = len(raw) - previewLineLimit
		raw = raw[:previewLineLimit]
	}

	lines := make(textview.Strings, len(raw))
	for idx, line := range raw {
		lines[idx] = strings.TrimSuffix(line, "\r")
		stat.Chars += utf8.RuneCountInString(lines[idx])
	}
	stat.Lines = len(lines)
	return lines, stat
}

// loadBitmap 把缓存里的 PNG 解码成整幅位图：预乘 BGRA、首行在上（与 gfx.Bitmap 一致）。
//
// 像素超过 previewPixelLimit 时按整数步长采样降一档（4K 截图原样显示）；
// 采样只取需要的像素，不额外分配原图大小的中间缓冲。
// 必须从 goroutine 调用。
func loadBitmap(path string) *gfx.Bitmap {
	if path == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	img, err := png.Decode(file)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	step := 1
	for (w/step)*(h/step) > previewPixelLimit {
		step++
	}
	ow, oh := w/step, h/step
	ow, oh = max(ow, 1), max(oh, 1)

	pix := make([]byte, ow*oh*4)
	switch src := img.(type) {
	case *image.RGBA: // PNG 无 alpha 通道时解码成 RGBA，像素已是预乘
		for y := 0; y < oh; y++ {
			row := src.Pix[(b.Min.Y+y*step-src.Rect.Min.Y)*src.Stride:]
			for x := 0; x < ow; x++ {
				s := row[(b.Min.X+x*step-src.Rect.Min.X)*4:]
				i := (y*ow + x) * 4
				pix[i+0], pix[i+1], pix[i+2], pix[i+3] = s[2], s[1], s[0], s[3]
			}
		}
	case *image.NRGBA: // 带 alpha 的 PNG 解码成 NRGBA，需自己预乘
		for y := 0; y < oh; y++ {
			row := src.Pix[(b.Min.Y+y*step-src.Rect.Min.Y)*src.Stride:]
			for x := 0; x < ow; x++ {
				s := row[(b.Min.X+x*step-src.Rect.Min.X)*4:]
				a := uint32(s[3])
				i := (y*ow + x) * 4
				pix[i+0] = uint8(uint32(s[2]) * a / 255)
				pix[i+1] = uint8(uint32(s[1]) * a / 255)
				pix[i+2] = uint8(uint32(s[0]) * a / 255)
				pix[i+3] = uint8(a)
			}
		}
	default: // 调色板/灰度等少见格式：走通用接口，慢一点但正确
		for y := 0; y < oh; y++ {
			sy := b.Min.Y + y*step
			for x := 0; x < ow; x++ {
				r, g, bl, a := img.At(b.Min.X+x*step, sy).RGBA() // RGBA() 已是预乘值
				i := (y*ow + x) * 4
				pix[i+0] = byte(bl >> 8)
				pix[i+1] = byte(g >> 8)
				pix[i+2] = byte(r >> 8)
				pix[i+3] = byte(a >> 8)
			}
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: ow, Height: oh, Stride: ow * 4}
}
