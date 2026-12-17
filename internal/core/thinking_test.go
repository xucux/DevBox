package core

import "testing"

func TestNormalizeAIProtocol(t *testing.T) {
	cases := map[string]string{
		"openai-chat-completion": AIProtocolOpenAIChat,
		"openai":                 AIProtocolOpenAIChat,
		"openai-compatible":      AIProtocolOpenAIChat,
		"azure":                  AIProtocolOpenAIChat,
		"azure-openai":           AIProtocolOpenAIChat,
		"custom":                 AIProtocolOpenAIChat,
		"":                       AIProtocolOpenAIChat,
		"weird-vendor":           AIProtocolOpenAIChat,
		"openai-responses":       AIProtocolOpenAIResponses,
		"responses":              AIProtocolOpenAIResponses,
		"OPENAI-RESPONSES":       AIProtocolOpenAIResponses,
		"anthropic":              AIProtocolAnthropic,
		"claude":                 AIProtocolAnthropic,
	}
	for raw, want := range cases {
		if got := NormalizeAIProtocol(raw); got != want {
			t.Errorf("NormalizeAIProtocol(%q) = %q，期望 %q", raw, got, want)
		}
	}
	if KnownAIProtocol("weird-vendor") || !KnownAIProtocol("openai-responses") || !KnownAIProtocol("openai") {
		t.Fatal("KnownAIProtocol 判定不对")
	}
}

func TestModelThinkingDefaults(t *testing.T) {
	provider := AIProvider{
		ID: "p", Slug: "p", Type: "openai-responses", BaseURL: "https://x",
		Models: []AIModel{
			{ID: "m1", Thinking: &ModelThinking{Type: "ENABLED", Effort: " high ", BudgetTokens: 512,
				EffortOptions: []string{"low", "low", " ", "high"}, Summary: "CONCISE"}},
			{ID: "m2", Thinking: &ModelThinking{Type: "unknown"}},
			{ID: "m3"},
		},
	}.WithDefaults(0)

	if provider.Type != AIProtocolOpenAIResponses {
		t.Fatalf("协议归一不对: %q", provider.Type)
	}
	m1 := provider.Models[0]
	if m1.Thinking == nil || m1.Thinking.Type != "enabled" || m1.Thinking.Effort != "high" {
		t.Fatalf("Thinking 归一不对: %+v", m1.Thinking)
	}
	if m1.Thinking.BudgetTokens != 1024 {
		t.Fatalf("预算低于下限应夹到 1024: %d", m1.Thinking.BudgetTokens)
	}
	if len(m1.Thinking.EffortOptions) != 2 || m1.Thinking.EffortOptions[0] != "low" || m1.Thinking.EffortOptions[1] != "high" {
		t.Fatalf("力度选项去重不对: %+v", m1.Thinking.EffortOptions)
	}
	if m1.Thinking.Summary != "concise" || !m1.Thinking.SupportsThinking() || !m1.Thinking.DefaultEnabled() {
		t.Fatalf("Summary / 开关默认不对: %+v", m1.Thinking)
	}
	if m1.Thinking.DefaultEffort() != "high" {
		t.Fatalf("默认力度不对: %q", m1.Thinking.DefaultEffort())
	}
	m2 := provider.Models[1]
	if m2.Thinking == nil || m2.Thinking.Type != "disabled" {
		t.Fatalf("未知 type 应落到 disabled: %+v", m2.Thinking)
	}
	if m2.Thinking.DefaultEnabled() || m2.Thinking.DefaultEffort() != "" {
		t.Fatal("disabled 不应默认开启")
	}
	m3 := provider.Models[2]
	if m3.Thinking != nil {
		t.Fatal("未配置 thinking 应保持 nil（未声明）")
	}
	// nil 视为未声明但允许手动开；默认选项回退。
	if !m3.Thinking.SupportsThinking() {
		t.Fatal("未声明应允许手动开启")
	}
	if opts := m3.Thinking.Options(); len(opts) != 4 || opts[0] != "low" || opts[3] != "none" {
		t.Fatalf("默认力度选项不对: %+v", opts)
	}
	unsupported := &ModelThinking{Type: "unsupported"}
	if unsupported.SupportsThinking() || unsupported.DefaultEnabled() {
		t.Fatal("unsupported 不应支持思考")
	}
}

func TestAIChatConfigThinkingRoundTrip(t *testing.T) {
	cfg := AIChatConfig{Providers: []AIProvider{{
		ID: "p1", Type: "openai-responses", BaseURL: "https://x",
		Models: []AIModel{{ID: "m1", Thinking: &ModelThinking{Type: "enabled", Effort: "xhigh",
			EffortOptions: []string{"low", "xhigh"}, BudgetTokens: 12000}}},
	}}}.WithDefaults()
	m := cfg.Providers[0].Models[0]
	if m.Thinking == nil || m.Thinking.Effort != "xhigh" || m.Thinking.BudgetTokens != 12000 {
		t.Fatalf("思考配置未保留: %+v", m.Thinking)
	}
}
