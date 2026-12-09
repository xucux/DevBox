package tools

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
)

func TestCronParseEveryFifteenMinutes(t *testing.T) {
	sched, err := parseCron("*/15 * * * *")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	for _, minute := range []int{0, 15, 30, 45} {
		when := time.Date(2026, 1, 1, 10, minute, 0, 0, time.Local)
		if !sched.matches(when) {
			t.Errorf("%02d 分应当触发", minute)
		}
	}
	if sched.matches(time.Date(2026, 1, 1, 10, 7, 0, 0, time.Local)) {
		t.Error("7 分不应触发")
	}

	next := sched.nextTimes(time.Date(2026, 1, 1, 10, 0, 0, 0, time.Local), 3)
	if len(next) != 3 {
		t.Fatalf("下次时间数量 = %d", len(next))
	}
	want := []string{"10:15", "10:30", "10:45"}
	for i, tm := range next {
		if got := tm.Format("15:04"); got != want[i] {
			t.Errorf("第 %d 个 = %s，想要 %s", i, got, want[i])
		}
	}
}

func TestCronWeekdayRangeAndMacro(t *testing.T) {
	sched, err := parseCron("0 9 * * MON-FRI")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	// 2026-01-01 是周四。
	next := sched.nextTimes(time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local), 4)
	if len(next) != 4 {
		t.Fatalf("下次时间数量 = %d", len(next))
	}
	want := []string{"2026-01-02 09:00", "2026-01-05 09:00", "2026-01-06 09:00", "2026-01-07 09:00"}
	for i, tm := range next {
		if got := tm.Format("2006-01-02 15:04"); got != want[i] {
			t.Errorf("第 %d 个 = %s，想要 %s", i, got, want[i])
		}
	}

	daily, err := parseCron("@daily")
	if err != nil {
		t.Fatalf("宏解析失败: %v", err)
	}
	if !daily.matches(time.Date(2026, 3, 4, 0, 0, 0, 0, time.Local)) {
		t.Error("@daily 应在零点触发")
	}
}

func TestCronDomDowOrSemantics(t *testing.T) {
	sched, err := parseCron("0 0 1 * MON")
	if err != nil {
		t.Fatal(err)
	}
	if !sched.matches(time.Date(2026, 1, 5, 0, 0, 0, 0, time.Local)) { // 周一
		t.Error("周一应当触发")
	}
	if !sched.matches(time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)) { // 1 号
		t.Error("1 号应当触发")
	}
	if sched.matches(time.Date(2026, 1, 6, 0, 0, 0, 0, time.Local)) {
		t.Error("既不是 1 号也不是周一，不应触发")
	}
}

func TestCronRejectsBadExpressions(t *testing.T) {
	for _, expr := range []string{"", "1 2 3", "60 * * * *", "*/0 * * * *", "* * * * XYZ", "@sometimes"} {
		if _, err := parseCron(expr); err == nil {
			t.Errorf("parseCron(%q) 应当报错", expr)
		}
	}
	if _, err := parseCron("@hourly"); err != nil {
		t.Errorf("@hourly 应当合法: %v", err)
	}
}

func TestPasswordClassesAndExclusion(t *testing.T) {
	classes := passwordClasses{Upper: true, Lower: true, Digits: true, Symbols: true, Exclude: true}
	for range 20 {
		pw, err := generatePassword(16, classes)
		if err != nil {
			t.Fatal(err)
		}
		if len(pw) != 16 {
			t.Fatalf("长度 = %d", len(pw))
		}
		for _, r := range pw {
			if strings.ContainsRune(ambiguousChars, r) {
				t.Fatalf("包含易混字符 %q: %s", r, pw)
			}
		}
		if !strings.ContainsAny(pw, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") ||
			!strings.ContainsAny(pw, "abcdefghijklmnopqrstuvwxyz") ||
			!strings.ContainsAny(pw, "0123456789") ||
			!strings.ContainsAny(pw, "!@#$%^&*()-_=+[]{};:,.?/") {
			t.Fatalf("缺少某个字符类: %s", pw)
		}
	}
}

func TestPasswordRejectsEmptyPool(t *testing.T) {
	if _, err := generatePassword(12, passwordClasses{}); err == nil {
		t.Fatal("没有字符类应当报错")
	}
	if _, err := generatePassword(2, passwordClasses{Lower: true}); err == nil {
		t.Fatal("长度过短应当报错")
	}
}

func TestColorConversions(t *testing.T) {
	cases := []string{"#4A67F4", "#FFFFFF", "#000000", "#12AB34"}
	for _, input := range cases {
		col, err := parseHexColor(input)
		if err != nil {
			t.Fatalf("%s 解析失败: %v", input, err)
		}
		h, s, l := rgbToHSL(col)
		back := hslToRGB(h, s, l)
		if diff(back.R, col.R) > 1 || diff(back.G, col.G) > 1 || diff(back.B, col.B) > 1 {
			t.Errorf("%s HSL 往返 = %s", input, back.hex())
		}
	}
	if col, err := parseHexColor("#fff"); err != nil || col.hex() != "#FFFFFF" {
		t.Errorf("#fff = %s, %v", col.hex(), err)
	}
	if _, err := parseHexColor("#xyz"); err == nil {
		t.Error("非法颜色应当报错")
	}
}

func TestColorHSVAndPalettes(t *testing.T) {
	red, _ := parseHexColor("#FF0000")
	h, s, v := rgbToHSV(red)
	if h != 0 || s != 1 || v != 1 {
		t.Errorf("红色 HSV = %v %v %v", h, s, v)
	}
	white, _ := parseHexColor("#FFFFFF")
	if _, s, _ := rgbToHSV(white); s != 0 {
		t.Errorf("白色饱和度 = %v", s)
	}
	for _, scheme := range colorSchemes {
		if len(paletteFor(red, scheme)) != 5 {
			t.Errorf("方案 %d 的颜色数量不是 5", scheme)
		}
	}
}

func TestHSVToRGBRoundTrip(t *testing.T) {
	for _, input := range []string{"#4A67F4", "#FFFFFF", "#000000", "#12AB34", "#FF8000"} {
		col, err := parseHexColor(input)
		if err != nil {
			t.Fatal(err)
		}
		h, s, v := rgbToHSV(col)
		back := hsvToRGB(h, s, v)
		if diff(back.R, col.R) > 1 || diff(back.G, col.G) > 1 || diff(back.B, col.B) > 1 {
			t.Errorf("%s HSV 往返 = %s", input, back.hex())
		}
	}
}

func TestColorPickerPointerUpdatesColor(t *testing.T) {
	f := New(Deps{})
	f.color.h = 0
	f.color.svRect = gfx.Rect{X: 100, Y: 50, Width: 200, Height: 100}

	// 点在色域中央：S=50%、V=50%。
	f.pickSV(gfx.PointerEvent{Kind: gfx.PointerDown, X: 200, Y: 100})
	want := hsvToRGB(0, 0.5, 0.5)
	if f.color.current != want {
		t.Fatalf("色域取色 = %s，想要 %s", f.color.current.hex(), want.hex())
	}
	if f.color.input != want.hex() {
		t.Fatalf("HEX 未同步: %s", f.color.input)
	}

	// 超出右边界要夹到 1。
	f.pickSV(gfx.PointerEvent{Kind: gfx.PointerDown, X: 999, Y: 50})
	if f.color.s != 1 || f.color.v != 1 {
		t.Fatalf("越界夹取 = s=%v v=%v", f.color.s, f.color.v)
	}

	f.pickSV(gfx.PointerEvent{Kind: gfx.PointerUp})
	if len(f.color.history) != 1 {
		t.Fatalf("松开后历史条数 = %d", len(f.color.history))
	}

	f.color.hueRect = gfx.Rect{X: 340, Y: 50, Width: 18, Height: 180}
	f.color.s, f.color.v = 1, 1
	f.pickHue(gfx.PointerEvent{Kind: gfx.PointerDown, X: 349, Y: 140})
	if diff(uint8(f.color.h), 180) > 1 {
		t.Fatalf("色相条取色 = %v，想要约 180", f.color.h)
	}
}

func TestColorHistoryDedupesAndCaps(t *testing.T) {
	f := &Feature{}
	first := rgbColor{R: 10, G: 20, B: 30}
	second := rgbColor{R: 40, G: 50, B: 60}
	f.setColor(first, true)
	f.setColor(second, true)
	f.setColor(first, true)

	if len(f.color.history) != 2 {
		t.Fatalf("去重后条数 = %d，想要 2", len(f.color.history))
	}
	if f.color.history[0].hex() != first.hex() {
		t.Fatalf("最新一条 = %s，想要 %s", f.color.history[0].hex(), first.hex())
	}

	for i := 0; i < colorHistoryLimit+20; i++ {
		f.setColor(rgbColor{R: uint8(i), G: 1, B: 2}, true)
	}
	if len(f.color.history) != colorHistoryLimit {
		t.Fatalf("历史条数 = %d，想要 %d", len(f.color.history), colorHistoryLimit)
	}
	if got := f.color.history[0]; got != (rgbColor{R: uint8(colorHistoryLimit + 19), G: 1, B: 2}) {
		t.Fatalf("最新一条 = %+v", got)
	}
}

func diff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestRegexMatchesGroupsAndReplacement(t *testing.T) {
	result, err := testRegex(`(\w+)@(\w+)\.com`, "a@b.com c@d.com", "$2 <- $1", regexFlags{})
	if err != nil {
		t.Fatalf("匹配失败: %v", err)
	}
	if len(result.Matches) != 2 {
		t.Fatalf("匹配数 = %d", len(result.Matches))
	}
	if result.Matches[0].Text != "a@b.com" || len(result.Matches[0].Groups) != 2 {
		t.Fatalf("第一条匹配 = %+v", result.Matches[0])
	}
	if result.Matches[0].Groups[0] != "a" || result.Matches[0].Groups[1] != "b" {
		t.Fatalf("捕获组 = %v", result.Matches[0].Groups)
	}
	if result.Replaced != "b <- a d <- c" {
		t.Fatalf("替换预览 = %q", result.Replaced)
	}
}

func TestRegexFlagsAndLimits(t *testing.T) {
	result, err := testRegex("hello", "HELLO hello", "", regexFlags{IgnoreCase: true})
	if err != nil {
		t.Fatalf("匹配失败: %v", err)
	}
	if len(result.Matches) != 2 {
		t.Fatalf("忽略大小写匹配数 = %d", len(result.Matches))
	}

	result, err = testRegex("a", strings.Repeat("a ", regexMatchLimit+50), "", regexFlags{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Truncated || len(result.Matches) != regexMatchLimit {
		t.Fatalf("截断状态 = %v，数量 = %d", result.Truncated, len(result.Matches))
	}

	if _, err := testRegex("", "x", "", regexFlags{}); err == nil {
		t.Fatal("空正则应当报错")
	}
	if _, err := testRegex("(", "x", "", regexFlags{}); err == nil {
		t.Fatal("非法正则应当报错")
	}
}

func TestCalcHistoryRing(t *testing.T) {
	f := &Feature{}
	total := calcHistoryLimit + 20
	for i := 0; i < total; i++ {
		f.calc.input = fmt.Sprintf("%d+1", i)
		f.runCalc()
	}
	if f.calc.count != calcHistoryLimit {
		t.Fatalf("历史条数 = %d，想要 %d", f.calc.count, calcHistoryLimit)
	}
	oldest := f.historyAt(0)
	if oldest.expr != "20+1" {
		t.Fatalf("最旧一条 = %q，想要 20+1", oldest.expr)
	}
	newest := f.historyAt(f.calc.count - 1)
	if newest.expr != "219+1" {
		t.Fatalf("最新一条 = %q，想要 219+1", newest.expr)
	}

	// 相同表达式 + 结果不重复记。
	f.calc.input = "1+1"
	f.runCalc()
	before := f.calc.count
	f.runCalc()
	if f.calc.count != before {
		t.Fatal("连续相同结果不应重复记录")
	}
}

func TestCalcKeypadAppendsAndBackspaces(t *testing.T) {
	f := &Feature{}
	for _, key := range []string{"1", "2", "×", "(", "3", ")", "÷", "0"} {
		f.pressCalcKey(key)
	}
	if f.calc.input != "12*(3)/0" {
		t.Fatalf("按键输入 = %q", f.calc.input)
	}
	f.pressCalcKey("DEL")
	if f.calc.input != "12*(3)/" {
		t.Fatalf("退格后 = %q", f.calc.input)
	}
	f.pressCalcKey("C")
	if f.calc.input != "" {
		t.Fatalf("清空后 = %q", f.calc.input)
	}
}
