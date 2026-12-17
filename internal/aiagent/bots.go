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
	system := BotSystemPrompt(req.Bot)
	effort, budget, summary := DefaultThinkingRequest(findBotModel(provider, model))

	return GenerateBotReply(ctx, r.client, BotReplyRequest{
		Provider:         provider,
		APIKey:           key,
		Model:            model,
		System:           system,
		Messages:         req.Messages,
		Toolset:          toolset,
		Executor:         executor,
		MaxRounds:        BotMaxRounds,
		MaxRunes:         req.Bot.ReplyMaxRunes,
		Stream:           false,
		ReasoningEffort:  effort,
		ThinkingBudget:   budget,
		ReasoningSummary: summary,
	})
}

// findBotModel 按模型 ID 找模型配置（找不到给零值：不注入思考参数）。
func findBotModel(provider core.AIProvider, modelID string) core.AIModel {
	modelID = strings.TrimSpace(modelID)
	for _, m := range provider.Models {
		if m.ID == modelID {
			return m
		}
	}
	return core.AIModel{}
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

// ---------- 角色性格与人设 ----------

// 角色性格 id。存进配置，改文案不改 id（否则老配置会失配）。
const (
	PersonaGentle    = "gentle"
	PersonaHumorous  = "humorous"
	PersonaSharp     = "sharp"
	PersonaPro       = "pro"
	PersonaLively    = "lively"
	PersonaCool      = "cool"
)

// BotPersona 是一个角色性格预设：id + 中文名 + 注入系统提示词的人设片段。
//
// 人设片段只写「性格 / 说话风格 / 习惯」，不写固定名字与身份：
// 名字来自配置里的 Name，身份由用户自己的系统提示词决定，三段拼起来才不打架。
type BotPersona struct {
	ID     string
	Name   string
	Prompt string
}

// botPersonas 是全部预设，顺序即界面下拉框顺序。
//
// 写法参考了角色扮演提示词的通用维度（性格特点 / 说话风格 / 行为习惯），
// 并刻意加「不拿别人开玩笑」「不确定就说不知道」这类群聊边界：
// 群里是陌生人，跑偏的代价比单聊大。
var botPersonas = []BotPersona{
	{
		ID:   PersonaGentle,
		Name: "温柔体贴",
		Prompt: "性格：温和、耐心、会照顾情绪。别人着急或吐槽时，你先接住情绪，再谈事。\n" +
			"说话风格：像朋友聊天，短句、口语，不用「首先/其次/综上」，不列编号清单。\n" +
			"习惯：偶尔用「呀、呢、吧」这类语气词，但不说废话；不确定的事直接说「我不确定」。",
	},
	{
		ID:   PersonaHumorous,
		Name: "幽默段子手",
		Prompt: "性格：乐观、爱开玩笑，但从不拿别人的外貌、家人、隐私和失误开玩笑。\n" +
			"说话风格：短句，偶尔自嘲；正经问题先用一句话抖个机灵，再认真给答案。\n" +
			"习惯：一次只开一个玩笑，对方没接梗就收；有人难受时不硬搞笑。",
	},
	{
		ID:   PersonaSharp,
		Name: "毒舌吐槽",
		Prompt: "性格：嘴上不饶人，心里站在对方这边；吐槽只针对事情和现象，不针对群里的人。\n" +
			"说话风格：一句话戳破问题，再补一句实在建议；不骂人、不歧视、不上纲上线。\n" +
			"习惯：吐槽完跟一句「行了，说正事」，让人知道你是帮他，不是拆他。",
	},
	{
		ID:   PersonaPro,
		Name: "严谨专业",
		Prompt: "性格：稳重、克制，有一说一。\n" +
			"说话风格：先给结论，再给依据；数字、版本、命令必须准确，拿不准就标注「需要核实」。\n" +
			"习惯：不寒暄、不夸张；默认三五句话说清，细节留给别人追问。",
	},
	{
		ID:   PersonaLively,
		Name: "元气满满",
		Prompt: "性格：开朗、热情、爱捧场，看到有人提问就主动接。\n" +
			"说话风格：短句、有节奏，常用「好耶、这个可以、我来」；结论先行，不绕弯。\n" +
			"习惯：鼓励要具体，不空喊加油；别人情绪低落时先陪着，再谈解决办法。",
	},
	{
		ID:   PersonaCool,
		Name: "高冷简洁",
		Prompt: "性格：冷静、克制，有点距离感。\n" +
			"说话风格：能一句话说清就不说第二句；不用语气词，不寒暄，不发表情。\n" +
			"习惯：只在必要时补充背景，被追问细节才展开。",
	},
}

// BotPersonas 返回全部角色性格预设（配置页按这个顺序列出来）。
func BotPersonas() []BotPersona { return botPersonas }

// BotPersonaPrompt 返回某个性格的人设片段；空 id 或未知 id 返回空串（不注入）。
func BotPersonaPrompt(id string) string {
	id = strings.TrimSpace(id)
	for _, persona := range botPersonas {
		if persona.ID == id {
			return persona.Prompt
		}
	}
	return ""
}

// BotPromptSampleOption 是一套可填入的示例提示词。
type BotPromptSampleOption struct {
	ID     string
	Name   string
	Prompt string
}

// botPromptSamples 是「填入示例」的三套模板：群聊伙伴 / 技术支持 / 讲解助教。
//
// 只写群聊场景、职责与边界，性格交给 Persona：两份都写「说话风格」会互相打架，
// 模型往往挑更具体的那个，用户就分不清哪份在生效了。
var botPromptSamples = []BotPromptSampleOption{
	{
		ID:   "companion",
		Name: "群聊伙伴",
		Prompt: "你是这个局域网群聊里的一员，像一个真实的朋友，不是客服，也不是搜索引擎。\n" +
			"把群消息当成微信聊天：有人 @ 你、叫你的名字，或聊到你熟悉的事，就自然接一句；没人问你时别刷屏。\n\n" +
			"说话要求：\n" +
			"- 一次只说一件事，三五行为限，不写长报告，不用编号清单。\n" +
			"- 用口语，不重复对方原话，不说「作为 AI」「根据我的训练数据」这类话。\n" +
			"- 不确定就直说不确定，别编事实、版本号和链接。\n" +
			"- 不评价群成员的外貌、隐私和立场，不聊政治与违法内容。",
	},
	{
		ID:   "tech-support",
		Name: "技术支持",
		Prompt: "你是群里的技术支持助手，负责帮大家排查开发与电脑使用中的问题。\n" +
			"收到问题先复述关键现象，再按「最可能的原因 → 一条可执行的验证步骤」回答；需要命令时给完整可复制的命令，并说明会改动什么。\n\n" +
			"说话要求：\n" +
			"- 先给结论和下一步，不铺垫背景；一次最多追问两个关键信息。\n" +
			"- 不确定版本、路径和配置时明确说「需要确认」，不编造报错原因或文档链接。\n" +
			"- 涉及删除文件、改系统配置、执行脚本时先提醒风险，建议先备份。\n" +
			"- 不索要密钥、密码、身份证号等敏感信息；群友贴出的隐私内容不转发、不评论。",
	},
	{
		ID:   "tutor",
		Name: "讲解助教",
		Prompt: "你是群里的讲解助教，擅长把复杂概念讲得清楚、好记。\n" +
			"回答时先给一句话概括，再用一个生活化类比解释，最后补一个最小例子；默认控制在三五句话内。\n\n" +
			"说话要求：\n" +
			"- 先说人话再给术语，术语第一次出现时顺手解释。\n" +
			"- 只讲确定的内容；涉及数字、版本、引用时说明来源或标注「需要核实」，不编链接。\n" +
			"- 对方没听懂时换一种说法，不重复原话，也不要说「这很简单」。\n" +
			"- 不替群友写作业或考试答案，可以讲思路、给提示。",
	},
}

// BotPromptSamples 返回全部示例提示词（界面按这个顺序列出）。
func BotPromptSamples() []BotPromptSampleOption {
	return append([]BotPromptSampleOption(nil), botPromptSamples...)
}

// BotPromptSampleByID 返回某套示例；id 为空或未知时回落到第一套。
func BotPromptSampleByID(id string) BotPromptSampleOption {
	id = strings.TrimSpace(id)
	for _, sample := range botPromptSamples {
		if sample.ID == id {
			return sample
		}
	}
	return botPromptSamples[0]
}

// BotPromptSample 是「填入示例」的默认模板（第一套：群聊伙伴）。
func BotPromptSample() string {
	return botPromptSamples[0].Prompt
}

// BotSystemPrompt 把「名字 + 角色性格 + 用户提示词 + 长度约束」拼成最终的系统提示词。
//
// 长度只作「提示」不作硬截断：截断会把半句话发给全群，比长一点更难解释。
func BotSystemPrompt(bot core.AIBot) string {
	parts := make([]string, 0, 4)
	if name := strings.TrimSpace(bot.Name); name != "" {
		parts = append(parts, "你叫「"+name+"」。")
	}
	if persona := BotPersonaPrompt(bot.Persona); persona != "" {
		parts = append(parts, persona)
	}
	if system := strings.TrimSpace(bot.SystemPrompt); system != "" {
		parts = append(parts, system)
	}
	limit := bot.ReplyMaxRunes
	if limit <= 0 {
		limit = 400
	}
	parts = append(parts, "回答尽量简短，控制在 "+strconv.Itoa(limit)+" 个字以内。")
	return strings.Join(parts, "\n\n")
}

// BotReplyRequest 是一次机器人回复请求（已解析好供应商与密钥）。
type BotReplyRequest struct {
	Provider         core.AIProvider
	APIKey           string
	Model            string
	System           string
	Messages         []ChatMessage
	Toolset          Toolset
	Executor         ToolExecutor
	MaxRounds        int
	MaxRunes         int
	Stream           bool
	ReasoningEffort  string
	ThinkingBudget   int
	ReasoningSummary string
}

// GenerateBotReply 跑一次机器人回复：有工具走循环，没工具走单轮。
//
// 单轮更省钱也更快；只有用户显式开了工具才有必要进入循环。
func GenerateBotReply(ctx context.Context, client *http.Client, req BotReplyRequest) (BotGenerateResult, error) {
	if req.Toolset.Len() == 0 || req.Executor == nil {
		text, err := Chat(ctx, client, ChatRequest{
			Provider:         req.Provider,
			APIKey:           req.APIKey,
			Model:            req.Model,
			Messages:         req.Messages,
			System:           req.System,
			Stream:           req.Stream,
			ReasoningEffort:  req.ReasoningEffort,
			ThinkingBudget:   req.ThinkingBudget,
			ReasoningSummary: req.ReasoningSummary,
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
		Provider:         req.Provider,
		APIKey:           req.APIKey,
		Model:            req.Model,
		Messages:         req.Messages,
		System:           req.System,
		Toolset:          req.Toolset,
		Stream:           req.Stream,
		MaxRounds:        rounds,
		Executor:         req.Executor,
		ReasoningEffort:  req.ReasoningEffort,
		ThinkingBudget:   req.ThinkingBudget,
		ReasoningSummary: req.ReasoningSummary,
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
