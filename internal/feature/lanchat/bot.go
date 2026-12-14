package lanchat

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
)

// botTriggerFreshWindow 是「这条消息还值得回」的时间窗（计划 §6.7 第 2 条）。
//
// 离线同步会一次性回放几十条历史消息：不设窗的话，一次上线就会补答一堆旧话，
// 既烧 token 又像是机器人在自说自话。
const botTriggerFreshWindow = 3 * time.Minute

// botTriggerResult 是触发判定的结果。
type botTriggerResult struct {
	Hit bool
	// Reason 是命中原因（all / mention / keyword:报错），进本机日志与试聊面板。
	// 排查「为什么它没回」时不用猜。
	Reason string
}

// botTriggerSet 把「群级覆盖 + 机器人默认」归一成最终生效的一组触发方式。
//
// 群级覆盖优先（D-35）：同一个机器人放进安静的群和热闹的群，合理规则本来就不同。
func botTriggerSet(bot core.AIBot, override []string) []string {
	if len(override) > 0 {
		return normalizeTriggerList(override)
	}
	return normalizeTriggerList(bot.Triggers)
}

// normalizeTriggerList 只留三种合法触发方式，按固定顺序输出。
//
// 顺序固定是硬要求：判定是「all → mention → keyword」短路，靠 map 迭代会让
// 同一条消息在不同帧得到不同的命中原因。
func normalizeTriggerList(list []string) []string {
	has := map[string]bool{}
	for _, raw := range list {
		switch strings.TrimSpace(raw) {
		case core.BotTriggerAll:
			has[core.BotTriggerAll] = true
		case core.BotTriggerMention:
			has[core.BotTriggerMention] = true
		case core.BotTriggerKeyword:
			has[core.BotTriggerKeyword] = true
		}
	}
	out := make([]string, 0, 3)
	for _, name := range []string{core.BotTriggerAll, core.BotTriggerMention, core.BotTriggerKeyword} {
		if has[name] {
			out = append(out, name)
		}
	}
	return out
}

// botTriggerInput 是一次触发判定需要的全部输入。
//
// 显式传参数而不是让函数读 Feature：这是纯函数，才能在单测里把矩阵跑全
// （三项全组合 × 覆盖/不覆盖 × 自己/机器人/系统/撤销/超时）。
type botTriggerInput struct {
	Bot core.AIBot
	// Override 是群资料里对触发方式的覆盖（`Group.Bots[i].Triggers`）。
	Override []string
	Message  Message
	// Now 是判定时刻，超窗的旧消息不触发。
	Now time.Time
}

// botTriggers 判定一条消息是否该让这个机器人回复。
//
// 判定顺序固定为 all → mention → keyword 并短路；不遍历 map，结果可复现。
func botTriggers(in botTriggerInput) botTriggerResult {
	msg := in.Message
	// 1. 只回群里的文本消息；撤销的消息正文不可信，不回。
	if GroupIDFromConv(msg.ConvID) == "" || msg.Kind != MsgKindText || msg.Revoked {
		return botTriggerResult{}
	}
	if strings.TrimSpace(msg.Text) == "" {
		return botTriggerResult{}
	}
	// 2. 防环：机器人自己的消息不触发（Bot 非空）。
	if msg.Bot != nil {
		return botTriggerResult{}
	}
	// 3. 主人自己的消息**不豁免**：三种触发入口（@ / 关键词 / 每条消息）
	//    对主人同样生效；防环由第 2 条兜住——机器人的回复带 Bot 标记，
	//    不会再触发自己，主人怎么聊都不会成环。
	// 4. 离线回放的旧消息不回。
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	if !msg.TS.IsZero() && now.Sub(msg.TS) > botTriggerFreshWindow {
		return botTriggerResult{}
	}

	triggers := botTriggerSet(in.Bot, in.Override)
	if len(triggers) == 0 {
		return botTriggerResult{}
	}
	for _, trigger := range triggers {
		switch trigger {
		case core.BotTriggerAll:
			// all 覆盖另外两项，直接短路。
			return botTriggerResult{Hit: true, Reason: core.BotTriggerAll}
		case core.BotTriggerMention:
			if botMentioned(msg, in.Bot) {
				return botTriggerResult{Hit: true, Reason: core.BotTriggerMention}
			}
		case core.BotTriggerKeyword:
			if keyword, ok := botKeywordHit(msg.Text, in.Bot.Keywords); ok {
				return botTriggerResult{Hit: true, Reason: core.BotTriggerKeyword + ":" + keyword}
			}
		}
	}
	return botTriggerResult{}
}

// botMentioned 报告消息是否 @ 了这个机器人。
//
// 两条路都要走：
//   - 结构化 Mentions 里带 botID（新版本客户端，最准确）；
//   - 正文里含 `@机器人名`（旧版本客户端没有结构化字段，只能靠文本）。
func botMentioned(msg Message, bot core.AIBot) bool {
	id := strings.TrimSpace(bot.ID)
	if id != "" {
		for _, mention := range msg.Mentions {
			if mention == id {
				return true
			}
		}
	}
	name := strings.TrimSpace(bot.Name)
	if name == "" {
		return false
	}
	hit, _ := textMentionsAny(msg.Text, []string{name}, nil)
	return hit
}

// botKeywordHit 报告正文是否含任一关键词，返回命中的那个。
//
// 忽略大小写的子串匹配（不做正则：正则写错更难自查）。关键词至少 2 字，
// 1 个字的关键词几乎必然误触发，UI 保存时已经拦过，这里再兜一层。
func botKeywordHit(text string, keywords []string) (string, bool) {
	lower := strings.ToLower(text)
	for _, raw := range keywords {
		keyword := strings.TrimSpace(raw)
		if utf8.RuneCountInString(keyword) < 2 {
			continue
		}
		if strings.Contains(lower, strings.ToLower(keyword)) {
			return keyword, true
		}
	}
	return "", false
}

// botRateKey 是限频表的键：同一个机器人在不同群里各算各的。
func botRateKey(groupID, botID string) string { return groupID + "|" + botID }

// botContextMessages 把群聊历史拼成模型要的对话（计划 §6.7「上下文」）。
//
// 规则：
//   - 机器人自己说过的话 → assistant；
//   - 其他人 → user，正文前加「昵称: 」；
//   - 非文本消息 → [图片]/[文件]/[骰子] 占位；
//   - 单条截断 BotContextMsgMaxRunes，总量 BotContextTotalRunes（从旧往新保留）。
func botContextMessages(history []Message, botID string, maxTurns int, label func(Message) string) []aiagent.ChatMessage {
	if maxTurns <= 0 {
		maxTurns = 12
	}
	if len(history) > maxTurns {
		history = history[len(history)-maxTurns:]
	}
	out := make([]aiagent.ChatMessage, 0, len(history))
	for _, msg := range history {
		text := botMessageText(msg)
		if text == "" {
			continue
		}
		if isBotOwnMessage(msg, botID) {
			out = append(out, aiagent.ChatMessage{Role: aiagent.RoleAssistant, Content: text})
			continue
		}
		name := label(msg)
		if name == "" {
			name = "群友"
		}
		out = append(out, aiagent.ChatMessage{Role: aiagent.RoleUser, Content: name + ": " + text})
	}
	return trimContextRunes(out, aiagent.BotContextTotalRunes)
}

// isBotOwnMessage 报告这条消息是不是这个机器人自己发的。
func isBotOwnMessage(msg Message, botID string) bool {
	return msg.Bot != nil && strings.TrimSpace(msg.Bot.ID) == strings.TrimSpace(botID)
}

// botMessageText 把一条消息转成给模型看的文本；非文本消息给占位符。
func botMessageText(msg Message) string {
	if msg.Revoked {
		return "[消息已撤回]"
	}
	var text string
	switch msg.Kind {
	case MsgKindText:
		text = strings.TrimSpace(msg.Text)
	case MsgKindImage:
		text = "[图片]"
	case MsgKindFile:
		name := ""
		if msg.File != nil {
			name = strings.TrimSpace(msg.File.Name)
		}
		if name != "" {
			text = "[文件] " + name
		} else {
			text = "[文件]"
		}
	case MsgKindDice:
		text = "[骰子] " + strings.TrimSpace(msg.Text) + " 点"
	case MsgKindNote:
		text = "[笔记] " + strings.TrimSpace(msg.Text)
	default:
		// 系统提示（某某加入群聊）对模型没有意义，跳过。
		return ""
	}
	return truncateRunes(text, aiagent.BotContextMsgMaxRunes)
}

// trimContextRunes 把总字符数压到上限以内，**从旧的一端裁**。
//
// 从旧往新裁而不是反过来：最近的几句话才决定「现在该回什么」。
func trimContextRunes(messages []aiagent.ChatMessage, limit int) []aiagent.ChatMessage {
	if limit <= 0 {
		return messages
	}
	total := 0
	start := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		total += utf8.RuneCountInString(messages[i].Content)
		if total > limit {
			break
		}
		start = i
	}
	return messages[start:]
}

// truncateRunes 按字符截断（不是字节），避免切在 UTF-8 中间。
func truncateRunes(text string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit]) + "…"
}

// botContextSource 由 Feature 注入：按会话取最近 N 条消息 + 生成显示名。
type botContextSource struct {
	// History 取最近 maxTurns 条消息（含系统消息，由 botContextMessages 过滤）。
	History func(convID string, maxTurns int) []Message
	// Label 给一条消息生成「发送人显示名」。
	Label func(Message) string
}

// BotRunner 是 lanchat 侧用到的机器人运行时能力（由 aiagent.BotRunner 实现）。
//
// 只声明这里真正需要的四个方法：lanchat 不关心工具循环、目录缓存怎么实现，
// 那些都在 aiagent 里；接口窄一点，单测也好造替身。
type BotRunner interface {
	// Take 判定限频并占位；返回 false 表示这次不该回（冷却中/超频/已在生成）。
	Take(key string, cooldownS, perMinute int) bool
	// Done 结束一次生成占位；无论成功失败都必须调。
	Done(key string)
	// Generate 生成一次回复；messages 已经拼好上下文。
	Generate(ctx context.Context, req aiagent.BotGenerateRequest) (aiagent.BotGenerateResult, error)
	// RecordError 记下/清除某个机器人最近一次失败（界面要显示原因）。
	RecordError(botID, text string)
}

// botGenerateFunc 是一次「生成回复」的注入点；返回空串表示没有内容可说。
//
// 抽成函数是为了让 lanchat 的单测可以完全绕开网络：触发矩阵与限频不需要真模型。
type botGenerateFunc func(ctx context.Context, bot core.AIBot, messages []aiagent.ChatMessage) (string, error)

// botReply 组装一次机器人回复的完整流程：上下文 → 生成 → 返回文本。
//
// 限频占位由调用方（chat.go）负责，这里只做「取上下文 + 调模型」。
func botReply(ctx context.Context, bot core.AIBot, convID string, src botContextSource, generate botGenerateFunc) (string, error) {
	var messages []aiagent.ChatMessage
	if src.History != nil {
		turns := bot.ContextTurns
		if turns <= 0 {
			turns = 12
		}
		history := src.History(convID, turns)
		messages = botContextMessages(history, bot.ID, turns, src.Label)
	}
	text, err := generate(ctx, bot, messages)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
}

// ---------- 挂载点 ----------

// maybeReplyAsBots 判断一条刚插入的群消息是否该触发本机的机器人回复。
//
// 可能同时命中多个机器人（各自被 @、或各自的关键词），所以返回的是列表而不是单个。
// 判定与限频都在窗口线程（读群资料、读机器人快照），生成在后台 goroutine，
// 结果再 Post 回窗口线程发送——与「窗口线程不阻塞」的铁律一致（AGENTS §4-5）。
func (f *Feature) maybeReplyAsBots(msg Message) {
	runner := f.deps.BotRunner
	groupID := GroupIDFromConv(msg.ConvID)
	if runner == nil || f.chat == nil || groupID == "" || len(f.deps.Bots()) == 0 {
		return
	}
	group, ok, err := f.chat.Group(groupID)
	if err != nil || !ok || group.Disbanded || len(group.Bots) == 0 {
		return
	}
	// 群资料里的机器人快照是有序切片：判定顺序稳定，日志可复现。
	for _, ref := range group.Bots {
		if ref.Owner != f.ident.NodeID {
			continue // 别人的机器人由别人跑，本机不代劳。
		}
		bot, ok := f.botConfig(ref.ID)
		if !ok || !bot.Enabled {
			continue
		}
		result := botTriggers(botTriggerInput{
			Bot:      bot,
			Override: ref.Triggers,
			Message:  msg,
			Now:      time.Now(),
		})
		if !result.Hit {
			continue
		}
		f.logBot(bot.ID, "命中触发", "reason", result.Reason, "msg", msg.ID)
		f.startBotReply(group, ref, bot, result.Reason)
	}
}

// botConfig 按 ID 取本机机器人配置。
func (f *Feature) botConfig(botID string) (core.AIBot, bool) {
	for _, bot := range f.deps.Bots() {
		if bot.ID == botID {
			return bot, true
		}
	}
	return core.AIBot{}, false
}

// startBotReply 占位限频并在后台生成回复。
func (f *Feature) startBotReply(group Group, ref BotRef, bot core.AIBot, reason string) {
	runner := f.deps.BotRunner
	key := botRateKey(group.ID, bot.ID)
	cooldown := bot.CooldownS
	perMinute := bot.PerMinute
	if !runner.Take(key, cooldown, perMinute) {
		f.logBot(bot.ID, "限频跳过", "group", group.ID, "reason", reason)
		return
	}
	// 占位成功后立刻挂「思考中」气泡：模型生成要几秒到几十秒，
	// 群里不能看起来像「@ 了没反应」。结果回来时统一摘掉。
	f.setBotPending(group, bot)
	if f.botCancel == nil {
		f.botCancel = map[string]context.CancelFunc{}
	}
	if cancel, ok := f.botCancel[key]; ok {
		cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.botCancel[key] = cancel

	convID := GroupConvID(group.ID)
	src := botContextSource{
		History: func(conv string, maxTurns int) []Message {
			if f.chat == nil {
				return nil
			}
			messages, err := f.chat.Messages(conv, maxTurns)
			if err != nil {
				return nil
			}
			return messages
		},
		Label: func(m Message) string { return f.botMessageLabel(m) },
	}
	generate := func(ctx context.Context, b core.AIBot, messages []aiagent.ChatMessage) (string, error) {
		result, err := runner.Generate(ctx, aiagent.BotGenerateRequest{Bot: b, Messages: messages})
		if err != nil {
			return "", err
		}
		return result.Text, nil
	}

	go func() {
		text, err := botReply(ctx, bot, convID, src, generate)
		f.post(func() {
			delete(f.botCancel, key)
			runner.Done(key)
			if err != nil {
				// 不往群里发错误消息（会很吵，且报错可能带本机敏感信息），
				// 而是把「思考中」占位转成本机可见的失败气泡（可手动关掉），
				// 原因同时进机器人 tab 与日志。
				f.logBot(bot.ID, "生成失败", "err", err.Error())
				runner.RecordError(bot.ID, err.Error())
				f.failBotPending(key, err.Error())
				return
			}
			// 成功与空回复在摘占位这条上是同一件事：占位消失，
			// 区别只在要不要把文本发进群。
			f.clearBotPending(key)
			if strings.TrimSpace(text) == "" {
				f.logBot(bot.ID, "空回复已跳过", "group", group.ID)
				return
			}
			f.sendBotMessage(group, bot, text)
		})
	}()
}

// sendBotMessage 以主人身份把机器人回复发进群。
//
// From 用主人 NodeID（引用回复、撤销、H5、同步日志全部照旧可用），
// Bot 只影响展示与触发判断（D-33）。FromNick 写成机器人名，旧客户端也能看懂。
func (f *Feature) sendBotMessage(group Group, bot core.AIBot, text string) {
	if f.chat == nil {
		return
	}
	msg := Message{
		ID:       newMessageID(f.ident.NodeID),
		ConvID:   GroupConvID(group.ID),
		From:     f.ident.NodeID,
		FromNick: bot.Name,
		Kind:     MsgKindText,
		Text:     text,
		TS:       time.Now(),
		State:    MsgStateSent,
		Bot: &BotMeta{
			ID:     bot.ID,
			Name:   bot.Name,
			Avatar: bot.Avatar,
			Owner:  f.ident.NodeID,
		},
	}
	if _, err := f.chat.SaveMessage(msg, false); err != nil {
		f.logBot(bot.ID, "保存回复失败", "err", err.Error())
		return
	}
	if engine := f.currentEngine(); engine != nil {
		engine.SendGroupMessage(msg, group.Members)
	}
	f.logBot(bot.ID, "已回复", "group", group.ID)
	f.reloadChat()
	f.invalidate()
}

// botMessageLabel 给一条历史消息生成「发送人显示名」，用于上下文里的 `昵称: ` 前缀。
//
// 机器人自己的消息由 botContextMessages 单独判成 assistant，这里只管其他人。
func (f *Feature) botMessageLabel(msg Message) string {
	if msg.Bot != nil {
		if name := strings.TrimSpace(msg.Bot.Name); name != "" {
			return name
		}
	}
	if msg.From == f.ident.NodeID {
		if nick := strings.TrimSpace(f.displayNick()); nick != "" {
			return nick
		}
		return f.deps.I18n.T("lanchat.chat.me")
	}
	if name := strings.TrimSpace(msg.FromNick); name != "" {
		return name
	}
	return shortNode(msg.From)
}

// StopBotReplies 取消所有正在生成的机器人回复（关页面/退群时调用）。
func (f *Feature) StopBotReplies() {
	for key, cancel := range f.botCancel {
		cancel()
		delete(f.botCancel, key)
	}
	f.clearAllBotPending()
}

// logBot 记一条机器人相关日志；没有 logger 时静默（测试）。
func (f *Feature) logBot(botID, op string, args ...any) {
	if f.deps.Log == nil {
		return
	}
	fields := append([]any{"feature", "lanchat", "bot", botID, "op", op}, args...)
	f.deps.Log.Info("机器人", fields...)
}
