package aiagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
)

// botSecretService / mcpSecretService 必须与 aichat 侧一致，否则读不到同一个密钥链条目。
//
// 这里断言的是字面值：改任一处都必须同步改另一处，而这条用例是唯一会失败的信号。
// （不能 import aichat：aiagent 是库包，不允许反向依赖 feature。）
func TestBotSecretServicesAreStable(t *testing.T) {
	if botSecretService != "DevBox AIChat" {
		t.Fatalf("供应商密钥服务名变了: %q（必须与 aichat.secretService 一致）", botSecretService)
	}
	if mcpSecretService != "devbox.mcp" {
		t.Fatalf("MCP 密钥服务名变了: %q（必须与 aichat.mcpSecretService 一致）", mcpSecretService)
	}
}

// BotStore 快照：Set 替换、Get 取值、All 不保证顺序但内容完整。
func TestBotStoreSnapshot(t *testing.T) {
	store := NewBotStore()
	store.Set([]core.AIBot{{ID: "bot_1", Name: "小盒"}, {ID: "bot_2", Name: "翻译官"}, {ID: ""}})
	if bot, ok := store.Get("bot_1"); !ok || bot.Name != "小盒" {
		t.Fatalf("Get 不对: %+v/%v", bot, ok)
	}
	// 空 ID 应被丢弃。
	if len(store.All()) != 2 {
		t.Fatalf("空 ID 应被丢弃，实际 %d 条", len(store.All()))
	}
	// 替换后旧值消失。
	store.Set([]core.AIBot{{ID: "bot_3", Name: "新机器人"}})
	if _, ok := store.Get("bot_1"); ok {
		t.Fatal("替换后不该还能取到旧机器人")
	}
}

// 机器人没有配密钥时要给出人话错误，而不是发一个必定 401 的请求。
func TestBotRunnerMissingKey(t *testing.T) {
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "deepseek", Name: "DeepSeek", Type: core.AIProtocolOpenAI,
		BaseURL: "https://api.deepseek.com", KeyRef: "deepseek", Enabled: true,
		Models: []core.AIModel{{ID: "deepseek-chat"}},
	}}
	runner := NewBotRunner(BotRunnerDeps{
		Config: func() *core.Config { return cfg },
		LoadSecret: func(_, _ string) ([]byte, error) {
			return nil, nil // 密钥不存在
		},
	})
	_, err := runner.Generate(context.Background(), BotGenerateRequest{
		Bot: core.AIBot{ID: "bot_1", ProviderID: "p1", ModelID: "deepseek-chat"},
	})
	if err == nil || !strings.Contains(err.Error(), "密钥") {
		t.Fatalf("应提示缺密钥，实际 %v", err)
	}
	if runner.LastError("bot_1") == "" {
		t.Fatal("失败原因应记进运行时（界面要显示）")
	}
}

// 供应商被删/停用时要明确告知，而不是静默不说话。
func TestBotRunnerUnusableProvider(t *testing.T) {
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Name: "DeepSeek", Type: core.AIProtocolOpenAI, Enabled: false,
	}}
	runner := NewBotRunner(BotRunnerDeps{Config: func() *core.Config { return cfg }})
	_, err := runner.Generate(context.Background(), BotGenerateRequest{
		Bot: core.AIBot{ID: "bot_1", ProviderID: "p1"},
	})
	if err == nil || !strings.Contains(err.Error(), "停用") {
		t.Fatalf("应提示供应商停用，实际 %v", err)
	}
	// 供应商 ID 不存在。
	_, err = runner.Generate(context.Background(), BotGenerateRequest{
		Bot: core.AIBot{ID: "bot_1", ProviderID: "gone"},
	})
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("应提示供应商不存在，实际 %v", err)
	}
}

// 端到端：无工具时走单轮，回复正文原样返回，成功要清掉上一次的错误。
func TestBotRunnerSingleTurn(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"是端口被占用了"}}]}`))
	}))
	defer server.Close()

	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Name: "OpenAI", Type: core.AIProtocolOpenAI,
		BaseURL: server.URL, Enabled: true, Models: []core.AIModel{{ID: "gpt-4o-mini"}},
	}}
	runner := NewBotRunner(BotRunnerDeps{
		Config:     func() *core.Config { return cfg },
		LoadSecret: func(_, _ string) ([]byte, error) { return []byte("sk-test"), nil },
	})
	// 先制造一次错误，验证成功后会被清掉。
	runner.RecordError("bot_1", "上一次失败")

	result, err := runner.Generate(context.Background(), BotGenerateRequest{
		Bot: core.AIBot{
			ID: "bot_1", ProviderID: "p1", ModelID: "gpt-4o-mini",
			SystemPrompt: "你是群里的助手", ReplyMaxRunes: 100,
		},
		Messages: []ChatMessage{{Role: RoleUser, Content: "小林: 报错了"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "是端口被占用了" {
		t.Fatalf("回复 = %q", result.Text)
	}
	if result.Rounds != 1 {
		t.Fatalf("无工具时应该只有一轮，实际 %d", result.Rounds)
	}
	if runner.LastError("bot_1") != "" {
		t.Fatal("成功后应清掉上次的错误")
	}
	// 系统提示词要进请求，且带长度约束。
	messages, _ := gotBody["messages"].([]any)
	if len(messages) == 0 {
		t.Fatalf("请求体里没有 messages: %v", gotBody)
	}
	first, _ := messages[0].(map[string]any)
	if first["role"] != "system" {
		t.Fatalf("第一条应是 system，实际 %v", first["role"])
	}
	if content, _ := first["content"].(string); !strings.Contains(content, "100") {
		t.Fatalf("系统提示词应带长度约束，实际 %q", content)
	}
	// 无工具时不该带 tools。
	if _, has := gotBody["tools"]; has {
		t.Fatal("没开工具时不该带 tools")
	}
}

// 机器人侧不传 Confirm：群里没人能点「允许」，必须自动执行。
func TestGenerateBotReplyAutoApprovesTools(t *testing.T) {
	executor := &fakeExecutor{text: "文件里是 hello"}
	set := toolsetFor(t, "s1", "files", "read_file")
	// 用一个假服务器跑一轮：模型要工具 → 执行 → 给出最终文本。
	llm := &fakeLLM{replies: []string{
		`{"choices":[{"message":{"tool_calls":[{"id":"c1","function":{"name":"` + set.Tools[0].Exposed + `","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
		`{"choices":[{"message":{"content":"文件里是 hello"}}]}`,
	}}
	server := llm.server(t)

	result, err := GenerateBotReply(context.Background(), server.Client(), BotReplyRequest{
		Provider:  core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: server.URL},
		Model:     "gpt",
		Toolset:   set,
		Executor:  executor,
		Messages:  []ChatMessage{{Role: RoleUser, Content: "读一下"}},
		MaxRounds: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "文件里是 hello" {
		t.Fatalf("最终文本 = %q", result.Text)
	}
	if len(result.Calls) != 1 || result.Calls[0].Rejected {
		t.Fatalf("工具应被自动执行（不该被拒绝）: %+v", result.Calls)
	}
	if len(executor.calls) != 1 {
		t.Fatalf("执行器应被调用一次，实际 %d", len(executor.calls))
	}
}

// 工具轮数上限在机器人侧被夹到 BotMaxRounds。
func TestGenerateBotReplyClampsRounds(t *testing.T) {
	// MaxRounds 传 99，内部应夹到 3；这里用一个总是要工具的模型验证「最终会停」。
	executor := &fakeExecutor{text: "ok"}
	set := toolsetFor(t, "s1", "files", "read_file")
	reply := `{"choices":[{"message":{"tool_calls":[{"id":"c1","function":{"name":"` + set.Tools[0].Exposed + `","arguments":"{}"}}]}}]}`
	llm := &fakeLLM{replies: []string{reply, reply, reply, reply, reply}}
	server := llm.server(t)

	result, err := GenerateBotReply(context.Background(), server.Client(), BotReplyRequest{
		Provider:  core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: server.URL},
		Model:     "gpt",
		Toolset:   set,
		Executor:  executor,
		MaxRounds: 99,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Exceeded {
		t.Fatal("反复要工具时应该因轮数上限而停")
	}
	if len(result.Calls) > BotMaxRounds {
		t.Fatalf("工具调用次数应 ≤ %d，实际 %d", BotMaxRounds, len(result.Calls))
	}
}

// 预算常量：机器人侧比聊天侧小（群里一次工具调用刷出 64 KB 会把上下文顶爆）。
func TestBotBudgetsAreSmaller(t *testing.T) {
	if BotMaxRounds > DefaultMaxRounds {
		t.Fatalf("机器人轮数上限不该超过聊天侧: %d > %d", BotMaxRounds, DefaultMaxRounds)
	}
	if BotToolResultMax > DefaultToolResultMax {
		t.Fatalf("机器人工具结果上限不该超过聊天侧: %d > %d", BotToolResultMax, DefaultToolResultMax)
	}
	if BotContextMsgMaxRunes <= 0 || BotContextTotalRunes <= BotContextMsgMaxRunes {
		t.Fatalf("上下文预算不合理: 单条 %d / 总量 %d", BotContextMsgMaxRunes, BotContextTotalRunes)
	}
	_ = time.Second
}
