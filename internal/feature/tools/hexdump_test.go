package tools

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestHexDumpOptions(t *testing.T) {
	data := []byte("0123456789ABCDEF0123")

	got := hexDumpWith(data, hexDumpOptions{BytesPerRow: 8, Upper: true, ShowASCII: true})
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("每行 8 字节应有 3 行，实际 %d：%q", len(lines), got)
	}
	if !strings.HasPrefix(lines[0], "00000000  30 31 32 33 34 35 36 37") {
		t.Fatalf("8 字节行 = %q", lines[0])
	}
	if !strings.HasSuffix(lines[0], " |01234567|") {
		t.Fatalf("ASCII 栏 = %q", lines[0])
	}
	if !strings.HasPrefix(lines[2], "00000010  30 31 32 33 ") || !strings.HasSuffix(lines[2], "|0123|") {
		t.Fatalf("尾行 = %q", lines[2])
	}

	noASCII := hexDumpWith([]byte("hello"), hexDumpOptions{BytesPerRow: 16, ShowASCII: false})
	if strings.Contains(noASCII, "|hello|") {
		t.Fatalf("关闭 ASCII 后不应出现 ASCII 栏：%q", noASCII)
	}
	upper := hexDumpWith([]byte{0xab}, hexDumpOptions{BytesPerRow: 16, Upper: true})
	if !strings.Contains(upper, "AB") {
		t.Fatalf("大写选项未生效：%q", upper)
	}
}

func TestHexParseBytesAndDecodeText(t *testing.T) {
	cases := []struct {
		in   string
		want []byte
		ok   bool
	}{
		{"68 65 6c 6c 6f", []byte("hello"), true},
		{"0x68,0x65,0x6c", []byte("hel"), true},
		{"68656C6C6F", []byte("hello"), true},
		{"68:65-6c", []byte("hel"), true},
		{"68 6", nil, false},
		{"zz", nil, false},
	}
	for _, tc := range cases {
		got, _, ok := hexParseBytes(tc.in)
		if ok != tc.ok {
			t.Errorf("hexParseBytes(%q) ok=%v，想要 %v", tc.in, ok, tc.ok)
			continue
		}
		if tc.ok && string(got) != string(tc.want) {
			t.Errorf("hexParseBytes(%q) = % x，想要 % x", tc.in, got, tc.want)
		}
	}

	if got, isHex := hexDecodeText("68 65 6c 6c 6f"); !isHex || string(got) != "hello" {
		t.Errorf("空格分隔十六进制应按字节解析：got=%q isHex=%v", got, isHex)
	}
	if got, isHex := hexDecodeText("hello"); isHex || string(got) != "hello" {
		t.Errorf("普通文本应按 UTF-8 解析：got=%q isHex=%v", got, isHex)
	}
	if got, isHex := hexDecodeText("deadbeef"); !isHex || len(got) != 4 {
		t.Errorf("无分隔含字母十六进制应按字节解析：got=% x isHex=%v", got, isHex)
	}
}

func TestHexFindMatches(t *testing.T) {
	data := []byte("Ducky\x00Ducky\x00ducky")
	got := hexFindMatches(data, "Ducky")
	if len(got) != 3 {
		t.Fatalf("ASCII 大小写不敏感匹配数 = %d，想要 3：%+v", len(got), got)
	}
	if got[0].Offset != 0 || got[1].Offset != 6 || got[2].Offset != 12 {
		t.Fatalf("匹配偏移 = %+v", got)
	}

	hexMatches := hexFindMatches([]byte{0xde, 0xad, 0xbe, 0xef, 0xde, 0xad}, "de ad")
	if len(hexMatches) != 2 || hexMatches[0].Offset != 0 || hexMatches[1].Offset != 4 {
		t.Fatalf("十六进制搜索 = %+v", hexMatches)
	}
	if n := len(hexFindMatches(data, "nope")); n != 0 {
		t.Fatalf("无匹配应返回 0，得到 %d", n)
	}
}

func TestParseHexOffset(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"0x20", 32, true},
		{"0X1F", 31, true},
		{"32", 32, true},
		{"1_024", 1024, true},
		{"-1", 0, false},
		{"abc", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, err := parseHexOffset(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("parseHexOffset(%q) err=%v，想要 ok=%v", tc.in, err, tc.ok)
			continue
		}
		if tc.ok && got != tc.want {
			t.Errorf("parseHexOffset(%q) = %d，想要 %d", tc.in, got, tc.want)
		}
	}
}

func TestHexFileBadge(t *testing.T) {
	cases := map[string]string{
		`C:\a\photo.jpg`: "JPG",
		"/a/b/x.tar.gz":  "GZ",
		"/a/README":      "FILE",
	}
	for path, want := range cases {
		if got := hexFileBadge(path); got != want {
			t.Errorf("hexFileBadge(%q) = %q，想要 %q", path, got, want)
		}
	}
}

// TestHexTextView 覆盖文本模式：输入十六进制字节串、点字节、搜索、跳转与复制。
func TestHexTextView(t *testing.T) {
	f := newTestFeature(t)
	f.active = toolHex
	f.hex.mode = hexModeText
	f.hex.text = "68 65 6c 6c 6f 20 57 6f 72 6c 64"
	f.syncHexText()
	f.syncHexSearch()

	s := openToolPage(t, f, kit.ThemeMint, false, 1040, 820)
	if err := s.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}

	if got := string(f.hex.textData); got != "hello World" {
		t.Fatalf("文本模式字节 = %q，想要 hello World", got)
	}
	for _, want := range []string{"00000000", "68", "已显示"} {
		if !s.HasText(want) {
			t.Errorf("转储区缺少 %q", want)
		}
	}

	// 点 0x00 字节格：固定选中，右侧详情显示 0x68 / 十进制 104。
	if err := s.ClickLabel("0x00000000"); err != nil {
		t.Fatalf("点字节失败: %v", err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.hex.selectedByte != 0 {
		t.Fatalf("选中字节 = %d，想要 0", f.hex.selectedByte)
	}
	if !s.HasText("0x68") || !s.HasText("十进制 104") {
		t.Error("字节详情应显示 0x68 与十进制 104")
	}

	// 搜索 ASCII：World 命中 1 处。
	f.hex.query = "World"
	f.syncHexSearch()
	if len(f.hex.matches) != 1 || f.hex.matches[0].Offset != 6 {
		t.Fatalf("搜索 World 匹配 = %+v", f.hex.matches)
	}
	f.hexJumpNextMatch()
	if f.hex.selectedByte != 6 {
		t.Fatalf("跳到命中后选中字节 = %d，想要 6", f.hex.selectedByte)
	}

	// 偏移跳转：0x0A 是最后一个字节。
	f.hex.jumpText = "0x0A"
	f.jumpHexOffset()
	if f.hex.selectedByte != 10 || f.hex.err != "" {
		t.Fatalf("跳转后 selected=%d err=%q", f.hex.selectedByte, f.hex.err)
	}
	f.hex.jumpText = "9999"
	f.jumpHexOffset()
	if f.hex.err == "" {
		t.Fatal("越界偏移应报错")
	}
	f.hex.err = ""

	// 复制：按当前偏好生成转储文本。
	origCopy := hexCopyText
	var copied string
	hexCopyText = func(text string) error {
		copied = text
		return nil
	}
	t.Cleanup(func() { hexCopyText = origCopy })
	f.copyHexText(f.hexDumpText())
	if !strings.Contains(copied, "68 65 6c 6c 6f 20 57 6f  72 6c 64") {
		t.Fatalf("复制内容 = %q", copied)
	}
}

// TestHexPrefsPersist 验证展示偏好落盘并在新实例读回。
func TestHexPrefsPersist(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := New(Deps{I18n: i18n, DB: db})
	f.loadHexPrefs()
	f.hex.prefs = hexPrefs{Upper: true, BytesPerRow: 8, ShowASCII: false}
	f.saveHexPrefs()

	restarted := New(Deps{I18n: i18n, DB: db})
	restarted.loadHexPrefs()
	if restarted.hex.prefs != (hexPrefs{Upper: true, BytesPerRow: 8, ShowASCII: false}) {
		t.Fatalf("偏好读回 = %+v", restarted.hex.prefs)
	}
}
