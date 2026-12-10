package tools

import (
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// 保序往返：键顺序、数字字面量、转义都要原样回来，只差缩进。
func TestJSONTreeRoundTripKeepsOrderAndLiterals(t *testing.T) {
	src := `{"z":1,"a":1.0,"m":1e3,"big":1234567890123456789012,"t":true,"n":null,"arr":[1,{"k":"v"}],"s":"a\"b\\c\n"}`

	tree, err := parseJSONTree(src)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	out := serializeJSONTree(tree)

	for _, want := range []string{`"z"`, `1.0`, `1e3`, `1234567890123456789012`, `true`, `null`, `"a\"b\\c\n"`} {
		if !strings.Contains(out, want) {
			t.Errorf("回写丢了 %s:\n%s", want, out)
		}
	}
	// 键顺序必须还是 z、a、m…
	if strings.Index(out, `"z"`) > strings.Index(out, `"a"`) {
		t.Errorf("键顺序被重排了:\n%s", out)
	}
	// 再解析一次得到的树必须与第一次一致（幂等）。
	again, err := parseJSONTree(out)
	if err != nil {
		t.Fatalf("二次解析失败: %v", err)
	}
	if serializeJSONTree(again) != out {
		t.Error("序列化不幂等")
	}
}

// 格式化后的文本与 formatJSON 一致：树自己的序列化器就是「美化」的实现。
func TestJSONTreeSerializesLikeFormat(t *testing.T) {
	src := `{"b":[1,2],"a":{"c":null}}`
	tree, err := parseJSONTree(src)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	want, err := formatJSON(src)
	if err != nil {
		t.Fatalf("格式化失败: %v", err)
	}
	if got := serializeJSONTree(tree); got != want {
		t.Errorf("序列化结果与格式化不一致:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestJSONTreeEmptyContainers(t *testing.T) {
	tree, err := parseJSONTree(`{"o":{},"a":[]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	out := serializeJSONTree(tree)
	if !strings.Contains(out, `"o": {}`) || !strings.Contains(out, `"a": []`) {
		t.Errorf("空对象/空数组应当写成 {} 与 []:\n%s", out)
	}
}

// 尾随内容、空输入、语法错误都要分清。
func TestJSONTreeParseErrors(t *testing.T) {
	if tree, err := parseJSONTree("   "); err != nil || tree != nil {
		t.Errorf("空白输入应当返回空树且无错，得到 %v / %v", tree, err)
	}
	if _, err := parseJSONTree(`{"a":1} trailing`); err == nil {
		t.Error("值后面的多余内容应当报错")
	} else if !strings.Contains(err.Error(), "多余内容") {
		t.Errorf("错误提示不对: %v", err)
	}
	_, err := parseJSONTree("{\n  \"a\": ,\n}")
	if err == nil {
		t.Fatal("非法 JSON 应当报错")
	}
	if !strings.Contains(err.Error(), "第") {
		t.Errorf("错误应当带行列，实际: %v", err)
	}
}

// 折叠只影响可见行：收起的容器不出现子孙，路径用下标表达。
func TestJSONTreeFlattenRespectsCollapse(t *testing.T) {
	tree, err := parseJSONTree(`{"a":{"b":{"c":1}},"d":[10,20]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	open := flattenJSONRows(tree, nil)
	// 根 + a + a.b + a.b.c + d + d[0] + d[1]
	if len(open) != 7 {
		t.Fatalf("展开时应有 7 行，实际 %d: %v", len(open), open)
	}

	collapsed := flattenJSONRows(tree, map[string]bool{"0": true})
	paths := make([]string, 0, len(collapsed))
	for _, row := range collapsed {
		paths = append(paths, row.path)
	}
	want := []string{"", "0", "1", "1.0", "1.1"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Errorf("收起 a 之后的行 = %v，想要 %v", paths, want)
	}
}

// 行的标签：对象成员显示键，数组元素显示 [下标]。
func TestJSONRowLabels(t *testing.T) {
	tree, err := parseJSONTree(`{"k":1,"arr":["x"]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	rows := flattenJSONRows(tree, nil)
	labels := make([]string, 0, len(rows))
	for _, row := range rows {
		labels = append(labels, row.label())
	}
	want := []string{"", "k", "arr", "[0]"}
	if strings.Join(labels, "|") != strings.Join(want, "|") {
		t.Errorf("标签 = %v，想要 %v", labels, want)
	}
}

func TestJSONStats(t *testing.T) {
	tree, err := parseJSONTree(`{"a":[1,"s",true,null],"b":{"c":false}}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	stats := countJSONStats(tree)
	if stats.objects != 2 || stats.arrays != 1 || stats.numbers != 1 ||
		stats.strings != 1 || stats.bools != 2 || stats.nulls != 1 {
		t.Errorf("类型统计不对: %+v", stats)
	}
	if stats.depth != 3 {
		t.Errorf("深度 = %d，想要 3", stats.depth)
	}
	if stats.nodes() != 8 {
		t.Errorf("节点数 = %d，想要 8", stats.nodes())
	}
}

func TestCollectJSONPaths(t *testing.T) {
	tree, err := parseJSONTree(`{"a":{"b":1},"c":[{}]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	paths := collectJSONPaths(tree)
	for _, want := range []string{"", "0", "1", "1.0"} {
		if !paths[want] {
			t.Errorf("缺少容器路径 %q: %v", want, paths)
		}
	}
	if paths["0.0"] {
		t.Error("标量不该出现在容器路径里")
	}
}

// JSON 数字的判定要按 JSON 语法，而不是 strconv：+1 / .5 / 1. / 0x10 都不合法。
func TestIsJSONNumber(t *testing.T) {
	for _, ok := range []string{"0", "-1", "1.0", "1e3", "1E-3", "12345678901234567890"} {
		if !isJSONNumber(ok) {
			t.Errorf("%q 应当是合法 JSON 数字", ok)
		}
	}
	for _, bad := range []string{"", "+1", ".5", "1.", "0x10", "1 ", "1,2", "NaN", "true"} {
		if isJSONNumber(bad) {
			t.Errorf("%q 不该被当成 JSON 数字", bad)
		}
	}
}

// 改值回写：只动被改的那一处，其余保持原样。
func TestJSONTreeEditWritesBack(t *testing.T) {
	tree, err := parseJSONTree(`{"port":8080,"name":"dev","debug":false}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	tree.children[0].text = "9090"
	if !isJSONNumber(tree.children[0].text) {
		t.Fatal("改后的值应当是合法数字")
	}
	out := serializeJSONTree(tree)
	if !strings.Contains(out, `"port": 9090`) {
		t.Errorf("改后的值没写回:\n%s", out)
	}
	if !strings.Contains(out, `"name": "dev"`) || !strings.Contains(out, `"debug": false`) {
		t.Errorf("其他字段被动了:\n%s", out)
	}
}

// 数字处于非法中间态时，序列化退回上一个合法值，左侧不会出现坏 JSON。
func TestJSONTreeFallsBackToSavedForInvalidNumber(t *testing.T) {
	tree, err := parseJSONTree(`{"n":12}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	tree.children[0].text = "12a"
	out := serializeJSONTree(tree)
	if !strings.Contains(out, `"n": 12`) {
		t.Errorf("非法数字应退回 12，实际:\n%s", out)
	}
}

// 右侧改值后，下一帧绝不能重解析：否则输入框绑到的节点已经脱离树，打一个字就丢。
func TestJSONEditSurvivesNextFrame(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"port":8080}`
	f.syncJSON()
	if st.tree == nil || len(st.tree.children) != 1 {
		t.Fatalf("解析结果不对: %+v", st.tree)
	}

	node := st.tree.children[0]
	node.text = "9090"
	f.editJSONValue(jsonRow{node: node, path: "0"}, node)
	if !strings.Contains(st.input, `"port": 9090`) {
		t.Fatalf("改值没回写左侧:\n%s", st.input)
	}

	before := st.tree
	f.syncJSON()
	if st.tree != before {
		t.Fatal("回写之后又被重解析了：正在编辑的输入框会绑到旧节点上，表现为打一个字就丢")
	}

	// 第二次编辑仍然生效（说明节点还在树里）。
	st.tree.children[0].text = "9091"
	f.editJSONValue(jsonRow{node: st.tree.children[0], path: "0"}, st.tree.children[0])
	if !strings.Contains(st.input, `"port": 9091`) {
		t.Fatalf("第二次改值没生效:\n%s", st.input)
	}
}

// 左侧输入被改（用户手打）时要重解析，树跟着变。
func TestJSONInputChangeReparses(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"a":1,"b":2}`
	f.syncJSON()
	if got := len(st.tree.children); got != 2 {
		t.Fatalf("子节点 = %d，想要 2", got)
	}

	st.input = `{"a":1}`
	f.syncJSON()
	if got := len(st.tree.children); got != 1 {
		t.Fatalf("改左侧后子节点 = %d，想要 1", got)
	}

	// 全删空：树清掉、无错误、统计归零。
	st.input = ""
	f.syncJSON()
	if st.tree != nil || len(st.rows) != 0 || st.parseErr != "" {
		t.Fatalf("清空后状态不对: tree=%v rows=%d err=%q", st.tree, len(st.rows), st.parseErr)
	}

	// 非法 JSON：给错误、不给树。
	st.input = `{"a":`
	f.syncJSON()
	if st.parseErr == "" || st.tree != nil {
		t.Fatalf("非法输入应当只报错不出树: err=%q tree=%v", st.parseErr, st.tree)
	}
}

// 数字改成非法文本：提示留下、左侧保持最后一个合法值。
func TestJSONInvalidNumberKeepsLeftSide(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"n":12}`
	f.syncJSON()
	node := st.tree.children[0]
	before := st.input

	node.text = "12a"
	f.editJSONValue(jsonRow{node: node, path: "0"}, node)
	if st.valueErr == "" {
		t.Error("应当给出「不是合法数字」的提示")
	}
	if st.input != before {
		t.Errorf("非法数字不该回写左侧:\n%s", st.input)
	}

	// 改成合法数字后提示消失、回写生效。
	node.text = "12.5"
	f.editJSONValue(jsonRow{node: node, path: "0"}, node)
	if st.valueErr != "" {
		t.Errorf("合法之后提示应当清掉: %q", st.valueErr)
	}
	if !strings.Contains(st.input, `"n": 12.5`) {
		t.Errorf("没回写:\n%s", st.input)
	}
}

// 折叠状态跨重解析保留：下标路径与节点一一对应。
func TestJSONCollapseSurvivesReparse(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"a":{"b":1},"c":2}`
	f.syncJSON()
	st.collapsed = map[string]bool{"0": true}
	f.syncJSON()
	if got := len(st.rows); got != 3 { // 根、a（收起）、c
		t.Fatalf("收起 a 之后行数 = %d，想要 3", got)
	}

	// 用户改了个值的空白（输入重排但结构一样）：收起的节点仍然收着。
	st.input = "{\n  \"a\": {\"b\": 1},\n  \"c\": 3\n}"
	f.syncJSON()
	if got := len(st.rows); got != 3 {
		t.Fatalf("重解析后行数 = %d，想要 3（折叠状态应保留）", got)
	}
}

// newTestFeature 造一个带 i18n 的工具页：editJSONValue 这类路径要取文案。
func newTestFeature(t *testing.T) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{I18n: i18n})
}

// 搜索：命中行 + 祖先链 + 命中容器的整棵子树，其余行都不出现。
func TestJSONFilterVisibility(t *testing.T) {
	tree, err := parseJSONTree(`{"name":"dev","build":{"target":"windows","debug":false},"list":["a","b"]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}

	// 命中键：build 整棵子树都留着，别的分支不出现。
	filter := newJSONFilter(tree, "build")
	if filter == nil || !filter.active() {
		t.Fatal("有关键字时应当过滤")
	}
	rows := flattenJSONRowsFiltered(tree, nil, filter)
	paths := make([]string, 0, len(rows))
	for _, row := range rows {
		paths = append(paths, row.path)
	}
	// 根 + build(1) + target(1.0) + debug(1.1)
	want := "|1|1.0|1.1"
	if strings.Join(paths, "|") != want {
		t.Errorf("路径 = %v，想要 %v", paths, want)
	}
	if filter.matched != 1 {
		t.Errorf("命中数 = %d，想要 1（只算自身命中的节点）", filter.matched)
	}

	// 命中值：只有那个叶子 + 祖先链。
	filter = newJSONFilter(tree, "windows")
	rows = flattenJSONRowsFiltered(tree, nil, filter)
	if len(rows) != 3 { // 根、build、target
		t.Fatalf("按值搜索应当留下 3 行，实际 %d", len(rows))
	}
	if rows[2].node.key != "target" {
		t.Errorf("最后一行应当是 target，实际 %q", rows[2].node.key)
	}

	// 大小写不敏感。
	if f := newJSONFilter(tree, "WINDOWS"); f == nil || f.matched != 1 {
		t.Errorf("搜索应当忽略大小写，matched = %v", f)
	}
}

// 没有命中时行列表为空（界面据此显示「没有匹配」）。
func TestJSONFilterNoMatch(t *testing.T) {
	tree, err := parseJSONTree(`{"a":1,"b":[true,null]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	filter := newJSONFilter(tree, "nope")
	if filter == nil {
		t.Fatal("有效关键字应当产出过滤器")
	}
	if filter.matched != 0 {
		t.Errorf("命中数 = %d，想要 0", filter.matched)
	}
	if rows := flattenJSONRowsFiltered(tree, nil, filter); len(rows) != 0 {
		t.Errorf("无命中时不该有行，实际 %d", len(rows))
	}
}

// 关键字为空 → 不过滤（返回 nil），行为与未搜索一致。
func TestJSONFilterEmptyQuery(t *testing.T) {
	tree, err := parseJSONTree(`{"a":1}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	for _, q := range []string{"", "   "} {
		if f := newJSONFilter(tree, q); f != nil {
			t.Errorf("%q 应当返回 nil（不过滤）", q)
		}
	}
}

// 搜索期间忽略折叠：命中藏在收起的分支里也要能看见。
func TestJSONSearchIgnoresCollapse(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"outer":{"inner":"hit"}}`
	f.syncJSON()
	st.collapsed = map[string]bool{"0": true}
	f.syncJSON()
	if got := len(st.rows); got != 2 { // 根 + outer（收起）
		t.Fatalf("收起后行数 = %d，想要 2", got)
	}

	st.query = "hit"
	f.syncJSON()
	if len(st.rows) != 3 { // 根 + outer + inner
		t.Fatalf("搜索时应当展开到命中行，实际 %d 行", len(st.rows))
	}

	// 清空关键字后恢复折叠。
	st.query = ""
	f.syncJSON()
	if got := len(st.rows); got != 2 {
		t.Fatalf("清空搜索后行数 = %d，想要 2（折叠状态还在）", got)
	}
}

// 下标路径 → 父节点与位置；根没有父，越界/非法段都返回失败。
func TestJSONParentOf(t *testing.T) {
	tree, err := parseJSONTree(`{"a":{"b":[1,2]},"c":3}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	parent, idx := jsonParentOf(tree, "0")
	if parent != tree || idx != 0 {
		t.Fatalf("0 的父应当是根第 0 个，得到 %v/%d", parent, idx)
	}
	parent, idx = jsonParentOf(tree, "0.0.1")
	if parent == nil || parent.kind != jsonArray || idx != 1 {
		t.Fatalf("0.0.1 的父应当是数组，得到 %+v/%d", parent, idx)
	}
	for _, bad := range []string{"", "9", "0.x", "0.0.9"} {
		if p, i := jsonParentOf(tree, bad); p != nil || i != -1 {
			t.Errorf("%q 不该找到父节点", bad)
		}
	}
}

func TestUniqueJSONKey(t *testing.T) {
	tree, err := parseJSONTree(`{"newKey":1,"newKey2":2}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got := uniqueJSONKey(tree, "newKey"); got != "newKey3" {
		t.Errorf("撞名顺延 = %q，想要 newKey3", got)
	}
	if got := uniqueJSONKey(tree, "other"); got != "other" {
		t.Errorf("不撞名应当原样 = %q", got)
	}
}

func TestJSONKeyPath(t *testing.T) {
	tree, err := parseJSONTree(`{"build":{"target":"windows"},"list":[{"x":1}]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	cases := map[string]string{
		"":      "$",
		"0":     "$.build",
		"0.0":   "$.build.target",
		"1":     "$.list",
		"1.0":   "$.list[0]",
		"1.0.0": "$.list[0].x",
	}
	for path, want := range cases {
		if got := jsonKeyPath(tree, path); got != want {
			t.Errorf("路径 %q = %q，想要 %q", path, got, want)
		}
	}
}

// 「复制值」：容器给完整 JSON，标量给原文本。
func TestJSONClipText(t *testing.T) {
	tree, err := parseJSONTree(`{"s":"hi","n":[1,2]}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got := jsonClipText(tree.children[0]); got != "hi" {
		t.Errorf("字符串应当复制原文，得到 %q", got)
	}
	if got := jsonClipText(tree.children[1]); !strings.Contains(got, "[") || !strings.Contains(got, "2") {
		t.Errorf("数组应当复制完整 JSON，得到 %q", got)
	}
}

// 新增成员：键名自动避撞、立刻回写左侧、父节点展开。
func TestJSONAddChild(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"build":{"target":"windows"}}`
	f.syncJSON()
	st.collapsed = map[string]bool{"0": true}
	f.syncJSON()

	build := jsonNodeAt(st.tree, "0")
	f.jsonAddChild(jsonRow{node: build, path: "0"})

	if len(build.children) != 2 {
		t.Fatalf("新增后子节点 = %d，想要 2", len(build.children))
	}
	if got := build.children[1].key; got != "newKey" {
		t.Errorf("新增键名 = %q，想要 newKey", got)
	}
	if !strings.Contains(st.input, `"newKey": null`) {
		t.Errorf("新增后没回写左侧:\n%s", st.input)
	}
	// 父节点被展开：新行要能看见。
	if st.collapsed["0"] {
		t.Error("新增之后父节点应当展开")
	}
	// 根 + build + target + 新增的 newKey = 4
	if st.stats.nodes() != 4 {
		t.Errorf("统计没跟着更新：%d", st.stats.nodes())
	}
}

// 删除成员/元素；根删不了。
func TestJSONDeleteNode(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"a":1,"b":[10,20]}`
	f.syncJSON()

	arr := jsonNodeAt(st.tree, "1")
	f.jsonDeleteNode(jsonRow{node: arr.children[0], path: "1.0"})
	if len(arr.children) != 1 || arr.children[0].text != "20" {
		t.Fatalf("删元素之后 = %+v", arr.children)
	}
	if strings.Contains(st.input, "10") {
		t.Errorf("删掉的元素还在左侧:\n%s", st.input)
	}

	f.jsonDeleteNode(jsonRow{node: jsonNodeAt(st.tree, "0"), path: "0"})
	if len(st.tree.children) != 1 || st.tree.children[0].key != "b" {
		t.Fatalf("删成员之后 = %+v", st.tree.children)
	}

	// 根没有父节点：调用应当无事发生。
	before := st.input
	f.jsonDeleteNode(jsonRow{node: st.tree, path: ""})
	if st.input != before {
		t.Error("根不该被删掉")
	}
}

// 改键名：左侧跟着变，搜索缓存作废（重新匹配）。
func TestJSONEditKey(t *testing.T) {
	f := newTestFeature(t)
	st := &f.json
	st.input = `{"old":1}`
	f.syncJSON()
	st.query = "old"
	f.syncJSON()
	if len(st.rows) != 2 {
		t.Fatalf("按 old 搜索应当命中，行数 = %d", len(st.rows))
	}

	node := st.tree.children[0]
	node.key = "renamed"
	f.editJSONKey(node)
	if !strings.Contains(st.input, `"renamed": 1`) {
		t.Errorf("改键没回写:\n%s", st.input)
	}
	// 缓存作废后按新键名能搜到。
	f.rebuildJSONRows()
	if len(st.rows) != 0 {
		t.Errorf("旧关键字 old 不该再命中，行数 = %d", len(st.rows))
	}
	st.query = "renamed"
	f.syncJSON()
	if len(st.rows) != 2 {
		t.Errorf("新关键字 renamed 应当命中，行数 = %d", len(st.rows))
	}
}
