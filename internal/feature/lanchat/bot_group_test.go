package lanchat

import (
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// testI18n 返回中文词典（文案断言用）。
func testI18n(t *testing.T) *kit.I18n {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return i18n
}

// botTestGroup 建一个群并把机器人拉进去（走真实的群 op，权限校验一起过）。
func botTestGroup(t *testing.T, feature *Feature, bots ...BotRef) Group {
	t.Helper()
	owner := feature.ident.NodeID
	group := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner,
		Group: Group{ID: "g1", Name: "项目群", Members: []string{owner, "nodeB"}}})
	if group.ID == "" {
		t.Fatal("建群失败")
	}
	for _, bot := range bots {
		bot.Owner = owner
		group = feature.HandleGroupOp(groupOpMsg{Op: GroupOpInviteBot, Actor: owner,
			Group: Group{ID: "g1", Bots: []BotRef{bot}}})
		if group.ID == "" {
			t.Fatalf("邀请机器人 %s 失败", bot.ID)
		}
	}
	return group
}

// 机器人不是节点：发送人是主人 NodeID，但气泡必须显示机器人名、走「对方」布局。
func TestSenderNamePrefersBot(t *testing.T) {
	feature := newGroupTestFeature(t)
	msg := Message{
		From: feature.ident.NodeID,
		Bot:  &BotMeta{ID: "bot_1", Name: "小盒", Owner: feature.ident.NodeID},
	}
	if name := feature.senderName(msg); name != "小盒" {
		t.Fatalf("机器人消息应显示机器人名，实际 %q", name)
	}
	// 没有 Bot 的自己消息仍然是「我」。
	if name := feature.senderName(Message{From: feature.ident.NodeID}); name == "小盒" || name == "" {
		t.Fatalf("普通自己消息不该走机器人分支: %q", name)
	}
}

// 会话列表预览带机器人名前缀：否则主人的会话看起来像自言自语。
func TestPreviewTextMarksBot(t *testing.T) {
	plain := previewText(Message{Kind: MsgKindText, Text: "文件里是 hello"})
	bot := previewText(Message{Kind: MsgKindText, Text: "文件里是 hello", Bot: &BotMeta{Name: "小盒"}})
	if plain != "文件里是 hello" {
		t.Fatalf("普通预览变了: %q", plain)
	}
	if !strings.HasPrefix(bot, "小盒：") {
		t.Fatalf("机器人预览应带名字: %q", bot)
	}
	// 超长仍要截断（前缀算在内）。
	long := previewText(Message{Kind: MsgKindText, Text: strings.Repeat("字", 100), Bot: &BotMeta{Name: "小盒"}})
	if len([]rune(long)) > 61 {
		t.Fatalf("超长预览没截断: %d", len([]rune(long)))
	}
}

// @ 候选要包含群里的机器人，且候选里是 bot ID（P6 靠它判定触发）。
func TestMentionCandidatesIncludeBots(t *testing.T) {
	feature := newGroupTestFeature(t)
	botTestGroup(t, feature, BotRef{ID: "bot_1", Name: "小盒", Avatar: "🤖"})

	candidates := feature.mentionMembersFor(GroupConvID("g1"))
	found := false
	for _, item := range candidates {
		if item.NodeID == "bot_1" {
			found = true
			if item.Name != "小盒" {
				t.Fatalf("机器人候选名字不对: %+v", item)
			}
		}
	}
	if !found {
		t.Fatalf("候选里没有机器人: %+v", candidates)
	}
	// 发送时 @小盒 要能反查成 bot ID。
	ids, _ := feature.mentionsFor(GroupConvID("g1"), "@小盒 帮我看下")
	if len(ids) != 1 || ids[0] != "bot_1" {
		t.Fatalf("@机器人 没反查到 bot ID: %v", ids)
	}
	// 正文里的 @小盒 要和 @人 一样高亮：切段后应有一段是 @ 提及。
	matcher := feature.mentionMatcherFor(GroupConvID("g1"))
	segments := parseSegmentsWithMentions("@小盒 帮我看下", matcher)
	highlighted := false
	for _, seg := range segments {
		if seg.Kind == segMention {
			highlighted = true
		}
	}
	if !highlighted {
		t.Fatalf("机器人名字应被识别为 @ 提及: %+v", segments)
	}
}

// 群级规则覆盖：空 = 跟随默认；有值按固定顺序文案化。
func TestBotRuleText(t *testing.T) {
	i18n := testI18n(t)
	if got := botRuleText(BotRef{}, i18n); !strings.Contains(got, "跟随") {
		t.Fatalf("空覆盖应说明跟随默认: %q", got)
	}
	got := botRuleText(BotRef{Triggers: []string{core.BotTriggerMention, core.BotTriggerKeyword}}, i18n)
	if !strings.Contains(got, "被 @") || !strings.Contains(got, "提到关键词") {
		t.Fatalf("覆盖文案不对: %q", got)
	}
}

// 主节点校验：别人的机器人不能被塞进群，只有主人能改本群规则。
func TestHandleGroupOpBotPermissions(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner,
		Group: Group{ID: "g1", Name: "群", Members: []string{owner, "nodeB"}}}); got.ID == "" {
		t.Fatal("建群失败")
	}

	// nodeB 邀请 owner 是 owner 的机器人：op.Actor=nodeB ≠ Owner，必须被拒。
	op := groupOpMsg{
		Op:    GroupOpInviteBot,
		Actor: "nodeB",
		Group: Group{ID: "g1", Bots: []BotRef{{ID: "bot_1", Name: "小盒", Owner: owner}}},
	}
	if group := feature.HandleGroupOp(op); group.ID != "" {
		t.Fatalf("非创建者不该能邀请: %+v", group.Bots)
	}
	// 创建者自己邀请：通过。
	op.Actor = owner
	group := feature.HandleGroupOp(op)
	if len(group.Bots) != 1 || group.Bots[0].ID != "bot_1" {
		t.Fatalf("创建者邀请失败: %+v", group.Bots)
	}
	// 非创建者改规则：不生效。
	op = groupOpMsg{
		Op:    GroupOpUpdateBot,
		Actor: "nodeB",
		Group: Group{ID: "g1", Bots: []BotRef{{ID: "bot_1", Triggers: []string{core.BotTriggerAll}}}},
	}
	// 被拒时 HandleGroupOp 返回空群（ID 为空）：调用方据此报「没生效」。
	if group = feature.HandleGroupOp(op); group.ID != "" {
		t.Fatalf("非创建者不该能改规则: %+v", group.Bots)
	}
	// 创建者改：生效。
	op.Actor = owner
	group = feature.HandleGroupOp(op)
	if len(group.Bots[0].Triggers) != 1 || group.Bots[0].Triggers[0] != core.BotTriggerAll {
		t.Fatalf("创建者改规则失败: %+v", group.Bots)
	}
	// 群主（= owner）移除机器人；创建者撤回自己的也走同一条。
	op = groupOpMsg{Op: GroupOpKickBot, Actor: owner, Group: Group{ID: "g1", Bots: []BotRef{{ID: "bot_1"}}}}
	if group := feature.HandleGroupOp(op); len(group.Bots) != 0 {
		t.Fatalf("移除失败: %+v", group.Bots)
	}
}

// 机器人拉群/移除必须幂等：发起方会先把乐观改动写进本机库，主节点再读到时就
// 已经是「已经在群里 / 已经不在群里」，不能因此判失败并把界面回滚掉。
func TestBotOpsAreIdempotent(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	botTestGroup(t, feature, BotRef{ID: "bot_1", Name: "小A"})

	again := feature.HandleGroupOp(groupOpMsg{Op: GroupOpInviteBot, Actor: owner,
		Group: Group{ID: "g1", Bots: []BotRef{{ID: "bot_1", Name: "小A"}}}})
	if again.ID == "" {
		t.Fatal("重复邀请应按成功处理（否则界面会回滚掉刚加进去的机器人）")
	}
	if len(again.Bots) != 1 {
		t.Fatalf("重复邀请不该加出第二个: %+v", again.Bots)
	}

	if group := feature.HandleGroupOp(groupOpMsg{Op: GroupOpKickBot, Actor: owner,
		Group: Group{ID: "g1", Bots: []BotRef{{ID: "bot_1"}}}}); group.ID == "" {
		t.Fatal("移除机器人失败")
	}
	if group := feature.HandleGroupOp(groupOpMsg{Op: GroupOpKickBot, Actor: owner,
		Group: Group{ID: "g1", Bots: []BotRef{{ID: "bot_1"}}}}); group.ID == "" {
		t.Fatal("重复移除应按成功处理（乐观删除后主节点看到的就是已移除）")
	}
}

// 机器人消息的 From 是主人：仍然要能撤销（撤销按 From 判定是自己发的）。
func TestBotMessageIsRevocable(t *testing.T) {
	feature := newGroupTestFeature(t)
	msg := Message{
		ID: "m1", ConvID: GroupConvID("g1"), From: feature.ident.NodeID,
		Kind: MsgKindText, Text: "回答", State: MsgStateSent, TS: time.Now(),
		Bot: &BotMeta{ID: "bot_1", Name: "小盒"},
	}
	if !feature.canRevoke(msg) {
		t.Fatal("机器人消息应可撤销（From 是主人自己）")
	}
}
