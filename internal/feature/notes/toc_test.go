package notes

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParseTOC(t *testing.T) {
	src := strings.Join([]string{
		"# 一级 标题",
		"正文",
		"## 二级 ##",
		"```go",
		"# 代码里的井号不是标题",
		"```",
		"   ### 缩进三级",
		"####### 七个井号不算",
		"#没有空格不算",
		"## ",
		"## 包含 `code` 的标题",
	}, "\n")
	got := parseTOC(src)
	want := []struct {
		level int
		text  string
		line  string
	}{
		{1, "一级 标题", "# 一级 标题"},
		{2, "二级", "## 二级 ##"},
		{3, "缩进三级", "   ### 缩进三级"},
		{2, "包含 `code` 的标题", "## 包含 `code` 的标题"},
	}
	if len(got) != len(want) {
		t.Fatalf("标题数 = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Level != w.level || got[i].Text != w.text {
			t.Fatalf("第 %d 条 = %+v, want %+v", i, got[i], w)
		}
		if strings.TrimSpace(src[got[i].Byte:]) == "" || !strings.HasPrefix(src[got[i].Byte:], w.line) {
			t.Fatalf("第 %d 条字节偏移错: %d -> %q", i, got[i].Byte, src[got[i].Byte:])
		}
		if got[i].Rune != utf8.RuneCountInString(src[:got[i].Byte]) {
			t.Fatalf("第 %d 条 rune 偏移错: %d vs %d", i, got[i].Rune, utf8.RuneCountInString(src[:got[i].Byte]))
		}
	}
}

func TestParseTOCEmpty(t *testing.T) {
	if got := parseTOC("只\n有\n正文\n"); len(got) != 0 {
		t.Fatalf("无标题应返回空: %+v", got)
	}
}
