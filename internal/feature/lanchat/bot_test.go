package lanchat

import (
	"encoding/json"
	"strings"
	"testing"
)

// 机器人字段是「加在 JSON 里的可选字段」，旧库与旧消息必须原样读得出来。
func TestMessageWithoutBotFieldStillDecodes(t *testing.T) {
	raw := `{"id":"m1","convId":"g:g1","from":"nodeA","kind":"text","text":"你好","state":"received"}`
	var msg Message
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Bot != nil {
		t.Fatalf("旧消息不应长出 Bot 字段: %+v", msg.Bot)
	}
	out, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `"bot"`) {
		t.Fatalf("Bot 为空时不该写进 JSON: %s", out)
	}
}

func TestNormalizeGroupKeepsBots(t *testing.T) {
	group := normalizeGroup(Group{
		ID:      "g1",
		Members: []string{"a", "a", ""},
		Bots: []BotRef{
			{ID: "bot_1", Name: " 小盒 ", Owner: "a", Triggers: []string{"keyword", "bogus", "keyword"}},
			{ID: "bot_1", Name: "重复"},
			{ID: "", Name: "没有标识"},
			{ID: "bot_2", Owner: "a"},
		},
	})
	if len(group.Bots) != 2 {
		t.Fatalf("机器人应去空去重，实际 %+v", group.Bots)
	}
	first := group.Bots[0]
	if first.Name != "小盒" {
		t.Fatalf("名字应去空白，实际 %q", first.Name)
	}
	if len(first.Triggers) != 1 || first.Triggers[0] != "keyword" {
		t.Fatalf("非法触发项应被丢弃，实际 %v", first.Triggers)
	}
	if group.Bots[1].Name == "" {
		t.Fatal("空名字应有兜底显示名")
	}
	if len(group.Members) != 1 {
		t.Fatalf("成员去重不应受机器人影响，实际 %v", group.Members)
	}
	if !group.HasBot("bot_1") || group.HasBot("bot_9") {
		t.Fatal("HasBot 判定不对")
	}
	if bot, ok := group.Bot("bot_2"); !ok || bot.ID != "bot_2" {
		t.Fatalf("Bot 查询不对: %+v %v", bot, ok)
	}
}
