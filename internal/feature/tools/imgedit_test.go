package tools

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestResizeBilinear(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 8; x++ {
			src.Set(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	out := resizeBilinear(src, 4, 2)
	if out.Bounds().Dx() != 4 || out.Bounds().Dy() != 2 {
		t.Fatalf("尺寸 = %v", out.Bounds())
	}
	got := out.RGBAAt(2, 1)
	if diff(got.R, 200) > 2 || diff(got.G, 100) > 2 || diff(got.B, 50) > 2 {
		t.Fatalf("缩放后颜色 = %v", got)
	}
}

func TestEncodeEditedImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 6, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 6; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 120, B: 240, A: 255})
		}
	}

	jpegBytes, err := encodeEditedImage(img, 0, 80)
	if err != nil {
		t.Fatalf("JPEG 编码失败: %v", err)
	}
	jcfg, format, err := image.DecodeConfig(bytes.NewReader(jpegBytes))
	if err != nil || format != "jpeg" {
		t.Fatalf("JPEG 解码配置失败: %v, %s", err, format)
	}
	if jcfg.Width != 6 || jcfg.Height != 3 {
		t.Fatalf("JPEG 尺寸 = %dx%d", jcfg.Width, jcfg.Height)
	}

	pngBytes, err := encodeEditedImage(img, 1, 0)
	if err != nil {
		t.Fatalf("PNG 编码失败: %v", err)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(pngBytes)); err != nil || format != "png" {
		t.Fatalf("PNG 解码配置失败: %v, %s", err, format)
	}
}

func TestImgTargetSize(t *testing.T) {
	f := &Feature{}
	f.edit.srcW, f.edit.srcH = 400, 200

	f.edit.keepRatio = true
	f.edit.widthText = "100"
	w, h, err := f.imgTargetSize()
	if err != nil || w != 100 || h != 50 {
		t.Fatalf("等比例 = %dx%d, %v", w, h, err)
	}

	f.edit.keepRatio = false
	f.edit.widthText = "100"
	f.edit.heightText = "80"
	w, h, err = f.imgTargetSize()
	if err != nil || w != 100 || h != 80 {
		t.Fatalf("自定义 = %dx%d, %v", w, h, err)
	}

	f.edit.widthText = "0"
	if _, _, err := f.imgTargetSize(); err == nil {
		t.Fatal("宽度 0 应当报错")
	}
	f.edit.widthText = "999999"
	f.edit.heightText = "999999"
	if _, _, err := f.imgTargetSize(); err == nil {
		t.Fatal("超大尺寸应当报错")
	}
}

func TestFitBoxAndSuggestName(t *testing.T) {
	w, h := fitBox(400, 200, 200, 200)
	if w != 200 || h != 100 {
		t.Fatalf("fitBox = %v×%v", w, h)
	}
	if name := suggestImageName("/tmp/photo.png", "jpg"); name != "photo-out.jpg" {
		t.Fatalf("建议文件名 = %q", name)
	}
	if name := suggestImageName("", "png"); name != "image-out.png" {
		t.Fatalf("空路径建议名 = %q", name)
	}
}

func TestPNGRoundTripThroughBitmap(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 5, 4))
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	bitmap, format, err := decodeImageBytes(buf.Bytes(), 0)
	if err != nil || format != "png" {
		t.Fatalf("解码失败: %v, %s", err, format)
	}
	if bitmap.Width != 5 || bitmap.Height != 4 {
		t.Fatalf("位图尺寸 = %dx%d", bitmap.Width, bitmap.Height)
	}
}
