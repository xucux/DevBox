package aichat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

func redesignFeature(t *testing.T) (*Feature, *core.Config) {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{
		{
			ID: "p1", Slug: "workbuddy", Name: "WorkBuddy", Type: core.AIProtocolOpenAIChat,
			BaseURL: "https://chat.example.com", KeyRef: "p1", Enabled: true, SortOrder: 0,
			Models: []core.AIModel{
				{ID: "chat-high", Name: "Chat High", Thinking: &core.ModelThinking{
					Type: "enabled", Effort: "high", EffortOptions: []string{"low", "medium", "high"},
				}},
				{ID: "chat-off", Name: "Chat Off", Thinking: &core.ModelThinking{Type: "disabled", Effort: "medium"}},
				{ID: "chat-unsupported", Name: "Chat Plain", Thinking: &core.ModelThinking{Type: "unsupported"}},
				{ID: "chat-undeclared", Name: "Chat Undeclared"},
			},
		},
		{
			ID: "p2", Slug: "anthropic", Name: "Anthropic", Type: core.AIProtocolAnthropic,
			BaseURL: "https://api.anthropic.com", KeyRef: "p2", Enabled: true, SortOrder: 1,
			Models: []core.AIModel{{
				ID: "claude", Name: "Claude", Thinking: &core.ModelThinking{Type: "enabled", Effort: "high"},
			}},
		},
		{
			ID: "p3", Slug: "responses", Name: "Responses", Type: core.AIProtocolOpenAIResponses,
			BaseURL: "https://api.openai.com", KeyRef: "p3", Enabled: true, SortOrder: 2,
			Models: []core.AIModel{{
				ID: "gpt", Name: "GPT", Thinking: &core.ModelThinking{
					Type: "enabled", Effort: "medium", BudgetTokens: 12000, Summary: "concise",
				},
			}},
		},
		{
			ID: "p4", Slug: "disabled", Name: "Disabled", Type: core.AIProtocolOpenAIChat,
			BaseURL: "https://off.example.com", KeyRef: "p4", Enabled: false, SortOrder: 3,
			Models: []core.AIModel{{ID: "hidden-model", Name: "Hidden"}},
		},
	}
	cfg.AIChat = cfg.AIChat.WithDefaults()
	f := New(Deps{I18n: i18n, Cfg: cfg, SaveConfig: func() error { return nil }})
	f.loaded = true
	f.load()
	return f, cfg
}

// 模型选择浮层：只列启用供应商，搜索同时匹配模型名 / ID / 供应商 / 协议。
func TestPickerEntriesFilter(t *testing.T) {
	f, _ := redesignFeature(t)
	all := f.pickerEntries()
	if len(all) != 6 {
		t.Fatalf("应列出 6 个模型（不含停用供应商），实际 %d", len(all))
	}
	for _, entry := range all {
		if entry.provider.ID == "p4" {
			t.Fatal("停用供应商的模型不该出现")
		}
	}
	f.pickerQuery = "claude"
	got := f.pickerEntries()
	if len(got) != 1 || got[0].model.ID != "claude" {
		t.Fatalf("按模型名过滤失败: %+v", got)
	}
	f.pickerQuery = "anthropic"
	if got := f.pickerEntries(); len(got) != 1 || got[0].provider.ID != "p2" {
		t.Fatalf("按供应商名过滤失败: %+v", got)
	}
	f.pickerQuery = "responses gpt"
	if got := f.pickerEntries(); len(got) != 1 || got[0].model.ID != "gpt" {
		t.Fatalf("多关键词过滤失败: %+v", got)
	}
	f.pickerQuery = "nothing-matches"
	if got := f.pickerEntries(); len(got) != 0 {
		t.Fatalf("无匹配应返回空: %+v", got)
	}
}

// 切模型重置思考默认值；三种协议按各自规则解析注入参数。
func TestResolveThinkingMatrix(t *testing.T) {
	f, _ := redesignFeature(t)

	// 1. 默认开启 high：不选手动力度时用模型默认 effort。
	f.providerID, f.modelID = "p1", "chat-high"
	f.syncThinkingDefaults()
	if !f.thinkingOn || f.thinkingEffort != "" {
		t.Fatalf("应默认开启且力度为默认: on=%v effort=%q", f.thinkingOn, f.thinkingEffort)
	}
	p, m, _ := f.selected()
	effort, budget, summary := f.resolveThinking(p, m)
	if effort != "high" || budget != 0 || summary != "" {
		t.Fatalf("Chat 默认解析不对: %q %d %q", effort, budget, summary)
	}
	f.thinkingEffort = "xhigh"
	if effort, _, _ := f.resolveThinking(p, m); effort != "xhigh" {
		t.Fatalf("手动力度应覆盖默认: %q", effort)
	}
	f.thinkingOn = false
	if effort, budget, summary := f.resolveThinking(p, m); effort != "" || budget != 0 || summary != "" {
		t.Fatalf("关闭思考不应注入任何参数: %q %d %q", effort, budget, summary)
	}

	// 2. 默认关闭：sync 后关；手动打开 + 力度仍可解析。
	f.providerID, f.modelID = "p1", "chat-off"
	f.syncThinkingDefaults()
	if f.thinkingOn {
		t.Fatal("disabled 模型默认应关闭")
	}
	f.thinkingOn = true
	p, m, _ = f.selected()
	if effort, _, _ := f.resolveThinking(p, m); effort != "medium" {
		t.Fatalf("disabled 手动开启后应沿用配置的默认力度: %q", effort)
	}

	// 3. unsupported：sync 强制关闭，resolve 永远不注入。
	f.providerID, f.modelID = "p1", "chat-unsupported"
	f.thinkingOn = true
	f.syncThinkingDefaults()
	if f.thinkingOn {
		t.Fatal("unsupported 不应允许开启")
	}
	f.thinkingOn = true // 即使状态被意外打开，resolve 也要拦住
	p, m, _ = f.selected()
	if effort, budget, summary := f.resolveThinking(p, m); effort != "" || budget != 0 || summary != "" {
		t.Fatalf("unsupported 不该注入参数: %q %d %q", effort, budget, summary)
	}

	// 4. 未声明：默认关闭但允许手动开启，选项回退默认列表。
	f.providerID, f.modelID = "p1", "chat-undeclared"
	f.syncThinkingDefaults()
	p, m, _ = f.selected()
	if f.thinkingOn {
		t.Fatal("未声明模型默认应关闭")
	}
	if opts := m.Thinking.Options(); len(opts) != 4 || opts[0] != "low" || opts[3] != "none" {
		t.Fatalf("未声明模型选项应回退默认: %+v", opts)
	}
	f.thinkingOn = true
	if effort, _, _ := f.resolveThinking(p, m); effort != "" {
		t.Fatalf("未声明且未选力度时不应注入 effort: %q", effort)
	}

	// 5. Anthropic：默认预算映射；none 不注入；显式预算优先。
	f.providerID, f.modelID = "p2", "claude"
	f.syncThinkingDefaults()
	p, m, _ = f.selected()
	effort, budget, _ = f.resolveThinking(p, m)
	if effort != "high" || budget != 8192 {
		t.Fatalf("Anthropic 预算映射不对: %q %d", effort, budget)
	}
	f.thinkingEffort = "none"
	if effort, budget, _ := f.resolveThinking(p, m); effort != "" || budget != 0 {
		t.Fatalf("Anthropic 力度 none 不该注入: %q %d", effort, budget)
	}
	f.thinkingEffort = "low"
	m.Thinking.BudgetTokens = 12000
	if _, budget, _ := f.resolveThinking(p, m); budget != 12000 {
		t.Fatalf("显式预算应优先: %d", budget)
	}

	// 6. Responses：effort + summary 透传。
	f.providerID, f.modelID = "p3", "gpt"
	f.syncThinkingDefaults()
	p, m, _ = f.selected()
	effort, _, summary = f.resolveThinking(p, m)
	if effort != "medium" || summary != "concise" {
		t.Fatalf("Responses 解析不对: effort=%q summary=%q", effort, summary)
	}
}

// 思考配置 JSON 校验：合法示例通过，非法输入给出可读错误。
func TestParseThinkingJSON(t *testing.T) {
	if thinking, err := parseThinkingJSON("  "); err != nil || thinking != nil {
		t.Fatalf("空文本应表示未声明: %+v %v", thinking, err)
	}
	thinking, err := parseThinkingJSON(`{"type":"enabled","effort":"xhigh","thinkingEffortOptions":["low","xhigh"],"budgetTokens":512}`)
	if err != nil {
		t.Fatal(err)
	}
	if thinking.Type != "enabled" || thinking.Effort != "xhigh" || thinking.BudgetTokens != 1024 ||
		len(thinking.EffortOptions) != 2 {
		t.Fatalf("解析结果不对: %+v", thinking)
	}
	bad := []string{
		`{"type":"enabled",}`,
		`{"type":"enabled"} extra`,
		`{"type":"auto"}`,
		`{"type":"enabled","unknownField":1}`,
		`{"type":"enabled","summary":"verbose"}`,
		`[]`,
	}
	for _, text := range bad {
		if _, err := parseThinkingJSON(text); err == nil {
			t.Errorf("应拒绝非法 JSON: %s", text)
		}
	}
	if _, err := parseThinkingJSON(`{"type":"unsupported"}`); err != nil {
		t.Fatalf("unsupported 应合法: %v", err)
	}
}

// 模型弹窗的摘要行与供应商模型行徽标。
func TestThinkingSummaryAndBadge(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	summary := summarizeThinkingJSON(`{"type":"enabled","effort":"high","thinkingEffortOptions":["low","high"],"budgetTokens":8192}`, i18n)
	if !strings.Contains(summary, "默认开启") || !strings.Contains(summary, "high") || !strings.Contains(summary, "8192") {
		t.Fatalf("摘要内容不对: %q", summary)
	}
	if empty := summarizeThinkingJSON("", i18n); !strings.Contains(empty, "未声明") {
		t.Fatalf("空配置摘要不对: %q", empty)
	}
	model := core.AIModel{ID: "m", Thinking: &core.ModelThinking{Type: "enabled", Effort: "high"}}
	if badge := thinkingBadge(model, i18n); !strings.Contains(badge, "开启") || !strings.Contains(badge, "high") {
		t.Fatalf("enabled 徽标不对: %q", badge)
	}
	if badge := thinkingBadge(core.AIModel{ID: "m"}, i18n); badge != "" {
		t.Fatalf("未声明不该有徽标: %q", badge)
	}
	if badge := thinkingBadge(core.AIModel{ID: "m", Thinking: &core.ModelThinking{Type: "unsupported"}}, i18n); badge != "不支持思考" {
		t.Fatalf("unsupported 徽标不对: %q", badge)
	}
}

// 示例提示词：三套可选，按 id 填充；未知 id 回落第一套。
func TestBotPromptSamplesFilledByID(t *testing.T) {
	feature, _ := botTestFeature(t)
	feature.fillBotPromptSampleByID("tech-support")
	if !strings.Contains(feature.botForm.SystemPrompt, "排查") {
		t.Fatalf("技术支持示例没填进去: %q", feature.botForm.SystemPrompt)
	}
	feature.fillBotPromptSampleByID("tutor")
	if !strings.Contains(feature.botForm.SystemPrompt, "讲解") {
		t.Fatalf("讲解助教示例没填进去: %q", feature.botForm.SystemPrompt)
	}
	feature.fillBotPromptSampleByID("unknown")
	if feature.botForm.SystemPrompt != aiagent.BotPromptSample() {
		t.Fatal("未知示例应回落第一套（群聊伙伴）")
	}
}

// 用量 / 错误码 / 响应体 / 模型要随会话落盘，重新加载后错误卡与用量仍能还原。
func TestMessageUsageAndErrorRoundTrip(t *testing.T) {
	f, paths := sessionTestFeature(t)
	f.ensureSession()
	f.messages = []Message{
		{ID: "u1", Role: roleUser, Content: "你好"},
		{ID: "a1", Role: roleAssistant, Content: "答案", Reasoning: "想一下",
			Model: "m1", Usage: &aiagent.TokenUsage{PromptTokens: 10, CompletionTokens: 4, TotalTokens: 14}},
		{ID: "a2", Role: roleAssistant, Content: "401 Unauthorized", Error: true,
			ErrorCode: "401", ErrorBody: `{"error":"invalid api key"}`},
	}
	f.persistSession()

	loaded := loadSessions(paths)
	if len(loaded) != 1 || len(loaded[0].Messages) != 3 {
		t.Fatalf("会话未落盘: %+v", loaded)
	}
	okMsg := loaded[0].Messages[1]
	if okMsg.Usage == nil || okMsg.Usage.TotalTokens != 14 || okMsg.Model != "m1" {
		t.Fatalf("用量/模型没落盘: %+v", okMsg)
	}
	errMsg := loaded[0].Messages[2]
	if !errMsg.Error || errMsg.ErrorCode != "401" || errMsg.ErrorBody == "" {
		t.Fatalf("错误信息没落盘: %+v", errMsg)
	}
}

// 聊天页重构后的关键可见元素：总 Token、用量行、错误卡、模型选择浮层。
func TestChatRedesignHeadless(t *testing.T) {
	f, _ := redesignFeature(t)
	f.providerID, f.modelID = "p1", "chat-high"
	f.syncThinkingDefaults()
	f.ensureSession()
	f.messages = []Message{
		{ID: "u1", Role: roleUser, Content: "你好"},
		{ID: "a1", Role: roleAssistant, Content: "你好呀", Model: "chat-high",
			Reasoning: "先礼貌回应",
			Usage:     &aiagent.TokenUsage{PromptTokens: 101, CompletionTokens: 98, TotalTokens: 199}},
		{ID: "a2", Role: roleAssistant, Content: "错误码: 404", Error: true, ErrorCode: "404", ErrorBody: `{"error":"model not found"}`},
	}
	f.resetMessageList()

	session := openChatSession(t, f, 760)
	for _, text := range []string{"总 Token", "199", "输入 101", "调用失败", "404", "Chat High"} {
		if !session.HasText(text) {
			t.Fatalf("聊天页缺少文本：%q", text)
		}
	}
	if session.HasText("温度") {
		t.Fatal("聊天页不该再出现温度输入")
	}

	// 点模型触发器打开浮层：右侧显示思考强度与力度选项。
	if err := session.ClickLabel("Chat High"); err != nil {
		t.Fatalf("点击模型触发器失败: %v", err)
	}
	if err := session.Wait(150 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"思考强度", "开启思考", "默认", "medium", "自定义"} {
		if !session.HasText(text) {
			t.Fatalf("模型浮层缺少文本：%q", text)
		}
	}
}

// 端到端：发送请求走 Responses 协议、注入思考参数、写回用量；失败时写回错误码与响应体。
func TestSendChatEndToEnd(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("路径 = %q", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"output":[
				{"type":"reasoning","summary":[{"type":"summary_text","text":"先想一下"}]},
				{"type":"message","content":[{"type":"output_text","text":"你好呀"}]}
			],
			"usage":{"input_tokens":10,"output_tokens":4,"total_tokens":14}
		}`)
	}))
	defer server.Close()

	f, cfg := redesignFeature(t)
	cfg.AIChat.Providers[2].BaseURL = server.URL
	f.deps.Client = server.Client()
	f.deps.LoadSecret = func(string, string) ([]byte, error) { return []byte("sk-test"), nil }
	f.providerID, f.modelID = "p3", "gpt"
	f.mode = core.AIChatModeHTTP
	f.syncThinkingDefaults()
	f.input = "你好"
	f.sendChat()

	deadline := time.Now().Add(3 * time.Second)
	for f.sending && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if f.sending {
		t.Fatal("发送未在超时内完成")
	}
	reasoning, _ := gotBody["reasoning"].(map[string]any)
	if reasoning["effort"] != "medium" || reasoning["summary"] != "concise" {
		t.Fatalf("请求未按模型配置注入思考参数: %+v", gotBody)
	}
	if _, ok := gotBody["temperature"]; ok {
		t.Fatalf("请求不该再携带 temperature: %+v", gotBody)
	}
	var last Message
	for _, msg := range f.messages {
		if msg.Role == roleAssistant {
			last = msg
		}
	}
	if last.Error || last.Content != "你好呀" || last.Reasoning != "先想一下" || last.Model != "gpt" {
		t.Fatalf("回复写回不对: %+v", last)
	}
	if last.Usage == nil || last.Usage.PromptTokens != 10 || last.Usage.CompletionTokens != 4 || last.Usage.TotalTokens != 14 {
		t.Fatalf("用量写回不对: %+v", last.Usage)
	}

	// 失败路径：401 要写回错误卡字段，不把错误混进正文。
	errServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer errServer.Close()
	// 新建一个 Features（errServer 上已记录一次调用）；沿用同一 Feature 也可以，
	// 但 provider 列表里 p1 指到 errServer，避免污染上面的成功路径配置。
	cfg2 := core.Default()
	cfg2.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "p1", Name: "DeepSeek", Type: core.AIProtocolOpenAIChat,
		BaseURL: errServer.URL, KeyRef: "p1", Enabled: true,
		Models: []core.AIModel{{ID: "m1", Name: "M1"}},
	}}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f2 := New(Deps{I18n: i18n, Cfg: cfg2, SaveConfig: func() error { return nil }, Client: errServer.Client(),
		LoadSecret: func(string, string) ([]byte, error) { return []byte("sk-bad"), nil }})
	f2.loaded = true
	f2.load()
	f2.mode = core.AIChatModeHTTP
	f2.input = "hi"
	f2.sendChat()
	deadline = time.Now().Add(3 * time.Second)
	for f2.sending && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if f2.sending {
		t.Fatal("错误请求未在超时内完成")
	}
	var errMsg Message
	for _, msg := range f2.messages {
		if msg.Role == roleAssistant {
			errMsg = msg
		}
	}
	if !errMsg.Error || errMsg.ErrorCode != "401" || !strings.Contains(errMsg.ErrorBody, "invalid api key") {
		t.Fatalf("错误卡字段不对: %+v", errMsg)
	}
	if strings.Contains(errMsg.Content, `{"error"`) {
		// 正文只是 Humanize 后的简短错误，不重复塞入整段响应体；响应体在 ErrorBody。
		t.Fatalf("正文不该混入原始响应体: %q", errMsg.Content)
	}
}

// 供应商页：三张协议卡片与请求地址预览；模型弹窗的思考 JSON 草稿与校验。
func TestProviderAndModelDialogThinking(t *testing.T) {
	f, cfg := redesignFeature(t)
	f.tab = tabProviders
	f.selID = "p1"
	f.syncForm()

	session := openChatSession(t, f, 1000)
	for _, text := range []string{"OpenAI · Chat", "OpenAI · Responses", "Anthropic · Messages", "请求地址预览", "openai-chat-completion"} {
		if !session.HasText(text) {
			t.Fatalf("供应商页缺少文本：%q", text)
		}
	}
	session.Close()

	// 打开模型弹窗：带出已有的思考配置 JSON。
	f.openModelDialog(0)
	if !strings.Contains(f.modelForm.ThinkingJSON, "thinkingEffortOptions") || !strings.Contains(f.modelForm.ThinkingJSON, "high") {
		t.Fatalf("模型弹窗未回填思考配置: %q", f.modelForm.ThinkingJSON)
	}
	// 非法 JSON：拒绝保存并给出错误提示。
	f.modelForm.ThinkingJSON = `{"type":"enabled",}`
	f.commitModel()
	if f.modelForm.ThinkingErr == "" {
		t.Fatal("非法 JSON 应给出错误提示")
	}
	// 合法 JSON：更新草稿并在保存供应商后落进配置。
	f.modelForm.ThinkingJSON = `{"type":"disabled","effort":"low","thinkingEffortOptions":["low","high"]}`
	f.commitModel()
	if f.modelForm.ThinkingErr != "" {
		t.Fatalf("合法 JSON 不应报错: %s", f.modelForm.ThinkingErr)
	}
	f.saveProvider()
	idx := findProvider(cfg, "p1")
	if idx < 0 {
		t.Fatal("供应商丢失")
	}
	updated := cfg.AIChat.Providers[idx]
	model, ok := findModel(updated, "chat-high")
	if !ok || model.Thinking == nil || model.Thinking.Type != "disabled" || model.Thinking.Effort != "low" ||
		len(model.Thinking.EffortOptions) != 2 {
		t.Fatalf("思考配置未保存: %+v", model.Thinking)
	}
}

// 机器人页：分组卡片、去温度、示例提示词菜单。
func TestBotRedesignHeadless(t *testing.T) {
	f, _ := redesignFeature(t)
	f.tab = tabBots
	f.botSelID = "bot_1"
	f.deps.Cfg.AIChat.Bots = []core.AIBot{{
		ID: "bot_1", Name: "小助手", Avatar: "🤖", Enabled: true,
		ProviderID: "p1", ModelID: "chat-high",
		Triggers: []string{core.BotTriggerMention, core.BotTriggerKeyword},
		Keywords: []string{"报错"},
		ContextTurns: 12, CooldownS: 5, PerMinute: 6, ReplyMaxRunes: 400,
	}}
	f.syncBotForm()

	session := openChatSession(t, f, 1200)
	for _, text := range []string{"基本信息", "模型与思考", "本地试聊", "报错"} {
		if !session.HasText(text) {
			t.Fatalf("机器人页缺少文本：%q", text)
		}
	}
	if session.HasText("温度") {
		t.Fatal("机器人页不该再出现温度字段")
	}
	// 打开示例菜单：三套示例都要列出来。
	if err := session.ClickLabel("填入示例"); err != nil {
		t.Fatalf("点击填入示例失败: %v", err)
	}
	if err := session.Wait(150 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"群聊伙伴", "技术支持", "讲解助教"} {
		if !session.HasText(text) {
			t.Fatalf("示例菜单缺少：%q", text)
		}
	}
}
