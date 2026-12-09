package tools

import (
	"strings"
	"testing"
)

func TestURLRoundTrip(t *testing.T) {
	in := "hello world/中文?x=1"
	f := &Feature{}
	f.enc.input = in
	f.runURL(false)
	encoded := f.enc.output
	if encoded == "" || encoded == in {
		t.Fatalf("编码结果异常: %q", encoded)
	}

	f.enc.input = encoded
	f.runURL(true)
	if f.enc.err != "" {
		t.Fatalf("解码失败: %s", f.enc.err)
	}
	if f.enc.output != in {
		t.Fatalf("往返 = %q，想要 %q", f.enc.output, in)
	}
}

func TestUnicodeEscapeRoundTrip(t *testing.T) {
	encoded := unicodeEscape("中😀")
	if encoded != `\u4E2D\uD83D\uDE00` {
		t.Fatalf("转义 = %q", encoded)
	}
	back, err := unicodeUnescape(encoded + "-ok")
	if err != nil {
		t.Fatalf("还原失败: %v", err)
	}
	if back != "中😀-ok" {
		t.Fatalf("还原 = %q", back)
	}
	if _, err := unicodeUnescape(`\uZZZZ`); err == nil {
		t.Fatal("非法转义应当报错")
	}
}

func TestHexInputAcceptsCommonForms(t *testing.T) {
	data, err := decodeHexInput("0x48 65:6C,6C\n6F")
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if string(data) != "Hello" {
		t.Fatalf("字节 = %q", data)
	}
	if _, err := decodeHexInput("abc"); err == nil {
		t.Fatal("奇数长度应当报错")
	}
	if _, err := decodeHexInput("   "); err == nil {
		t.Fatal("空输入应当报错")
	}
}

func TestConvertBase(t *testing.T) {
	cases := []struct {
		in       string
		from, to int
		want     string
	}{
		{"ff", 16, 10, "255"},
		{"255", 10, 2, "11111111"},
		{"zz", 36, 10, "1295"},
		{"-10", 10, 16, "-A"},
	}
	for _, c := range cases {
		got, err := convertBase(c.in, c.from, c.to)
		if err != nil {
			t.Errorf("convertBase(%q,%d,%d) 报错: %v", c.in, c.from, c.to, err)
			continue
		}
		if got != c.want {
			t.Errorf("convertBase(%q,%d,%d) = %q，想要 %q", c.in, c.from, c.to, got, c.want)
		}
	}
	if _, err := convertBase("2", 2, 10); err == nil {
		t.Fatal("2 不是合法二进制")
	}
}

func TestCharsetRoundTrip(t *testing.T) {
	for _, charset := range charsets {
		text := "Hello"
		if charset == "UTF-8" || charset == "UTF-16LE" || charset == "UTF-16BE" {
			text = "中文Hello"
		}
		data, err := encodeCharset(text, charset)
		if err != nil {
			t.Fatalf("%s 编码失败: %v", charset, err)
		}
		back, err := decodeCharset(data, charset)
		if err != nil {
			t.Fatalf("%s 解码失败: %v", charset, err)
		}
		if back != text {
			t.Fatalf("%s 往返 = %q，想要 %q", charset, back, text)
		}
	}
	if _, err := encodeCharset("😀", "ISO-8859-1"); err == nil {
		t.Fatal("emoji 超出 ISO-8859-1，应当报错")
	}
}

func TestMojibakeFix(t *testing.T) {
	original := "中文"
	data, err := encodeCharset(original, "UTF-8")
	if err != nil {
		t.Fatal(err)
	}
	// 模拟「UTF-8 字节被当作 Latin-1」得到的乱码。
	var garbled strings.Builder
	for _, b := range data {
		garbled.WriteRune(rune(b))
	}
	back, err := mojibakeFix(garbled.String())
	if err != nil {
		t.Fatalf("修复失败: %v", err)
	}
	if back != original {
		t.Fatalf("修复 = %q，想要 %q", back, original)
	}
}
