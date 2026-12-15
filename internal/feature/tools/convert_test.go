package tools

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

// mustFeature 构造一个带中文词典的 Feature，供需要 i18n 的测试使用。
func mustFeature(t *testing.T) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{I18n: i18n})
}

func TestJSONFormatKeepsKeyOrder(t *testing.T) {
	out, err := formatJSON(`{"b":1,"a":2}`)
	if err != nil {
		t.Fatalf("格式化失败: %v", err)
	}
	if !strings.Contains(out, "\n  \"b\": 1") {
		t.Fatalf("格式化结果没有缩进: %q", out)
	}
	if strings.Index(out, "\"b\"") > strings.Index(out, "\"a\"") {
		t.Fatalf("键顺序被打乱: %q", out)
	}

	minified, err := minifyJSON(out)
	if err != nil {
		t.Fatalf("压缩失败: %v", err)
	}
	if minified != `{"b":1,"a":2}` {
		t.Fatalf("压缩 = %q", minified)
	}
}

func TestJSONValidateReportsLine(t *testing.T) {
	err := validateJSON("{\n  \"a\": ,\n}")
	if err == nil {
		t.Fatal("非法 JSON 应当报错")
	}
	if !strings.Contains(err.Error(), "第 2 行") {
		t.Fatalf("错误未定位到行: %v", err)
	}
	if err := validateJSON(`{"ok":true}`); err != nil {
		t.Fatalf("合法 JSON 报错: %v", err)
	}
}

func TestYAMLJSONRoundTrip(t *testing.T) {
	src := `{"name":"devbox","n":3,"list":["a","b"]}`
	yamlText, err := jsonToYAML(src)
	if err != nil {
		t.Fatalf("JSON→YAML 失败: %v", err)
	}
	if !strings.Contains(yamlText, "name: devbox") {
		t.Fatalf("YAML 内容异常: %q", yamlText)
	}
	back, err := yamlToJSON(yamlText)
	if err != nil {
		t.Fatalf("YAML→JSON 失败: %v", err)
	}
	if !strings.Contains(back, `"name": "devbox"`) || !strings.Contains(back, `"n": 3`) {
		t.Fatalf("JSON 内容异常: %q", back)
	}
}

func TestConvertAllBasesAndFormulas(t *testing.T) {
	n, perr := parseBaseInput("48879", 10)
	if perr.kind != baseInputOK || n.Int64() != 48879 {
		t.Fatalf("解析 48879 失败: %+v n=%v", perr, n)
	}
	got := convertAll(n)
	want := []struct {
		base    int
		value   string
		display string
		formula string
	}{
		{2, "1011111011101111", "1011 1110 1110 1111", "= 1×2¹⁵ + 0×2¹⁴ + 1×2¹³ + 1×2¹² + … + 1×2² + 1×2¹ + 1×2⁰"},
		{8, "137357", "137357", "= 1×8⁵ + 3×8⁴ + 7×8³ + 3×8² + 5×8¹ + 7×8⁰"},
		{10, "48879", "48879", "= 4×10⁴ + 8×10³ + 8×10² + 7×10¹ + 9×10⁰"},
		{16, "BEEF", "BEEF", "= 11×16³ + 14×16² + 14×16¹ + 15×16⁰"},
		{36, "11PR", "11PR", "= 1×36³ + 1×36² + 25×36¹ + 27×36⁰"},
	}
	if len(got) != len(want) {
		t.Fatalf("结果条数 = %d，想要 %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.Base != w.base || g.Value != w.value || g.Display != w.display || g.Formula != w.formula {
			t.Errorf("第 %d 项 = %+v\n想要 {%d %s %s %s}", i, g, w.base, w.value, w.display, w.formula)
		}
	}
	if copyAll := baseCopyAllText(got); copyAll != "2  1011111011101111\n8  137357\n10  48879\n16  BEEF\n36  11PR" {
		t.Fatalf("复制全部文本 = %q", copyAll)
	}
}

func TestBaseParseInputValidation(t *testing.T) {
	cases := []struct {
		input string
		from  int
		kind  baseInputErrKind
		digit rune
	}{
		{"ff", 16, baseInputOK, 0},
		{"1_000", 10, baseInputOK, 0},
		{"+FF", 16, baseInputOK, 0},
		{"_", 10, baseInputEmpty, 0},
		{"1G", 10, baseInputDigit, 'G'},
		{"2", 2, baseInputDigit, '2'},
		{"FF", 2, baseInputDigit, 'F'},
		{"101", 37, baseInputBadBase, 0},
	}
	for _, tc := range cases {
		n, perr := parseBaseInput(tc.input, tc.from)
		if perr.kind != tc.kind || (tc.kind == baseInputDigit && perr.digit != tc.digit) {
			t.Errorf("parseBaseInput(%q, %d) = kind %d digit %q，想要 kind %d digit %q",
				tc.input, tc.from, perr.kind, perr.digit, tc.kind, tc.digit)
		}
		if tc.kind == baseInputOK && (n == nil || perr.kind != baseInputOK) {
			t.Errorf("parseBaseInput(%q, %d) 应当成功", tc.input, tc.from)
		}
	}
	n, _ := parseBaseInput("ff", 16)
	if n == nil || n.Int64() != 255 {
		t.Fatalf("ff(16) = %v，想要 255", n)
	}
	n, _ = parseBaseInput("1_000", 10)
	if n == nil || n.Int64() != 1000 {
		t.Fatalf("1_000(10) = %v，想要 1000", n)
	}
}

func TestBaseGroupingNegativeAndSmallNumbers(t *testing.T) {
	if got := groupBaseValue("12345", 16); got != "1 2345" {
		t.Errorf("hex 分组 = %q", got)
	}
	if got := groupBaseValue("1234", 16); got != "1234" {
		t.Errorf("4 位 hex 不应分组: %q", got)
	}
	if got := groupBaseValue("12345", 10); got != "12345" {
		t.Errorf("十进制不应分组: %q", got)
	}
	if got := groupBaseValue("-1011111011101111", 2); got != "-1011 1110 1110 1111" {
		t.Errorf("负二进制分组 = %q", got)
	}

	n, _ := parseBaseInput("-255", 10)
	results := convertAll(n)
	byBase := map[int]baseResult{}
	for _, r := range results {
		byBase[r.Base] = r
	}
	if r := byBase[10]; r.Value != "-255" || r.Display != "-255" ||
		r.Formula != "= -(2×10² + 5×10¹ + 5×10⁰)" {
		t.Errorf("负十进制 = %+v", r)
	}
	if r := byBase[16]; r.Value != "-FF" || r.Formula != "= -(15×16¹ + 15×16⁰)" {
		t.Errorf("负十六进制 = %+v", r)
	}

	// 0：各档都输出 0，不出现空串或除零。
	zero, _ := parseBaseInput("0", 10)
	for _, r := range convertAll(zero) {
		if r.Value != "0" || r.Display != "0" || r.Formula != fmt.Sprintf("= 0×%d⁰", r.Base) {
			t.Errorf("0 的 %d 进制结果 = %+v", r.Base, r)
		}
	}

	// 8 位二进制（255）全展开；9 位起截断为首 4 尾 3。
	if got := convertAll(big.NewInt(255))[0].Formula; strings.Contains(got, "…") {
		t.Errorf("8 位二进制不应截断: %q", got)
	}
	if got := convertAll(big.NewInt(511))[0].Formula; !strings.Contains(got, "… + ") {
		t.Errorf("9 位二进制应截断: %q", got)
	}
}

func TestBaseRowCopiedExpires(t *testing.T) {
	f := mustFeature(t)
	f.base.copiedBase = 16
	f.base.copiedUntil = time.Now().Add(-time.Second)
	if f.baseRowCopied(16) {
		t.Fatal("超过反馈时长的「已复制」应已失效")
	}
	if f.base.copiedBase != 0 {
		t.Fatalf("失效后应清 copiedBase，实际 %d", f.base.copiedBase)
	}
}

func TestUUIDv4Format(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := map[string]bool{}
	for range 50 {
		id, err := newUUIDv4()
		if err != nil {
			t.Fatal(err)
		}
		if !pattern.MatchString(id) {
			t.Fatalf("UUID 格式不对: %s", id)
		}
		if seen[id] {
			t.Fatalf("生成了重复 UUID: %s", id)
		}
		seen[id] = true
	}
}

func TestReceiveKeepsStatusAcrossTools(t *testing.T) {
	f := mustFeature(t)
	f.enc.input = "aGVsbG8="
	f.enc.tab = encTabBase64
	f.runBase64(true)
	if f.enc.output != "hello" {
		t.Fatalf("Base64 解码 = %q", f.enc.output)
	}
	// 切到别的工具再回来，状态还在。
	f.active = toolCalc
	f.calc.input = "1+1"
	f.runCalc()
	if f.calc.result != "2" {
		t.Fatalf("计算器 = %q", f.calc.result)
	}
	if f.enc.output != "hello" {
		t.Fatalf("切走后编码结果丢失: %q", f.enc.output)
	}
}
