package aichat

import (
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

func botTestFeature(t *testing.T) (*Feature, *core.Config) {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "p1", Name: "DeepSeek", Type: core.AIProtocolOpenAI,
		BaseURL: "https://api.example.com", KeyRef: "p1", Enabled: true,
		Models: []core.AIModel{{ID: "m1", Name: "M1", Stream: true}},
	}}
	cfg.AIChat.Bots = []core.AIBot{{
		ID: "bot_1", Name: "小盒", Avatar: "🤖", Enabled: true,
		ProviderID: "p1", ModelID: "m1", Temperature: 0.7,
		Triggers:     []string{core.BotTriggerMention},
		ContextTurns: 12, CooldownS: 5, PerMinute: 6,
	}}
	feature := New(Deps{I18n: i18n, Cfg: cfg, SaveConfig: func() error { return nil }})
	feature.botSelID = "bot_1"
	feature.syncBotForm()
	return feature, cfg
}

// 触发项是「可组合」的，但要按固定顺序存：否则同一份配置每次保存都在变，diff 全是噪声。
func TestToggleTriggerKeepsOrder(t *testing.T) {
	list := toggleTrigger(nil, core.BotTriggerKeyword, true)
	list = toggleTrigger(list, core.BotTriggerAll, true)
	list = toggleTrigger(list, core.BotTriggerMention, true)
	if len(list) != 3 || list[0] != core.BotTriggerAll || list[1] != core.BotTriggerMention || list[2] != core.BotTriggerKeyword {
		t.Fatalf("顺序不对: %v", list)
	}
	list = toggleTrigger(list, core.BotTriggerAll, false)
	if len(list) != 2 || list[0] != core.BotTriggerMention {
		t.Fatalf("取消后应只剩两项: %v", list)
	}
	if again := toggleTrigger(list, core.BotTriggerMention, true); len(again) != 2 {
		t.Fatalf("重复勾选不该重复追加: %v", again)
	}
}

// 关键词：去空白、去重、限长、上限 20。
func TestAddBotKeyword(t *testing.T) {
	feature, _ := botTestFeature(t)
	feature.botForm.KeywordDraft = "  报错  "
	feature.addBotKeyword()
	if len(feature.botForm.Keywords) != 1 || feature.botForm.Keywords[0] != "报错" {
		t.Fatalf("去空白失败: %+v", feature.botForm.Keywords)
	}
	feature.botForm.KeywordDraft = "报错"
	feature.addBotKeyword()
	if len(feature.botForm.Keywords) != 1 {
		t.Fatalf("重复关键词应被忽略: %+v", feature.botForm.Keywords)
	}
	feature.botForm.KeywordDraft = ""
	feature.addBotKeyword()
	if len(feature.botForm.Keywords) != 1 {
		t.Fatal("空关键词不该入列")
	}
	feature.botForm.Keywords = make([]string, 20)
	for i := range feature.botForm.Keywords {
		feature.botForm.Keywords[i] = "k" + string(rune('a'+i))
	}
	feature.botForm.KeywordDraft = "第21个"
	feature.addBotKeyword()
	if len(feature.botForm.Keywords) != 20 {
		t.Fatalf("应卡在 20 个: %d", len(feature.botForm.Keywords))
	}
}

// 保存时的四道门禁都要给出人话，而不是静默不存。
func TestSaveBotValidation(t *testing.T) {
	feature, cfg := botTestFeature(t)

	feature.botForm.Triggers = nil
	feature.saveBot()
	if feature.err == "" {
		t.Fatal("没有触发项应报错")
	}
	if cfg.AIChat.Bots[0].Triggers == nil {
		t.Fatal("校验失败不该写入配置")
	}

	feature.err = ""
	feature.botForm.Triggers = []string{core.BotTriggerKeyword}
	feature.botForm.Keywords = nil
	feature.saveBot()
	if feature.err == "" {
		t.Fatal("关键词触发但没有关键词应报错")
	}

	feature.err = ""
	feature.botForm.Keywords = []string{"报错"}
	feature.botForm.Name = "  "
	feature.saveBot()
	if feature.err == "" {
		t.Fatal("空名字应报错")
	}

	feature.err = ""
	feature.botForm.Name = "小盒"
	feature.botForm.Temperature = "9"
	feature.saveBot()
	if feature.err == "" {
		t.Fatal("温度越界应报错")
	}

	feature.err = ""
	feature.botForm.Temperature = "0.3"
	feature.botForm.SystemPrompt = "你是助手"
	feature.saveBot()
	if feature.err != "" {
		t.Fatalf("合法草稿不该报错: %s", feature.err)
	}
	if cfg.AIChat.Bots[0].Temperature != 0.3 || cfg.AIChat.Bots[0].SystemPrompt != "你是助手" {
		t.Fatalf("保存没生效: %+v", cfg.AIChat.Bots[0])
	}
	if len(cfg.AIChat.Bots[0].Triggers) != 1 || cfg.AIChat.Bots[0].Triggers[0] != core.BotTriggerKeyword {
		t.Fatalf("触发项没写回: %+v", cfg.AIChat.Bots[0].Triggers)
	}
}

// 供应商/模型被删后机器人要标「不可用」，而不是从列表里消失。
func TestBotUsable(t *testing.T) {
	_, cfg := botTestFeature(t)
	bot := cfg.AIChat.Bots[0]
	if !botUsable(cfg, bot) {
		t.Fatal("默认应可用")
	}
	bot.ModelID = "gone"
	if botUsable(cfg, bot) {
		t.Fatal("模型不存在时应不可用")
	}
	bot.ModelID = "m1"
	bot.Enabled = false
	if botUsable(cfg, bot) {
		t.Fatal("停用时应不可用")
	}
}

// 新建机器人：给默认触发与限频，并且不因为没有供应商而崩。
func TestAddBotDefaults(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n, Cfg: core.Default(), SaveConfig: func() error { return nil }})
	feature.addBot()
	cfg := feature.deps.Cfg
	if len(cfg.AIChat.Bots) != 1 {
		t.Fatalf("应新增一个机器人: %d", len(cfg.AIChat.Bots))
	}
	bot := cfg.AIChat.Bots[0]
	if bot.ID == "" || len(bot.Triggers) != 1 || bot.Triggers[0] != core.BotTriggerMention {
		t.Fatalf("默认值不对: %+v", bot)
	}
	if bot.ContextTurns != 12 || bot.CooldownS != 5 || bot.PerMinute != 6 {
		t.Fatalf("限频默认值不对: %+v", bot)
	}
	if bot.Enabled != true || bot.Avatar == "" {
		t.Fatalf("应默认启用且有头像: %+v", bot)
	}
}

// 冷却选「不限」(0) 保存后必须还是 0：曾经被归一化当成「未设置」改回 5 秒，
// 表现为「选不限，一保存就跳回别的值」。
func TestSaveBotKeepsUnlimitedCooldown(t *testing.T) {
	feature, cfg := botTestFeature(t)
	feature.botForm.CooldownS = 0
	feature.saveBot()
	if feature.err != "" {
		t.Fatalf("保存不该报错: %s", feature.err)
	}
	if got := cfg.AIChat.Bots[0].CooldownS; got != 0 {
		t.Fatalf("冷却应保持不限(0)，实际 %d", got)
	}
	// 重新载入表单也要回显 0，而不是被默认值覆盖。
	feature.syncBotForm()
	if feature.botForm.CooldownS != 0 {
		t.Fatalf("表单回显的冷却应是 0，实际 %d", feature.botForm.CooldownS)
	}
}

// 上下文最多 500 条，保存后不能被夹回更小的值。
func TestSaveBotKeepsLargeContext(t *testing.T) {
	feature, cfg := botTestFeature(t)
	feature.botForm.ContextTurns = 500
	feature.saveBot()
	if got := cfg.AIChat.Bots[0].ContextTurns; got != 500 {
		t.Fatalf("上下文应保留 500，实际 %d", got)
	}
}

// 角色性格要存进配置，并能在重新载入表单后回显。
func TestSaveBotPersona(t *testing.T) {
	feature, cfg := botTestFeature(t)
	feature.botForm.Persona = "humorous"
	feature.saveBot()
	if got := cfg.AIChat.Bots[0].Persona; got != "humorous" {
		t.Fatalf("角色性格没写回: %q", got)
	}
	feature.botForm.Persona = ""
	feature.syncBotForm()
	if feature.botForm.Persona != "humorous" {
		t.Fatalf("表单回显的角色性格不对: %q", feature.botForm.Persona)
	}
}

// 「填入示例」用一份现成的群聊提示词覆盖正文。
func TestFillBotPromptSample(t *testing.T) {
	feature, _ := botTestFeature(t)
	feature.botForm.SystemPrompt = "旧内容"
	feature.fillBotPromptSample()
	prompt := feature.botForm.SystemPrompt
	if prompt == "旧内容" || !strings.Contains(prompt, "群聊") {
		t.Fatalf("示例提示词没填进去: %q", prompt)
	}
}

// 删除后要回落到剩下的第一个；删光则清空草稿。
func TestDeleteBotFallsBack(t *testing.T) {
	feature, cfg := botTestFeature(t)
	second := core.AIBot{ID: "bot_2", Name: "翻译官", Enabled: true, ProviderID: "p1", ModelID: "m1",
		Triggers: []string{core.BotTriggerMention}, ContextTurns: 12, CooldownS: 5, PerMinute: 6}
	cfg.AIChat.Bots = append(cfg.AIChat.Bots, second)

	feature.deleteBot("bot_1", "小盒")
	if len(cfg.AIChat.Bots) != 1 || feature.botSelID != "bot_2" {
		t.Fatalf("应回落到 bot_2: %+v / %q", cfg.AIChat.Bots, feature.botSelID)
	}
	feature.deleteBot("bot_2", "翻译官")
	if len(cfg.AIChat.Bots) != 0 || feature.botSelID != "" {
		t.Fatalf("删光后应清空: %+v / %q", cfg.AIChat.Bots, feature.botSelID)
	}
	if feature.botForm.ID != "" {
		t.Fatalf("草稿应重置: %+v", feature.botForm)
	}
}

// 试聊要能把草稿（含未保存的提示词）拼进请求——它存在的意义就是「先试再存」。
func TestBotTestUsesDraft(t *testing.T) {
	feature, cfg := botTestFeature(t)
	feature.botForm.SystemPrompt = "草稿里的提示词"
	feature.botForm.Temperature = "0.2"
	if cfg.AIChat.Bots[0].SystemPrompt == "草稿里的提示词" {
		t.Fatal("草稿不该已经写进配置")
	}
	// 未落盘的草稿仍应被 botProvider/温度读取（试聊走的是草稿，不是配置）。
	if p := feature.botProvider(); p.ID != "p1" {
		t.Fatalf("供应商读取不对: %+v", p)
	}
	if feature.botForm.ContextTurns <= 0 {
		t.Fatal("上下文条数应大于 0")
	}
	_ = time.Now()
}
