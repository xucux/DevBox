package tools

import (
	"strings"
	"testing"
)

func TestParseHexDigits(t *testing.T) {
	cases := []struct {
		in   string
		want int
		bad  bool
	}{
		{"16", 16, false},
		{" 8 ", 8, false},
		{"1", 1, false},
		{"1024", 1024, false},
		{"", 0, true},
		{"0", 0, true},
		{"-4", 0, true},
		{"1025", 0, true},
		{"8位", 0, true},
		{"1.5", 0, true},
	}
	for _, tc := range cases {
		got, err := parseHexDigits(tc.in)
		if tc.bad {
			if err == nil {
				t.Errorf("%q 应当报错，实际得到 %d", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q 解析失败: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%q 解析成 %d，想要 %d", tc.in, got, tc.want)
		}
	}
}

// 生成的长度必须精确等于位数（奇数位也要截齐），且只用十六进制字符。
func TestRandomHexLengthAndAlphabet(t *testing.T) {
	for _, digits := range []int{1, 2, 3, 7, 8, 16, 63, 64, 1024} {
		text, err := randomHex(digits, false)
		if err != nil {
			t.Fatalf("%d 位生成失败: %v", digits, err)
		}
		if len(text) != digits {
			t.Errorf("%d 位生成了 %d 个字符: %q", digits, len(text), text)
		}
		for _, r := range text {
			if !strings.ContainsRune("0123456789abcdef", r) {
				t.Errorf("出现非小写十六进制字符 %q: %q", r, text)
			}
		}
	}
	// 两次生成不该相同（1024 位撞上的概率可以忽略）。
	a, _ := randomHex(64, false)
	b, _ := randomHex(64, false)
	if a == b {
		t.Errorf("两次生成结果相同: %s", a)
	}
}

func TestDecorateHex(t *testing.T) {
	cases := []struct {
		in          string
		upper, pref bool
		want        string
	}{
		{"deadBEEF", false, false, "deadbeef"},
		{"deadBEEF", true, false, "DEADBEEF"},
		{"deadbeef", false, true, "0xdeadbeef"},
		{"0xDEADbeef", true, true, "0xDEADBEEF"},
		{"0XDEADbeef", false, false, "deadbeef"},
	}
	for _, tc := range cases {
		if got := decorateHex(tc.in, tc.upper, tc.pref); got != tc.want {
			t.Errorf("decorateHex(%q, %v, %v) = %q，想要 %q", tc.in, tc.upper, tc.pref, got, tc.want)
		}
	}
}

// 切换大小写/前缀后已有条目要跟着变，且长度不变（往返无损）。
func TestHexGenReformatKeepsLength(t *testing.T) {
	f := newTestFeature(t)
	f.hexgen.digitsText = "8"
	f.generateHex(8, nil, 3)
	if len(f.hexgen.items) != 3 {
		t.Fatalf("生成 3 条，实际 %d", len(f.hexgen.items))
	}
	for _, item := range f.hexgen.items {
		if len(item) != 8 {
			t.Fatalf("条目长度 = %d，想要 8: %q", len(item), item)
		}
	}

	f.hexgen.prefix = true
	f.reformatHex()
	for _, item := range f.hexgen.items {
		if !strings.HasPrefix(item, "0x") || len(item) != 10 {
			t.Fatalf("加前缀后 = %q，想要 0x + 8 位", item)
		}
	}

	f.hexgen.upper = true
	f.reformatHex()
	for _, item := range f.hexgen.items {
		// 前缀固定写成小写 0x，只有数字部分变大写。
		if digits := strings.TrimPrefix(item, "0x"); digits != strings.ToUpper(digits) {
			t.Fatalf("大写后仍是小写: %q", item)
		}
	}

	f.hexgen.prefix = false
	f.hexgen.upper = false
	f.reformatHex()
	for _, item := range f.hexgen.items {
		if strings.HasPrefix(item, "0x") || item != strings.ToLower(item) || len(item) != 8 {
			t.Fatalf("恢复后 = %q", item)
		}
	}
}

// 非法位数时不生成、不清空已有条目，错误留在 err 里显示。
func TestHexGenRejectsBadDigits(t *testing.T) {
	f := newTestFeature(t)
	f.generateHex(16, nil, 1)
	before := len(f.hexgen.items)
	digits, err := parseHexDigits("9999")
	if err == nil {
		t.Fatal("9999 位应当报错")
	}
	f.generateHex(digits, err, 1)
	if f.hexgen.err == "" {
		t.Error("应当把错误留下来")
	}
	if len(f.hexgen.items) != before {
		t.Errorf("非法位数不该改动已有条目：%d → %d", before, len(f.hexgen.items))
	}
}

// 条目上限 50：只留最新的，避免无限增长。
func TestHexGenKeepsLastFifty(t *testing.T) {
	f := newTestFeature(t)
	f.generateHex(4, nil, 60)
	if len(f.hexgen.items) != 50 {
		t.Fatalf("条目数 = %d，想要 50", len(f.hexgen.items))
	}
}
