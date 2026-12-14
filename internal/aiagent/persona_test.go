package aiagent

import (
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
)

// 系统提示词的拼装顺序：名字 → 角色性格 → 用户提示词 → 长度约束。
func TestBotSystemPromptComposition(t *testing.T) {
	got := BotSystemPrompt(core.AIBot{
		Name:          "小盒",
		Persona:       PersonaSharp,
		SystemPrompt:  "只在被 @ 时回答业务问题。",
		ReplyMaxRunes: 120,
	})
	for _, part := range []string{"小盒", "嘴上不饶人", "业务问题", "120"} {
		if !strings.Contains(got, part) {
			t.Fatalf("系统提示词缺少 %q：\n%s", part, got)
		}
	}
}

// 自定义性格（空 id / 未知 id）不能注入任何片段，只留名字与长度约束。
func TestBotSystemPromptWithoutPersona(t *testing.T) {
	for _, persona := range []string{"", "  ", "not-exist"} {
		got := BotSystemPrompt(core.AIBot{Name: "小盒", Persona: persona, ReplyMaxRunes: 100})
		if strings.Contains(got, "性格：") {
			t.Fatalf("性格 %q 不该注入人设：\n%s", persona, got)
		}
		if !strings.Contains(got, "100") {
			t.Fatalf("长度约束不该丢：\n%s", got)
		}
	}
}

// 每个预置都要有姓名、人设片段，id 不能重复（配置里存的就是 id）。
func TestBotPersonasAreComplete(t *testing.T) {
	list := BotPersonas()
	if len(list) < 4 {
		t.Fatalf("预置太少: %d", len(list))
	}
	seen := map[string]bool{}
	for _, persona := range list {
		if persona.ID == "" || persona.Name == "" || persona.Prompt == "" {
			t.Fatalf("预置不完整: %+v", persona)
		}
		if seen[persona.ID] {
			t.Fatalf("预置 id 重复: %s", persona.ID)
		}
		seen[persona.ID] = true
		if BotPersonaPrompt(persona.ID) != persona.Prompt {
			t.Fatalf("按 id 取不到人设: %s", persona.ID)
		}
	}
}

// 示例提示词要真的「像人」：有群聊场景和边界，而不是一句空话。
func TestBotPromptSampleIsUsable(t *testing.T) {
	sample := BotPromptSample()
	for _, part := range []string{"群聊", "不是客服", "不确定"} {
		if !strings.Contains(sample, part) {
			t.Fatalf("示例提示词缺少 %q：\n%s", part, sample)
		}
	}
}
