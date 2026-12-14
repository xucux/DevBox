package lanchat

import (
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
)

// botMsg 造一条群消息，默认是「别人刚发的文本」。
func botMsg(text string) Message {
	return Message{
		ID: "m1", ConvID: GroupConvID("g1"), From: "peer-a", FromNick: "小林",
		Kind: MsgKindText, Text: text, TS: time.Now(), State: MsgStateReceive,
	}
}

// triggerBot 造一个只勾了指定触发项的机器人。
func triggerBot(triggers ...string) core.AIBot {
	return core.AIBot{
		ID: "bot_1", Name: "小盒", Enabled: true,
		Triggers: triggers, Keywords: []string{"报错", "帮助"},
		ContextTurns: 12, CooldownS: 5, PerMinute: 6, ReplyMaxRunes: 400,
	}
}

// 触发矩阵：三项全组合 × 覆盖/不覆盖 × 消息类型。
//
// 这是 P6 最核心的一条用例：判定错了的表现是「群里突然刷屏」或「@ 了没反应」，
// 两者都比崩溃更难排查。
func TestBotTriggersMatrix(t *testing.T) {
	cases := []struct {
		name     string
		triggers []string
		override []string
		msg      Message
		want     bool
		reason   string
	}{
		// all：任何文本消息都回。
		{"all 普通消息", []string{core.BotTriggerAll}, nil, botMsg("随便聊聊"), true, core.BotTriggerAll},
		{"all 含关键词", []string{core.BotTriggerAll}, nil, botMsg("这里报错了"), true, core.BotTriggerAll},
		// mention：结构化 Mentions 命中。
		{"mention 结构化", []string{core.BotTriggerMention}, nil,
			func() Message { m := botMsg("@小盒 看下"); m.Mentions = []string{"bot_1"}; return m }(), true, core.BotTriggerMention},
		// mention：旧客户端只有正文，靠文本兜底。
		{"mention 正文兜底", []string{core.BotTriggerMention}, nil, botMsg("@小盒 看下"), true, core.BotTriggerMention},
		{"mention 未命中", []string{core.BotTriggerMention}, nil, botMsg("大家早"), false, ""},
		// keyword：子串匹配。
		{"keyword 命中", []string{core.BotTriggerKeyword}, nil, botMsg("这里报错了"), true, core.BotTriggerKeyword + ":报错"},
		{"keyword 未命中", []string{core.BotTriggerKeyword}, nil, botMsg("大家早"), false, ""},
		// 组合：并集（命中任意一项即回）。
		{"mention+keyword 命中关键词", []string{core.BotTriggerMention, core.BotTriggerKeyword}, nil, botMsg("求帮助"), true, core.BotTriggerKeyword + ":帮助"},
		{"mention+keyword 命中@", []string{core.BotTriggerMention, core.BotTriggerKeyword}, nil, botMsg("@小盒 在吗"), true, core.BotTriggerMention},
		{"mention+keyword 都不中", []string{core.BotTriggerMention, core.BotTriggerKeyword}, nil, botMsg("大家早"), false, ""},
		// 群级覆盖优先于机器人默认。
		{"覆盖为 all", []string{core.BotTriggerMention}, []string{core.BotTriggerAll}, botMsg("大家早"), true, core.BotTriggerAll},
		{"覆盖为 mention 后关键词不生效", []string{core.BotTriggerKeyword}, []string{core.BotTriggerMention}, botMsg("这里报错了"), false, ""},
		// 短路顺序固定：all 优先于 mention。
		{"all 优先于 mention", []string{core.BotTriggerMention, core.BotTriggerAll}, nil, botMsg("@小盒 在吗"), true, core.BotTriggerAll},
		// 不勾任何一项 = 不说话。
		{"不勾任何一项", nil, nil, botMsg("@小盒 在吗"), false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := botTriggers(botTriggerInput{
				Bot:      triggerBot(tc.triggers...),
				Override: tc.override,
				Message:  tc.msg,
				Now:      time.Now(),
			})
			if got.Hit != tc.want {
				t.Fatalf("Hit = %v, want %v (reason %q)", got.Hit, tc.want, got.Reason)
			}
			if tc.want && got.Reason != tc.reason {
				t.Fatalf("Reason = %q, want %q", got.Reason, tc.reason)
			}
		})
	}
}

// 防环与边界：机器人自己、系统消息、撤销、超窗、非文本都不该触发；
// 主人的消息**不豁免**——三种入口（@ / 关键词 / 每条消息）对主人同样生效。
func TestBotTriggersGuards(t *testing.T) {
	self := "self-node"
	all := triggerBot(core.BotTriggerAll)
	base := func() botTriggerInput {
		return botTriggerInput{Bot: all, Message: botMsg("随便聊聊"), Now: time.Now()}
	}

	// 基线：应该触发。
	if got := botTriggers(base()); !got.Hit {
		t.Fatal("基线应该触发")
	}
	// 机器人自己的消息。
	in := base()
	in.Message.Bot = &BotMeta{ID: "bot_1", Name: "小盒"}
	if got := botTriggers(in); got.Hit {
		t.Fatal("机器人自己发的消息不该触发（防环）")
	}
	// 主人自己发的消息：与别人一样走判定，三种入口都生效。
	in = base()
	in.Message.From = self
	if got := botTriggers(in); !got.Hit || got.Reason != core.BotTriggerAll {
		t.Fatalf("主人普通消息在「每条消息都回」下应该触发，实际 %+v", got)
	}
	// 主人显式 @ 了机器人（mention 触发）。
	mention := triggerBot(core.BotTriggerMention)
	in = base()
	in.Bot = mention
	in.Message.From = self
	in.Message.Text = "@小盒 看下"
	in.Message.Mentions = []string{"bot_1"}
	if got := botTriggers(in); !got.Hit || got.Reason != core.BotTriggerMention {
		t.Fatalf("主人显式 @ 机器人应该触发，实际 %+v", got)
	}
	// 主人手打 @昵称（旧客户端没有结构化字段）同样算。
	in = base()
	in.Bot = mention
	in.Message.From = self
	in.Message.Text = "@小盒 看下"
	if got := botTriggers(in); !got.Hit {
		t.Fatal("主人手打 @昵称也应该触发")
	}
	// 主人正文提到关键词（keyword 触发）。
	keyword := triggerBot(core.BotTriggerKeyword)
	in = base()
	in.Bot = keyword
	in.Message.From = self
	in.Message.Text = "这里报错了"
	if got := botTriggers(in); !got.Hit || got.Reason != core.BotTriggerKeyword+":报错" {
		t.Fatalf("主人提到关键词应该触发，实际 %+v", got)
	}
	// 系统消息。
	in = base()
	in.Message.Kind = MsgKindSystem
	if got := botTriggers(in); got.Hit {
		t.Fatal("系统消息不该触发")
	}
	// 已撤销。
	in = base()
	in.Message.Revoked = true
	if got := botTriggers(in); got.Hit {
		t.Fatal("已撤销的消息不该触发")
	}
	// 超窗（离线回放）。
	in = base()
	in.Message.TS = time.Now().Add(-botTriggerFreshWindow - time.Minute)
	if got := botTriggers(in); got.Hit {
		t.Fatal("超过时间窗的旧消息不该触发")
	}
	// 非群会话。
	in = base()
	in.Message.ConvID = DirectConvID(self, "peer-a")
	if got := botTriggers(in); got.Hit {
		t.Fatal("私聊不该触发机器人")
	}
	// 空正文。
	in = base()
	in.Message.Text = "   "
	if got := botTriggers(in); got.Hit {
		t.Fatal("空正文不该触发")
	}
}

// 关键词：忽略大小写、至少 2 字、返回命中的那个。
func TestBotKeywordHit(t *testing.T) {
	if _, ok := botKeywordHit("这里 Error 了", []string{"error"}); !ok {
		t.Fatal("应忽略大小写命中")
	}
	if _, ok := botKeywordHit("这里报错了", []string{"错"}); ok {
		t.Fatal("1 个字的关键词不该生效（几乎必然误触发）")
	}
	hit, ok := botKeywordHit("请帮助我", []string{"报错", "帮助"})
	if !ok || hit != "帮助" {
		t.Fatalf("应返回命中的关键词，得到 %q/%v", hit, ok)
	}
}

// 触发项归一化：去非法、去重、固定顺序（all→mention→keyword）。
func TestNormalizeTriggerList(t *testing.T) {
	got := normalizeTriggerList([]string{"keyword", "bogus", "all", "keyword"})
	want := []string{core.BotTriggerAll, core.BotTriggerKeyword}
	if len(got) != len(want) {
		t.Fatalf("归一化结果 = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("归一化结果 = %v, want %v", got, want)
		}
	}
	if len(normalizeTriggerList(nil)) != 0 {
		t.Fatal("空列表应保持为空（= 不说话）")
	}
}

// 上下文拼装：自己→assistant、他人→user 带昵称前缀、非文本→占位、单条截断。
func TestBotContextMessages(t *testing.T) {
	now := time.Now()
	history := []Message{
		{ID: "1", Kind: MsgKindText, From: "peer-a", FromNick: "小林", Text: "这个报错怎么处理", TS: now},
		{ID: "2", Kind: MsgKindText, From: "self-node", FromNick: "小盒", Text: "改成 38471 就行", TS: now,
			Bot: &BotMeta{ID: "bot_1", Name: "小盒"}},
		{ID: "3", Kind: MsgKindImage, From: "peer-a", FromNick: "小林", TS: now},
		{ID: "4", Kind: MsgKindSystem, From: systemSender, Text: "小林 加入了群聊", TS: now},
		{ID: "5", Kind: MsgKindText, From: "peer-b", FromNick: "阿豆", Text: strings.Repeat("字", 2000), TS: now},
	}
	label := func(m Message) string { return m.FromNick }
	out := botContextMessages(history, "bot_1", 12, label)

	if len(out) != 4 {
		t.Fatalf("应过滤掉系统消息，得到 %d 条: %+v", len(out), out)
	}
	if out[0].Role != aiagent.RoleUser || !strings.HasPrefix(out[0].Content, "小林: ") {
		t.Fatalf("他人消息应为 user 且带昵称前缀: %+v", out[0])
	}
	if out[1].Role != aiagent.RoleAssistant || strings.HasPrefix(out[1].Content, "小盒: ") {
		t.Fatalf("机器人自己的话应为 assistant 且不带前缀: %+v", out[1])
	}
	if out[2].Role != aiagent.RoleUser || out[2].Content != "小林: [图片]" {
		t.Fatalf("图片应为占位: %+v", out[2])
	}
	// 超长单条要被截断（不是原样 2000 字）。
	if n := len([]rune(out[3].Content)); n > aiagent.BotContextMsgMaxRunes+10 {
		t.Fatalf("单条未截断: %d 字", n)
	}
}

// 上下文总量上限：从旧的一端裁，保留最近的对话。
func TestTrimContextRunes(t *testing.T) {
	messages := []aiagent.ChatMessage{
		{Role: aiagent.RoleUser, Content: strings.Repeat("a", 100)},
		{Role: aiagent.RoleUser, Content: strings.Repeat("b", 100)},
		{Role: aiagent.RoleUser, Content: strings.Repeat("c", 100)},
	}
	out := trimContextRunes(messages, 150)
	if len(out) != 1 {
		t.Fatalf("应只保留最后一条，得到 %d 条", len(out))
	}
	if out[0].Content[0] != 'c' {
		t.Fatalf("应保留最近的消息，实际保留了 %q", out[0].Content[:1])
	}
}

// 限频：冷却期内不重复、每分钟上限、同一键在飞时不并发。
func TestBotRateLimiter(t *testing.T) {
	limiter := aiagent.NewBotRateLimiter()
	now := time.Now()

	if !limiter.Take("g1|bot_1", 5, 6, now) {
		t.Fatal("第一次应放行")
	}
	// 在飞时（没调 Done）同一个键不能再来一次。
	if limiter.Take("g1|bot_1", 5, 6, now) {
		t.Fatal("在飞时不该重复放行")
	}
	limiter.Done("g1|bot_1")
	// 冷却期内仍然不放行。
	if limiter.Take("g1|bot_1", 5, 6, now.Add(2*time.Second)) {
		t.Fatal("冷却期内不该放行")
	}
	// 冷却过后放行。
	if !limiter.Take("g1|bot_1", 5, 6, now.Add(6*time.Second)) {
		t.Fatal("冷却过后应放行")
	}
	limiter.Done("g1|bot_1")

	// 每分钟上限：cooldown=0 时只受 perMinute 约束。
	limiter2 := aiagent.NewBotRateLimiter()
	base := time.Now()
	for i := 0; i < 3; i++ {
		if !limiter2.Take("k", 0, 3, base) {
			t.Fatalf("第 %d 次应放行", i+1)
		}
		limiter2.Done("k")
	}
	if limiter2.Take("k", 0, 3, base) {
		t.Fatal("超过每分钟上限应拒绝")
	}
	// 下一分钟恢复。
	if !limiter2.Take("k", 0, 3, base.Add(time.Minute)) {
		t.Fatal("跨分钟后应恢复")
	}
}

// 触发项归一化不能依赖 map 迭代：同一份输入必须得到同一份输出。
func TestBotTriggerSetStable(t *testing.T) {
	bot := triggerBot(core.BotTriggerKeyword, core.BotTriggerMention, core.BotTriggerAll)
	first := botTriggerSet(bot, nil)
	for i := 0; i < 20; i++ {
		next := botTriggerSet(bot, nil)
		if strings.Join(first, ",") != strings.Join(next, ",") {
			t.Fatalf("顺序不稳定: %v vs %v", first, next)
		}
	}
	// 群级覆盖优先。
	override := botTriggerSet(bot, []string{core.BotTriggerMention})
	if len(override) != 1 || override[0] != core.BotTriggerMention {
		t.Fatalf("覆盖没生效: %v", override)
	}
}
