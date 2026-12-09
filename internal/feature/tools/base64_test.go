package tools

import (
	"testing"

	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
)

func TestDecodeBase64AcceptsCommonForms(t *testing.T) {
	cases := map[string]string{
		"aGVsbG8=":     "hello",
		"aGVsbG8":      "hello", // 无填充
		"aGVs\nbG8=":   "hello", // 换行
		"  aGVsbG8=  ": "hello", // 首尾空白
		"5Lit5paH":     "中文",
	}
	for input, want := range cases {
		got, err := decodeBase64(input)
		if err != nil {
			t.Errorf("decodeBase64(%q) 报错: %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("decodeBase64(%q) = %q，想要 %q", input, got, want)
		}
	}
}

func TestDecodeBase64RejectsGarbage(t *testing.T) {
	if _, err := decodeBase64("not base64 at all!!!"); err == nil {
		t.Fatalf("非法输入应当报错")
	}
	if _, err := decodeBase64("   "); err == nil {
		t.Fatalf("空输入应当报错")
	}
}

func TestReceiveFillsAndEncodes(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n})
	if err := f.Receive(handoff.Payload{Kind: "text", Text: "hello"}); err != nil {
		t.Fatalf("Receive 失败: %v", err)
	}
	if f.active != toolEncoding || f.enc.tab != encTabBase64 {
		t.Fatalf("带入后应进编码工具箱的 Base64 标签，得到 active=%q tab=%d", f.active, f.enc.tab)
	}
	if f.enc.input != "hello" {
		t.Fatalf("输入未填充: %q", f.enc.input)
	}
	if f.enc.output != "aGVsbG8=" {
		t.Fatalf("编码结果 = %q，想要 aGVsbG8=", f.enc.output)
	}
	if f.enc.err != "" {
		t.Fatalf("不应有错误: %s", f.enc.err)
	}
}
