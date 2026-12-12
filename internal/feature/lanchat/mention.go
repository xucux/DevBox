package lanchat

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 群聊 @ 提及的语法：正文里的 "@昵称"（或 "@所有人"）。
//
// 发送端把昵称原样写进正文，另在 Message.Mentions / MentionAll 里记结构化信息：
// 正文保证旧版本客户端照样能读，结构化字段保证「对方给我起了备注」时也能准确提醒。
// 接收端判定顺序是「结构化优先、缺字段才退回文本匹配」。
const (
	// mentionMaxQueryRunes 是候选过滤允许的最大键入长度：再长就不是在挑人。
	mentionMaxQueryRunes = 16
	// mentionListMax 是候选列表最多显示的行数。
	mentionListMax = 8
	// mentionAllToken 是本机 UI 里「@所有人」的默认写法。
	mentionAllToken = "所有人"
)

// mentionAllNames 是「@所有人」的别名表：一端中文一端英文也要能互相提醒。
var mentionAllNames = []string{"所有人", "全体成员", "everyone", "all"}

// mentionCandidate 是一个可以 @ 的对象。
//
// Name 是候选列表的展示名（备注优先），Nick 是要写进正文的昵称——正文是跨端
// 协议，备注只有本机认识，@备注 在对方端既不高亮、文本兜底也匹配不到。
type mentionCandidate struct {
	NodeID string
	Name   string
	Nick   string
	All    bool
	Online bool
}

// insertName 返回这个候选要写进正文的 @ 名字：昵称优先，未知昵称退回展示名。
func (c mentionCandidate) insertName() string {
	if c.Nick != "" {
		return c.Nick
	}
	return c.Name
}

// mentionQuery 返回光标前正在输入的 @ 查询。
//
// 索引全是**字节**下标（正文切片用），而 Viva 的 Editor.Caret 是 **rune** 下标，
// 调用方必须先用 byteIndex 换算——中文昵称前面有中文时直接混用会切在 UTF-8 中间。
// 只认「行首或空白之后的 @」——邮箱、代码里的 @ 不该弹候选。
func mentionQuery(text string, caret int) (query string, start, end int, ok bool) {
	if caret < 0 || caret > len(text) {
		return "", 0, 0, false
	}
	i := caret
	runes := 0
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		if r == '@' || unicode.IsSpace(r) {
			break
		}
		if runes == mentionMaxQueryRunes {
			return "", 0, 0, false
		}
		runes++
		i -= size
	}
	if i == 0 || text[i-1] != '@' {
		return "", 0, 0, false
	}
	at := i - 1
	if at > 0 {
		prev, _ := utf8.DecodeLastRuneInString(text[:at])
		if !unicode.IsSpace(prev) {
			return "", 0, 0, false
		}
	}
	return text[i:caret], at, caret, true
}

// byteIndex 把 rune 下标换算成字节下标；越界会被夹到文本边界。
func byteIndex(text string, runeAt int) int {
	if runeAt <= 0 {
		return 0
	}
	count := 0
	for i := range text {
		if count == runeAt {
			return i
		}
		count++
	}
	return len(text)
}

// rankMentionCandidates 过滤候选：名称或节点 ID 含查询串（忽略大小写）。
//
// 前缀命中的排前面，其余保持调用方给的原顺序（在线在前、名称升序），再截到 mentionListMax 行。
func rankMentionCandidates(all []mentionCandidate, query string) []mentionCandidate {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]mentionCandidate, 0, len(all))
	for _, c := range all {
		if q == "" {
			out = append(out, c)
			continue
		}
		// 备注与昵称都能命中：候选列表显示的是备注，但用户可能记得的是昵称。
		if strings.Contains(strings.ToLower(c.Name), q) ||
			strings.Contains(strings.ToLower(c.Nick), q) ||
			strings.Contains(strings.ToLower(c.NodeID), q) {
			out = append(out, c)
		}
	}
	if q != "" {
		sort.SliceStable(out, func(i, j int) bool {
			return mentionRank(out[i], q) < mentionRank(out[j], q)
		})
	}
	if len(out) > mentionListMax {
		out = out[:mentionListMax]
	}
	return out
}

// mentionRank 越小越靠前：0 名称前缀、1 名称包含、2 仅节点 ID 命中。
func mentionRank(c mentionCandidate, q string) int {
	name := strings.ToLower(c.Name)
	if strings.HasPrefix(name, q) {
		return 0
	}
	if strings.Contains(name, q) {
		return 1
	}
	return 2
}

// mentionTarget 是一个可匹配的 @ 目标（渲染切段与发送反查共用）。
type mentionTarget struct {
	Runes  []rune
	Name   string
	NodeID string
	All    bool
}

// mentionInsertCandidates 把候选换算成「正文里实际会出现」的名字表：
// 插入的是昵称，所以昵称是主条目；备注名也补一条同节点的条目——
// 用户不点候选、手打 @备注 时同样能反查到节点。
func mentionInsertCandidates(candidates []mentionCandidate) []mentionCandidate {
	out := make([]mentionCandidate, 0, len(candidates)*2)
	for _, c := range candidates {
		name := c.insertName()
		out = append(out, mentionCandidate{NodeID: c.NodeID, Name: name, All: c.All})
		if c.NodeID != "" && c.Name != "" && c.Name != name {
			out = append(out, mentionCandidate{NodeID: c.NodeID, Name: c.Name})
		}
	}
	return out
}

// mentionTargets 把成员与「所有人」别名合成一张表，按名字长度降序——
// 保证「@张三丰」不会被「@张三」先吃掉。
func mentionTargets(members []mentionCandidate, allNames []string) []mentionTarget {
	seen := make(map[string]bool, len(members)+len(allNames))
	out := make([]mentionTarget, 0, len(members)+len(allNames))
	for _, name := range allNames {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, mentionTarget{Runes: []rune(name), Name: name, All: true})
	}
	for _, m := range members {
		if m.Name == "" || seen[m.Name] {
			continue
		}
		seen[m.Name] = true
		out = append(out, mentionTarget{Runes: []rune(m.Name), Name: m.Name, NodeID: m.NodeID, All: m.All})
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Runes) > len(out[j].Runes) })
	return out
}

// collectMentions 从正文里找出被 @ 的成员，返回节点 ID（不含自己）与「@所有人」。
//
// 发送时用：正文是唯一事实来源，候选表由群成员 + 输入面板选过的人合成，
// 所以「同名成员」这种歧义在面板选过人之后也能落到正确节点上。
func collectMentions(text, self string, targets []mentionTarget) (ids []string, all bool) {
	if text == "" || len(targets) == 0 {
		return nil, false
	}
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '@' {
			continue
		}
		if i > 0 && !unicode.IsSpace(runes[i-1]) {
			continue
		}
		if target, ok := matchMentionTarget(targets, runes, i+1); ok {
			if target.All {
				all = true
				continue
			}
			if target.NodeID != "" && target.NodeID != self && !containsString(ids, target.NodeID) {
				ids = append(ids, target.NodeID)
			}
		}
	}
	return ids, all
}

// matchMentionTarget 在 runes[at:] 上尝试最长前缀匹配。
func matchMentionTarget(targets []mentionTarget, runes []rune, at int) (mentionTarget, bool) {
	if at < 0 || at >= len(runes) {
		return mentionTarget{}, false
	}
	for _, t := range targets {
		if hasRunePrefix(runes[at:], t.Runes) {
			return t, true
		}
	}
	return mentionTarget{}, false
}

// hasRunePrefix 报告 runes 是否以 prefix 开头。
func hasRunePrefix(runes, prefix []rune) bool {
	if len(prefix) == 0 || len(runes) < len(prefix) {
		return false
	}
	for i := range prefix {
		if runes[i] != prefix[i] {
			return false
		}
	}
	return true
}

// textMentionsAny 报告正文里是否 @ 了 names 中的任何一个，或 @ 了所有人。
func textMentionsAny(text string, names, allNames []string) (hit, all bool) {
	targets := mentionTargetsFromNames(names, allNames)
	if len(targets) == 0 {
		return false, false
	}
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '@' {
			continue
		}
		if i > 0 && !unicode.IsSpace(runes[i-1]) {
			continue
		}
		if target, ok := matchMentionTarget(targets, runes, i+1); ok {
			return true, target.All
		}
	}
	return false, false
}

// mentionTargetsFromNames 把「我的各种称呼」与「所有人」别名合成匹配表。
func mentionTargetsFromNames(names, allNames []string) []mentionTarget {
	out := make([]mentionTarget, 0, len(names)+len(allNames))
	seen := make(map[string]bool, len(names)+len(allNames))
	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, mentionTarget{Runes: []rune(name), Name: name})
	}
	for _, name := range allNames {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, mentionTarget{Runes: []rune(name), Name: name, All: true})
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Runes) > len(out[j].Runes) })
	return out
}

// messageMentionsMe 报告一条收到的消息是否点了本机。
//
// 结构化字段是权威的：新版本消息只要带了 Mentions/MentionAll，就不再猜文本；
// 旧版本消息（两个字段都没有）才退回按昵称/备注匹配正文。
func messageMentionsMe(msg Message, self string, myNames, allNames []string) bool {
	if msg.MentionAll {
		return true
	}
	if len(msg.Mentions) > 0 {
		return containsString(msg.Mentions, self)
	}
	hit, _ := textMentionsAny(msg.Text, myNames, allNames)
	return hit
}

// mentionMatcher 是渲染用的匹配表：一条消息切段时反复查同一个会话的成员，预先算好。
type mentionMatcher struct {
	targets []mentionTarget
}

// newMentionMatcher 构造匹配表；names 是会话里可见的昵称/备注。
func newMentionMatcher(names []string, allNames []string) *mentionMatcher {
	return &mentionMatcher{targets: mentionTargetsFromNames(names, allNames)}
}

// empty 报告匹配表是否为空（私聊、成员还没加载时都是空）。
func (m *mentionMatcher) empty() bool {
	return m == nil || len(m.targets) == 0
}

// at 在 runes[at:] 上做最长前缀匹配；at 是 '@' 之后的 rune 下标。
func (m *mentionMatcher) at(runes []rune, at int) (mentionTarget, bool) {
	if m.empty() {
		return mentionTarget{}, false
	}
	return matchMentionTarget(m.targets, runes, at)
}
