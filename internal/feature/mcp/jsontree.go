package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// structuredContent 的树视图。
//
// tools/jsontree.go 里有一份功能齐全的（可编辑、可搜索、右键菜单），但 feature 之间
// 不允许互相 import，这里只保留「只读可折叠」这一半：解析保序 → 摊平成可见行 → ui.List 虚拟化。

// treeKind 是节点类型。
type treeKind int

const (
	treeObject treeKind = iota
	treeArray
	treeScalar
)

// treeNode 是 JSON 树的一节点。
type treeNode struct {
	Kind     treeKind
	Key      string // 对象成员名；数组元素为空
	Text     string // 标量原文（字符串是解码后的文本）
	IsString bool
	Children []*treeNode
}

// parseTree 解析 JSON 成节点树；空输入返回 nil。
func parseTree(raw json.RawMessage) (*treeNode, error) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	node, err := parseTreeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("JSON 之后还有内容")
	}
	return node, nil
}

func parseTreeValue(dec *json.Decoder) (*treeNode, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch value := token.(type) {
	case json.Delim:
		switch value {
		case '{':
			node := &treeNode{Kind: treeObject}
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := keyToken.(string)
				child, err := parseTreeValue(dec)
				if err != nil {
					return nil, err
				}
				child.Key = key
				node.Children = append(node.Children, child)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return node, nil
		case '[':
			node := &treeNode{Kind: treeArray}
			for dec.More() {
				child, err := parseTreeValue(dec)
				if err != nil {
					return nil, err
				}
				node.Children = append(node.Children, child)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return node, nil
		}
		return nil, fmt.Errorf("意外的分隔符 %v", value)
	case string:
		return &treeNode{Kind: treeScalar, Text: value, IsString: true}, nil
	case json.Number:
		return &treeNode{Kind: treeScalar, Text: value.String()}, nil
	case bool:
		return &treeNode{Kind: treeScalar, Text: strconv.FormatBool(value)}, nil
	case nil:
		return &treeNode{Kind: treeScalar, Text: "null"}, nil
	}
	return nil, fmt.Errorf("无法识别的 JSON 值")
}

// treeRow 是树里可见的一行。
type treeRow struct {
	Node      *treeNode
	Path      string
	Depth     int
	ArrayElem bool
}

// flattenTree 把树摊平成可见行：折叠的节点只出现自己。
//
// budget 是行数上限：structuredContent 可能很大，超出部分用一行「已省略」收尾，
// 避免一次绘制里摊平出几万个行对象。
func flattenTree(root *treeNode, collapsed map[string]bool, budget int) []treeRow {
	if root == nil {
		return nil
	}
	if budget <= 0 {
		budget = 1
	}
	rows := make([]treeRow, 0, 32)
	rows = append(rows, treeRow{Node: root, Path: ""})
	if root.Kind != treeScalar && !collapsed[""] {
		appendTreeChildren(root, "", 1, collapsed, budget, &rows)
	}
	return rows
}

func appendTreeChildren(parent *treeNode, path string, depth int, collapsed map[string]bool, budget int, rows *[]treeRow) {
	for index, child := range parent.Children {
		if len(*rows) >= budget {
			*rows = append(*rows, treeRow{Node: truncatedNode, Path: path, Depth: depth})
			return
		}
		childPath := strconv.Itoa(index)
		if path != "" {
			childPath = path + "." + childPath
		}
		*rows = append(*rows, treeRow{Node: child, Path: childPath, Depth: depth, ArrayElem: parent.Kind == treeArray})
		if child.Kind != treeScalar && !collapsed[childPath] {
			appendTreeChildren(child, childPath, depth+1, collapsed, budget, rows)
		}
	}
}

// truncatedNode 是「超出显示上限」的占位节点。
var truncatedNode = &treeNode{Kind: treeScalar, Text: "…（内容过长，只显示前 4000 行）"}

// treeSummary 是容器节点的一行摘要，如 "{ 3 项 }"。
func treeSummary(node *treeNode) string {
	if node.Kind == treeArray {
		if len(node.Children) == 0 {
			return "[]"
		}
		return fmt.Sprintf("[ %d 项 ]", len(node.Children))
	}
	if len(node.Children) == 0 {
		return "{}"
	}
	return fmt.Sprintf("{ %d 项 }", len(node.Children))
}
