package tools

import (
	"strings"
	"testing"
)

func TestEvalExpr(t *testing.T) {
	cases := map[string]float64{
		"1+2*3":       7,
		"(1+2)*3":     9,
		"2^3^2":       512, // 幂右结合
		"0x10+0b11":   19,
		"0o10+1":      9,
		"10%3":        1,
		"-3+2":        -1,
		"1<<3|1":      9,
		"~0":          -1,
		"7&3":         3,
		"2*(3+4)-5":   9,
		"1.5*2":       3,
		"((2+3)^2)/5": 5,
	}
	for src, want := range cases {
		got, err := evalExpr(src)
		if err != nil {
			t.Errorf("evalExpr(%q) 报错: %v", src, err)
			continue
		}
		if got != want {
			t.Errorf("evalExpr(%q) = %v，想要 %v", src, got, want)
		}
	}
}

func TestEvalExprErrorsLocatePosition(t *testing.T) {
	for _, src := range []string{"1/0", "1+", "abc", "(1+2", "1||2", "1.2.3"} {
		if _, err := evalExpr(src); err == nil {
			t.Errorf("evalExpr(%q) 应当报错", src)
		} else if !strings.Contains(err.Error(), "位置") {
			t.Errorf("evalExpr(%q) 错误缺少位置: %v", src, err)
		}
	}
}

func TestFormatCalc(t *testing.T) {
	if got := formatCalc(7); got != "7" {
		t.Fatalf("formatCalc(7) = %q", got)
	}
	if got := formatCalc(2.5); got != "2.5" {
		t.Fatalf("formatCalc(2.5) = %q", got)
	}
}
