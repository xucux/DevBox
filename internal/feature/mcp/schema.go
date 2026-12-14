package mcp

import (
	"encoding/json"
	"fmt"
	"github.com/xucux/devbox/internal/mcpkit"
	"sort"
	"strconv"
	"strings"
)

// 参数表单：把工具的 inputSchema 里**常见子集**转成控件，同时与「原始 JSON」保持同一份数据。
//
// 支持的子集覆盖现实 server 的绝大多数情况：
//
//	string → TextField；带 enum → Select；format=date-time 只加提示
//	number / integer → TextField（失焦/运行前校验），数字按字面量原样发回
//	boolean → Checkbox
//	array（items 为标量）→ 逗号分隔的一行输入
//	object → 逐属性递归（深度上限 4）
//	anyOf / oneOf / $ref / 对象数组 → 不生成控件，提示改用原始 JSON
//
// 值的存放原则：字段里存**用户输入的原文**（数字不经过 float64），
// 生成参数时再按 schema 校验后原样写进 JSON——> 123456789012345678 这类大整数不会失真。

// maxFormDepth 是对象嵌套的最大层数，超过就交给原始 JSON。
const maxFormDepth = 4

// argsView 是参数编辑区的两个视图。
type argsView int

const (
	argsViewForm argsView = iota
	argsViewRaw
)

// sideTab 是左侧列表的三个数据源。
type sideTab int

const (
	sideTools sideTab = iota
	sideResources
	sidePrompts
)

// fieldKind 是表单控件的类型。
type fieldKind int

const (
	fieldString fieldKind = iota
	fieldNumber
	fieldInteger
	fieldBoolean
	fieldEnum
	fieldArray
	fieldUnsupported // 只能通过原始 JSON 编辑
)

// formField 是一个表单字段。
type formField struct {
	// Path 是从根对象出发的属性路径；嵌套对象时长度大于 1。
	Path        []string
	Depth       int
	Name        string
	Title       string
	Description string
	Group       string // 所属对象的路径（顶层为空），用于画分组标题
	Required    bool
	Kind        fieldKind
	Format      string
	Options     []string // enum 的候选值
	ItemKind    fieldKind

	// 值：三态各自独立，Present 表示「原始 JSON 里本来就有这个键」。
	Text    string
	On      bool
	Choice  string
	Present bool
	Invalid string
}

// toolForm 是一个工具的参数表单。
type toolForm struct {
	Fields []formField
	// base 是原始参数的深拷贝：生成参数时以它为基底，未识别的键（含嵌套里的）原样保留。
	base  map[string]json.RawMessage
	Note  string
	empty bool
}

// buildForm 由 schema 与现有参数文本构造表单。
//
// 参数不是合法 JSON 对象时按「没有参数」处理：表单不该因为用户正在原始视图里
// 敲半截 JSON 就清空自己，等切回表单视图时由调用方决定是否重建。
func buildForm(schema json.RawMessage, args json.RawMessage) toolForm {
	form := toolForm{}
	if len(schema) > 0 {
		var doc struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal(schema, &doc); err != nil {
			form.Note = "schema 不是 JSON 对象，参数只能按原始 JSON 编辑"
		} else {
			required := make(map[string]bool, len(doc.Required))
			for _, name := range doc.Required {
				required[name] = true
			}
			flattenProperties(nil, doc.Properties, required, 0, &form)
		}
	}
	form.base = decodeRawObject(args)
	for i := range form.Fields {
		field := &form.Fields[i]
		field.load(rawAt(form.base, field.Path))
		field.applyDefault(field.defaultRaw(schema))
	}
	form.empty = len(form.Fields) == 0
	return form
}

// defaultRaw 从 schema 里取该字段的 default 原文。
func (f *formField) defaultRaw(schema json.RawMessage) json.RawMessage {
	if len(schema) == 0 {
		return nil
	}
	node := json.RawMessage(schema)
	for _, name := range f.Path {
		var object map[string]json.RawMessage
		if json.Unmarshal(node, &object) != nil {
			return nil
		}
		if node = object["properties"]; len(node) == 0 {
			return nil
		}
		var props map[string]json.RawMessage
		if json.Unmarshal(node, &props) != nil {
			return nil
		}
		if node = props[name]; len(node) == 0 {
			return nil
		}
	}
	var holder map[string]json.RawMessage
	if json.Unmarshal(node, &holder) != nil {
		return nil
	}
	raw := holder["default"]
	return raw
}

// applyDefault 在字段缺省时用它填上默认值（并当作「有值」，保证表单与 JSON 一致）。
func (f *formField) applyDefault(raw json.RawMessage) {
	if f.Present || len(raw) == 0 {
		return
	}
	f.load(raw)
	f.Present = true
}

// propDesc 是 schema 里一个属性的摘要。
type propDesc struct {
	kind        fieldKind
	itemKind    fieldKind
	title       string
	description string
	format      string
	enum        []string
	properties  map[string]json.RawMessage
	required    map[string]bool
	unsupported bool
}

// describeProperty 读一个属性的类型信息。
func describeProperty(raw json.RawMessage) propDesc {
	var meta map[string]json.RawMessage
	if json.Unmarshal(raw, &meta) != nil {
		return propDesc{unsupported: true}
	}
	desc := propDesc{}
	if title, ok := meta["title"]; ok {
		_ = json.Unmarshal(title, &desc.title)
	}
	if text, ok := meta["description"]; ok {
		_ = json.Unmarshal(text, &desc.description)
	}
	if format, ok := meta["format"]; ok {
		_ = json.Unmarshal(format, &desc.format)
	}
	if _, ok := meta["$ref"]; ok {
		desc.unsupported = true
		return desc
	}
	if _, ok := meta["anyOf"]; ok {
		desc.unsupported = true
		return desc
	}
	if _, ok := meta["oneOf"]; ok {
		desc.unsupported = true
		return desc
	}
	if enumRaw, ok := meta["enum"]; ok {
		var values []json.RawMessage
		if json.Unmarshal(enumRaw, &values) == nil {
			allStrings := true
			for _, value := range values {
				var text string
				if json.Unmarshal(value, &text) != nil {
					allStrings = false
					break
				}
				desc.enum = append(desc.enum, text)
			}
			if allStrings && len(desc.enum) > 0 {
				desc.kind = fieldEnum
				return desc
			}
			desc.unsupported = true
			return desc
		}
	}

	typeName := ""
	if typeRaw, ok := meta["type"]; ok {
		typeName = decodeTypeName(typeRaw)
	}
	switch typeName {
	case "object":
		desc.kind = fieldString // 占位，真正走递归时不会成为字段
		if props, ok := meta["properties"]; ok {
			_ = json.Unmarshal(props, &desc.properties)
		}
		if required, ok := meta["required"]; ok {
			var names []string
			if json.Unmarshal(required, &names) == nil {
				desc.required = make(map[string]bool, len(names))
				for _, name := range names {
					desc.required[name] = true
				}
			}
		}
		if desc.properties == nil {
			desc.unsupported = true
		}
	case "array":
		desc.kind = fieldArray
		items, ok := meta["items"]
		if !ok {
			desc.itemKind = fieldString
			return desc
		}
		item := describeProperty(items)
		switch item.kind {
		case fieldNumber, fieldInteger:
			desc.itemKind = item.kind
		case fieldString, fieldEnum:
			desc.itemKind = fieldString
		default:
			// items 是对象/引用：表单不展开，交给原始 JSON。
			desc.kind = fieldUnsupported
		}
	case "integer":
		desc.kind = fieldInteger
	case "number":
		desc.kind = fieldNumber
	case "boolean":
		desc.kind = fieldBoolean
	case "string", "":
		desc.kind = fieldString
	default:
		desc.kind = fieldUnsupported
	}
	return desc
}

// decodeTypeName 读 type 字段：可能是字符串，也可能是字符串数组（取第一个）。
func decodeTypeName(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		return list[0]
	}
	return ""
}

// flattenProperties 把 properties 摊平成表单字段（对象递归，叶子成字段）。
func flattenProperties(prefix []string, props map[string]json.RawMessage, required map[string]bool, depth int, form *toolForm) {
	for _, name := range sortedKeys(props) {
		desc := describeProperty(props[name])
		path := append(append([]string(nil), prefix...), name)
		if !desc.unsupported && desc.properties != nil {
			// 对象：递归展开，超过深度上限才退化成「用原始 JSON」。
			if depth+1 > maxFormDepth {
				form.addNote("对象嵌套超过 " + strconv.Itoa(maxFormDepth) + " 层，更深的部分请用原始 JSON 编辑")
				continue
			}
			flattenProperties(path, desc.properties, desc.required, depth+1, form)
			continue
		}
		field := formField{
			Path:        path,
			Depth:       depth,
			Name:        name,
			Title:       mcpkit.FirstNonEmpty(desc.title, name),
			Description: desc.description,
			Group:       strings.Join(prefix, "."),
			Required:    required[name],
			Kind:        desc.kind,
			Format:      desc.format,
			Options:     desc.enum,
			ItemKind:    desc.itemKind,
		}
		if desc.unsupported {
			field.Kind = fieldUnsupported
		}
		if field.Kind == fieldUnsupported {
			form.addNote("「" + field.Title + "」的结构表单不支持，请用原始 JSON 编辑")
		}
		form.Fields = append(form.Fields, field)
	}
}

func (t *toolForm) addNote(note string) {
	if t.Note == "" {
		t.Note = note
		return
	}
	if !strings.Contains(t.Note, note) {
		t.Note += "；" + note
	}
}

// load 用已有的参数值填充字段。
func (f *formField) load(raw json.RawMessage) {
	if len(raw) == 0 {
		if f.Kind == fieldEnum && len(f.Options) > 0 {
			f.Choice = f.Options[0]
		}
		return
	}
	f.Present = true
	switch f.Kind {
	case fieldString:
		var text string
		if json.Unmarshal(raw, &text) == nil {
			f.Text = text
		}
	case fieldEnum:
		var text string
		if json.Unmarshal(raw, &text) == nil {
			f.Choice = text
		}
		if !containsString(f.Options, f.Choice) {
			if len(f.Options) > 0 {
				f.Choice = f.Options[0]
			}
		}
	case fieldNumber, fieldInteger:
		f.Text = strings.TrimSpace(string(raw))
	case fieldBoolean:
		var value bool
		if json.Unmarshal(raw, &value) == nil {
			f.On = value
		}
	case fieldArray:
		f.Text = arrayText(raw)
	case fieldUnsupported:
		f.Text = prettyJSON(raw)
	}
}

// arrayText 把数组原值转成逗号分隔的一行文本（对象元素原样展示为 JSON）。
func arrayText(raw json.RawMessage) string {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		var text string
		if json.Unmarshal(item, &text) == nil {
			parts = append(parts, text)
			continue
		}
		parts = append(parts, strings.TrimSpace(string(item)))
	}
	return strings.Join(parts, ", ")
}

// arguments 生成参数 JSON。任一字段非法时返回错误，并把原因写到该字段的 Invalid。
func (t *toolForm) arguments() ([]byte, error) {
	root := cloneRawObject(t.base)
	for i := range t.Fields {
		field := &t.Fields[i]
		field.Invalid = ""
		if field.Kind == fieldUnsupported {
			// 值只在原始 JSON 里改：这里不动它。
			continue
		}
		raw, include, err := field.encode()
		if err != nil {
			field.Invalid = err.Error()
			return nil, err
		}
		if include {
			setRawAt(root, field.Path, raw)
		}
	}
	return json.MarshalIndent(root, "", "  ")
}

// encode 把一个字段转成 JSON 值。include 为假表示这个键不该出现在参数里。
func (f *formField) encode() (json.RawMessage, bool, error) {
	switch f.Kind {
	case fieldString, fieldEnum:
		value := f.Text
		if f.Kind == fieldEnum {
			value = f.Choice
		}
		if value == "" && !f.Present {
			return nil, false, nil
		}
		raw, err := json.Marshal(value)
		return raw, err == nil, err
	case fieldNumber:
		text := strings.TrimSpace(f.Text)
		if text == "" {
			if f.Present {
				return nil, false, fmt.Errorf("%s：这里需要填一个数字", f.Title)
			}
			return nil, false, nil
		}
		if !isJSONNumber(text) {
			return nil, false, fmt.Errorf("%s：%q 不是合法的 JSON 数字", f.Title, text)
		}
		return json.RawMessage(text), true, nil
	case fieldInteger:
		text := strings.TrimSpace(f.Text)
		if text == "" {
			if f.Present {
				return nil, false, fmt.Errorf("%s：这里需要填一个整数", f.Title)
			}
			return nil, false, nil
		}
		if !isJSONNumber(text) || strings.ContainsAny(text, ".eE") {
			return nil, false, fmt.Errorf("%s：%q 不是整数", f.Title, text)
		}
		return json.RawMessage(text), true, nil
	case fieldBoolean:
		if !f.Present && !f.On {
			return nil, false, nil
		}
		if f.On {
			return json.RawMessage("true"), true, nil
		}
		return json.RawMessage("false"), true, nil
	case fieldArray:
		text := strings.TrimSpace(f.Text)
		if text == "" {
			if f.Present {
				return json.RawMessage("[]"), true, nil
			}
			return nil, false, nil
		}
		items := splitCSV(text)
		if f.ItemKind == fieldNumber || f.ItemKind == fieldInteger {
			for _, item := range items {
				if !isJSONNumber(item) {
					return nil, false, fmt.Errorf("%s：%q 不是合法数字", f.Title, item)
				}
				if f.ItemKind == fieldInteger && strings.ContainsAny(item, ".eE") {
					return nil, false, fmt.Errorf("%s：%q 不是整数", f.Title, item)
				}
			}
			raw, err := json.Marshal(items)
			return raw, err == nil, err
		}
		raw, err := json.Marshal(items)
		return raw, err == nil, err
	}
	return nil, false, nil
}

// splitCSV 按逗号切分并去掉两端空白与空项。
func splitCSV(text string) []string {
	parts := strings.Split(text, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// isJSONNumber 判断 text 是否是一个合法的 JSON 数字字面量（不接受 +1 / .5 / 1. / 0x10）。
func isJSONNumber(text string) bool {
	if text == "" || strings.TrimSpace(text) != text {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	token, err := dec.Token()
	if err != nil {
		return false
	}
	if _, ok := token.(json.Number); !ok {
		return false
	}
	var extra json.RawMessage
	return dec.Decode(&extra) != nil
}

// decodeRawObject 把 JSON 解析成「键 → 原文」的映射；不是对象时返回空映射。
func decodeRawObject(raw json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// cloneRawObject 深拷贝「键 → 原文」，保证生成参数不改到原始数据。
func cloneRawObject(src map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(src))
	for key, raw := range src {
		if object := decodeRawObject(raw); len(object) > 0 {
			if nested, err := json.Marshal(cloneRawObject(object)); err == nil {
				out[key] = nested
				continue
			}
		}
		out[key] = raw
	}
	return out
}

// rawAt 按路径取原文。
func rawAt(root map[string]json.RawMessage, path []string) json.RawMessage {
	if len(path) == 0 {
		return nil
	}
	raw := root[path[0]]
	for _, name := range path[1:] {
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil {
			return nil
		}
		raw = object[name]
	}
	return raw
}

// setRawAt 按路径写原文，必要时补出中间对象。
func setRawAt(root map[string]json.RawMessage, path []string, raw json.RawMessage) {
	if len(path) == 0 {
		return
	}
	if len(path) == 1 {
		root[path[0]] = raw
		return
	}
	child := decodeRawObject(root[path[0]])
	setRawAt(child, path[1:], raw)
	encoded, err := json.Marshal(child)
	if err != nil {
		return
	}
	root[path[0]] = encoded
}

// sortedKeys 返回排好序的键，保证表单与生成的 JSON 顺序稳定。
func sortedKeys(props map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(props))
	for key := range props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
