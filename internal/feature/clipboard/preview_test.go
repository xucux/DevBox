package clipboard

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildPreviewKeepsLinesAndCounts(t *testing.T) {
	it := &Item{Kind: KindText, Text: "第一行\r\n第二行\n\n第四行"}
	lines, stat := buildPreview(it)

	if stat.Lines != 4 {
		t.Fatalf("行数 = %d，想要 4（内容：%q）", stat.Lines, lines)
	}
	if lines[0] != "第一行" || lines[1] != "第二行" || lines[2] != "" || lines[3] != "第四行" {
		t.Fatalf("切行不对：%q", lines)
	}
	// CRLF 折行后不应残留 \r，否则等宽渲染会在行尾画出空格。
	for _, line := range lines {
		if strings.ContainsRune(line, '\r') {
			t.Fatalf("行里残留 \\r：%q", line)
		}
	}
	if want := len([]rune("第一行")) + len([]rune("第二行")) + len([]rune("第四行")); stat.Chars != want {
		t.Fatalf("字符数 = %d，想要 %d", stat.Chars, want)
	}
	if stat.CutBytes != 0 || stat.CutLines != 0 {
		t.Fatalf("短文本不该报截断：%+v", stat)
	}
}

func TestBuildPreviewFilesShowsFullPaths(t *testing.T) {
	it := &Item{Kind: KindFile, Files: []string{`C:\a\报价单.xlsx`, `C:\b\合同.pdf`}}
	lines, stat := buildPreview(it)

	if stat.Lines != 2 || lines[0] != `C:\a\报价单.xlsx` || lines[1] != `C:\b\合同.pdf` {
		t.Fatalf("文件预览应逐行给出完整路径：%q", lines)
	}
}

func TestBuildPreviewIgnoresTrailingNewline(t *testing.T) {
	lines, stat := buildPreview(&Item{Kind: KindText, Text: "a\nb\n"})

	if stat.Lines != 2 || len(lines) != 2 {
		t.Fatalf("末尾换行不该多算一行：lines=%d stat=%d %q", len(lines), stat.Lines, lines)
	}
	if lines[1] != "b" {
		t.Fatalf("最后一行 = %q，想要 b", lines[1])
	}
}

func TestBuildPreviewCutsLongText(t *testing.T) {
	long := strings.Repeat("0123456789", previewByteLimit/10+64)
	_, stat := buildPreview(&Item{Kind: KindText, Text: long})

	if stat.CutBytes <= 0 {
		t.Fatalf("超长文本应标记截断字节数：%+v", stat)
	}
	if stat.CutBytes+previewByteLimit != len(long) {
		t.Fatalf("截断字节数 = %d，想要 %d", stat.CutBytes, len(long)-previewByteLimit)
	}
}

func TestBuildPreviewCutsManyLines(t *testing.T) {
	text := strings.Repeat("x\n", previewLineLimit+9)
	lines, stat := buildPreview(&Item{Kind: KindText, Text: text})

	if len(lines) > previewLineLimit {
		t.Fatalf("行数 %d 超过上限 %d", len(lines), previewLineLimit)
	}
	if stat.CutLines <= 0 {
		t.Fatalf("超长行数应标记未展示行数：%+v", stat)
	}
}

// TestLoadBitmapKeepsARGBAndSize 用小图验证解码后的通道顺序（BGRA + 预乘）。
func TestLoadBitmapKeepsARGBAndSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.png")
	src := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	src.Set(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})  // 不透明红
	src.Set(1, 0, color.NRGBA{R: 0, G: 0, B: 255, A: 128})  // 半透明蓝
	src.Set(2, 2, color.NRGBA{R: 10, G: 20, B: 30, A: 255}) // 底色样本
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, src); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	bmp := loadBitmap(path)
	if bmp == nil {
		t.Fatal("解码失败")
	}
	if bmp.Width != 4 || bmp.Height != 3 || bmp.Stride != 4*4 {
		t.Fatalf("位图尺寸 = %d×%d stride=%d", bmp.Width, bmp.Height, bmp.Stride)
	}
	if got := bmp.Pix[0:4]; got[0] != 0 || got[1] != 0 || got[2] != 255 || got[3] != 255 {
		t.Fatalf("红色像素 BGRA = %v，想要 [0 0 255 255]", got)
	}
	// 半透明蓝：预乘后 B≈128、alpha=128，R/G 为 0。
	blue := bmp.Pix[4:8]
	if blue[3] != 128 || blue[0] < 120 || blue[0] > 130 {
		t.Fatalf("半透明蓝 BGRA = %v，想要 B≈128 A=128", blue)
	}
	idx := (2*bmp.Width + 2) * 4
	if got := bmp.Pix[idx : idx+4]; got[0] != 30 || got[1] != 20 || got[2] != 10 || got[3] != 255 {
		t.Fatalf("(2,2) BGRA = %v，想要 [30 20 10 255]", got)
	}
}

// TestLoadBitmapDownsamplesHugePicture 确认超过像素上限的图会降采样，而不是原样占满内存。
func TestLoadBitmapDownsamplesHugePicture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wide.png")
	const w, h = 4000, 3200 // 12.8M 像素，超过 previewPixelLimit
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	bmp := loadBitmap(path)
	if bmp == nil {
		t.Fatal("解码失败")
	}
	if int64(bmp.Width)*int64(bmp.Height) > previewPixelLimit {
		t.Fatalf("降采样后仍有 %d 像素，上限 %d", bmp.Width*bmp.Height, previewPixelLimit)
	}
	if bmp.Width <= 0 || bmp.Height <= 0 || len(bmp.Pix) != bmp.Width*bmp.Height*4 {
		t.Fatalf("位图不完整：%d×%d pix=%d", bmp.Width, bmp.Height, len(bmp.Pix))
	}
}

func TestLoadBitmapMissingFile(t *testing.T) {
	if bmp := loadBitmap(filepath.Join(t.TempDir(), "nope.png")); bmp != nil {
		t.Fatalf("缺失文件应返回 nil，得到 %d×%d", bmp.Width, bmp.Height)
	}
	if bmp := loadBitmap(""); bmp != nil {
		t.Fatal("空路径应返回 nil")
	}
}
