package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// jsonKind 是树节点类型。
type jsonKind int

const (
	jsonObject jsonKind = iota
	jsonArray
	jsonString
	jsonNumber
	jsonBool
	jsonNull
)

// jsonNode 是保序 JSON 树的一节点。
//
// 为什么要自己建树而不是 Unmarshal 到 any：「改一个值就回写左侧」要求回写后的文本
// 与原文只差被改的那一处——键顺序、数字字面量（1.0 / 1e3 / 超长整数）都不能被重排或改写。
// map[string]any + float64 这两点都做不到。
type jsonNode struct {
	kind     jsonKind
	key      string // 对象成员名；数组元素与根为空
	text     string // 标量原文：字符串是解码后的文本，数字/布尔/空是字面量
	saved    string // 上一帧已回写到 input 的值（TextField 没有 Changed，只能比对）
	savedKey string // 同上，键名用
	children []*jsonNode
}

// jsonStats 是右侧「分析」一行的数据。
type jsonStats struct {
	objects int
	arrays  int
	strings int
	numbers int
	bools   int
	nulls   int
	depth   int
}

// nodes 返回节点总数。
func (s jsonStats) nodes() int {
	return s.objects + s.arrays + s.strings + s.numbers + s.bools + s.nulls
}

// parseJSONTree 解析 src 成保序树；错误带上「第 N 行第 M 列」。
func parseJSONTree(src string) (*jsonNode, error) {
	if strings.TrimSpace(src) == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(src))
	dec.UseNumber()
	root, err := parseJSONValue(dec, src)
	if err != nil {
		return nil, err
	}
	// 值后面还有内容（如 `{"a":1} x`）也是语法错误。
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, fmt.Errorf("JSON 之后还有多余内容")
		}
		return nil, fmt.Errorf("JSON 之后还有多余内容（%w）", jsonError(src, err))
	}
	return root, nil
}

// parseJSONValue 读一个值（对象/数组会递归读到收尾分隔符）。
func parseJSONValue(dec *json.Decoder, src string) (*jsonNode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, jsonError(src, err)
	}
	switch value := tok.(type) {
	case json.Delim:
		switch value {
		case '{':
			node := &jsonNode{kind: jsonObject}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, jsonError(src, err)
				}
				key, ok := keyTok.(string)
				if !ok {
					return nil, fmt.Errorf("对象的键必须是字符串")
				}
				child, err := parseJSONValue(dec, src)
				if err != nil {
					return nil, err
				}
				child.key, child.savedKey = key, key
				node.children = append(node.children, child)
			}
			if _, err := dec.Token(); err != nil { // 收尾的 '}'
				return nil, jsonError(src, err)
			}
			return node, nil
		case '[':
			node := &jsonNode{kind: jsonArray}
			for dec.More() {
				child, err := parseJSONValue(dec, src)
				if err != nil {
					return nil, err
				}
				node.children = append(node.children, child)
			}
			if _, err := dec.Token(); err != nil { // 收尾的 ']'
				return nil, jsonError(src, err)
			}
			return node, nil
		}
		return nil, fmt.Errorf("意外的分隔符 %v", value)
	case string:
		return &jsonNode{kind: jsonString, text: value, saved: value}, nil
	case json.Number:
		text := value.String()
		return &jsonNode{kind: jsonNumber, text: text, saved: text}, nil
	case bool:
		text := "false"
		if value {
			text = "true"
		}
		return &jsonNode{kind: jsonBool, text: text, saved: text}, nil
	case nil:
		return &jsonNode{kind: jsonNull, text: "null", saved: "null"}, nil
	}
	return nil, fmt.Errorf("无法识别的 JSON 值")
}

// jsonRow 是树里可见的一行。
type jsonRow struct {
	node  *jsonNode
	path  string
	depth int
	root  bool
	// inArray 为真表示这一行是数组元素，左侧标签显示 [下标]。
	inArray bool
}

// flattenJSONRows 把树摊平成可见行：折叠的节点只出现自己，不出现子孙。
//
// path 是「子节点下标路径」（如 "0.2"）而不是 $.a.b：键里带点或引号时字符串路径会撞车，
// 下标路径天然唯一；结构没变时它稳定，所以折叠状态能跨重解析保留。
func flattenJSONRows(root *jsonNode, collapsed map[string]bool) []jsonRow {
	return flattenJSONRowsFiltered(root, collapsed, nil)
}

// flattenJSONRowsFiltered 与 flattenJSONRows 相同，但只留下 filter 认可的行走。
//
// 过滤时「祖先链」与「命中容器的整棵子树」也算可见（见 jsonFilter），
// 所以用户看到的仍是一条能顺着读下去的路径，而不是一堆没有层级的孤儿行。
func flattenJSONRowsFiltered(root *jsonNode, collapsed map[string]bool, filter *jsonFilter) []jsonRow {
	if root == nil {
		return nil
	}
	var rows []jsonRow
	// 过滤且全树没有命中时连根行也不留：界面据此显示「没有匹配」，
	// 否则只剩一行「{ 3 项 }」，看起来像搜出了东西。
	if filter == nil || filter.visible[""] {
		rows = append(rows, jsonRow{node: root, path: "", root: true})
	}
	appendJSONChildren(root, root.kind == jsonArray, "", 1, collapsed, filter, &rows)
	return rows
}

// appendJSONChildren 按深度优先顺序追加子节点；折叠的容器不再往下走。
func appendJSONChildren(parent *jsonNode, inArray bool, path string, depth int, collapsed map[string]bool, filter *jsonFilter, rows *[]jsonRow) {
	for idx, child := range parent.children {
		childPath := childPath(path, idx)
		if filter == nil || filter.visible[childPath] {
			*rows = append(*rows, jsonRow{node: child, path: childPath, depth: depth, inArray: inArray})
		}
		if !child.isContainer() || collapsed[childPath] {
			continue
		}
		appendJSONChildren(child, child.kind == jsonArray, childPath, depth+1, collapsed, filter, rows)
	}
}

// jsonFilter 是搜索过滤的结果：query 为空时 active 为假，整棵树都显示。
//
// 可见性有三条来源，缺一条用户就会看到「有结果但读不成结构」：
//  1. 自身命中（键或标量值包含关键字）；
//  2. 子孙里有命中——祖先必须留着，否则命中行没有归属；
//  3. 自身命中且是容器——它整棵子树都留着，用户搜 "build" 就是想看 build 里的东西。
type jsonFilter struct {
	query   string
	visible map[string]bool
	// matched 是「自身命中」的节点数（祖先与子树不计），用来显示匹配条数。
	matched int
}

// newJSONFilter 按关键字建过滤器；关键字为空返回 nil（不过滤）。
func newJSONFilter(root *jsonNode, query string) *jsonFilter {
	query = strings.TrimSpace(query)
	if root == nil || query == "" {
		return nil
	}
	filter := &jsonFilter{query: strings.ToLower(query), visible: map[string]bool{}}
	filter.walk(root, "", false)
	return filter
}

// active 报告是否真的在过滤。
func (f *jsonFilter) active() bool { return f != nil && f.query != "" }

// walk 递归标记可见性，返回该子树是否含命中。
func (f *jsonFilter) walk(n *jsonNode, path string, ancestorMatched bool) bool {
	self := f.nodeMatches(n)
	if self {
		f.matched++
	}
	hasMatch := self || ancestorMatched
	for idx, child := range n.children {
		if f.walk(child, childPath(path, idx), ancestorMatched || self) {
			hasMatch = true
		}
	}
	if hasMatch {
		f.visible[path] = true
	}
	if self {
		f.markSubtree(n, path)
	}
	return hasMatch
}

// markSubtree 把命中的容器整棵子树标成可见。
func (f *jsonFilter) markSubtree(n *jsonNode, path string) {
	for idx, child := range n.children {
		childPath := childPath(path, idx)
		f.visible[childPath] = true
		f.markSubtree(child, childPath)
	}
}

// nodeMatches 判断单个节点是否命中关键字：对象成员看键，标量看值，数组元素只看值。
func (f *jsonFilter) nodeMatches(n *jsonNode) bool {
	if n.key != "" && strings.Contains(strings.ToLower(n.key), f.query) {
		return true
	}
	if !n.isContainer() && strings.Contains(strings.ToLower(n.text), f.query) {
		return true
	}
	return false
}

// isContainer 判断节点是否为对象/数组。
func (n *jsonNode) isContainer() bool {
	return n.kind == jsonObject || n.kind == jsonArray
}

// childPath 返回第 idx 个子节点的下标路径。
func childPath(parent string, idx int) string {
	if parent == "" {
		return fmt.Sprintf("%d", idx)
	}
	return fmt.Sprintf("%s.%d", parent, idx)
}

// label 返回该行左半边显示的内容：对象成员名，或数组元素的 [下标]。
func (r jsonRow) label() string {
	if r.root {
		return ""
	}
	if r.inArray {
		return "[" + lastSegment(r.path) + "]"
	}
	return r.node.key
}

// lastSegment 取下标路径的最后一段。
func lastSegment(path string) string {
	if idx := strings.LastIndexByte(path, '.'); idx >= 0 {
		return path[idx+1:]
	}
	return path
}

// summarize 返回容器节点的摘要，如「{ 3 项 }」「[ 5 项 ]」。
func (n *jsonNode) summarize() string {
	if len(n.children) == 0 {
		if n.kind == jsonArray {
			return "[]"
		}
		return "{}"
	}
	if n.kind == jsonArray {
		return fmt.Sprintf("[ %d 项 ]", len(n.children))
	}
	return fmt.Sprintf("{ %d 项 }", len(n.children))
}

// countJSONStats 统计类型、节点数与最大深度。
func countJSONStats(root *jsonNode) jsonStats {
	var stats jsonStats
	var walk func(n *jsonNode, depth int)
	walk = func(n *jsonNode, depth int) {
		if n == nil {
			return
		}
		if depth > stats.depth {
			stats.depth = depth
		}
		switch n.kind {
		case jsonObject:
			stats.objects++
		case jsonArray:
			stats.arrays++
		case jsonString:
			stats.strings++
		case jsonNumber:
			stats.numbers++
		case jsonBool:
			stats.bools++
		case jsonNull:
			stats.nulls++
		}
		for _, child := range n.children {
			walk(child, depth+1)
		}
	}
	walk(root, 1)
	return stats
}

// serializeJSONTree 把树写回成 2 空格缩进的 JSON 文本。
func serializeJSONTree(root *jsonNode) string {
	if root == nil {
		return ""
	}
	var b strings.Builder
	writeJSONValue(&b, root, 0, "")
	return b.String()
}

// writeJSONValue 写一个值；key 非空时写成对象的成员。
func writeJSONValue(b *strings.Builder, n *jsonNode, depth int, key string) {
	if key != "" {
		quoted, err := json.Marshal(key)
		if err == nil {
			b.Write(quoted)
			b.WriteString(": ")
		}
	}
	pad := strings.Repeat("  ", depth+1)
	indent := strings.Repeat("  ", depth)
	switch n.kind {
	case jsonObject:
		if len(n.children) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for idx, child := range n.children {
			b.WriteString(pad)
			writeJSONValue(b, child, depth+1, child.key)
			if idx < len(n.children)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent)
		b.WriteString("}")
	case jsonArray:
		if len(n.children) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for idx, child := range n.children {
			b.WriteString(pad)
			writeJSONValue(b, child, depth+1, "")
			if idx < len(n.children)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent)
		b.WriteString("]")
	case jsonString:
		quoted, err := json.Marshal(n.text)
		if err != nil {
			b.WriteString(`""`)
			return
		}
		b.Write(quoted)
	case jsonNumber:
		// 数字处于非法中间态（用户正敲 "-" 或 "1e"）时退回上一个合法值：
		// 左侧永远是合法 JSON，而右侧输入框里的半成品不会被抹掉。
		if isJSONNumber(n.text) {
			b.WriteString(n.text)
			return
		}
		if isJSONNumber(n.saved) {
			b.WriteString(n.saved)
			return
		}
		b.WriteString("0")
	case jsonBool:
		b.WriteString(n.text)
	case jsonNull:
		b.WriteString("null")
	}
}

// isJSONNumber 判断 text 是否是一个合法的 JSON 数字字面量。
//
// 用解码器而不是 strconv：JSON 不接受 +1、.5、1.、0x10 这些 strconv 会放过的写法。
func isJSONNumber(text string) bool {
	if text == "" {
		return false
	}
	// 数字字面量本身不能带空白：解码器会把 "1 " 解成 1 且吃掉尾随空白，
	// 这里要的是「这一个值就是数字」，所以先挡掉首尾空白。
	if strings.TrimSpace(text) != text {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	if _, ok := tok.(json.Number); !ok {
		return false
	}
	_, err = dec.Token()
	return errors.Is(err, io.EOF)
}

// jsonParentOf 按下标路径找到父节点与该节点在父里的位置；根返回 (nil, -1)。
func jsonParentOf(root *jsonNode, path string) (*jsonNode, int) {
	if root == nil || path == "" {
		return nil, -1
	}
	node := root
	segments := strings.Split(path, ".")
	for i, segment := range segments {
		idx, err := strconv.Atoi(segment)
		if err != nil || idx < 0 || idx >= len(node.children) {
			return nil, -1
		}
		if i == len(segments)-1 {
			return node, idx
		}
		node = node.children[idx]
	}
	return nil, -1
}

// jsonNodeAt 按下标路径取节点本身。
func jsonNodeAt(root *jsonNode, path string) *jsonNode {
	if root == nil {
		return nil
	}
	if path == "" {
		return root
	}
	node := root
	for _, segment := range strings.Split(path, ".") {
		idx, err := strconv.Atoi(segment)
		if err != nil || idx < 0 || idx >= len(node.children) {
			return nil
		}
		node = node.children[idx]
	}
	return node
}

// uniqueJSONKey 给新增成员取一个不撞车的键名：newKey、newKey2、newKey3…
func uniqueJSONKey(parent *jsonNode, base string) string {
	exists := func(name string) bool {
		for _, child := range parent.children {
			if child.key == name {
				return true
			}
		}
		return false
	}
	if !exists(base) {
		return base
	}
	for i := 2; ; i++ {
		name := fmt.Sprintf("%s%d", base, i)
		if !exists(name) {
			return name
		}
	}
}

// jsonKeyPath 把下标路径翻成给人复制出去的键路径：$.build.target、$.list[0]。
func jsonKeyPath(root *jsonNode, path string) string {
	if root == nil || path == "" {
		return "$"
	}
	out := "$"
	node := root
	for _, segment := range strings.Split(path, ".") {
		idx, err := strconv.Atoi(segment)
		if err != nil || idx < 0 || idx >= len(node.children) {
			return out
		}
		child := node.children[idx]
		if node.kind == jsonArray {
			out += "[" + segment + "]"
		} else {
			out += "." + child.key
		}
		node = child
	}
	return out
}
