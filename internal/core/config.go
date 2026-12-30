package core

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ConfigVersion 是当前配置结构版本。新增字段不改版本（靠默认值兼容），
// 只有语义变化（重命名、改类型、拆结构）才升版本并写迁移函数。
const ConfigVersion = 1

// Config 是 config.json 的根结构。
type Config struct {
	Version   int             `json:"version"`
	UI        UIConfig        `json:"ui"`
	Notes     NotesConfig     `json:"notes"`
	Clipboard ClipboardConfig `json:"clipboard"`
	Env       EnvConfig       `json:"env"`
	Manual    ManualConfig    `json:"manual"`
	Recommend RecommendConfig `json:"recommend"`
	Backup    BackupConfig    `json:"backup"`
	AIChat    AIChatConfig    `json:"aichat"`
	Translate TranslateConfig `json:"translate"`
	Update    UpdateConfig    `json:"update"`
	Log       LogConfig       `json:"log"`
	MCP       MCPConfig       `json:"mcp"`
	Proxy     ProxyConfig     `json:"proxy"`
}

// 抓包代理默认值（计划 2026-12-30 §3.1 / 审阅结论 Q8）。
const (
	DefaultProxyPort        = 8888
	DefaultProxyMaxRecords  = 500
	DefaultProxyBodyLimitKB = 64
)

// ProxyConfig 是抓包代理的偏好。
//
// 抓包内容（请求/响应正文与头）只在内存里，不在这里、不落盘；这里只有偏好。
// 布尔一律用「Disable*」反向表达：零值即开启，避免旧配置缺字段把默认开启的开关悄悄关掉。
// 系统代理是否接管不在配置里：它是工具条上的临时开关（默认不接管，停止抓包必还原）。
type ProxyConfig struct {
	Port         int      `json:"port,omitempty"`         // 监听端口，1024–65535
	MaxRecords   int      `json:"maxRecords,omitempty"`   // 内存里保留的最大记录数，100–5000
	BodyLimitKB  int      `json:"bodyLimitKB,omitempty"`  // 单方向正文保留上限（KB），4–1024
	DisableHTTPS bool     `json:"disableHttps,omitempty"` // true = CONNECT 只隧道透传，不解密
	LANAccess    bool     `json:"lanAccess,omitempty"`    // true = 监听 0.0.0.0，允许手机等接入
	Passthrough  []string `json:"passthrough,omitempty"`  // 不解密的域名（支持 *.example.com）
	// StrictUpstream 为 true 时严格校验上游证书：上游证书不受信任的站点会请求失败；
	// 默认 false（兼容自签/内网证书，仅在详情里标注「不受系统信任」）。
	StrictUpstream bool `json:"strictUpstream,omitempty"`
}

// WithDefaults 合法化抓包偏好；零值回落默认值，布尔字段保持调用方给的值。
func (c ProxyConfig) WithDefaults() ProxyConfig {
	c.Port = clampInt(c.Port, 1024, 65535, DefaultProxyPort)
	c.MaxRecords = clampInt(c.MaxRecords, 100, 5000, DefaultProxyMaxRecords)
	c.BodyLimitKB = clampInt(c.BodyLimitKB, 4, 1024, DefaultProxyBodyLimitKB)
	c.Passthrough = uniqueNonEmpty(c.Passthrough, 64)
	return c
}

// MCPConfig 是 MCP 测试台的偏好：最近连过的服务器与默认超时。
//
// 头信息里的 Authorization/token 属于凭据，按计划 P2 迁到系统密钥链；
// 当前先与条目一起落 config.json（界面里打码显示，文档里写明这一点）。
type MCPConfig struct {
	// Servers 是可复用的服务器注册表（AI 助手「MCP 服务」页与管理共用的唯一来源）。
	Servers []MCPServer `json:"servers,omitempty"`
	// Entries 是旧版「最近 8 个服务器」，只读兼容：加载时迁移进 Servers，写盘不再输出。
	Entries  []MCPEntry `json:"entries,omitempty"`
	TimeoutS int        `json:"timeoutS,omitempty"`
	// Transport 是上次用的传输选择（auto / stream / sse）。
	Transport string `json:"transport,omitempty"`
	// URL 是上次连的地址，下次打开自动回填。
	URL string `json:"url,omitempty"`
}

// MCPEntry 是一个「最近服务器」条目。
type MCPEntry struct {
	URL       string      `json:"url"`
	Transport string      `json:"transport,omitempty"`
	Headers   []MCPHeader `json:"headers,omitempty"`
	TimeoutS  int         `json:"timeoutS,omitempty"`
	// Detected 记住上次自动检测的结论（modern / handshake / sse），下次可直连。
	Detected string `json:"detected,omitempty"`
	// Server 是 last 连接时服务器自报的名字与版本（界面历史里展示）。
	Server   string    `json:"server,omitempty"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

// MCPHeader 是一条自定义请求头。
type MCPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// MCPServer 是一个可复用的 MCP 服务器配置。
//
// 工具清单不在这里：几十个工具的描述会让 config.json 每次保存都写几十 KB，
// 它缓存在 <数据目录>/mcp/catalog.json（计划 §4.2）。
type MCPServer struct {
	ID        string      `json:"id"`
	Name      string      `json:"name,omitempty"`
	URL       string      `json:"url"`
	Transport string      `json:"transport,omitempty"` // auto | stream | sse
	Headers   []MCPHeader `json:"headers,omitempty"`
	TimeoutS  int         `json:"timeoutS,omitempty"`
	Enabled   bool        `json:"enabled"`

	// ToolDeny 非空表示「这些工具不带进聊天」；空 = 全量（需求默认）。
	// ToolAllow 是白名单高级用法，界面不暴露，两者互斥时以 Allow 为准。
	ToolAllow []string `json:"toolAllow,omitempty"`
	ToolDeny  []string `json:"toolDeny,omitempty"`

	Detected      string    `json:"detected,omitempty"`
	ServerName    string    `json:"serverName,omitempty"`
	ServerVersion string    `json:"serverVersion,omitempty"`
	ToolCount     int       `json:"toolCount,omitempty"`
	LastUsed      time.Time `json:"lastUsed,omitempty"`
	LastChecked   time.Time `json:"lastChecked,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
}

// WithDefaults 归一化单个服务器；index 用于空标识时生成稳定值。
func (s MCPServer) WithDefaults(index int) MCPServer {
	s.ID = strings.TrimSpace(s.ID)
	s.URL = strings.TrimSpace(s.URL)
	s.Name = strings.TrimSpace(s.Name)
	if s.ID == "" && s.URL != "" {
		s.ID = "mcp_" + stableIDSuffix(s.URL)
	}
	if s.Name == "" {
		if host := mcpHostName(s.URL); host != "" {
			s.Name = host
		} else {
			s.Name = s.ID
		}
	}
	switch strings.ToLower(strings.TrimSpace(s.Transport)) {
	case "stream", "http":
		s.Transport = "stream"
	case "sse":
		s.Transport = "sse"
	default:
		s.Transport = "auto"
	}
	s.TimeoutS = clampInt(s.TimeoutS, 5, 300, 30)
	s.ToolAllow = uniqueNonEmpty(s.ToolAllow, 256)
	s.ToolDeny = uniqueNonEmpty(s.ToolDeny, 256)
	seenHeader := make(map[string]bool, len(s.Headers))
	headers := make([]MCPHeader, 0, len(s.Headers))
	for _, h := range s.Headers {
		h.Name = strings.TrimSpace(h.Name)
		if h.Name == "" || seenHeader[strings.ToLower(h.Name)] {
			continue
		}
		seenHeader[strings.ToLower(h.Name)] = true
		headers = append(headers, h)
	}
	s.Headers = headers
	return s
}

// WithDefaults 归一化注册表，并把旧版「最近服务器」单向迁移进来。
//
// 迁移是单向的（计划 D-32）：降级回旧版本看不到 servers（旧版本不认这个字段），
// 不做双写——两套并存的维护成本高于一次重配。相同 URL 的旧记录合并成一条。
func (c MCPConfig) WithDefaults() MCPConfig {
	c.TimeoutS = clampInt(c.TimeoutS, 5, 300, 30)
	switch strings.ToLower(strings.TrimSpace(c.Transport)) {
	case "stream", "http":
		c.Transport = "stream"
	case "sse":
		c.Transport = "sse"
	default:
		c.Transport = "auto"
	}
	servers := make([]MCPServer, 0, len(c.Servers)+len(c.Entries))
	seen := make(map[string]bool, len(c.Servers)+len(c.Entries))
	for index, raw := range c.Servers {
		server := raw.WithDefaults(index)
		if server.URL == "" || seen[server.ID] {
			continue
		}
		seen[server.ID] = true
		servers = append(servers, server)
	}
	for _, entry := range c.Entries {
		if strings.TrimSpace(entry.URL) == "" {
			continue
		}
		server := MCPServer{
			URL:         entry.URL,
			Transport:   entry.Transport,
			Headers:     entry.Headers,
			TimeoutS:    entry.TimeoutS,
			Enabled:     true, // 迁移过来的默认启用：用户当初连它就是为了用
			Detected:    entry.Detected,
			ServerName:  entry.Server,
			LastUsed:    entry.LastUsed,
			LastChecked: entry.LastUsed,
		}.WithDefaults(len(servers))
		if seen[server.ID] {
			continue
		}
		seen[server.ID] = true
		servers = append(servers, server)
	}
	c.Servers = servers
	c.Entries = nil
	return c
}

// MCPHeaderSecretAccount 返回某台服务器某条请求头在系统密钥链里的账号名。
//
// 用 URL 而不是服务器 ID：旧版本测试台就是按 URL 存的，改口径会让已保存的凭据全部读不到；
// sha1 只用来取一个定长、与 URL 一一对应的串（不是安全用途）。
func MCPHeaderSecretAccount(rawURL, name string) string {
	sum := sha1.Sum([]byte(strings.TrimSpace(rawURL)))
	return hex.EncodeToString(sum[:]) + "/" + strings.ToLower(strings.TrimSpace(name))
}

// mcpHostName 从 URL 里取 host[:port] 作为默认显示名。
func mcpHostName(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return parsed.Host
}

// UpdateConfig 是软件更新的偏好。
type UpdateConfig struct {
	// Beta 为真时检查测试通道（beta feed）；默认关，只接收正式版。
	Beta bool `json:"beta"`
	// SkippedVersion 是用户点过「跳过此版本」的版本；自动检查不再提示它，
	// 手动检查仍然可以看到。
	SkippedVersion string `json:"skippedVersion,omitempty"`
	// Source 是更新源：github（直连 GitHub）或 mirror（用 Mirror 前缀加速）。
	Source string `json:"source,omitempty"`
	// Mirror 是镜像加速前缀，默认 https://gh-proxy.org/。
	// 拉取 latest.json 与下载安装包时，把它拼在 GitHub 原始地址前面。
	Mirror string `json:"mirror,omitempty"`
	// Proxy 是检查更新与下载更新包时使用的代理：
	//
	//	""/"system"  跟随系统（读 HTTP_PROXY/HTTPS_PROXY，等于历史行为）
	//	"none"       不使用任何代理（内网直连、抓包排查）
	//	"<url>"      http://、https:// 或 socks5://[user:pass@]host:port
	//
	// 只影响更新链路，不动其它网络请求——用户设代理通常就是为了更新这一个动作。
	Proxy string `json:"proxy,omitempty"`
	// LANShare 是「局域网共享更新包」开关：开时既从邻居拉取也向邻居提供，默认开。
	LANShare bool `json:"lanShare"`
}

// 更新代理的三种取值语义；空串等价 system。
const (
	UpdateProxySystem = "system"
	UpdateProxyNone   = "none"
)

// 更新源：github 直连官方地址；mirror 用镜像前缀加速。
const (
	UpdateSourceGitHub = "github"
	UpdateSourceMirror = "mirror"

	// DefaultUpdateMirror 是默认镜像加速前缀，用户可在设置里改。
	DefaultUpdateMirror = "https://gh-proxy.org/"
)

// UpdateMirrorPreset 是镜像加速地址的一个预设选项：Label 是下拉里显示的短名
// （主机名），URL 是归一化后的前缀。
type UpdateMirrorPreset struct {
	Label string
	URL   string
}

// UpdateMirrorPresets 是设置页「镜像加速地址」下拉里的预设，顺序即展示顺序。
// 第一项与 DefaultUpdateMirror 保持一致。
var UpdateMirrorPresets = []UpdateMirrorPreset{
	{Label: "gh-proxy.org", URL: "https://gh-proxy.org/"},
	{Label: "ghproxy.net", URL: "https://ghproxy.net/"},
}

// legacyUpdateMirrorHosts 是已下线/不可访问的镜像主机，旧配置命中时回落到默认镜像。
var legacyUpdateMirrorHosts = map[string]bool{
	"ghfast.top": true,
}

// NormalizeUpdateSource 把配置里的更新源归一化；未知值按 GitHub 处理。
func NormalizeUpdateSource(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), UpdateSourceMirror) {
		return UpdateSourceMirror
	}
	return UpdateSourceGitHub
}

// NormalizeUpdateMirror 校验并归一化镜像前缀。
//
// 空串用默认镜像；必须带 https 主机，结尾统一补一个 "/"，这样拼 GitHub 原始地址时
// 不需要再判断分隔符。已下线的旧镜像（如 ghfast.top）自动迁移到默认镜像，
// 避免升级后还拿着一个打不开的地址。
func NormalizeUpdateMirror(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		value = DefaultUpdateMirror
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("镜像地址无法解析: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
		return "", fmt.Errorf("镜像地址必须是 https 地址，例如 %s", DefaultUpdateMirror)
	}
	if legacyUpdateMirrorHosts[strings.ToLower(parsed.Hostname())] {
		return DefaultUpdateMirror, nil
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/"
	return parsed.String(), nil
}

// NormalizeUpdateProxy 校验并归一化更新代理设置。
//
// 返回值可直接落盘：空串/system → "system"，none → "none"，合法 URL 原样
// （socks5h 归一化成 Go 的 Transport 认识的 socks5）。非法输入返回错误，
// 由界面显示——绝不静默回落成「不使用代理」，否则用户会以为设置在生效。
func NormalizeUpdateProxy(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return UpdateProxySystem, nil
	}
	switch strings.ToLower(value) {
	case UpdateProxySystem:
		return UpdateProxySystem, nil
	case UpdateProxyNone:
		return UpdateProxyNone, nil
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("代理地址无法解析: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https":
	case "socks5", "socks5h":
		// Go 的 http.Transport 只认 socks5；socks5h（远端解析 DNS）行为一致。
		parsed.Scheme = "socks5"
	default:
		return "", fmt.Errorf("代理只支持 http/https/socks5，当前是 %q", parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Port() == "" {
		return "", fmt.Errorf("代理地址必须带主机与端口，例如 socks5://127.0.0.1:1080")
	}
	return parsed.String(), nil
}

// AIChat 的调用模式。
const (
	AIChatModeHTTP = "http"
	AIChatModeSSE  = "sse"
)

// AI 供应商的协议族。三类协议与 i-code 同名：OpenAI Chat Completions / OpenAI Responses / Anthropic Messages。
// 旧配置里的 openai、custom、openai-compatible、azure 等值由 NormalizeAIProtocol 归一到 Chat Completions。
const (
	AIProtocolOpenAIChat      = "openai-chat-completion"
	AIProtocolOpenAIResponses = "openai-responses"
	AIProtocolAnthropic       = "anthropic"

	// 兼容旧引用（旧配置值 / 旧代码里的常量名）；语义都等于 OpenAI Chat Completions。
	AIProtocolOpenAI = AIProtocolOpenAIChat
	AIProtocolCustom = AIProtocolOpenAIChat
)

// DefaultThinkingEffortOptions 是模型未声明力度选项时的默认档位。
var DefaultThinkingEffortOptions = []string{"low", "medium", "high", "none"}

// DefaultTranslatePrompt 是快速翻译的默认提示词；{target} 与 {text} 由调用方替换。
const DefaultTranslatePrompt = "把下面的内容翻译成{target}，只输出译文，不要解释：\n{text}"

// AIChatConfig 是 AI 助手的持久化偏好。
//
// 供应商只存元信息与模型清单；apiKey 进系统密钥链，这里只留 KeyRef。
type AIChatConfig struct {
	Providers      []AIProvider `json:"providers,omitempty"`
	LastProviderID string       `json:"lastProviderId,omitempty"`
	LastModelID    string       `json:"lastModelId,omitempty"`
	Mode           string       `json:"mode"`
	// Temperature 为 0 时按默认 0.7 处理（配置里无法区分「未设置」与「0」）。
	Temperature     float64 `json:"temperature"`
	TranslatePrompt string  `json:"translatePrompt"`
	TranslateTarget string  `json:"translateTarget"`

	// MCP 工具默认开启，所以用**反向布尔**存：旧配置缺字段时零值即「开」，
	// 写成 UseMCP 会让所有老用户升级后工具静默消失（D-16 同类坑）。
	MCPDisabled  bool `json:"mcpDisabled,omitempty"`
	MCPMaxRounds int  `json:"mcpMaxRounds"`
	// AutoApproveTools 是「不问就执行」：零值 false = 首次调用前要确认（推荐默认）。
	AutoApproveTools bool     `json:"autoApproveTools,omitempty"`
	ToolPick         []string `json:"toolPick,omitempty"`

	// Bots 是局域网群聊里可被邀请的机器人；字节只存配置，密钥沿用供应商的 KeyRef。
	Bots []AIBot `json:"bots,omitempty"`
}

// AIProvider 是一个供应商。ID 为本地稳定标识，Slug 是导入导出兼容 i-code 的标识。
type AIProvider struct {
	ID            string            `json:"id"`
	Slug          string            `json:"slug"`
	Name          string            `json:"name"`
	Type          string            `json:"type"` // openai | anthropic | custom
	BaseURL       string            `json:"baseUrl"`
	UseRawBaseURL bool              `json:"useRawBaseUrl"`
	KeyRef        string            `json:"keyRef,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Body          map[string]any    `json:"body,omitempty"`
	Remark        string            `json:"remark,omitempty"`
	Enabled       bool              `json:"enabled"`
	SortOrder     int               `json:"sortOrder"`
	Models        []AIModel         `json:"models,omitempty"`
	// ICodeRaw 保存导入时的原始导出 JSON，用于「导入 → 导出」不丢字段。
	ICodeRaw json.RawMessage `json:"icodeRaw,omitempty"`
}

// AIModel 是供应商下的一个模型。
type AIModel struct {
	ID         string         `json:"id"`
	Name       string         `json:"name,omitempty"`
	ContextMax int            `json:"contextMax,omitempty"`
	OutputMax  int            `json:"outputMax,omitempty"`
	Stream     bool           `json:"stream"`
	PricePer1M float64        `json:"pricePer1m,omitempty"`
	Thinking   *ModelThinking `json:"thinking,omitempty"`
	// Temperature 仅为兼容旧配置保留：不再读取、不进请求、界面不展示。
	Temperature float64 `json:"temperature,omitempty"`
}

// ModelThinking 是模型的思考配置（模型弹窗里以 JSON 编辑，直接落在 config.json 的模型上）。
//
//	{"type":"enabled","effort":"high","thinkingEffortOptions":["low","medium","high"],"budgetTokens":8192}
//
// Type：
//   - enabled：支持思考，聊天默认开启，默认力度取 Effort；
//   - disabled：支持思考，聊天默认关闭，用户可手动开启；
//   - unsupported：不支持思考，聊天浮层隐藏开关与力度；
//   - 模型没有 Thinking（nil）视为「未声明」，聊天页允许手动开启并回退默认选项。
type ModelThinking struct {
	Type          string   `json:"type"`
	Effort        string   `json:"effort,omitempty"`
	BudgetTokens  int      `json:"budgetTokens,omitempty"`
	EffortOptions []string `json:"thinkingEffortOptions,omitempty"`
	Summary       string   `json:"summary,omitempty"`
}

// WithDefaults 归一化思考配置：type 只允许三种枚举，力度选项去空去重，预算夹到 Anthropic 下限。
func (m *ModelThinking) WithDefaults() *ModelThinking {
	if m == nil {
		return nil
	}
	out := *m
	switch strings.ToLower(strings.TrimSpace(out.Type)) {
	case "enabled":
		out.Type = "enabled"
	case "unsupported":
		out.Type = "unsupported"
	default:
		out.Type = "disabled"
	}
	out.Effort = strings.TrimSpace(out.Effort)
	out.Summary = strings.ToLower(strings.TrimSpace(out.Summary))
	switch out.Summary {
	case "auto", "concise", "detailed", "none":
	default:
		out.Summary = ""
	}
	if out.BudgetTokens < 0 {
		out.BudgetTokens = 0
	}
	if out.BudgetTokens > 0 && out.BudgetTokens < 1024 {
		out.BudgetTokens = 1024
	}
	out.EffortOptions = uniqueNonEmpty(out.EffortOptions, 8)
	return &out
}

// SupportsThinking 报告这个模型是否允许开启思考：nil（未声明）允许手动开，unsupported 禁止。
func (m *ModelThinking) SupportsThinking() bool {
	return m == nil || m.Type != "unsupported"
}

// DefaultEnabled 报告思考是否默认开启。
func (m *ModelThinking) DefaultEnabled() bool {
	return m != nil && m.Type == "enabled"
}

// Options 返回浮层里展示的力度选项（不含首位的「默认」）；未声明时回退默认列表。
func (m *ModelThinking) Options() []string {
	if m != nil && len(m.EffortOptions) > 0 {
		return append([]string(nil), m.EffortOptions...)
	}
	return append([]string(nil), DefaultThinkingEffortOptions...)
}

// DefaultEffort 返回模型配置的默认力度；没有配置或为默认关时返回空串。
func (m *ModelThinking) DefaultEffort() string {
	if m == nil || m.Type != "enabled" {
		return ""
	}
	return strings.TrimSpace(m.Effort)
}

// WithDefaults 归一化供应商：补齐标识、协议与排序，模型去空去重。
func (p AIProvider) WithDefaults(index int) AIProvider {
	p.ID = strings.TrimSpace(p.ID)
	p.Slug = strings.TrimSpace(p.Slug)
	p.Name = strings.TrimSpace(p.Name)
	if p.Slug == "" {
		p.Slug = p.ID
	}
	if p.ID == "" {
		p.ID = p.Slug
	}
	if p.Name == "" {
		p.Name = p.Slug
	}
	p.Type = NormalizeAIProtocol(p.Type)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if p.KeyRef == "" {
		p.KeyRef = p.Slug
	}
	if p.SortOrder == 0 {
		p.SortOrder = index
	}
	models := make([]AIModel, 0, len(p.Models))
	seen := make(map[string]bool, len(p.Models))
	for _, m := range p.Models {
		m.ID = strings.TrimSpace(m.ID)
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		if strings.TrimSpace(m.Name) == "" {
			m.Name = m.ID
		}
		if m.ContextMax < 0 {
			m.ContextMax = 0
		}
		if m.OutputMax < 0 {
			m.OutputMax = 0
		}
		if m.PricePer1M < 0 {
			m.PricePer1M = 0
		}
		if m.Temperature < 0 || m.Temperature > 2 {
			m.Temperature = 0
		}
		m.Thinking = m.Thinking.WithDefaults()
		models = append(models, m)
	}
	p.Models = models
	return p
}

// NormalizeAIProtocol 把外部类型归一化成三种协议族。
//
// 旧值（openai / openai-compatible / azure / custom）与未知值都落到 openai-chat-completion：
// 这是兼容面最广的协议；openai-responses 与 anthropic 需精确匹配别名。
func NormalizeAIProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "openai-responses", "responses":
		return AIProtocolOpenAIResponses
	case "anthropic", "claude":
		return AIProtocolAnthropic
	case "openai-chat-completion", "openai", "openai-compatible", "azure-openai", "azure", "custom":
		return AIProtocolOpenAIChat
	}
	return AIProtocolOpenAIChat
}

// KnownAIProtocol 报告原始协议字符串是否是已知写法（用于 i-code 导入时给未知协议警告）。
func KnownAIProtocol(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "openai-chat-completion", "openai", "openai-compatible", "azure-openai", "azure", "custom",
		"openai-responses", "responses", "anthropic", "claude":
		return true
	}
	return false
}

// WithDefaults 补齐调用偏好并归一化供应商清单。
//
// slug/id 冲突时自动加数字后缀；顺序按 SortOrder 稳定排序。
func (c AIChatConfig) WithDefaults() AIChatConfig {
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case AIChatModeHTTP:
		c.Mode = AIChatModeHTTP
	default:
		c.Mode = AIChatModeSSE
	}
	if c.Temperature <= 0 || c.Temperature > 2 {
		c.Temperature = 0.7
	}
	if strings.TrimSpace(c.TranslatePrompt) == "" {
		c.TranslatePrompt = DefaultTranslatePrompt
	}
	if strings.TrimSpace(c.TranslateTarget) == "" {
		c.TranslateTarget = "中文"
	}

	normalized := make([]AIProvider, 0, len(c.Providers))
	for i, raw := range c.Providers {
		p := raw.WithDefaults(i)
		if p.ID == "" {
			continue
		}
		normalized = append(normalized, p)
	}
	// 先按用户给定顺序排好，再去重：SortOrder 小的供应商保留原始 slug。
	sort.SliceStable(normalized, func(i, j int) bool { return normalized[i].SortOrder < normalized[j].SortOrder })

	providers := make([]AIProvider, 0, len(normalized))
	seenID := make(map[string]bool, len(normalized))
	seenSlug := make(map[string]bool, len(normalized))
	for _, p := range normalized {
		baseID, baseSlug := p.ID, p.Slug
		for suffix := 2; seenID[p.ID]; suffix++ {
			p.ID = fmt.Sprintf("%s-%d", baseID, suffix)
		}
		for suffix := 2; seenSlug[p.Slug]; suffix++ {
			p.Slug = fmt.Sprintf("%s-%d", baseSlug, suffix)
		}
		if p.KeyRef == baseSlug {
			p.KeyRef = p.Slug
		}
		seenID[p.ID] = true
		seenSlug[p.Slug] = true
		if p.KeyRef == "" {
			p.KeyRef = p.Slug
		}
		providers = append(providers, p)
	}
	c.Providers = providers
	if c.LastProviderID != "" && !seenID[c.LastProviderID] {
		c.LastProviderID = ""
		c.LastModelID = ""
	}
	c.MCPMaxRounds = clampInt(c.MCPMaxRounds, 1, 16, 6)
	c.ToolPick = uniqueNonEmpty(c.ToolPick, 64)
	c.Bots = normalizeBots(c.Bots)
	return c
}

// 机器人触发方式。
//
// 三项是可组合的（命中任意一项就回复），不是互斥枚举：真实诉求常是
// 「@我 或 提到'报错'都回」，单选表达不了（计划 D-35）。
const (
	BotTriggerMention = "mention"
	BotTriggerKeyword = "keyword"
	BotTriggerAll     = "all"
)

// AIBot 是一个可在局域网群聊里说话的机器人。
//
// 不含任何密钥：模型调用沿用供应商的 KeyRef；群里的身份由主人节点代理（见 plan §3.3）。
type AIBot struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Avatar        string    `json:"avatar,omitempty"`
	Enabled       bool      `json:"enabled"`
	ProviderID    string    `json:"providerId,omitempty"`
	ModelID       string    `json:"modelId,omitempty"`
	SystemPrompt  string    `json:"systemPrompt,omitempty"`
	Persona       string    `json:"persona,omitempty"` // 角色性格 id；空 = 不做性格注入
	Temperature   float64   `json:"temperature,omitempty"`
	Triggers      []string  `json:"triggers,omitempty"`
	Keywords      []string  `json:"keywords,omitempty"`
	ContextTurns  int       `json:"contextTurns"` // 0 = 用默认 12，上限 500
	ReplyMaxRunes int       `json:"replyMaxRunes"`
	UseMCP        bool      `json:"useMcp"`
	MCPServerIDs  []string  `json:"mcpServerIds,omitempty"`
	CooldownS     int       `json:"cooldownS"` // 0 = 不限
	PerMinute     int       `json:"perMinute"` // 0 = 用默认 6
	CreatedAt     time.Time `json:"createdAt,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt,omitempty"`
}

// normalizeBots 归一化机器人清单：补标识、去重、夹取数值、规整触发项。
func normalizeBots(list []AIBot) []AIBot {
	out := make([]AIBot, 0, len(list))
	seen := make(map[string]bool, len(list))
	for index, raw := range list {
		bot := raw
		bot.ID = strings.TrimSpace(bot.ID)
		bot.Name = strings.TrimSpace(bot.Name)
		if bot.ID == "" {
			// 手改配置漏了 id：按内容派生一个稳定值，至少不会每次加载都换一个。
			bot.ID = "bot_" + stableIDSuffix(bot.Name, bot.ProviderID, bot.ModelID, bot.SystemPrompt, fmt.Sprint(index))
		}
		if seen[bot.ID] {
			continue
		}
		seen[bot.ID] = true
		if bot.Name == "" {
			bot.Name = "AI 助手"
		}
		if len([]rune(bot.Name)) > 24 {
			bot.Name = string([]rune(bot.Name)[:24])
		}
		if bot.Temperature < 0 || bot.Temperature > 2 {
			bot.Temperature = 0.7
		}
		bot.Triggers = normalizeTriggers(bot.Triggers)
		bot.Keywords = uniqueNonEmpty(bot.Keywords, 20)
		for i, kw := range bot.Keywords {
			if runes := []rune(kw); len(runes) > 32 {
				bot.Keywords[i] = string(runes[:32])
			}
		}
		bot.ContextTurns = clampInt(bot.ContextTurns, 1, 500, 12)
		bot.ReplyMaxRunes = clampInt(bot.ReplyMaxRunes, 60, 2000, 400)
		// 冷却允许 0 = 不限，所以 fallback 也必须是 0：clampInt 会把 0 换成 fallback，
		// 之前写 5 导致「选了不限，保存后又变回 5 秒」。
		bot.CooldownS = clampInt(bot.CooldownS, 0, 120, 0)
		bot.PerMinute = clampInt(bot.PerMinute, 1, 30, 6)
		bot.Persona = strings.TrimSpace(bot.Persona)
		if len([]rune(bot.Persona)) > 32 {
			bot.Persona = string([]rune(bot.Persona)[:32])
		}
		bot.MCPServerIDs = uniqueNonEmpty(bot.MCPServerIDs, 32)
		out = append(out, bot)
	}
	return out
}

// normalizeTriggers 只保留合法触发项，去重并按固定顺序输出（决定判定顺序，不能靠 map 迭代）。
func normalizeTriggers(list []string) []string {
	has := map[string]bool{}
	for _, raw := range list {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case BotTriggerMention:
			has[BotTriggerMention] = true
		case BotTriggerKeyword:
			has[BotTriggerKeyword] = true
		case BotTriggerAll:
			has[BotTriggerAll] = true
		}
	}
	out := make([]string, 0, 3)
	for _, name := range []string{BotTriggerAll, BotTriggerMention, BotTriggerKeyword} {
		if has[name] {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		out = append(out, BotTriggerMention)
	}
	return out
}

// 翻译引擎标识。与 internal/feature/translate 的 EngineID 一一对应，
// 是落盘值，不随界面文案变化（界面叫「阿里云翻译」也还是 aliyun）。
const (
	TranslateEngineAliyun  = "aliyun"
	TranslateEngineTencent = "tencent"
	TranslateEngineDeepL   = "deepl"

	// DefaultTranslateHotkey 是唤出迷你翻译面板的默认组合键（归一化写法）。
	DefaultTranslateHotkey = "ctrl+alt+t"
	// DefaultMiniPanelHotkey 是唤出迷你便签面板的默认组合键。
	DefaultMiniPanelHotkey = "ctrl+alt+n"
)

// 腾讯云机器翻译的地域；只有这三个在界面上出现。
const (
	TranslateRegionGuangzhou = "ap-guangzhou"
	TranslateRegionShanghai  = "ap-shanghai"
	TranslateRegionBeijing   = "ap-beijing"
)

// TranslateConfig 是翻译页与迷你面板的偏好。
//
// 密钥不在这里：AK/Secret 进系统密钥链，条目里只留 KeyRef。
type TranslateConfig struct {
	Engine        string            `json:"engine"`
	SourceLang    string            `json:"sourceLang"`
	TargetLang    string            `json:"targetLang"`
	HistoryMax    int               `json:"historyMax"`
	Panel         TranslatePanelCfg `json:"panel"`
	Hotkey        string            `json:"hotkey"`
	HotkeyEnabled bool              `json:"hotkeyEnabled"`
	Engines       []TranslateEngine `json:"engines,omitempty"`
}

// TranslateEngine 是一个引擎的启用状态与连接参数。
//
// Enabled 的语义是「用户保存过可用凭证并勾选了启用」：下拉只列 Enabled 的引擎，
// 没配过凭证的引擎不会出现在列表里，避免选中后必然失败。
type TranslateEngine struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	KeyRef  string `json:"keyRef,omitempty"`
	// Region 只对腾讯云有效；空值由调用方按广州处理。
	Region string `json:"region,omitempty"`
	// Plan 只对 DeepL 有效：free | pro；空值表示按密钥后缀 :fx 自动判定。
	Plan string `json:"plan,omitempty"`
	// Endpoint 覆盖默认域名（企业网关/自建代理），空值用官方地址。
	Endpoint string `json:"endpoint,omitempty"`
}

// TranslatePanelCfg 是迷你面板的尺寸、位置与两条开关。
//
// 布尔项是「缺省即开启」，靠 Default() 预置；WithDefaults 不去翻转显式的 false，
// 否则用户关掉的开关会在下次启动被悄悄打开（AGENTS 里 D-16 同类坑）。
type TranslatePanelCfg struct {
	Width  int  `json:"width"`
	Height int  `json:"height"`
	X      int  `json:"x"`
	Y      int  `json:"y"`
	HasPos bool `json:"hasPos"`
	// AlwaysOnTop 置顶；PasteClipboard 唤出时用剪贴板文本预填。
	AlwaysOnTop    bool    `json:"alwaysOnTop"`
	PasteClipboard bool    `json:"pasteClipboard"`
	Opacity        float32 `json:"opacity"`
}

// WithDefaults 补齐面板尺寸与透明度；布尔项保持调用方给的值。
func (p TranslatePanelCfg) WithDefaults() TranslatePanelCfg {
	if p.Width < 360 || p.Width > 640 {
		p.Width = 420
	}
	if p.Height < 200 || p.Height > 520 {
		p.Height = 250
	}
	if p.Opacity < 0.5 || p.Opacity > 1 {
		p.Opacity = 0.96
	}
	return p
}

// WithDefaults 归一化翻译偏好：引擎标识、语向、历史上限、热键与引擎条目。
//
// 只做「合法化」，不改用户意图：未知引擎回落阿里云、未知地域回落广州、
// 未知 DeepL 套餐当作自动判定（空串）。
func (c TranslateConfig) WithDefaults() TranslateConfig {
	c.Engine = strings.ToLower(strings.TrimSpace(c.Engine))
	switch c.Engine {
	case TranslateEngineAliyun, TranslateEngineTencent, TranslateEngineDeepL:
	default:
		c.Engine = TranslateEngineAliyun
	}
	c.SourceLang = strings.ToLower(strings.TrimSpace(c.SourceLang))
	c.TargetLang = strings.ToLower(strings.TrimSpace(c.TargetLang))
	if c.SourceLang == "" {
		c.SourceLang = "auto"
	}
	if c.TargetLang == "" {
		c.TargetLang = "zh"
	}
	if c.HistoryMax < 50 || c.HistoryMax > 1000 {
		c.HistoryMax = 200
	}
	if strings.TrimSpace(c.Hotkey) == "" {
		// 没写过热键 = 没关过它：补默认键并视为启用。
		// 用户要关掉时保留热键文本、把 HotkeyEnabled 置 false，这样还能显示「Ctrl+Alt+T（已关闭）」。
		c.Hotkey = DefaultTranslateHotkey
		c.HotkeyEnabled = true
	}
	if key := NormalizeHotkey(c.Hotkey); key != "" {
		c.Hotkey = key
	} else {
		// 手改配置写进了不支持的组合：回落默认键，避免注册必然失败。
		c.Hotkey = DefaultTranslateHotkey
	}

	if c.Panel.Width == 0 && c.Panel.Height == 0 {
		// 整个 panel 段从未写过：连布尔开关一起补默认（缺省即开启）。
		c.Panel = TranslatePanelCfg{AlwaysOnTop: true, PasteClipboard: true}
	}
	c.Panel = c.Panel.WithDefaults()

	engines := make([]TranslateEngine, 0, len(c.Engines))
	seen := make(map[string]bool, len(c.Engines))
	for _, raw := range c.Engines {
		id := strings.ToLower(strings.TrimSpace(raw.ID))
		switch id {
		case TranslateEngineAliyun, TranslateEngineTencent, TranslateEngineDeepL:
		default:
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		raw.ID = id
		if strings.TrimSpace(raw.KeyRef) == "" {
			raw.KeyRef = id
		}
		switch id {
		case TranslateEngineTencent:
			switch raw.Region {
			case TranslateRegionGuangzhou, TranslateRegionShanghai, TranslateRegionBeijing:
			default:
				raw.Region = TranslateRegionGuangzhou
			}
		default:
			raw.Region = ""
		}
		if id != TranslateEngineDeepL {
			raw.Plan = ""
		} else if raw.Plan != "free" && raw.Plan != "pro" {
			raw.Plan = ""
		}
		engines = append(engines, raw)
	}
	c.Engines = engines
	if c.Engine != "" && len(engines) > 0 && !seen[c.Engine] {
		// 选中的引擎被删掉了：回落到第一个已启用的，其次是第一个存在的。
		c.Engine = engines[0].ID
		for _, e := range engines {
			if e.Enabled {
				c.Engine = e.ID
				break
			}
		}
	}
	return c
}

// TranslateEngineByID 返回指定引擎的条目；不存在时返回零值与 false。
func (c TranslateConfig) TranslateEngineByID(id string) (TranslateEngine, bool) {
	for _, e := range c.Engines {
		if e.ID == id {
			return e, true
		}
	}
	return TranslateEngine{}, false
}

// UpsertEngine 写入或替换同 ID 的引擎条目（保存凭证后调用）。
func (c *TranslateConfig) UpsertEngine(e TranslateEngine) {
	for i := range c.Engines {
		if c.Engines[i].ID == e.ID {
			c.Engines[i] = e
			return
		}
	}
	c.Engines = append(c.Engines, e)
}

// ManualConfig 是速查手册的收藏。
type ManualConfig struct {
	// Favorites 是条目 id 列表；加载时会丢弃已不存在的手册条目。
	Favorites []string `json:"favorites,omitempty"`
}

// WithDefaults 去空白、去重并限制数量。
func (m ManualConfig) WithDefaults() ManualConfig {
	out := make([]string, 0, len(m.Favorites))
	seen := make(map[string]bool, len(m.Favorites))
	for _, id := range m.Favorites {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) == 500 {
			break
		}
	}
	m.Favorites = out
	return m
}

// RecommendConfig 是推荐软件远程更新的设置。
type RecommendConfig struct {
	// URL 是 Markdown 原文地址（GitHub raw）；为空时用内置默认。
	URL string `json:"url"`
}

// BackupConfig 是备份设置（WebDAV 与本地备份共用内容策略）。
type BackupConfig struct {
	WebDAV           WebDAVConfig `json:"webdav"`
	IncludeClipboard bool         `json:"includeClipboard"`
	// AutoHours 是自动上传间隔（小时）；0 表示关闭。上限 168（一周）。
	AutoHours int `json:"autoHours"`
	// LastUpload 是上次成功上传时间，用于自动上传的节流。
	LastUpload time.Time `json:"lastUpload,omitempty"`
	// LocalDir 是本地备份目录；为空时用 <数据根目录>/local-backups。
	LocalDir string `json:"localDir,omitempty"`
}

// WebDAVConfig 是连接参数；密码单独存系统密钥链，不在这里。
type WebDAVConfig struct {
	URL       string `json:"url"`
	Username  string `json:"username"`
	RemoteDir string `json:"remoteDir"`
}

// DefaultRecommendURL 是推荐软件列表的默认远程地址。
const DefaultRecommendURL = "https://raw.githubusercontent.com/xucux/devbox/main/assets/recommend/software.md"

// WithDefaults 补齐 WebDAV 默认目录并夹住自动上传间隔。
func (b BackupConfig) WithDefaults() BackupConfig {
	if strings.TrimSpace(b.WebDAV.RemoteDir) == "" {
		b.WebDAV.RemoteDir = "/DevBox"
	}
	if b.AutoHours < 0 {
		b.AutoHours = 0
	}
	if b.AutoHours > 168 {
		b.AutoHours = 168
	}
	return b
}

// EnvConfig 是环境变量页的记忆项。
type EnvConfig struct {
	// ManualJDKs 是用户手动添加的 JDK 根目录，重启后仍参与扫描。
	ManualJDKs []string `json:"manualJDKs,omitempty"`
}

// WithDefaults 归一化手动 JDK 列表：去空白、去重、限制条目数。
//
// 不截断路径长度：JDK 可能装在很深的目录里，截断后目录就失效了。
func (e EnvConfig) WithDefaults() EnvConfig {
	out := make([]string, 0, len(e.ManualJDKs))
	seen := make(map[string]bool, len(e.ManualJDKs))
	for _, path := range e.ManualJDKs {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		key := strings.ToLower(path)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, path)
		if len(out) == 32 {
			break
		}
	}
	e.ManualJDKs = out
	return e
}

// ClipboardConfig 是剪贴板历史的保留策略。
//
// 不加密落盘是既定决策（D-07），敏感内容的保护靠「备份默认排除」（D-02）；
// 这里只控制容量，避免复制大日志/大截图把 data.db 撑爆。
type ClipboardConfig struct {
	// MaxEntries 是非置顶条目的保留上限，超出按时间淘汰。
	MaxEntries int `json:"maxEntries"`
	// MaxTextKB 是单条文本的存储上限，超出截断并标记。
	MaxTextKB int `json:"maxTextKB"`
	// Paused 为真时暂停收录新内容，已有历史保留。
	//
	// 反向命名（而不是 Enabled）：旧配置文件没有这个字段时零值必须是「正在记录」，
	// 否则升级后剪贴板会「默认关闭」——这类缺省即关闭的坑别再踩（D-16）。
	Paused bool `json:"paused"`
	// IgnoreApps 是来源进程的可执行文件名（如 keepass.exe），不区分大小写。
	IgnoreApps []string `json:"ignoreApps,omitempty"`
	// SkipSecrets 打开后跳过疑似私钥/令牌的文本；默认关，启发式会有误杀（D-16）。
	SkipSecrets bool `json:"skipSecrets"`
}

// WithDefaults 补齐越界/缺失的值，并归一化忽略应用列表。
func (c ClipboardConfig) WithDefaults() ClipboardConfig {
	if c.MaxEntries < 50 || c.MaxEntries > 100000 {
		c.MaxEntries = 2000
	}
	if c.MaxTextKB < 8 || c.MaxTextKB > 16384 {
		c.MaxTextKB = 1024
	}
	c.IgnoreApps = NormalizeAppNames(c.IgnoreApps)
	return c
}

// NormalizeAppNames 去空白、去空项、忽略大小写去重，最多保留 64 项。
//
// 不强制转小写：展示时保留用户输入的样子，比较时由调用方统一小写。
func NormalizeAppNames(names []string) []string {
	out := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if runes := []rune(name); len(runes) > 128 {
			name = string(runes[:128])
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
		if len(out) == 64 {
			break
		}
	}
	return out
}

// NotesConfig 是笔记模块的界面记忆。
type NotesConfig struct {
	// LastOpened 是上次打开的笔记相对路径，启动时自动恢复。
	LastOpened string `json:"lastOpened,omitempty"`
	// HideList 为真时启动不显示左侧目录栏（header 图标按钮可恢复）。
	HideList bool `json:"hideList,omitempty"`
	// View 是上次的视图模式：edit | split | preview，缺省 edit。
	View string `json:"view,omitempty"`
	// AutoSave 为真时停手后自动保存当前笔记；缺省关闭，手动点保存图标或 Ctrl/⌘+S 落盘。
	AutoSave bool `json:"autoSave,omitempty"`
	// ListWidth 是左侧目录栏宽度（像素），0 表示使用默认宽度；由中间分栏拖拽写入。
	ListWidth float32 `json:"listWidth,omitempty"`
}

// UIConfig 是界面偏好。
type UIConfig struct {
	Lang             string          `json:"lang"` // zh-CN | en-US
	Theme            string          `json:"theme"`
	Mode             string          `json:"mode"` // light | dark | system
	SidebarCollapsed bool            `json:"sidebarCollapsed"`
	MiniPanel        MiniPanelConfig `json:"miniPanel"`
	// TitlebarTools 是固定到标题栏的工具箱工具 ID，顺序即显示顺序。
	// 未知 ID 与数量上限由外壳对照工具目录过滤（core 不认识 feature）。
	TitlebarTools []string `json:"titlebarTools,omitempty"`
}

// NormalizeTitlebarTools 去空白、去空项、保序去重；不校验 ID 是否真实存在。
func NormalizeTitlebarTools(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MiniPanelConfig 是迷你便签面板的尺寸、位置与透明度（D-06：记忆上次位置）。
type MiniPanelConfig struct {
	Opacity     float32 `json:"opacity"` // 0.5 ~ 1.0
	Width       int     `json:"width"`   // 逻辑像素
	Height      int     `json:"height"`
	AlwaysOnTop bool    `json:"alwaysOnTop"`
	// Hotkey/HotkeyEnabled 是唤出迷你面板的系统级快捷键。
	Hotkey        string `json:"hotkey"`
	HotkeyEnabled bool   `json:"hotkeyEnabled"`
	// X/Y 是上次的屏幕坐标；HasPos 为 false 时交给系统摆放。
	X      int  `json:"x"`
	Y      int  `json:"y"`
	HasPos bool `json:"hasPos"`
}

// WithDefaults 补齐越界/缺失的面板参数与热键。
func (m MiniPanelConfig) WithDefaults() MiniPanelConfig {
	if m.Opacity < 0.5 || m.Opacity > 1 {
		m.Opacity = 0.92
	}
	if m.Width < 240 || m.Width > 900 {
		m.Width = 340
	}
	if m.Height < 240 || m.Height > 1200 {
		m.Height = 460
	}
	if strings.TrimSpace(m.Hotkey) == "" {
		// 同翻译面板：没写过 = 没关过，补默认键并视为启用。
		m.Hotkey = DefaultMiniPanelHotkey
		m.HotkeyEnabled = true
	}
	if key := NormalizeHotkey(m.Hotkey); key != "" {
		m.Hotkey = key
	} else {
		m.Hotkey = DefaultMiniPanelHotkey
	}
	return m
}

// ShortcutBinding 是一条系统级全局快捷键的当前值。
//
// Keys 用 core.NormalizeHotkey 的规范写法；Enabled 为 false 时不注册但仍保留文本，
// 这样设置页能显示「Ctrl+Alt+T（已关闭）」。
type ShortcutBinding struct {
	Keys    string
	Enabled bool
}

// ShortcutSettings 是设置页「快捷键」分类展示的两条系统级热键。
//
// 应用内的 Primary 快捷键（Ctrl+K、Ctrl+S 等）固定，不进入这里。
type ShortcutSettings struct {
	MiniPanel ShortcutBinding
	Translate ShortcutBinding
}

// LogConfig 是日志设置。
type LogConfig struct {
	Level string `json:"level"` // debug | info | warn | error
}

// Default 返回出厂配置。
func Default() *Config {
	return &Config{
		Version: ConfigVersion,
		UI: UIConfig{
			Lang:  "zh-CN",
			Theme: "mono",
			Mode:  "dark",
			MiniPanel: MiniPanelConfig{
				Opacity: 0.92, Width: 340, Height: 460, AlwaysOnTop: true,
				Hotkey: DefaultMiniPanelHotkey, HotkeyEnabled: true,
			},
		},
		Clipboard: ClipboardConfig{MaxEntries: 2000, MaxTextKB: 1024},
		Recommend: RecommendConfig{URL: DefaultRecommendURL},
		Backup:    BackupConfig{WebDAV: WebDAVConfig{RemoteDir: "/DevBox"}},
		Update:    UpdateConfig{Source: UpdateSourceGitHub, Mirror: DefaultUpdateMirror, LANShare: true},
		MCP:       MCPConfig{Transport: "auto", TimeoutS: 30},
		AIChat: AIChatConfig{
			Mode:            AIChatModeSSE,
			Temperature:     0.7,
			TranslatePrompt: DefaultTranslatePrompt,
			TranslateTarget: "中文",
		},
		Translate: TranslateConfig{
			Engine:        TranslateEngineAliyun,
			SourceLang:    "auto",
			TargetLang:    "zh",
			HistoryMax:    200,
			Hotkey:        DefaultTranslateHotkey,
			HotkeyEnabled: true,
			Panel: TranslatePanelCfg{
				Width: 420, Height: 250,
				AlwaysOnTop: true, PasteClipboard: true, Opacity: 0.96,
			},
		},
		Log: LogConfig{Level: "info"},
		Proxy: ProxyConfig{
			Port:        DefaultProxyPort,
			MaxRecords:  DefaultProxyMaxRecords,
			BodyLimitKB: DefaultProxyBodyLimitKB,
		},
	}
}

// Load 读取配置；文件不存在时写入默认配置，损坏时备份原文件并回落默认值。
func Load(p Paths) (*Config, error) {
	raw, err := os.ReadFile(p.ConfigPath())
	if os.IsNotExist(err) {
		cfg := Default()
		if saveErr := Save(p, cfg); saveErr != nil {
			return cfg, fmt.Errorf("写入默认配置失败: %w", saveErr)
		}
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取配置失败: %w", err)
	}

	cfg := Default()
	if err := json.Unmarshal(raw, cfg); err != nil {
		broken := p.ConfigPath() + ".broken"
		_ = os.WriteFile(broken, raw, 0o644)
		return Default(), fmt.Errorf("配置解析失败（已备份到 %s）: %w", broken, err)
	}
	if err := migrate(cfg); err != nil {
		return Default(), err
	}
	applyDefaults(cfg)
	return cfg, nil
}

// Save 原子写配置：先写同目录临时文件再 rename，避免断电留下半截 JSON。
func Save(p Paths, cfg *Config) error {
	cfg.Version = ConfigVersion
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	target := p.ConfigPath()
	tmp := filepath.Join(p.Root, ConfigFile+".tmp")
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("写入临时配置失败: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换配置失败: %w", err)
	}
	return nil
}

// migrate 按版本顺序升级；目前只有 v1，占位保持调用点稳定。
func migrate(cfg *Config) error {
	if cfg.Version > ConfigVersion {
		return fmt.Errorf("配置版本 %d 高于程序支持的 %d，请升级 DevBox", cfg.Version, ConfigVersion)
	}
	// 未来：for cfg.Version < 2 { ...; cfg.Version = 2 }
	return nil
}

// applyDefaults 补齐空字段，保证旧文件与新字段共存。
func applyDefaults(cfg *Config) {
	def := Default()
	if cfg.UI.Lang == "" {
		cfg.UI.Lang = def.UI.Lang
	}
	if cfg.UI.Theme == "" {
		cfg.UI.Theme = def.UI.Theme
	}
	if cfg.UI.Mode == "" {
		cfg.UI.Mode = def.UI.Mode
	}
	if cfg.Log.Level == "" {
		cfg.Log.Level = def.Log.Level
	}
	if cfg.UI.MiniPanel == (MiniPanelConfig{}) {
		cfg.UI.MiniPanel = def.UI.MiniPanel
	}
	cfg.UI.MiniPanel = cfg.UI.MiniPanel.WithDefaults()
	cfg.UI.TitlebarTools = NormalizeTitlebarTools(cfg.UI.TitlebarTools)
	cfg.Clipboard = cfg.Clipboard.WithDefaults()
	cfg.Env = cfg.Env.WithDefaults()
	cfg.Manual = cfg.Manual.WithDefaults()
	if cfg.Recommend.URL == "" {
		cfg.Recommend.URL = DefaultRecommendURL
	}
	cfg.Backup = cfg.Backup.WithDefaults()
	cfg.AIChat = cfg.AIChat.WithDefaults()
	cfg.MCP = cfg.MCP.WithDefaults()
	cfg.Proxy = cfg.Proxy.WithDefaults()
	// 整个 translate 段缺失（旧配置文件）时连布尔开关一起取默认；
	// 只要用户改过任意一项，就只做合法化，不翻转他关掉的开关。
	if cfg.Translate.Hotkey == "" && cfg.Translate.Engine == "" && len(cfg.Translate.Engines) == 0 {
		cfg.Translate = def.Translate
	} else {
		cfg.Translate = cfg.Translate.WithDefaults()
	}
	cfg.Update.Source = NormalizeUpdateSource(cfg.Update.Source)
	if mirror, err := NormalizeUpdateMirror(cfg.Update.Mirror); err == nil {
		cfg.Update.Mirror = mirror
	} else {
		// 配置里存了非法镜像（手改 config.json）：回落默认，保证更新可用。
		cfg.Update.Mirror = DefaultUpdateMirror
	}
	if cfg.Version == 0 {
		cfg.Version = ConfigVersion
	}
}

// clampInt 把值夹到 [lo, hi]；零值（未设置）回落 fallback。
func clampInt(v, lo, hi, fallback int) int {
	if v == 0 {
		v = fallback
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// uniqueNonEmpty 去空白、去重并限制条数，保持原顺序。
func uniqueNonEmpty(list []string, limit int) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, raw := range list {
		value := strings.TrimSpace(raw)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// stableIDSuffix 用内容派生 8 位短标识（sha1 只取定长，不是安全用途）。
func stableIDSuffix(parts ...string) string {
	sum := sha1.Sum([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:4])
}
