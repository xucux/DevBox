package lanchat

import "testing"

func TestSplitLinkParts(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		want  []textPart
		empty bool
	}{
		{
			name: "纯文本原样一段",
			text: "今天天气不错",
			want: []textPart{{Text: "今天天气不错"}},
		},
		{
			name: "句子中间的链接",
			text: "看这个 https://vivaui.dev/zh/components/ 挺好",
			want: []textPart{
				{Text: "看这个 "},
				{Text: "https://vivaui.dev/zh/components/", Link: true},
				{Text: " 挺好"},
			},
		},
		{
			name: "中文句号不算链接",
			text: "官网 https://devbox.local/docs。",
			want: []textPart{
				{Text: "官网 "},
				{Text: "https://devbox.local/docs", Link: true},
				{Text: "。"},
			},
		},
		{
			name: "英文句末标点与右括号",
			text: "(see https://a.io/x_(y)).",
			want: []textPart{
				{Text: "(see "},
				{Text: "https://a.io/x_(y)", Link: true},
				{Text: ")."},
			},
		},
		{
			name: "www 也算链接",
			text: "www.example.com/a",
			want: []textPart{{Text: "www.example.com/a", Link: true}},
		},
		{
			name: "前面粘着字母的不算",
			text: "xwww.example.com",
			want: []textPart{{Text: "xwww.example.com"}},
		},
		{
			name: "一条消息多个链接",
			text: "http://a.cn 与 https://b.cn",
			want: []textPart{
				{Text: "http://a.cn", Link: true},
				{Text: " 与 "},
				{Text: "https://b.cn", Link: true},
			},
		},
		{
			name: "只有前缀没有主机也按链接放过",
			text: "https://",
			want: []textPart{{Text: "https://", Link: true}},
		},
		{
			name:  "空串不产出片段",
			text:  "",
			empty: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitLinkParts(tc.text)
			if tc.empty {
				if len(got) != 0 {
					t.Fatalf("空串应返回空片段: %+v", got)
				}
				return
			}
			if len(got) != len(tc.want) {
				t.Fatalf("片段数 = %d，想要 %d：%+v", len(got), len(tc.want), got)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("第 %d 段 = %+v，想要 %+v", i, got[i], tc.want[i])
				}
			}
			// 拼回去必须与原文完全一致：切分不能吞字。
			var joined string
			for _, part := range got {
				joined += part.Text
			}
			if joined != tc.text {
				t.Fatalf("拼回 = %q，原文 %q", joined, tc.text)
			}
		})
	}
}

func TestLinkURLAddsScheme(t *testing.T) {
	cases := map[string]string{
		"www.a.cn":         "https://www.a.cn",
		"WWW.A.CN":         "https://WWW.A.CN",
		"http://a.cn":      "http://a.cn",
		"https://a.cn/x?y": "https://a.cn/x?y",
	}
	for in, want := range cases {
		if got := linkURL(in); got != want {
			t.Fatalf("linkURL(%q) = %q，想要 %q", in, got, want)
		}
	}
}
