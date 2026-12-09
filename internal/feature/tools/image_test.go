package tools

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestHexDumpLayout(t *testing.T) {
	out := hexDump([]byte("hello"))
	if !strings.HasPrefix(out, "00000000  ") {
		t.Fatalf("缺少偏移: %q", out)
	}
	if !strings.Contains(out, "68 65 6c 6c 6f") {
		t.Fatalf("缺少十六进制: %q", out)
	}
	if !strings.Contains(out, "|hello|") {
		t.Fatalf("缺少 ASCII: %q", out)
	}
	if got := hexDump(nil); got != "" {
		t.Fatalf("空数据 = %q", got)
	}
}

func TestDecodeDataURIAndBitmap(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 3))
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}

	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	data, err := decodeDataURI(uri)
	if err != nil {
		t.Fatalf("data URI 解码失败: %v", err)
	}
	if !bytes.Equal(data, buf.Bytes()) {
		t.Fatal("data URI 内容不一致")
	}

	bitmap, format, err := decodeImageBytes(data, 0)
	if err != nil {
		t.Fatalf("图片解码失败: %v", err)
	}
	if format != "png" {
		t.Fatalf("格式 = %q", format)
	}
	if bitmap.Width != 4 || bitmap.Height != 3 || len(bitmap.Pix) != 4*3*4 {
		t.Fatalf("位图尺寸不对: %dx%d pix=%d", bitmap.Width, bitmap.Height, len(bitmap.Pix))
	}

	if _, err := decodeDataURI("  "); err == nil {
		t.Fatal("空输入应当报错")
	}
	if _, _, err := decodeImageBytes([]byte("not an image"), 0); err == nil {
		t.Fatal("非图片应当报错")
	}
}

func TestGenerateQR(t *testing.T) {
	bitmap, err := generateQR("https://vivaui.dev", 128)
	if err != nil {
		t.Fatalf("生成二维码失败: %v", err)
	}
	if bitmap.Width <= 0 || bitmap.Height <= 0 {
		t.Fatalf("二维码尺寸异常: %dx%d", bitmap.Width, bitmap.Height)
	}
	if len(bitmap.Pix) != bitmap.Width*bitmap.Height*4 {
		t.Fatalf("位图长度不对: %d", len(bitmap.Pix))
	}
}
