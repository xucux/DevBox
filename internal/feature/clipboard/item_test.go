package clipboard

import (
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

func TestDetectKind(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{"https", "https://vivaui.dev/zh/components/", KindURL},
		{"www", "www.example.com", KindURL},
		{"windows path", `C:\Users\xuux\notes\a.md`, KindPath},
		{"unc path", `\\server\share\file.txt`, KindPath},
		{"unix path", "/var/log/devbox.log", KindPath},
		{"home path", "~/devbox/plan", KindPath},
		{"json object", `{"a":1,"b":[true]}`, KindJSON},
		{"json array", `[1, 2, 3]`, KindJSON},
		{"broken json", `{"a": }`, KindText},
		{"multi line", "line one\nline two", KindText},
		{"url with space is text", "see https://x.dev now", KindText},
		{"plain", "hello world", KindText},
		{"empty", "   ", KindText},
	}
	for _, tc := range cases {
		if got := detectKind(tc.text); got != tc.want {
			t.Errorf("%s: detectKind(%q) = %q，想要 %q", tc.name, tc.text, got, tc.want)
		}
	}
}

func TestPreviewTextCollapsesWhitespace(t *testing.T) {
	got := previewText("第一行\n\n  第二行\t结束")
	want := "第一行 第二行 结束"
	if got != want {
		t.Fatalf("previewText = %q，想要 %q", got, want)
	}
}

func TestPreviewTextTruncatesByRune(t *testing.T) {
	text := strings.Repeat("中", maxPreviewRunes+20)
	got := previewText(text)
	runes := []rune(got)
	if len(runes) != maxPreviewRunes+1 || runes[len(runes)-1] != '…' {
		t.Fatalf("截断结果长度 = %d，末字符 = %q", len(runes), runes[len(runes)-1])
	}
}

func TestPreviewFilesUsesBaseNames(t *testing.T) {
	got := previewFiles([]string{`C:\a\b.txt`, "/tmp/c/d.md"})
	if got != "b.txt、d.md" {
		t.Fatalf("previewFiles = %q", got)
	}
}

func TestTruncateUTF8DoesNotSplitRune(t *testing.T) {
	text := strings.Repeat("中", 10) // 每字 3 字节
	cut, truncated := truncateUTF8(text, 10)
	if !truncated {
		t.Fatalf("10 字节上限下应标记截断")
	}
	if !strings.HasPrefix(text, cut) {
		t.Fatalf("截断结果不是原串前缀: %q", cut)
	}
	if len([]rune(cut)) != 3 {
		t.Fatalf("只应留下 3 个完整汉字，得到 %q", cut)
	}
}

func TestHashIsStable(t *testing.T) {
	if hashBytes([]byte("abc")) != hashBytes([]byte("abc")) {
		t.Fatalf("同内容哈希不稳定")
	}
	if hashBytes([]byte("abc")) == hashBytes([]byte("abd")) {
		t.Fatalf("不同内容哈希相同")
	}
}

func TestAgeText(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatalf("词典载入失败: %v", err)
	}
	now := time.Now()
	cases := []struct {
		at   time.Duration
		want string
	}{
		{0, "刚刚"},
		{-5 * time.Minute, "5 分钟前"},
		{-3 * time.Hour, "3 小时前"},
	}
	for _, tc := range cases {
		got := ageText(i18n, now.Add(tc.at), now)
		if got != tc.want {
			t.Errorf("ageText(%v) = %q，想要 %q", tc.at, got, tc.want)
		}
	}
}

func TestSizeText(t *testing.T) {
	cases := map[int]string{
		12:              "12 B",
		2048:            "2.0 KB",
		3 * 1024 * 1024: "3.0 MB",
	}
	for n, want := range cases {
		if got := sizeText(n); got != want {
			t.Errorf("sizeText(%d) = %q，想要 %q", n, got, want)
		}
	}
}

func TestItemKeyIsTimeOrdered(t *testing.T) {
	now := time.Now()
	older := itemKey(now, "aaaaaaaaaaaa")
	newer := itemKey(now.Add(time.Second), "bbbbbbbbbbbb")
	if older >= newer {
		t.Fatalf("key 未按时间有序: %q >= %q", older, newer)
	}
	if len(older) != 19+1+8 {
		t.Fatalf("key 长度 = %d，想要 28", len(older))
	}
}
