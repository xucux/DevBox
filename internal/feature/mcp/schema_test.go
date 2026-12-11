package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

const testSchema = `{
  "type": "object",
  "required": ["location"],
  "properties": {
    "location": {"type": "string", "description": "City name"},
    "units": {"type": "string", "enum": ["celsius", "fahrenheit"], "default": "celsius"},
    "days": {"type": "integer", "default": 3},
    "precise": {"type": "number"},
    "flag": {"type": "boolean"},
    "tags": {"type": "array", "items": {"type": "string"}},
    "limits": {"type": "object", "properties": {"max": {"type": "integer"}}},
    "weird": {"anyOf": [{"type": "string"}, {"type": "number"}]}
  }
}`

func TestBuildFormKinds(t *testing.T) {
	form := buildForm(json.RawMessage(testSchema), json.RawMessage(`{"location":"Seattle"}`))
	kinds := map[string]fieldKind{}
	required := map[string]bool{}
	for _, field := range form.Fields {
		kinds[field.Name] = field.Kind
		required[field.Name] = field.Required
	}
	want := map[string]fieldKind{
		"location": fieldString,
		"units":    fieldEnum,
		"days":     fieldInteger,
		"precise":  fieldNumber,
		"flag":     fieldBoolean,
		"tags":     fieldArray,
		"max":      fieldInteger, // 嵌套对象递归成字段
		"weird":    fieldUnsupported,
	}
	for name, kind := range want {
		if kinds[name] != kind {
			t.Errorf("%s 的类型 = %v, want %v", name, kinds[name], kind)
		}
	}
	if !required["location"] {
		t.Error("location 应为必填")
	}
	if !strings.Contains(form.Note, "weird") {
		t.Errorf("不支持的字段应写进 Note: %q", form.Note)
	}
	// default 要预填进来，保证表单与原始 JSON 一致。
	for _, field := range form.Fields {
		switch field.Name {
		case "units":
			if field.Choice != "celsius" {
				t.Errorf("units 默认值 = %q", field.Choice)
			}
		case "days":
			if field.Text != "3" {
				t.Errorf("days 默认值 = %q", field.Text)
			}
		}
	}
}

// TestFormArgumentsKeepsBigIntegers 大整数不能经过 float64：9007199254740993 这两个
// 数在 float64 下会变成同一个值，一旦走 any 就会静默失真。
func TestFormArgumentsKeepsBigIntegers(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"},"big":{"type":"number"}}}`)
	form := buildForm(schema, json.RawMessage(`{"id":9007199254740993,"big":1.234567890123456789}`))
	raw, err := form.arguments()
	if err != nil {
		t.Fatalf("arguments: %v", err)
	}
	if !strings.Contains(string(raw), "9007199254740993") {
		t.Fatalf("大整数失真: %s", raw)
	}
	if !strings.Contains(string(raw), "1.234567890123456789") {
		t.Fatalf("高精度小数失真: %s", raw)
	}
}

// TestFormArgumentsDistinguishesEmptyFromAbsent 空字符串与缺省字段是两回事。
func TestFormArgumentsDistinguishesEmptyFromAbsent(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"absent":{"type":"string"},"empty":{"type":"string"}}}`)
	form := buildForm(schema, json.RawMessage(`{}`))
	raw, err := form.arguments()
	if err != nil {
		t.Fatalf("arguments: %v", err)
	}
	if strings.Contains(string(raw), "absent") || strings.Contains(string(raw), "empty") {
		t.Fatalf("未填写的字段不该出现在参数里: %s", raw)
	}

	form = buildForm(schema, json.RawMessage(`{"empty":""}`))
	raw, err = form.arguments()
	if err != nil {
		t.Fatalf("arguments: %v", err)
	}
	if !strings.Contains(string(raw), `"empty": ""`) {
		t.Fatalf("显式的空字符串应保留: %s", raw)
	}
	if strings.Contains(string(raw), "absent") {
		t.Fatalf("缺省字段仍不该出现: %s", raw)
	}
}

func TestFormArgumentsValidation(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer"},"tags":{"type":"array","items":{"type":"integer"}}}}`)
	form := buildForm(schema, json.RawMessage(`{}`))
	for index := range form.Fields {
		if form.Fields[index].Name == "count" {
			form.Fields[index].Text = "1.5"
		}
		if form.Fields[index].Name == "tags" {
			form.Fields[index].Text = "1, x"
		}
	}
	if _, err := form.arguments(); err == nil {
		t.Fatal("非法整数应报错")
	}
	var badField string
	for _, field := range form.Fields {
		if field.Invalid != "" {
			badField = field.Name
		}
	}
	if badField == "" {
		t.Fatal("非法字段应带 Invalid 原因")
	}
}

func TestFormArgumentsNestedObject(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"limits":{"type":"object","properties":{"max":{"type":"integer"},"min":{"type":"integer"}}}}}`)
	form := buildForm(schema, json.RawMessage(`{}`))
	for index := range form.Fields {
		switch form.Fields[index].Name {
		case "max":
			form.Fields[index].Text = "10"
		case "min":
			form.Fields[index].Text = "2"
		}
	}
	raw, err := form.arguments()
	if err != nil {
		t.Fatalf("arguments: %v", err)
	}
	var object map[string]map[string]json.Number
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("生成的参数不是合法嵌套对象: %s (%v)", raw, err)
	}
	if object["limits"]["max"].String() != "10" || object["limits"]["min"].String() != "2" {
		t.Fatalf("嵌套对象生成错误: %s", raw)
	}
}

// TestFormKeepsUnknownKeys 未识别的参数（嵌套里的也算）不能被表单吞掉。
func TestFormKeepsUnknownKeys(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"known":{"type":"string"}}}`)
	form := buildForm(schema, json.RawMessage(`{"known":"a","extra":{"deep":1}}`))
	for index := range form.Fields {
		if form.Fields[index].Name == "known" {
			form.Fields[index].Text = "b"
		}
	}
	raw, err := form.arguments()
	if err != nil {
		t.Fatalf("arguments: %v", err)
	}
	if !strings.Contains(string(raw), "extra") || !strings.Contains(string(raw), "deep") {
		t.Fatalf("未识别字段被丢掉了: %s", raw)
	}
	if !strings.Contains(string(raw), `"known": "b"`) {
		t.Fatalf("已知字段没有更新: %s", raw)
	}
}

func TestFormArrayRoundTrip(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"tags":{"type":"array","items":{"type":"string"}},"nums":{"type":"array","items":{"type":"number"}}}}`)
	form := buildForm(schema, json.RawMessage(`{"tags":["a","b"],"nums":[1,2.5]}`))
	texts := map[string]string{}
	for _, field := range form.Fields {
		texts[field.Name] = field.Text
	}
	if texts["tags"] != "a, b" || texts["nums"] != "1, 2.5" {
		t.Fatalf("数组回填 = %+v", texts)
	}
	raw, err := form.arguments()
	if err != nil {
		t.Fatalf("arguments: %v", err)
	}
	var parsed struct {
		Tags []string      `json:"tags"`
		Nums []json.Number `json:"nums"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("生成的数组无法解析: %s (%v)", raw, err)
	}
	if len(parsed.Tags) != 2 || parsed.Tags[1] != "b" || parsed.Nums[1].String() != "2.5" {
		t.Fatalf("数组生成错误: %s", raw)
	}
}
