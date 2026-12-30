package lanchat

import (
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/kit"
)

func TestMentionQuery(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		caret int
		query string
		start int
		ok    bool
	}{
		{"cursor after at", "hi @", 4, "", 3, true},
		{"typing name", "hi @小", 7, "小", 3, true},
		{"line start", "@小", 4, "小", 0, true},
		{"after newline", "a\n@小", 6, "小", 2, true},
		{"email is not a mention", "a@b", 3, "", 0, false},
		{"mid word", "hi@小", 5, "", 0, false},
		{"space closes the query", "@小 林", 6, "", 0, false},
		{"query too long", "@" + string(make([]rune, mentionMaxQueryRunes+2)), mentionMaxQueryRunes + 3, "", 0, false},
		{"caret out of range", "hi", 99, "", 0, false},
	}
	for _, tc := range cases {
		query, start, end, ok := mentionQuery(tc.text, tc.caret)
		if ok != tc.ok {
			t.Fatalf("%s: ok = %v, want %v", tc.name, ok, tc.ok)
		}
		if !ok {
			continue
		}
		if query != tc.query || start != tc.start {
			t.Fatalf("%s: query=%q start=%d, want %q/%d", tc.name, query, start, tc.query, tc.start)
		}
		if end != tc.caret {
			t.Fatalf("%s: end = %d, want %d", tc.name, end, tc.caret)
		}
	}
}

// 「查询串」和「当前会话成员」一起决定候选：前缀命中的排前面。
func TestRankMentionCandidates(t *testing.T) {
	members := []mentionCandidate{
		{Name: "所有人", All: true},
		{NodeID: "n1", Name: "张三", Online: true},
		{NodeID: "n2", Name: "张三丰", Online: false},
		{NodeID: "n3", Name: "李四", Online: true},
		{NodeID: "n4", Name: "小张", Online: true},
	}
	got := rankMentionCandidates(members, "张")
	if len(got) != 3 {
		t.Fatalf("candidates = %+v", got)
	}
	if got[0].Name != "张三" || got[1].Name != "张三丰" || got[2].Name != "小张" {
		t.Fatalf("order = %q/%q/%q, want 前缀优先", got[0].Name, got[1].Name, got[2].Name)
	}
	// 空查询保持调用方给的顺序（在线在前）。
	all := rankMentionCandidates(members, "")
	if len(all) != len(members) || all[0].Name != "所有人" {
		t.Fatalf("all = %+v", all)
	}
	// 超过 mentionListMax 要截断。
	many := make([]mentionCandidate, 0, 20)
	for i := 0; i < 20; i++ {
		many = append(many, mentionCandidate{Name: "成员", NodeID: "x"})
	}
	if got := rankMentionCandidates(many, ""); len(got) != mentionListMax {
		t.Fatalf("cap = %d, want %d", len(got), mentionListMax)
	}
}

// 名字更长的成员优先：@张三丰 不能被 @张三 抢走。
func TestCollectMentionsLongestMatch(t *testing.T) {
	members := []mentionCandidate{
		{NodeID: "n1", Name: "张三"},
		{NodeID: "n2", Name: "张三丰"},
	}
	targets := mentionTargets(members, mentionAllNames)
	ids, all := collectMentions("@张三丰 帮我看下", "self", targets)
	if all || len(ids) != 1 || ids[0] != "n2" {
		t.Fatalf("mentions = %+v all=%v, want n2", ids, all)
	}
}

func TestCollectMentionsIgnoresSelfAndDedupes(t *testing.T) {
	members := []mentionCandidate{
		{NodeID: "self", Name: "我自己"},
		{NodeID: "n1", Name: "小林"},
	}
	targets := mentionTargets(members, mentionAllNames)
	ids, all := collectMentions("@小林 @小林 @我自己", "self", targets)
	if all || len(ids) != 1 || ids[0] != "n1" {
		t.Fatalf("mentions = %+v all=%v", ids, all)
	}
}

func TestCollectMentionsAll(t *testing.T) {
	targets := mentionTargets([]mentionCandidate{{NodeID: "n1", Name: "小林"}}, mentionAllNames)
	for _, text := range []string{"@所有人 开会", "@全体成员", "@everyone ping", "@all"} {
		ids, all := collectMentions(text, "self", targets)
		if !all || len(ids) != 0 {
			t.Fatalf("%q: ids=%+v all=%v", text, ids, all)
		}
	}
}

// 面板选过的人优先：同名成员只有面板能分辨出是哪一个。
func TestMentionsForPickedOverride(t *testing.T) {
	members := []mentionCandidate{
		{Name: "所有人", All: true},
		{NodeID: "old", Name: "小林"},
	}
	targets := mentionTargets(members, mentionAllNames)
	for i := range targets {
		if targets[i].Name == "小林" {
			targets[i].NodeID = "new"
		}
	}
	ids, _ := collectMentions("@小林", "self", targets)
	if len(ids) != 1 || ids[0] != "new" {
		t.Fatalf("ids = %+v, want new", ids)
	}
}

func TestMessageMentionsMe(t *testing.T) {
	my := []string{"小林"}
	if !messageMentionsMe(Message{Mentions: []string{"me"}}, "me", my, mentionAllNames) {
		t.Fatal("structured mention should hit")
	}
	if messageMentionsMe(Message{Mentions: []string{"other"}}, "me", my, mentionAllNames) {
		t.Fatal("structured mention of someone else must not hit")
	}
	if !messageMentionsMe(Message{MentionAll: true}, "me", my, mentionAllNames) {
		t.Fatal("mention all should hit")
	}
	// 旧客户端没有字段：退回文本匹配。
	if !messageMentionsMe(Message{Text: "hi @小林"}, "me", my, mentionAllNames) {
		t.Fatal("legacy text mention should hit")
	}
	if messageMentionsMe(Message{Text: "hi @别人"}, "me", my, mentionAllNames) {
		t.Fatal("legacy text of someone else must not hit")
	}
	// 结构化字段在，就不许再猜文本（备注名会产生假阳性）。
	if messageMentionsMe(Message{Text: "hi @小林", Mentions: []string{"other"}}, "me", my, mentionAllNames) {
		t.Fatal("structured field must win over text")
	}
}

// 气泡切段：命中名单的 @ 变 segMention，未命中的原样留在文本里。
func TestParseSegmentsWithMentions(t *testing.T) {
	m := newMentionMatcher([]string{"小林", "all"}, mentionAllNames)
	segs := parseSegmentsWithMentions("hi @小林 看这个 [微笑]", m)
	var kinds []segKind
	var texts []string
	for _, seg := range segs {
		kinds = append(kinds, seg.Kind)
		switch seg.Kind {
		case segText:
			texts = append(texts, seg.Text)
		case segMention:
			texts = append(texts, "@"+seg.Name)
		}
	}
	wantKinds := []segKind{segText, segMention, segText, segEmoji}
	if len(kinds) != len(wantKinds) {
		t.Fatalf("kinds = %v, texts = %q", kinds, texts)
	}
	for i := range wantKinds {
		if kinds[i] != wantKinds[i] {
			t.Fatalf("kinds = %v, want %v", kinds, wantKinds)
		}
	}
	if texts[1] != "@小林" {
		t.Fatalf("mention text = %q", texts[1])
	}

	// 未命中名单：保持纯文本单段。
	segs = parseSegmentsWithMentions("@不认识的人 你好", m)
	if len(segs) != 1 || segs[0].Kind != segText {
		t.Fatalf("unknown mention segments = %+v", segs)
	}

	// 私聊（空名单）走快路径。
	segs = parseSegmentsWithMentions("@小林 你好", newMentionMatcher(nil, nil))
	if len(segs) != 1 || segs[0].Kind != segText {
		t.Fatalf("no-name segments = %+v", segs)
	}
}

func TestParseSegmentsMentionAtLineStart(t *testing.T) {
	m := newMentionMatcher([]string{"小林"}, mentionAllNames)
	segs := parseSegmentsWithMentions("@小林", m)
	if len(segs) != 1 || segs[0].Kind != segMention {
		t.Fatalf("segments = %+v", segs)
	}
	if segs[0].Name != "小林" {
		t.Fatalf("name = %q", segs[0].Name)
	}
}

// Enter 与候选的配合：enterSendAt 给出的下标正好是光标位置，mentionQuery 能在那里认出 @。
func TestEnterSendAtFeedsMentionQuery(t *testing.T) {
	before := "hi @小"
	now := before + "\n"
	point, ok := enterSendAt(before, now)
	if !ok || point != len(before) {
		t.Fatalf("enterSendAt = %d/%v, want %d/true", point, ok, len(before))
	}
	query, start, end, ok := mentionQuery(before, point)
	if !ok || query != "小" || start != 3 || end != point {
		t.Fatalf("mentionQuery = %q/%d/%d/%v", query, start, end, ok)
	}
}

// 会话落了「@我」计数：未读一起清，@ 角标也要一起清。
func TestStoreMentionCounts(t *testing.T) {
	store := openTestStore(t, "self")
	convID := GroupConvID("g1")
	msg := Message{
		ID: "m1", ConvID: convID, From: "peer", Kind: MsgKindText,
		Text: "@self 开会", Mentions: []string{"self"}, TS: time.Now(), State: MsgStateReceive,
	}
	if _, err := store.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}
	convs, err := store.Conversations()
	if err != nil || len(convs) != 1 {
		t.Fatalf("conversations = %+v, %v", convs, err)
	}
	if convs[0].Unread != 1 || convs[0].Mentions != 1 {
		t.Fatalf("conversation = %+v, want unread=1 mentions=1", convs[0])
	}

	// 旧客户端：没有结构字段，由页面层补记。
	legacy := Message{
		ID: "m2", ConvID: convID, From: "peer", Kind: MsgKindText,
		Text: "hi @self", TS: time.Now().Add(time.Second), State: MsgStateReceive,
	}
	if _, err := store.SaveMessage(legacy, true); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkMention(convID); err != nil {
		t.Fatal(err)
	}
	convs, _ = store.Conversations()
	if convs[0].Unread != 2 || convs[0].Mentions != 2 {
		t.Fatalf("after legacy = %+v", convs[0])
	}

	// 读掉之后 @ 计数归零，否则角标会一直挂着。
	if _, err := store.MarkReadChanged(convID); err != nil {
		t.Fatal(err)
	}
	convs, _ = store.Conversations()
	if convs[0].Unread != 0 || convs[0].Mentions != 0 {
		t.Fatalf("after read = %+v", convs[0])
	}
	if changed, err := store.MarkReadChanged(convID); err != nil || changed {
		t.Fatalf("second MarkReadChanged = %v/%v, want false", changed, err)
	}
}

// 输入框替换：@查询串 要按字节被换成「@昵称 」，光标落在空格之后。
func TestApplyMentionReplacesQuery(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n})
	f.setInputText("hi @小")
	caret := len("hi @小")
	ed := f.input.GetEditor()
	if ed == nil {
		t.Fatal("input field has no editor")
	}
	ed.MoveTo(caret, false)
	f.mentionStart, f.mentionEnd = len("hi "), caret
	f.applyMention(mentionCandidate{NodeID: "n1", Name: "小林"})

	if got := f.inputText(); got != "hi @小林 " {
		t.Fatalf("text = %q", got)
	}
	// Caret 是 rune 下标（编辑器内部按 rune 记光标），不是字节。
	if got := f.input.GetEditor().Caret(); got != utf8.RuneCountInString("hi @小林 ") {
		t.Fatalf("caret = %d, want %d", got, utf8.RuneCountInString("hi @小林 "))
	}
	if f.mentionPicked["小林"] != "n1" {
		t.Fatalf("picked = %+v", f.mentionPicked)
	}
	if f.mentionOpen {
		t.Fatal("mention panel should close after choosing")
	}
}

// 群聊里按正文反查成员：名字、@所有人、以及不同语言的「所有人」写法。
func TestMentionsForGroupText(t *testing.T) {
	f := newGroupTestFeature(t)
	self := f.ident.NodeID
	alice := "alice-node"
	group := Group{ID: "g1", Name: "项目群", Members: []string{self, alice}}
	if got := f.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: self, Group: group}); got.ID == "" {
		t.Fatal("create group failed")
	}
	f.activeConv = GroupConvID("g1")

	name := f.memberLabel(alice)
	ids, all := f.mentionsFor(f.activeConv, "@"+name+" 看下这个")
	if all || len(ids) != 1 || ids[0] != alice {
		t.Fatalf("mentions = %+v all=%v, want [%s]", ids, all, alice)
	}

	if _, all := f.mentionsFor(f.activeConv, "@"+f.deps.I18n.T("lanchat.mention.all")+" 开会"); !all {
		t.Fatal("@所有人 没有被识别")
	}
	// 群里 @ 人，但会话不在前台（H5 代发）也要能反查到。
	if ids, all := f.mentionsFor(GroupConvID("g1"), "@"+name+" 代发"); all || len(ids) != 1 || ids[0] != alice {
		t.Fatalf("inactive group mentions = %+v all=%v", ids, all)
	}

	// 私聊不产生结构化提及。
	f.activeConv = DirectConvID(self, alice)
	if ids, all := f.mentionsFor(f.activeConv, "@"+name+" 你好"); all || len(ids) != 0 {
		t.Fatalf("direct chat mentions = %+v all=%v", ids, all)
	}
}

// 中文在光标前面时，Caret 的 rune 下标必须换算成字节再判断 @ 位置。
func TestMentionQueryAfterCJK(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n})
	const typed = "很长的中文 @小"
	f.setInputText(typed)
	ed := f.input.GetEditor()
	ed.MoveTo(utf8.RuneCountInString(typed), false)

	text := ed.String()
	query, start, end, ok := mentionQuery(text, byteIndex(text, ed.Caret()))
	if !ok {
		t.Fatal("mention query not found")
	}
	if query != "小" || text[start:end] != "@小" {
		t.Fatalf("query=%q slice=%q", query, text[start:end])
	}
	if start != len("很长的中文 ") {
		t.Fatalf("start = %d, want %d", start, len("很长的中文 "))
	}
}

// 候选框开着时按 Enter 是「选人」：正文被替换成完整提及，且不发送消息。
func TestPickMentionAtChoosesInsteadOfSending(t *testing.T) {
	f := newGroupTestFeature(t)
	self := f.ident.NodeID
	alice := "alice-node"
	group := Group{ID: "g1", Name: "项目群", Members: []string{self, alice}}
	if got := f.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: self, Group: group}); got.ID == "" {
		t.Fatal("create group failed")
	}
	f.activeConv = GroupConvID("g1")

	f.setInputText("@")
	if ed := f.input.GetEditor(); ed != nil {
		ed.MoveTo(1, false)
	}
	f.mentionRows = rankMentionCandidates(f.mentionMembersFor(f.activeConv), "")
	if len(f.mentionRows) == 0 {
		t.Fatal("no candidates")
	}
	f.mentionOpen = true
	f.pickMentionAt("@", 1)

	want := "@" + f.mentionRows[0].Name + " "
	if got := f.inputText(); got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if f.mentionOpen {
		t.Fatal("选完人浮层应该关掉")
	}
}

// TestMentionInsertsNickNotAlias 验证 @ 的名字语义：
// 成员备注「老王」、昵称「阿旺」——候选显示备注，正文插入昵称；
// 发送反查 @昵称 与 @备注 都能落到同一个节点；渲染匹配表两个名字都高亮。
func TestMentionInsertsNickNotAlias(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n})
	f.ident = Identity{NodeID: "self"}
	f.cfg = DefaultConfig()
	f.cfg.Enabled = false
	f.cfg.Aliases = map[string]string{"wang-node": "老王"}

	// 引擎未启动时 peer 快照为空：memberNick 回退到展示名（备注），
	// 至少保证插入的名字非空。
	if got := f.memberNick("wang-node"); got != f.memberLabel("wang-node") {
		t.Fatalf("memberNick fallback = %q, want %q", got, f.memberLabel("wang-node"))
	}

	wang := mentionCandidate{NodeID: "wang-node", Name: "老王", Nick: "阿旺"}
	if inserted := wang.insertName(); inserted != "阿旺" {
		t.Fatalf("insertName = %q, want 阿旺", inserted)
	}

	// 发送反查表：昵称是主条目，备注补一条同节点条目。
	targets := mentionTargets(mentionInsertCandidates([]mentionCandidate{wang}), mentionAllNames)
	if ids, _ := collectMentions("hi @阿旺 在吗", "self", targets); len(ids) != 1 || ids[0] != "wang-node" {
		t.Fatalf("mentions by nick = %+v", ids)
	}
	if ids, _ := collectMentions("@老王 收到", "self", targets); len(ids) != 1 || ids[0] != "wang-node" {
		t.Fatalf("mentions by alias = %+v", ids)
	}

	// 渲染匹配表：昵称与备注都要能切段高亮。
	matcher := newMentionMatcher([]string{"老王", "阿旺"}, mentionAllNames)
	if _, ok := matcher.at([]rune("阿旺"), 0); !ok {
		t.Fatal("matcher should hit nick")
	}
	if _, ok := matcher.at([]rune("老王"), 0); !ok {
		t.Fatal("matcher should hit alias")
	}

	// applyMention 插入昵称，picked 按插入名记录节点。
	f.setInputText("hi @")
	f.mentionStart, f.mentionEnd = len("hi "), len("hi @")
	f.applyMention(wang)
	if got := f.inputText(); got != "hi @阿旺 " {
		t.Fatalf("text = %q, want hi @阿旺 ", got)
	}
	if f.mentionPicked["阿旺"] != "wang-node" {
		t.Fatalf("picked = %+v", f.mentionPicked)
	}

	// 候选检索：昵称与备注都要能命中。
	candidates := []mentionCandidate{wang}
	for _, q := range []string{"阿旺", "老王"} {
		if rows := rankMentionCandidates(candidates, q); len(rows) != 1 {
			t.Fatalf("search %q = %+v", q, rows)
		}
	}
}

// @ 候选浮层开着时，方向键 ↑↓ 在候选之间循环移动选中项且不移动光标；Enter 插入选中的那一位。
func TestMentionArrowKeysSelectCandidate(t *testing.T) {
	f, session := openGroupChatPage(t)
	inputLabel := f.deps.I18n.T("lanchat.chat.input")
	if err := session.ClickLabel(inputLabel); err != nil {
		t.Skipf("找不到输入框: %v", err)
	}
	if err := session.Type("hi @"); err != nil {
		t.Fatalf("输入 @: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !f.mentionOpen || len(f.mentionRows) < 2 {
		t.Fatalf("候选浮层未打开或候选不足: open=%v rows=%d", f.mentionOpen, len(f.mentionRows))
	}
	if f.mentionIndex != 0 {
		t.Fatalf("刚打开时选中下标 = %d, want 0", f.mentionIndex)
	}
	caret := f.input.GetEditor().Caret()

	// ↓ 选中第二行，光标不应跟着移动（否则就把方向键「吃掉」变成普通行移动了）。
	if err := session.Driver().Key(gfx.KeyDown, 0); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if f.mentionIndex != 1 {
		t.Fatalf("按 ↓ 后选中下标 = %d, want 1", f.mentionIndex)
	}
	if got := f.input.GetEditor().Caret(); got != caret {
		t.Fatalf("按 ↓ 选人时光标被移动了: %d -> %d", caret, got)
	}

	// ↑ 回到第一行。
	if err := session.Driver().Key(gfx.KeyUp, 0); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if f.mentionIndex != 0 {
		t.Fatalf("按 ↑ 后选中下标 = %d, want 0", f.mentionIndex)
	}

	// ↑ 从第一行循环到最后一行，再按 Enter 应插入这最后一位。
	if err := session.Driver().Key(gfx.KeyUp, 0); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	last := len(f.mentionRows) - 1
	if f.mentionIndex != last {
		t.Fatalf("第一行按 ↑ 应循环到最后一行: index=%d, want %d", f.mentionIndex, last)
	}
	want := "hi @" + f.mentionRows[last].insertName() + " "
	if err := session.Driver().Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if got := f.inputText(); got != want {
		t.Fatalf("Enter 后正文 = %q, want %q", got, want)
	}
	if f.mentionOpen {
		t.Fatal("选完人浮层应关闭")
	}
}

// 候选浮层没开时，↑↓ 仍然是输入框自己的行移动，不能被按键接管改坏。
func TestComposerArrowMovesCaretWithoutMention(t *testing.T) {
	f, session := openGroupChatPage(t)
	if err := session.ClickLabel(f.deps.I18n.T("lanchat.chat.input")); err != nil {
		t.Skipf("找不到输入框: %v", err)
	}
	if err := session.Type("aaa\nbbb"); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	ed := f.input.GetEditor()
	if ed == nil {
		t.Fatal("输入框没有编辑器")
	}
	end := ed.Caret()
	if err := session.Driver().Key(gfx.KeyUp, 0); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if moved := ed.Caret(); moved == end || moved > end {
		t.Fatalf("没有候选浮层时按 ↑ 应把光标移到上一行: %d -> %d", end, moved)
	}
}
