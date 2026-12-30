package lanchat

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 输入框：值绑在 ui.Field 上而不是 string。
//
// 只有 Field 能给出 Editor，@ 候选要读光标（Caret）并按字节替换「@查询串」；
// 绑 string 的话光标位置在页面私有结构里，业务代码拿不到。
// 下面三个小方法是全包唯一的读写入口，别再直接碰 f.input。

// inputText 返回输入框当前文本。
func (f *Feature) inputText() string {
	return f.input.Text()
}

// setInputText 整体替换输入框文本。
func (f *Feature) setInputText(text string) {
	f.input.SetText(text)
}

// insertInputNewline 在光标处插入一个真换行（Ctrl+Enter 用）。
//
// 框架会把 Primary+Enter 先交给页面快捷键（`ui.Shortcut`），命中后平台就不再
// 自己插换行，所以这里补回来；没有 Editor 时退回追加，至少不吞掉这次按键。
func (f *Feature) insertInputNewline() {
	ed := f.input.GetEditor()
	if ed == nil {
		f.setInputText(f.inputText() + "\n")
		return
	}
	ed.Insert("\n")
}

// ---------- @ 候选 ----------

// mentionAvailable 报告某个会话能不能 @ 人：只有群聊、且成员表已加载。
func (f *Feature) mentionAvailable(convID string) bool {
	if f.chat == nil || convID == "" {
		return false
	}
	group, ok := f.groupForConv(convID)
	return ok && len(group.Members) > 0
}

// memberNick 返回成员的「昵称」——@ 插入正文用的名字。
//
// 备注只有本机认识，@备注 写进正文后：对方端的 @ 高亮匹配的是昵称表、
// 文本兜底匹配的也是「我的昵称」，都落空。所以正文必须写昵称；
// 昵称未知（离线、匿名）时退回展示名，至少不插入空串。
func (f *Feature) memberNick(nodeID string) string {
	if nodeID == f.ident.NodeID {
		return strings.TrimSpace(f.displayNick())
	}
	if peer, ok := f.peerByID(nodeID); ok && !peer.Anonymous {
		if nick := strings.TrimSpace(peer.Nick); nick != "" {
			return nick
		}
	}
	return f.memberLabel(nodeID)
}

// mentionMembersFor 返回某会话的候选：第一行固定是「所有人」，其余是在线优先的成员（不含自己）。
func (f *Feature) mentionMembersFor(convID string) []mentionCandidate {
	if !f.mentionAvailable(convID) {
		return nil
	}
	group, _ := f.groupForConv(convID)
	self := f.ident.NodeID
	out := make([]mentionCandidate, 0, len(group.Members)+1)
	out = append(out, mentionCandidate{
		Name:   f.deps.I18n.T("lanchat.mention.all"),
		All:    true,
		Online: true,
	})
	var members []mentionCandidate
	for _, member := range group.Members {
		if member == self {
			continue
		}
		name := strings.TrimSpace(f.memberLabel(member))
		if name == "" {
			continue
		}
		members = append(members, mentionCandidate{
			NodeID: member,
			Name:   name,
			Nick:   strings.TrimSpace(f.memberNick(member)),
			Online: f.memberOnline(member),
		})
	}
	// 机器人也进候选：@ 它是 P6 触发的主要方式（Mentions 里带 bot ID）。
	for _, bot := range group.Bots {
		if strings.TrimSpace(bot.ID) == "" {
			continue
		}
		members = append(members, mentionCandidate{
			NodeID: bot.ID,
			Name:   strings.TrimSpace(bot.Name),
			Online: true,
		})
	}
	// 在线在前、同状态按名称升序：候选列表每次绘制都会重排，必须稳定。
	sort.SliceStable(members, func(i, j int) bool {
		if members[i].Online != members[j].Online {
			return members[i].Online
		}
		return members[i].Name < members[j].Name
	})
	return append(out, members...)
}

// mentionMatcherFor 返回某个会话的成员名匹配表（切段渲染用）。
//
// 昵称与备注都收进表里：正文里的 @ 写的是昵称，但旧消息/手打 @备注 也要能高亮。
func (f *Feature) mentionMatcherFor(convID string) *mentionMatcher {
	if f.mentionCache == nil {
		f.mentionCache = map[string]*mentionMatcher{}
	}
	if m, ok := f.mentionCache[convID]; ok {
		return m
	}
	var names []string
	if group, ok := f.groupForConv(convID); ok {
		for _, member := range group.Members {
			label := f.memberLabel(member)
			names = append(names, label)
			if nick := f.memberNick(member); nick != label {
				names = append(names, nick)
			}
		}
		// 机器人名字也要能高亮：@小盒 在正文里必须看起来和 @人 一样，
		// 否则「我明明 @ 了它」会因为没有视觉反馈被当成没生效。
		for _, bot := range group.Bots {
			if name := strings.TrimSpace(bot.Name); name != "" {
				names = append(names, name)
			}
		}
	}
	m := newMentionMatcher(names, mentionAllNames)
	f.mentionCache[convID] = m
	return m
}

// myMentionNames 返回「别人 @ 我时可能写下的名字」。
//
// 沿用本机昵称：匿名模式下没有昵称，只能靠结构化 Mentions 字段，文本匹配会落空（可接受降级）。
func (f *Feature) myMentionNames() []string {
	if nick := strings.TrimSpace(f.displayNick()); nick != "" {
		return []string{nick}
	}
	return nil
}

// isMyMentionName 报告某个被 @ 的昵称是不是本机。
func (f *Feature) isMyMentionName(name string) bool {
	for _, mine := range f.myMentionNames() {
		if mine == name {
			return true
		}
	}
	return false
}

// mentionsFor 反查正文里 @ 到的成员（发送时用）：返回节点 ID 与「@所有人」。
//
// convID 显式传入而不是用 activeConv：H5（手机端代发）的会话未必是当前打开的会话。
func (f *Feature) mentionsFor(convID, text string) (ids []string, all bool) {
	if strings.TrimSpace(text) == "" || GroupIDFromConv(convID) == "" {
		return nil, false
	}
	targets := mentionTargets(mentionInsertCandidates(f.mentionMembersFor(convID)), mentionAllNames)
	// 面板选过的人按名字覆盖：同名成员只有面板记录能分辨出是哪一个。
	for name, nodeID := range f.mentionPicked {
		for i := range targets {
			if targets[i].Name == name {
				targets[i].NodeID = nodeID
			}
		}
	}
	return collectMentions(text, f.ident.NodeID, targets)
}

// mentionPanel 计算并画候选浮层。
//
// anchor 是 TextArea 的 Box，只在本次绘制内有效；候选为空或不在 @ 语境时直接关掉。
func (f *Feature) mentionPanel(c ui.C, anchor ui.Box) {
	ed := f.input.GetEditor()
	if ed == nil || !f.mentionAvailable(f.activeConv) {
		f.closeMention()
		return
	}
	text := ed.String()
	if text != f.mentionDismissed {
		f.mentionDismissed = ""
	}
	if text == f.mentionDismissed {
		f.closeMention()
		return
	}
	query, start, end, ok := mentionQuery(text, byteIndex(text, ed.Caret()))
	if !ok {
		f.closeMention()
		return
	}
	rows := rankMentionCandidates(f.mentionMembersFor(f.activeConv), query)
	if len(rows) == 0 {
		f.closeMention()
		return
	}
	// 查询串（或会话）一变就把选中项收回第一行；候选数量变少时也要夹回合法范围。
	queryKey := f.activeConv + "\x00" + query
	if queryKey != f.mentionQueryKey {
		f.mentionQueryKey = queryKey
		f.mentionIndex = 0
	}
	if f.mentionIndex < 0 || f.mentionIndex >= len(rows) {
		f.mentionIndex = 0
	}
	f.mentionRows = rows
	f.mentionStart, f.mentionEnd = start, end
	if !anchor.Valid() {
		f.mentionOpen = false
		return
	}
	wasOpen := f.mentionOpen
	f.mentionOpen = true
	ui.Popover(c, anchor, &f.mentionOpen, ui.PopoverSpec{Width: 240, Align: ui.Start}, func() {
		f.mentionList(c)
	})
	if wasOpen && !f.mentionOpen {
		// 弹层被点外面关掉了：同一份正文不要在这一帧又弹回来。
		f.mentionDismissed = text
		f.mentionIndex = 0
		f.mentionQueryKey = ""
	}
}

// closeMention 关掉候选浮层并清掉选中位置（候选为空/离开 @ 语境时用）。
func (f *Feature) closeMention() {
	f.mentionOpen = false
	f.mentionIndex = 0
	f.mentionQueryKey = ""
}

// moveMention 把选中项在候选里循环移动 delta 行（-1 上一行、+1 下一行）。
func (f *Feature) moveMention(delta int) {
	total := len(f.mentionRows)
	if total == 0 {
		return
	}
	f.mentionIndex = (f.mentionIndex + delta + total) % total
}

// composerKey 接管聊天输入框的行导航键。
//
// TextArea 的 ↑↓ 原本由 Field.Key 按行移动光标；@ 候选浮层开着时把它们借来切换
// 选中候选，其余情况（以及 Home/End/PageUp/PageDown、带修饰键的组合）原样交回
// Field.Key，光标行为不变。
func (f *Feature) composerKey(event gfx.KeyEvent) gfx.EventResult {
	if f.mentionOpen && len(f.mentionRows) > 0 && event.Modifiers == 0 {
		switch event.Key {
		case gfx.KeyUp:
			f.moveMention(-1)
			return gfx.EventResult{Handled: true, Repaint: true}
		case gfx.KeyDown:
			f.moveMention(1)
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	}
	return f.input.Key(event)
}

// mentionList 是候选行：头像/广播图标 + 展示名 + 昵称副行 + 在线状态。
// 展示名是备注优先；备注与昵称不同时把昵称也摆出来，挑人时两个名字都对得上。
func (f *Feature) mentionList(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	for i, target := range f.mentionRows {
		cc := c.KeyInt(7600 + i)
		label := "@" + target.Name
		row := ui.Row(cc).FillWidth().PadX(8).PadY(6).Radius(6).Gap(8).Items(ui.Center).
			Hit(ui.ID(cc), label)
		if i == f.mentionIndex {
			row = row.Background(theme.Secondary)
		} else {
			row = row.Hover(ui.Look{}.Background(theme.Hover))
		}
		clicked := row.Clicked()
		row.Children(func() {
			if target.All {
				ui.Icon(cc, kit.IconNavLanChat).Size(16, 16).Color(theme.Primary)
			} else {
				f.avatarBadge(cc, target.NodeID, target.Name, 20)
			}
			ui.Column(cc).Grow(1).Gap(1).Children(func() {
				ui.Text(cc, target.Name).FontSize(12).Ellipsis()
				if !target.All && target.Nick != "" && target.Nick != target.Name {
					ui.Text(cc, target.Nick).FontSize(9).Muted().Ellipsis()
				}
			})
			switch {
			case target.All:
				ui.Text(cc, i18n.T("lanchat.mention.allHint")).FontSize(9).Muted()
			case !target.Online:
				ui.Text(cc, i18n.T("lanchat.group.offline")).FontSize(9).Muted()
			}
		})
		if clicked {
			f.applyMention(target)
		}
	}
}

// pickMentionAt 处理「候选框开着时按 Enter」：选中第一个候选。
//
// text 是去掉新增换行后的正文，point 是当时光标的字节位置。
func (f *Feature) pickMentionAt(text string, point int) {
	_, start, end, ok := mentionQuery(text, point)
	if !ok || len(f.mentionRows) == 0 {
		// 上一帧的开关还没来得及更新：按普通 Enter 处理，别把这条消息吞掉。
		f.mentionOpen = false
		f.setInputText(text)
		f.sendChat()
		return
	}
	// Enter 在 TextArea 里先把换行写进了编辑器，而 start/end 是按去掉换行的正文算的：
	// 先把正文收回成 text，再替换「@查询串」，否则 applyMention 读到的编辑器文本多一个
	// 换行，替换后尾部会留下一个悬空换行。
	f.setInputText(text)
	f.mentionStart, f.mentionEnd = start, end
	idx := f.mentionIndex
	if idx < 0 || idx >= len(f.mentionRows) {
		idx = 0
	}
	f.applyMention(f.mentionRows[idx])
}

// applyMention 把「@查询串」替换成「@昵称 」，光标落在空格之后。
//
// 正文写昵称而不是备注：正文是跨端协议，备注只有本机认识。
// mentionPicked 记的是「插入名 → 节点」，发送时据此分辨同名成员。
func (f *Feature) applyMention(target mentionCandidate) {
	ed := f.input.GetEditor()
	if ed == nil {
		f.mentionOpen = false
		return
	}
	text := ed.String()
	start, end := f.mentionStart, f.mentionEnd
	if start < 0 || start > end || end > len(text) {
		f.mentionOpen = false
		return
	}
	insert := "@" + target.insertName() + " "
	merged := text[:start] + insert + text[end:]
	f.setInputText(merged)
	if ed = f.input.GetEditor(); ed != nil {
		// MoveTo 要的是 rune 下标，字节位置在这里换算一次。
		ed.MoveTo(utf8.RuneCountInString(merged[:start+len(insert)]), false)
	}
	if target.NodeID != "" {
		if f.mentionPicked == nil {
			f.mentionPicked = map[string]string{}
		}
		f.mentionPicked[target.insertName()] = target.NodeID
	}
	f.mentionOpen = false
	f.mentionIndex = 0
	f.mentionQueryKey = ""
	f.invalidate()
}

// resetMention 清掉候选浮层状态（切会话、发送后调用）。
func (f *Feature) resetMention() {
	f.mentionOpen = false
	f.mentionRows = nil
	f.mentionIndex = 0
	f.mentionQueryKey = ""
}
