package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"gopkg.in/yaml.v3"

	"github.com/xucux/devbox/internal/kit"
)

// jsonArrow 是树里折叠箭头的边长：与 Spacer 占位同一尺寸，叶子节点才会和
// 容器节点的键对齐成一条竖线。
const jsonArrow float32 = 16

// jsonKeyWidth 是键名输入框的定宽：键普遍很短，给固定宽度让值那一侧对齐成一条线。
const jsonKeyWidth float32 = 120

// jsonState 是 JSON 工具的状态：左边输入是唯一真相，右边是它的保序树视图。
//
// synced 记录「树与输入对齐过」的那一版输入。右侧改值会把结果写回 input，
// 同时把 synced 也设成同一串——否则下一帧看见 input 变了就重解析、重建树，
// 正在编辑的输入框会绑到已经脱离树的旧节点上，表现是「打一个字就丢」。
type jsonState struct {
	input     string
	synced    string
	tree      *jsonNode
	parseErr  string
	valueErr  string
	collapsed map[string]bool
	rows      []jsonRow
	stats     jsonStats
	list      ui.ListState

	// 搜索：query 是输入框里的原文，filter 是它作用在这棵树上的结果。
	// filterQuery/filterTree 记着「这份过滤结果是哪个关键字、哪棵树算出来的」，
	// 两者都没变就不重算——一趟全树遍历不该每帧做。
	query       string
	filter      *jsonFilter
	filterQuery string
	filterTree  *jsonNode
}

// yamlState 是 YAML ↔ JSON 工具的状态。
type yamlState struct {
	input  string
	output string
	err    string
}

// jsonView 是 JSON 查看/编辑：左右分栏，左边输入、右边对象树。
//
// 树的每一行都是「键 + 标量控件」：字符串/数字就地输入、布尔用勾选框，
// 改完立刻把整棵树回写成左侧文本（序列化只差被改的那一处）。
func (f *Feature) jsonView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	f.syncJSON()
	f.errorBar(c, &f.json.parseErr)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.json.format")).Clicked() {
			f.runJSON("format")
		}
		if ui.Button(c, i18n.T("tools.json.minify")).Outline().Clicked() {
			f.runJSON("minify")
		}
		if ui.Button(c, i18n.T("tools.json.validate")).Ghost().Clicked() {
			f.runJSON("validate")
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.json.input, &f.json.parseErr)
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Small().Clicked() {
			f.json.input, f.json.synced = "", ""
			f.json.tree, f.json.rows = nil, nil
			f.json.parseErr, f.json.valueErr = "", ""
			f.json.stats = jsonStats{}
			f.invalidate()
		}
	})

	ui.Row(c).Grow(1).FillWidth().Gap(10).Children(func() {
		// 左：可编辑输入。
		ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
			ui.Text(c, i18n.T("tools.input")).FontSize(11).Muted()
			ui.TextArea(c, &f.json.input, "", i18n.T("tools.json.placeholder")).
				FillWidth().Grow(1).Mono()
		})
		ui.Divider(c)
		// 右：对象树 + 分析。
		ui.Column(c).Grow(1).FillHeight().Gap(4).Children(func() {
			f.jsonTreeHeader(c)
			f.jsonTreeBody(c, theme)
		})
	})
}

// jsonTreeHeader 是右栏顶部：分析统计 + 展开/收起。
func (f *Feature) jsonTreeHeader(c ui.C) {
	i18n := f.deps.I18n
	st := &f.json

	filtering := st.filter.active()

	// 一行搞定：标题 + 搜索框 + 匹配条数。表头每多一行，树就少一行。
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
		if st.tree != nil {
			ui.TextField(c, &st.query, i18n.T("tools.json.search"), i18n.T("tools.json.searchPlaceholder")).
				FillWidth().Grow(1)
			if st.query != st.filterQuery {
				// 行是这一帧开头按旧关键字摊平的，请求下一帧重算，输入才不滞后。
				f.invalidate()
			}
			if filtering {
				ui.Text(c, i18n.Tf("tools.json.matchCount", "n", fmt.Sprintf("%d", st.filter.matched))).
					FontSize(10).Muted()
			}
			return
		}
		ui.Spacer(c)
	})

	if st.tree == nil {
		return
	}
	// 分析一行、类型一行；「全部展开/收起」跟在分析行右侧，不另占一行。
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.Tf("tools.json.stats",
			"nodes", fmt.Sprintf("%d", st.stats.nodes()),
			"depth", fmt.Sprintf("%d", st.stats.depth),
			"size", humanBytes(int64(len(st.input))),
		)).FontSize(10).Muted().Grow(1)
		// 搜索期间折叠不参与：命中行可能藏在收起的分支里，那时「搜到了却看不见」。
		if !filtering && len(st.rows) > 0 {
			if ui.Button(c, i18n.T("tools.json.expandAll")).Ghost().Small().Clicked() {
				st.collapsed = nil
				f.invalidate()
			}
			if ui.Button(c, i18n.T("tools.json.collapseAll")).Ghost().Small().Clicked() {
				st.collapsed = collectJSONPaths(st.tree)
				f.invalidate()
			}
		}
	})
	ui.Text(c, i18n.Tf("tools.json.types",
		"objects", fmt.Sprintf("%d", st.stats.objects),
		"arrays", fmt.Sprintf("%d", st.stats.arrays),
		"strings", fmt.Sprintf("%d", st.stats.strings),
		"numbers", fmt.Sprintf("%d", st.stats.numbers),
		"bools", fmt.Sprintf("%d", st.stats.bools),
		"nulls", fmt.Sprintf("%d", st.stats.nulls),
	)).FontSize(10).Muted()
	if st.valueErr != "" {
		ui.Text(c, st.valueErr).FontSize(10).Color(c.Theme().Danger)
	}
}

// jsonTreeBody 是右栏主体：树（虚拟化列表）或空态/错误态。
func (f *Feature) jsonTreeBody(c ui.C, theme *gfx.Theme) {
	i18n := f.deps.I18n
	st := &f.json

	switch {
	case st.parseErr != "":
		ui.Text(c, i18n.T("tools.json.broken")).FontSize(11).Muted().FillWidth()
		return
	case st.tree == nil:
		ui.Text(c, i18n.T("tools.json.treeEmpty")).FontSize(11).Muted().FillWidth()
		return
	case st.filter.active() && len(st.rows) == 0:
		ui.Text(c, i18n.Tf("tools.json.noMatch", "q", st.filter.query)).FontSize(11).Muted().FillWidth()
		return
	}

	ui.List(c, &st.list, len(st.rows), func(row ui.ListRow) {
		f.jsonTreeRow(row, theme)
	}).Grow(1).FillWidth()
}

// jsonTreeRow 声明树的一行：缩进 + 折叠箭头 + 键 + 值控件。
func (f *Feature) jsonTreeRow(row ui.ListRow, theme *gfx.Theme) {
	st := &f.json
	if row.Index < 0 || row.Index >= len(st.rows) {
		return
	}
	item := st.rows[row.Index]
	node := item.node

	row.Element.PadX(4).PadY(2).Gap(6).Items(ui.Center)
	row.Element.Children(func() {
		// 缩进用空容器而不是 Spacer：Spacer 自带 Grow(1)，会把整行内容顶到右边。
		ui.Row(row.C).Width(float32(item.depth) * 14)

		if node.isContainer() && st.filter.active() {
			// 搜索期间一律展开，箭头没有意义：留个占位保持键对齐。
			ui.Row(row.C).Width(jsonArrow)
		} else if node.isContainer() {
			// 箭头用字形而不是图标：框架的下三角图标只有「下」一个朝向，
			// 收起态需要一个朝右的。整块 16×16 可点，命中区比字形本身大。
			open := !st.collapsed[item.path]
			glyph := "▸"
			name := f.deps.I18n.T("tools.json.expand")
			if open {
				glyph = "▾"
				name = f.deps.I18n.T("tools.json.collapse")
			}
			toggle := ui.Row(row.C).Size(jsonArrow, jsonArrow).Radius(4).Items(ui.Center).
				Hit(ui.ID(row.C), name).
				Hover(ui.Look{}.Background(theme.Hover))
			if toggle.Clicked() {
				f.toggleJSONNode(item.path)
			}
			toggle.Children(func() {
				ui.Text(row.C, glyph).FontSize(10).Color(theme.MutedForeground)
			})
		} else {
			ui.Row(row.C).Width(jsonArrow)
		}

		matched := st.filter.active() && st.filter.nodeMatches(node)
		switch {
		case item.root:
			ui.Text(row.C, f.deps.I18n.T("tools.json.root")).FontSize(12).Color(theme.Primary).Mono()
		case item.inArray:
			// 数组元素的下标是结构位置，不给改；命中时加粗。
			labelText := ui.Text(row.C, item.label()).FontSize(12).Color(theme.MutedForeground).Mono()
			if matched {
				labelText.Bold()
			}
		default:
			// 键名做成输入框：新增成员后要能立刻起名字，改键也就是顺手的事。
			// 定宽 120 + Tooltip：键太长时字段内部滚动，不挤压值那一侧。
			keyField := ui.TextField(row.C, &node.key, f.deps.I18n.T("tools.json.keyName"), "").
				Mono().FontSize(12).Width(jsonKeyWidth).Color(theme.Primary).Border(0, gfx.Color{}).
				Tooltip(node.key)
			f.jsonRowMenu(row.C, keyField, item, node)
			if node.key != node.savedKey {
				f.editJSONKey(node)
			}
			if matched {
				// 命中高亮靠底色：输入框没有 Bold 可言。
				ui.Row(row.C).Width(2).Height(14).Radius(1).Background(theme.WarningColor())
			}
		}
		if !item.inArray {
			ui.Text(row.C, ":").FontSize(12).Muted()
		}
		f.jsonValueControl(row.C, item, node, theme)
	})

	// 右键：复制（键/值/路径）与结构增删。
	f.jsonRowMenu(row.C, row.Element, item, node)
}

// jsonRowMenu 是树行的右键菜单。
//
// 容器行给「新增」；除根之外都给「删除」。复制路径给的是可用的键路径
// （$.build.target），而不是内部的下标路径——下标路径对用户没有意义。
func (f *Feature) jsonRowMenu(c ui.C, target ui.Box, item jsonRow, node *jsonNode) {
	i18n := f.deps.I18n
	ui.ContextMenu(c, target, func(menu *ui.MenuItems) {
		if !item.inArray && !item.root {
			if menu.Item(i18n.T("tools.json.copyKey")).Icon(kit.IconActionCopy).Clicked() {
				f.copyJSONText(node.key)
			}
		}
		if menu.Item(i18n.T("tools.json.copyValue")).Icon(kit.IconActionCopy).Clicked() {
			f.copyJSONText(jsonClipText(node))
		}
		if !item.root {
			if menu.Item(i18n.T("tools.json.copyPath")).Icon(kit.IconActionCopy).Clicked() {
				f.copyJSONText(jsonKeyPath(f.json.tree, item.path))
			}
		}
		menu.Separator()
		if node.isContainer() {
			label := i18n.T("tools.json.addKey")
			if node.kind == jsonArray {
				label = i18n.T("tools.json.addItem")
			}
			if menu.Item(label).Icon(kit.IconActionInsert).Clicked() {
				f.jsonAddChild(item)
			}
		}
		if !item.root {
			if menu.Item(i18n.T("tools.json.deleteNode")).Icon(kit.IconActionDelete).
				Destructive().Clicked() {
				f.jsonDeleteNode(item)
			}
		}
	})
}

// jsonClipText 是「复制值」放回剪贴板的内容：容器给完整 JSON，标量给原文本。
func jsonClipText(node *jsonNode) string {
	if node == nil {
		return ""
	}
	if node.isContainer() {
		return serializeJSONTree(node)
	}
	return node.text
}

// copyJSONText 复制并提示；失败原因落在右栏表头的状态行（与其他提示共用一格）。
func (f *Feature) copyJSONText(text string) {
	if text == "" {
		return
	}
	f.copyText(text, &f.json.valueErr)
}

// editJSONKey 键名改动后回写左侧：键参与搜索匹配，所以过滤器缓存一并作废。
func (f *Feature) editJSONKey(node *jsonNode) {
	node.savedKey = node.key
	f.applyJSONStructure()
}

// jsonAddChild 在容器末尾插入一个 null 成员/元素；父节点顺带展开，新行才看得见。
func (f *Feature) jsonAddChild(item jsonRow) {
	parent := item.node
	if !parent.isContainer() {
		return
	}
	child := &jsonNode{kind: jsonNull, text: "null", saved: "null"}
	if parent.kind == jsonObject {
		child.key = uniqueJSONKey(parent, "newKey")
		child.savedKey = child.key
	}
	parent.children = append(parent.children, child)
	if f.json.collapsed != nil {
		delete(f.json.collapsed, item.path)
	}
	f.applyJSONStructure()
}

// jsonDeleteNode 删除一个成员/元素；根没有父节点，删不了。
func (f *Feature) jsonDeleteNode(item jsonRow) {
	parent, idx := jsonParentOf(f.json.tree, item.path)
	if parent == nil || idx < 0 || idx >= len(parent.children) {
		return
	}
	parent.children = append(parent.children[:idx], parent.children[idx+1:]...)
	f.applyJSONStructure()
}

// applyJSONStructure 结构改动（增删、改键）之后：回写左侧、重算统计、丢掉过滤器缓存。
//
// 折叠状态保留：下标路径会因增删而错位，但那只是让个别节点的收放态变了，
// 比起「每次改结构就把折叠全清掉」更不打扰。
func (f *Feature) applyJSONStructure() {
	st := &f.json
	if st.tree == nil {
		return
	}
	st.input = serializeJSONTree(st.tree)
	st.synced = st.input
	st.stats = countJSONStats(st.tree)
	st.filterTree = nil // 结构变了，可见性映射必须按新树重算
	st.valueErr = ""
	f.rebuildJSONRows()
	f.invalidate()
}

// jsonValueControl 按节点类型画值的编辑控件。
//
// 容器只显示摘要；标量就地可改——字符串/数字用单行输入框，布尔用勾选框，
// 空值只读（改类型会造出「null 变字符串」这种迷惑行为，不做）。
func (f *Feature) jsonValueControl(c ui.C, item jsonRow, node *jsonNode, theme *gfx.Theme) {
	// 右键菜单同时挂在输入框/勾选框上：框架的 ContextMenu 只在「次级按键正好按在
	// 目标自己的命中区上」时打开，而这些控件几乎盖满整行，只挂整行会导致右键永远打不开。
	// 容器与 null 行的内容是叶子文本（不接受命名），落点自然归到整行，无需单独挂。
	switch node.kind {
	case jsonObject, jsonArray:
		ui.Text(c, node.summarize()).FontSize(12).Color(theme.MutedForeground)

	case jsonString:
		// 输入框也能着色：字符串绿、数字橙，配合「键用主色」就是这套高亮。
		field := ui.TextField(c, &node.text, node.key, "").Mono().Grow(1).Color(theme.Success).Border(0, gfx.Color{})
		f.jsonRowMenu(c, field, item, node)
		if node.text != node.saved {
			f.editJSONValue(item, node)
		}

	case jsonNumber:
		field := ui.TextField(c, &node.text, node.key, "").Mono().Grow(1).Color(theme.WarningColor()).Border(0, gfx.Color{})
		f.jsonRowMenu(c, field, item, node)
		if node.text != node.saved {
			f.editJSONValue(item, node)
		}
		if !isJSONNumber(node.text) {
			ui.Text(c, f.deps.I18n.T("tools.json.badNumber")).FontSize(10).Color(theme.Danger)
		}

	case jsonBool:
		value := node.text == "true"
		check := ui.Checkbox(c, &value, "")
		f.jsonRowMenu(c, check, item, node)
		if check.Clicked() && value != (node.text == "true") {
			if value {
				node.text = "true"
			} else {
				node.text = "false"
			}
			f.editJSONValue(item, node)
		}
		// 布尔用「亮前景 + 粗体」：主题里没有紫色令牌，Accent 是悬停底色，当文字色读不出来。
		ui.Text(c, node.text).FontSize(12).Mono().Bold().Color(theme.Foreground)

	default: // jsonNull
		ui.Text(c, "null").FontSize(12).Mono().Color(theme.MutedForeground)
	}
}

// editJSONValue 把右侧的改动回写成左侧文本。
//
// 数字允许中途非法（用户正在敲 "-" 或 "1e"）：此时只提示、不落盘，
// 序列化也会退回上一个合法值，所以左侧始终是合法 JSON，什么都不丢。
func (f *Feature) editJSONValue(item jsonRow, node *jsonNode) {
	if node.kind == jsonNumber && !isJSONNumber(node.text) {
		f.json.valueErr = f.deps.I18n.Tf("tools.json.badNumberAt", "path", jsonPathText(item))
		f.invalidate()
		return
	}
	node.saved = node.text
	f.json.valueErr = ""
	f.json.input = serializeJSONTree(f.json.tree)
	f.json.synced = f.json.input
	f.invalidate()
}

// jsonPathText 把下标路径转成给人看的定位，如「根.1.2」。
func jsonPathText(item jsonRow) string {
	if item.path == "" {
		return "根"
	}
	return "根." + item.path
}

// syncJSON 在左侧输入变化时重解析；否则只按折叠状态重算可见行。
func (f *Feature) syncJSON() {
	st := &f.json
	if st.input != st.synced {
		st.synced = st.input
		st.valueErr = ""
		tree, err := parseJSONTree(st.input)
		if err != nil {
			st.tree, st.stats = nil, jsonStats{}
			st.parseErr = err.Error()
		} else {
			st.parseErr = ""
			st.tree = tree
			st.stats = countJSONStats(tree)
		}
	}
	f.rebuildJSONRows()
}

// rebuildJSONRows 按当前关键字与折叠状态摊平可见行。
//
// 过滤器只在「关键字变了」或「换了一棵树」时重建：一趟全树遍历放每帧做不值。
func (f *Feature) rebuildJSONRows() {
	st := &f.json
	if st.tree == nil {
		st.rows, st.filter = nil, nil
		st.filterQuery, st.filterTree = st.query, nil
		return
	}
	if st.query != st.filterQuery || st.filterTree != st.tree {
		st.filter = newJSONFilter(st.tree, st.query)
		st.filterQuery, st.filterTree = st.query, st.tree
	}
	// 搜索期间忽略折叠：命中可能就在收起的分支里。
	collapsed := st.collapsed
	if st.filter.active() {
		collapsed = nil
	}
	st.rows = flattenJSONRowsFiltered(st.tree, collapsed, st.filter)
}

// toggleJSONNode 折叠/展开一个容器节点。
func (f *Feature) toggleJSONNode(path string) {
	if f.json.collapsed == nil {
		f.json.collapsed = map[string]bool{}
	}
	if f.json.collapsed[path] {
		delete(f.json.collapsed, path)
	} else {
		f.json.collapsed[path] = true
	}
	f.invalidate()
}

// collectJSONPaths 收集所有容器节点的下标路径，供「全部收起」。
func collectJSONPaths(root *jsonNode) map[string]bool {
	out := map[string]bool{}
	var walk func(n *jsonNode, path string)
	walk = func(n *jsonNode, path string) {
		if n == nil {
			return
		}
		if n.isContainer() {
			out[path] = true
		}
		for idx, child := range n.children {
			walk(child, childPath(path, idx))
		}
	}
	walk(root, "")
	return out
}

// runJSON 按动作执行：format / minify / validate。
// runJSON 按动作执行：format / minify 改左侧文本（树在下一帧自动重解析），
// validate 只给结论。
func (f *Feature) runJSON(action string) {
	if f.json.input == "" {
		f.json.parseErr = ""
		f.invalidate()
		return
	}
	var (
		out string
		err error
	)
	switch action {
	case "format":
		out, err = formatJSON(f.json.input)
	case "minify":
		out, err = minifyJSON(f.json.input)
	default:
		err = validateJSON(f.json.input)
		if err == nil {
			f.json.parseErr = ""
			f.toaster.Show(f.deps.I18n.T("tools.json.valid"), "", ui.ToastSuccess)
			f.invalidate()
			return
		}
	}
	if err != nil {
		f.json.parseErr = err.Error()
		f.invalidate()
		return
	}
	f.json.input = out
	f.json.parseErr = ""
	f.invalidate()
}

// yamlView 是 YAML ↔ JSON 互转。
func (f *Feature) yamlView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.yaml.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.yaml.toYAML")).Clicked() {
			f.runYAML(true)
		}
		if ui.Button(c, i18n.T("tools.yaml.toJSON")).Outline().Clicked() {
			f.runYAML(false)
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.yaml.output, &f.yaml.err)
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Small().Clicked() {
			f.yaml.input, f.yaml.output, f.yaml.err = "", "", ""
		}
	})

	ui.Text(c, i18n.T("tools.yaml.placeholder")).FontSize(11).Muted()
	ui.TextArea(c, &f.yaml.input, "", "").FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
	ui.TextArea(c, &f.yaml.output, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// runYAML 按方向转换；toYAML 为真表示 JSON → YAML。
func (f *Feature) runYAML(toYAML bool) {
	if f.yaml.input == "" {
		f.yaml.output, f.yaml.err = "", ""
		f.invalidate()
		return
	}
	var (
		out string
		err error
	)
	if toYAML {
		out, err = jsonToYAML(f.yaml.input)
	} else {
		out, err = yamlToJSON(f.yaml.input)
	}
	if err != nil {
		f.yaml.output = ""
		f.yaml.err = err.Error()
		f.invalidate()
		return
	}
	f.yaml.output = out
	f.yaml.err = ""
	f.invalidate()
}

// formatJSON 只做缩进，保留键顺序与数字原样。
func formatJSON(src string) (string, error) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(src), "", "  "); err != nil {
		return "", jsonError(src, err)
	}
	return buf.String(), nil
}

// minifyJSON 去掉多余空白。
func minifyJSON(src string) (string, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(src)); err != nil {
		return "", jsonError(src, err)
	}
	return buf.String(), nil
}

// validateJSON 校验并给出行列位置。
func validateJSON(src string) error {
	var v any
	if err := json.Unmarshal([]byte(src), &v); err != nil {
		return jsonError(src, err)
	}
	return nil
}

// jsonError 把偏移量补成「第 N 行第 M 列」。
func jsonError(src string, err error) error {
	var syn *json.SyntaxError
	if errors.As(err, &syn) {
		line, col := lineCol(src, int(syn.Offset))
		return fmt.Errorf("%s（第 %d 行第 %d 列）", syn.Error(), line, col)
	}
	return err
}

// lineCol 把 1 起始的字节偏移换成行列。
func lineCol(src string, offset int) (int, int) {
	if offset < 1 {
		offset = 1
	}
	line, col := 1, 1
	for i := 0; i < offset-1 && i < len(src); i++ {
		if src[i] == '\n' {
			line++
			col = 1
			continue
		}
		col++
	}
	return line, col
}

// jsonToYAML 把 JSON 转成 YAML。
func jsonToYAML(src string) (string, error) {
	var v any
	if err := json.Unmarshal([]byte(src), &v); err != nil {
		return "", jsonError(src, err)
	}
	out, err := yaml.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("生成 YAML 失败: %w", err)
	}
	return string(out), nil
}

// yamlToJSON 把 YAML 转成 JSON；YAML 的键必须是字符串。
func yamlToJSON(src string) (string, error) {
	var v any
	if err := yaml.Unmarshal([]byte(src), &v); err != nil {
		return "", fmt.Errorf("YAML 解析失败: %w", err)
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", fmt.Errorf("生成 JSON 失败（YAML 键必须是字符串）: %w", err)
	}
	return string(out), nil
}
