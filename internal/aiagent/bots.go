package aiagent

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

// 机器人回复的上下文预算（计划 §6.7）。
//
// 单条与总量都设上限：群聊动辄几百条，原样塞进去会直接顶爆窗口，
// 而模型对「被截断的旧消息」本来也不敏感。
const (
	BotContextMsgMaxRunes = 1000
	BotContextTotalRunes  = 12000
)

// BotStore 是本机机器人的只读快照。
//
// 配置在窗口线程改、回复在后台 goroutine 读，必须过锁；直接读 cfg.AIChat.Bots
// 会在用户保存配置时撞上并发读写（配置切片被整体替换）。
type BotStore struct {
	mu   sync.RWMutex
	bots map[string]core.AIBot
}

// NewBotStore 构造空注册表。
func NewBotStore() *BotStore { return &BotStore{bots: map[string]core.AIBot{}} }

// Set 用一份新清单替换快照。
func (s *BotStore) Set(list []core.AIBot) {
	if s == nil {
		return
	}
	next := make(map[string]core.AIBot, len(list))
	for _, bot := range list {
		if id := strings.TrimSpace(bot.ID); id != "" {
			next[id] = bot
		}
	}
	s.mu.Lock()
	s.bots = next
	s.mu.Unlock()
}

// Get 按 ID 取机器人。
func (s *BotStore) Get(id string) (core.AIBot, bool) {
	if s == nil {
		return core.AIBot{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	bot, ok := s.bots[id]
	return bot, ok
}

// All 返回全部机器人（顺序不定）。
//
// 注意：**不要用它做触发判定**。Go 的 map 遍历顺序随机，同一批消息在不同帧
// 会得到不同的回复顺序，日志也会飘。判定要遍历群资料里的 Bots 切片（有序）。
func (s *BotStore) All() []core.AIBot {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]core.AIBot, 0, len(s.bots))
	for _, bot := range s.bots {
		out = append(out, bot)
	}
	return out
}

// BotRateLimiter 按「群 + 机器人」限制回复频率（计划 §6.7 第 6 条）。
//
// 冷却与每分钟上限都在这里；同一个键同时只允许一个在飞的生成，
// 否则一条消息被重复投递时会出现两句一模一样的回复。
type BotRateLimiter struct {
	mu       sync.Mutex
	last     map[string]time.Time
	window   map[string]botMinuteWindow
	inflight map[string]bool
}

type botMinuteWindow struct {
	minute int64
	count  int
}

// NewBotRateLimiter 构造限频器。
func NewBotRateLimiter() *BotRateLimiter {
	return &BotRateLimiter{
		last:     map[string]time.Time{},
		window:   map[string]botMinuteWindow{},
		inflight: map[string]bool{},
	}
}

// Take 判定并占位：允许时返回 true，同时记下「这次正在生成」。
//
// 占位而不是「成功后再记」：生成失败也照样消耗一次配额。理由是失败多半来自
// 供应商限流或断网，立刻重试只会更糟；而「失败不占配额」会让一条消息被反复重试。
// 调用方必须在生成结束时调 Done。
func (r *BotRateLimiter) Take(key string, cooldownS, perMinute int, now time.Time) bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inflight[key] {
		return false
	}
	if cooldownS > 0 {
		if last, ok := r.last[key]; ok && now.Sub(last) < time.Duration(cooldownS)*time.Second {
			return false
		}
	}
	if perMinute > 0 {
		minute := now.Unix() / 60
		window := r.window[key]
		if window.minute != minute {
			window = botMinuteWindow{minute: minute}
		}
		if window.count >= perMinute {
			return false
		}
		window.count++
		r.window[key] = window
	}
	r.last[key] = now
	r.inflight[key] = true
	return true
}

// Done 标记一次生成结束（成功或失败都要调，否则这个键会永远卡在 in-flight）。
func (r *BotRateLimiter) Done(key string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.inflight, key)
	r.mu.Unlock()
}

// BotGenerateRequest 是一次「让机器人说话」的请求。
type BotGenerateRequest struct {
	Bot      core.AIBot
	Messages []ChatMessage
}

// BotGenerateResult 是一次机器人回复的结果。
type BotGenerateResult struct {
	Text     string
	Rounds   int
	Calls    []CallRecord
	Exceeded bool
}

// BotRunnerDeps 是机器人运行时的外部依赖，由 app 装配。
//
// 这些都是「读」：配置快照、密钥链、工具目录。写（保存配置、落库）都在 feature 侧，
// 保持 aiagent 不反向依赖任何 feature。
type BotRunnerDeps struct {
	// Config 返回当前配置的只读快照；为 nil 时运行时不可用。
	Config func() *core.Config
	// LoadSecret 读系统密钥链（供应商密钥）。
	LoadSecret func(service, account string) ([]byte, error)
	// Catalog 是 MCP 工具目录；为空表示没有可用工具。
	Catalog *Catalog
	// AppVersion 是发给 MCP server 的客户端版本。
	AppVersion string
	// Log 可为 nil。
	Log func(msg string, args ...any)
}

// BotRunner 生成机器人回复：查供应商 → 读密钥 → 备工具 → 调模型。
//
// 它同时持有「机器人快照」与「限频表」，因为两者都必须在多个 goroutine 间共享。
type BotRunner struct {
	deps    BotRunnerDeps
	client  *http.Client
	bots    *BotStore
	limiter *BotRateLimiter

	errMu   sync.RWMutex
	lastErr map[string]string
}

// NewBotRunner 构造运行时。
func NewBotRunner(d BotRunnerDeps) *BotRunner {
	return &BotRunner{
		deps:    d,
		client:  &http.Client{},
		bots:    NewBotStore(),
		limiter: NewBotRateLimiter(),
		lastErr: map[string]string{},
	}
}

// Bots 返回机器人快照（lanchat 用它按 ID 取配置）。
func (r *BotRunner) Bots() *BotStore {
	if r == nil {
		return nil
	}
	return r.bots
}

// Sync 把配置里的机器人同步进快照；配置变化后由装配方调用。
func (r *BotRunner) Sync(list []core.AIBot) {
	if r == nil {
		return
	}
	r.bots.Set(list)
}

// Take 判定限频并占位；调用方必须在生成结束后调 Done。
func (r *BotRunner) Take(key string, cooldownS, perMinute int) bool {
	if r == nil {
		return false
	}
	return r.limiter.Take(key, cooldownS, perMinute, time.Now())
}

// Done 结束一次生成占位。
func (r *BotRunner) Done(key string) {
	if r == nil {
		return
	}
	r.limiter.Done(key)
}

// RecordError 记下某个机器人最近一次失败（界面要显示「为什么它不说话」）。
func (r *BotRunner) RecordError(botID, text string) {
	if r == nil {
		return
	}
	text = strings.TrimSpace(text)
	r.errMu.Lock()
	if text == "" {
		delete(r.lastErr, botID)
	} else {
		r.lastErr[botID] = text
	}
	r.errMu.Unlock()
}

// LastError 返回某个机器人最近一次失败原因；空表示没有错误。
func (r *BotRunner) LastError(botID string) string {
	if r == nil {
		return ""
	}
	r.errMu.RLock()
	defer r.errMu.RUnlock()
	return r.lastErr[botID]
}

// Generate 生成一次机器人回复。
//
// 任何失败都要记进 lastErr：群里不发错误消息（会很吵），用户只能靠机器人 tab 里
// 那行「上次生成失败」知道原因，漏记就等于「它不说话，而且没人知道为什么」。
func (r *BotRunner) Generate(ctx context.Context, req BotGenerateRequest) (BotGenerateResult, error) {
	if r == nil || r.deps.Config == nil {
		return BotGenerateResult{}, fmt.Errorf("机器人运行时不可用")
	}
	cfg := r.deps.Config()
	if cfg == nil {
		return BotGenerateResult{}, fmt.Errorf("配置不可用")
	}
	result, err := r.generate(ctx, cfg, req)
	if err != nil {
		r.RecordError(req.Bot.ID, err.Error())
		return BotGenerateResult{}, err
	}
	r.RecordError(req.Bot.ID, "")
	return result, nil
}

// generate 是 Generate 的实际流程（拆出来让错误记录只有一处）。
func (r *BotRunner) generate(ctx context.Context, cfg *core.Config, req BotGenerateRequest) (BotGenerateResult, error) {
	provider, model, err := resolveBotModel(cfg, req.Bot)
	if err != nil {
		return BotGenerateResult{}, err
	}
	key, err := r.loadKey(provider)
	if err != nil {
		return BotGenerateResult{}, err
	}
	if strings.TrimSpace(key) == "" && provider.KeyRef != "" {
		return BotGenerateResult{}, fmt.Errorf("供应商「%s」没有配置密钥", provider.Name)
	}

	toolset, executor := r.botTools(cfg, req.Bot)
	system := botSystemPrompt(req.Bot)

	return GenerateBotReply(ctx, r.client, BotReplyRequest{
		Provider:    provider,
		APIKey:      key,
		Model:       model,
		System:      system,
		Temperature: req.Bot.Temperature,
		Messages:    req.Messages,
		Toolset:     toolset,
		Executor:    executor,
		MaxRounds:   BotMaxRounds,
		MaxRunes:    req.Bot.ReplyMaxRunes,
		Stream:      false,
	})
}

// resolveBotModel 找出机器人绑定的供应商与模型。
func resolveBotModel(cfg *core.Config, bot core.AIBot) (core.AIProvider, string, error) {
	for _, provider := range cfg.AIChat.Providers {
		if provider.ID != bot.ProviderID {
			continue
		}
		if !provider.Enabled {
			return core.AIProvider{}, "", fmt.Errorf("供应商「%s」已停用", provider.Name)
		}
		model := strings.TrimSpace(bot.ModelID)
		if model == "" && len(provider.Models) > 0 {
			model = provider.Models[0].ID
		}
		if model == "" {
			return core.AIProvider{}, "", fmt.Errorf("供应商「%s」没有可用模型", provider.Name)
		}
		return provider, model, nil
	}
	return core.AIProvider{}, "", fmt.Errorf("机器人绑定的供应商已不存在")
}

// loadKey 读供应商密钥（与 AI 助手页共用同一条密钥链条目）。
func (r *BotRunner) loadKey(provider core.AIProvider) (string, error) {
	if r.deps.LoadSecret == nil {
		return "", nil
	}
	account := strings.TrimSpace(provider.KeyRef)
	if account == "" {
		account = strings.TrimSpace(provider.Slug)
	}
	if account == "" {
		return "", nil
	}
	raw, err := r.deps.LoadSecret(botSecretService, account)
	if err != nil {
		// 密钥不存在不是错误：下面按「没配密钥」处理并给出人话。
		return "", nil
	}
	return string(raw), nil
}

// botSecretService 必须与 aichat 的 secretService 一致，否则读不到同一个条目。
//
// 这里写常量而不是 import aichat：aiagent 是库包，不能反向依赖 feature。
// 两处取值由 `TestBotSecretServiceMatchesAIChat` 守着。
const botSecretService = "DevBox AIChat"

// botTools 按机器人配置准备工具集与执行器。
//
// 默认不带工具（D-34）：群里任何人都能触发，等于把一个能读写本机的工具暴露给全群。
func (r *BotRunner) botTools(cfg *core.Config, bot core.AIBot) (Toolset, ToolExecutor) {
	if !bot.UseMCP || r.deps.Catalog == nil {
		return Toolset{}, nil
	}
	servers := botServers(cfg.MCP.Servers, bot.MCPServerIDs)
	set := BuildToolset(servers, r.deps.Catalog)
	if set.Len() == 0 {
		return set, nil
	}
	executor := NewMCPExecutor(servers, r.headersFor(servers), r.deps.AppVersion, nil)
	executor.SetResultMax(BotToolResultMax)
	return set, executor
}

// botServers 只保留机器人允许使用的服务器；白名单为空 = 全部启用的。
func botServers(all []core.MCPServer, allow []string) []core.MCPServer {
	if len(allow) == 0 {
		return all
	}
	want := make(map[string]bool, len(allow))
	for _, id := range allow {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	out := make([]core.MCPServer, 0, len(want))
	for _, server := range all {
		if want[server.ID] {
			out = append(out, server)
		}
	}
	return out
}

// headersFor 把配置里的凭据头补上密钥链真值。
//
// 机器人侧没有 aichat 的 headerSecret 读写封装，这里直接按同一口径（core 推导账号）
// 从密钥链取值：两边读的是同一条目，改哪边都生效。
func (r *BotRunner) headersFor(servers []core.MCPServer) func(core.MCPServer) []mcpkit.Header {
	return func(server core.MCPServer) []mcpkit.Header {
		if len(server.Headers) == 0 {
			return nil
		}
		out := make([]mcpkit.Header, 0, len(server.Headers))
		for _, header := range server.Headers {
			value := header.Value
			if value == "" && mcpkit.IsSecretName(header.Name) && r.deps.LoadSecret != nil {
				account := core.MCPHeaderSecretAccount(server.URL, header.Name)
				if raw, err := r.deps.LoadSecret(mcpSecretService, account); err == nil {
					value = string(raw)
				}
			}
			out = append(out, mcpkit.Header{Name: header.Name, Value: value})
		}
		return out
	}
}

// mcpSecretService 必须与 aichat 的 mcpSecretService 一致。
const mcpSecretService = "devbox.mcp"

// botSystemPrompt 在用户提示词后面补一句长度约束。
//
// 长度只作「提示」不作硬截断：截断会把半句话发给全群，比长一点更难解释。
func botSystemPrompt(bot core.AIBot) string {
	system := strings.TrimSpace(bot.SystemPrompt)
	limit := bot.ReplyMaxRunes
	if limit <= 0 {
		limit = 400
	}
	hint := "回答尽量简短，控制在 " + strconv.Itoa(limit) + " 个字以内。"
	if system == "" {
		return hint
	}
	return system + "\n\n" + hint
}

// BotReplyRequest 是一次机器人回复请求（已解析好供应商与密钥）。
type BotReplyRequest struct {
	Provider    core.AIProvider
	APIKey      string
	Model       string
	System      string
	Temperature float64
	Messages    []ChatMessage
	Toolset     Toolset
	Executor    ToolExecutor
	MaxRounds   int
	MaxRunes    int
	Stream      bool
}

// GenerateBotReply 跑一次机器人回复：有工具走循环，没工具走单轮。
//
// 单轮更省钱也更快；只有用户显式开了工具才有必要进入循环。
func GenerateBotReply(ctx context.Context, client *http.Client, req BotReplyRequest) (BotGenerateResult, error) {
	if req.Toolset.Len() == 0 || req.Executor == nil {
		text, err := Chat(ctx, client, ChatRequest{
			Provider:    req.Provider,
			APIKey:      req.APIKey,
			Model:       req.Model,
			Messages:    req.Messages,
			System:      req.System,
			Temperature: req.Temperature,
			Stream:      req.Stream,
		}, nil)
		if err != nil {
			return BotGenerateResult{}, err
		}
		return BotGenerateResult{Text: strings.TrimSpace(text), Rounds: 1}, nil
	}

	rounds := req.MaxRounds
	if rounds <= 0 || rounds > BotMaxRounds {
		rounds = BotMaxRounds
	}
	result, err := Run(ctx, client, RunRequest{
		Provider:    req.Provider,
		APIKey:      req.APIKey,
		Model:       req.Model,
		Messages:    req.Messages,
		System:      req.System,
		Toolset:     req.Toolset,
		Temperature: req.Temperature,
		Stream:      req.Stream,
		MaxRounds:   rounds,
		Executor:    req.Executor,
		// 群里没人能点「允许」：机器人侧强制自动执行（D-34）。
		Confirm: nil,
	})
	if err != nil {
		return BotGenerateResult{}, err
	}
	return BotGenerateResult{
		Text:     strings.TrimSpace(result.Text),
		Rounds:   result.Rounds,
		Calls:    result.Calls,
		Exceeded: result.Exceeded,
	}, nil
}
