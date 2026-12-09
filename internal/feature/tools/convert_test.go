package tools

import (
	"regexp"
	"strings"
	"testing"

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

func TestConvertToBases(t *testing.T) {
	out, err := convertToBases("255", 10)
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	for _, want := range []string{"11111111", "377", "255", "FF"} {
		if !strings.Contains(out, want) {
			t.Fatalf("输出缺少 %q:\n%s", want, out)
		}
	}
	if _, err := convertToBases("xyz", 10); err == nil {
		t.Fatal("非法十进制应当报错")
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
