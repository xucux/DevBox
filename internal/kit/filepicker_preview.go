package kit

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/textview"
)

// 预览上限：图片降采样到约 120 万像素，文本只读前 256KB / 4000 行。
const (
	pickerPreviewBytes  = 256 << 10
	pickerPreviewLines  = 4000
	pickerPreviewPixels = 1_200_000
	pickerPreviewWidth  = 240
	pickerPreviewHeight = 240
)

var (
	errPickerPreviewFailed      = errors.New("preview failed")
	errPickerPreviewUnsupported = errors.New("preview unsupported")
)

// pickerPreview 是文件选择器右侧的预览状态。
type pickerPreview struct {
	Open     bool
	Seq      int
	Name     string
	Path     string
	Size     int64
	ModTime  time.Time
	Width    int
	Height   int
	Loading  bool
	Bitmap   *gfx.Bitmap
	View     *textview.View
	Lines    textview.Strings
	Revision uint64
	Err      string
}

// openPreview 打开某个文件的预览；图片与文本在后台读取，完成后回到窗口线程。
func (p *filePickerState) openPreview(entry pickerEntry) {
	p.mu.Lock()
	p.previewSeq++
	seq := p.previewSeq
	p.preview = pickerPreview{
		Open: true, Seq: seq, Name: entry.Name, Path: entry.Path,
		Size: entry.Size, ModTime: entry.ModTime, Loading: true,
	}
	labels := p.labels
	p.mu.Unlock()
	p.invalidatePicker()
	go p.loadPreview(seq, entry, labels)
}

func (p *filePickerState) closePreview() {
	p.mu.Lock()
	p.preview = pickerPreview{}
	p.mu.Unlock()
	p.invalidatePicker()
}

func (p *filePickerState) loadPreview(seq int, entry pickerEntry, labels FilePickerLabels) {
	path := entry.Path
	preview := pickerPreview{
		Open: true, Seq: seq, Name: entry.Name, Path: path,
		Size: entry.Size, ModTime: entry.ModTime,
	}
	if pickerImageExt(path) {
		preview.Bitmap = decodePickerBitmap(path)
		if preview.Bitmap != nil {
			preview.Width, preview.Height = preview.Bitmap.Width, preview.Bitmap.Height
		}
	}
	if preview.Bitmap == nil {
		lines, truncated, err := readPickerText(path)
		if err != nil {
			if errors.Is(err, errPickerPreviewUnsupported) {
				preview.Err = labels.PreviewUnsupported
			} else {
				preview.Err = labels.PreviewFailed
			}
		} else {
			if truncated {
				lines = append(lines, pickerFormat(labels.PreviewTruncated, pickerPreviewBytes/1024))
			}
			preview.Lines = textview.Strings(lines)
			preview.View = &textview.View{}
			preview.Revision = 1
		}
	}
	preview.Loading = false

	p.mu.Lock()
	if p.preview.Seq != seq || !p.preview.Open {
		p.mu.Unlock()
		return
	}
	p.preview = preview
	p.mu.Unlock()
	p.invalidatePicker()
}

// previewPane 在文件列表右侧声明预览区。
func (p *filePickerState) previewPane(c ui.C, preview pickerPreview, labels FilePickerLabels) {
	theme := c.Theme()
	ui.Column(c).Width(pickerPreviewWidth + 20).FillHeight().Pad(8).Gap(6).
		Background(theme.Card).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
			ui.Text(c, preview.Name).FontSize(12).Bold().Grow(1).Ellipsis()
			if ui.Button(c, labels.ClosePreview).Icon(IconActionClose).
				Ghost().IconOnly().Tooltip(labels.ClosePreview).Clicked() {
				p.closePreview()
			}
		})
		switch {
		case preview.Loading:
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, labels.Loading).FontSize(11).Muted()
			})
		case preview.Err != "":
			ui.Text(c, preview.Err).FontSize(11).Muted()
		case preview.Bitmap != nil:
			width, height := pickerFitSize(preview.Bitmap.Width, preview.Bitmap.Height,
				pickerPreviewWidth, pickerPreviewHeight)
			ui.Image(c, *preview.Bitmap).Size(width, height)
		case preview.View != nil:
			preview.View.Declare(c, textview.Spec{
				Label:      preview.Name,
				Source:     preview.Lines,
				Font:       gfx.TextStyle{Size: 12, Color: theme.Foreground, Mono: true},
				LineHeight: 18,
				PadX:       8,
				PadY:       6,
				Selection:  theme.Selection,
				Scroll:     true,
				Wrap:       true,
				Revision:   preview.Revision,
			}).FillWidth().Grow(1)
		}
		// 详细信息：类型、尺寸、大小、修改时间。
		if preview.Path != "" && !preview.Loading {
			ui.Divider(c)
			ui.Text(c, labels.Details).FontSize(10.5).Bold().Muted()
			p.detailRow(c, labels.Type, pickerKindLabel(preview.Path, labels))
			if preview.Width > 0 && preview.Height > 0 {
				p.detailRow(c, labels.Dimensions, strconv.Itoa(preview.Width)+" × "+strconv.Itoa(preview.Height))
			}
			if preview.Size > 0 {
				p.detailRow(c, labels.Size, humanPickerSize(preview.Size))
			}
			if !preview.ModTime.IsZero() {
				p.detailRow(c, labels.Modified, pickerTime(preview.ModTime))
			}
		}
	})
}

// detailRow 是详细信息里的一行「标签 —— 值」。
func (p *filePickerState) detailRow(c ui.C, label, value string) {
	ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(11).Muted().Shrink(0)
		ui.Text(c, value).FontSize(11).Ellipsis().Grow(1)
	})
}

// pickerKindLabel 按扩展名给出人类可读的类型名。
func pickerKindLabel(path string, labels FilePickerLabels) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	switch ext {
	case "png":
		return "PNG " + labels.Pictures
	case "jpg", "jpeg":
		return "JPEG " + labels.Pictures
	case "gif":
		return "GIF " + labels.Pictures
	}
	if ext == "" {
		return labels.Type
	}
	return strings.ToUpper(ext)
}

func pickerImageExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

// readPickerText 读取文本/代码文件前 256KB；含 NUL 的二进制直接判为不支持。
func readPickerText(path string) ([]string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false, errPickerPreviewFailed
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, pickerPreviewBytes+1))
	if err != nil {
		return nil, false, errPickerPreviewFailed
	}
	truncated := len(data) > pickerPreviewBytes
	if truncated {
		data = data[:pickerPreviewBytes]
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, false, errPickerPreviewUnsupported
	}
	if !utf8.Valid(data) {
		data = bytes.ToValidUTF8(data, []byte("�"))
	}

	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > pickerPreviewLines {
		lines = lines[:pickerPreviewLines]
		truncated = true
	}
	return lines, truncated, nil
}

// decodePickerBitmap 把图片解码成预乘 BGRA，并对超大图按整数步长降采样。
func decodePickerBitmap(path string) *gfx.Bitmap {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	img, _, err := image.Decode(file)
	if err != nil {
		return nil
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil
	}
	step := 1
	for (width/step)*(height/step) > pickerPreviewPixels {
		step++
	}
	outW, outH := max(width/step, 1), max(height/step, 1)
	pix := make([]byte, outW*outH*4)
	for y := 0; y < outH; y++ {
		for x := 0; x < outW; x++ {
			r, g, b, a := img.At(bounds.Min.X+x*step, bounds.Min.Y+y*step).RGBA()
			i := (y*outW + x) * 4
			pix[i+0] = byte(b >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(r >> 8)
			pix[i+3] = byte(a >> 8)
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: outW, Height: outH, Stride: outW * 4}
}

func pickerFitSize(width, height int, maxWidth, maxHeight float32) (float32, float32) {
	if width <= 0 || height <= 0 {
		return maxWidth, maxHeight
	}
	w, h := float32(width), float32(height)
	scale := maxWidth / w
	if candidate := maxHeight / h; candidate < scale {
		scale = candidate
	}
	if scale > 1 {
		scale = 1
	}
	return w * scale, h * scale
}
