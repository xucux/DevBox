package aiagent

import (
	"strings"
	"testing"
)

// 「填入示例」至少有三套风格不同的模板，id 唯一且都能按 id 取到。
func TestBotPromptSamples(t *testing.T) {
	samples := BotPromptSamples()
	if len(samples) < 3 {
		t.Fatalf("示例提示词至少三套，实际 %d", len(samples))
	}
	seenID := map[string]bool{}
	seenPrompt := map[string]bool{}
	for _, sample := range samples {
		if strings.TrimSpace(sample.ID) == "" || strings.TrimSpace(sample.Name) == "" || strings.TrimSpace(sample.Prompt) == "" {
			t.Fatalf("示例字段不能为空: %+v", sample)
		}
		if seenID[sample.ID] {
			t.Fatalf("示例 id 重复: %q", sample.ID)
		}
		if seenPrompt[sample.Prompt] {
			t.Fatalf("示例内容重复: %q", sample.ID)
		}
		seenID[sample.ID] = true
		seenPrompt[sample.Prompt] = true
		got := BotPromptSampleByID(sample.ID)
		if got.ID != sample.ID || got.Prompt != sample.Prompt {
			t.Fatalf("按 id 取示例不对: %+v", got)
		}
	}
	if got := BotPromptSampleByID("not-exist"); got.ID != samples[0].ID {
		t.Fatalf("未知 id 应回落第一套: %+v", got)
	}
	if BotPromptSample() != samples[0].Prompt {
		t.Fatal("BotPromptSample 应等于第一套示例")
	}
	// 三套分别覆盖群聊、排错、讲解三种场景。
	joined := samples[0].Prompt + samples[1].Prompt + samples[2].Prompt
	for _, keyword := range []string{"群聊", "排查", "讲解"} {
		if !strings.Contains(joined, keyword) {
			t.Fatalf("示例缺少场景关键词 %q", keyword)
		}
	}
}
