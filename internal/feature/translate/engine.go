// Package translate 是「翻译」功能：云翻译引擎接入、文本翻译页与快捷迷你面板。
//
// 本包按协议拆文件：
//
//	engine.go          跨引擎契约（标识、接口、请求/结果、错误类型）
//	langmap.go         内部语种 ↔ 三家引擎的码表（最容易抄错的地方）
//	engine_aliyun.go   阿里云 OpenAPI（RPC 签名 v1.0 + TranslateGeneral）
//	engine_tencent.go  腾讯云 TMT（TC3-HMAC-SHA256 + TextTranslate）
//	engine_deepl.go    DeepL（/v2/translate + /v2/usage）
//	errtext.go         厂商错误码 → 人话
//	secret.go          系统密钥链读写与引擎装配
//
// P0 只有这些：不声明界面、不碰窗口。
package translate

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

// EngineID 是引擎的稳定标识，与 core.TranslateEngine.ID 落盘值一致。
type EngineID string

const (
	EngineAliyun  EngineID = "aliyun"
	EngineTencent EngineID = "tencent"
	EngineDeepL   EngineID = "deepl"
)

// 三家引擎的默认地址；Endpoint 配置可覆盖（企业网关/自建代理）。
const (
	aliyunEndpoint  = "https://mt.aliyuncs.com/"
	tencentEndpoint = "https://tmt.tencentcloudapi.com/"
	deeplEndpoint   = "https://api.deepl.com"
	deeplFreeURL    = "https://api-free.deepl.com"
)

// engineTimeout 是单次 HTTP 请求的上限。
//
// 4000 字的单片在正常网络下 1~3 秒；20 秒足够覆盖慢速代理，又不会让「停止」看起来失灵
// （调用方还可以用 ctx 提前取消）。
const engineTimeout = 20 * time.Second

// EngineIDs 返回全部引擎，顺序即界面展示顺序。
func EngineIDs() []EngineID {
	return []EngineID{EngineAliyun, EngineTencent, EngineDeepL}
}

// NormalizeEngineID 把外部字符串归一化成受支持的引擎；未知值回落阿里云。
func NormalizeEngineID(raw string) EngineID {
	switch EngineID(strings.ToLower(strings.TrimSpace(raw))) {
	case EngineTencent:
		return EngineTencent
	case EngineDeepL:
		return EngineDeepL
	}
	return EngineAliyun
}

// EngineLabel 返回引擎在界面上的名字（已按当前语言）。
func EngineLabel(i18n *kit.I18n, id EngineID) string {
	switch id {
	case EngineTencent:
		return text(i18n, "translate.engine.tencent", "腾讯云翻译")
	case EngineDeepL:
		return text(i18n, "translate.engine.deepl", "DeepL 翻译")
	}
	return text(i18n, "translate.engine.aliyun", "阿里云翻译")
}

// Request 是一次翻译请求。Source 为 LangAuto 时由引擎自检。
type Request struct {
	Text   string
	Source LangCode
	Target LangCode
}

// Result 是一次翻译结果。Detected 可能为空（引擎没回报源语种）。
type Result struct {
	Text     string
	Detected LangCode
	Chars    int // 送出的字符数（按 rune 计），用于界面统计
	// Chunks 是这次翻译拆了几片；1 表示一次请求。引擎自己填 0，由分片层统一设置。
	Chunks  int
	Elapsed time.Duration
}

// Probe 是「测试连接」的结果。Used/Limit 只有 DeepL 有（/v2/usage），其余为 0。
type Probe struct {
	Latency time.Duration
	Used    int64
	Limit   int64
}

// Engine 是一个翻译引擎。实现必须并发安全：页面与迷你面板可能同时发起请求。
type Engine interface {
	ID() EngineID
	// Label 返回已本地化的名字。
	Label() string
	Translate(ctx context.Context, req Request) (Result, error)
	// Probe 用最小代价验证凭证是否可用，并尽量带上用量。
	Probe(ctx context.Context) (Probe, error)
}

// EngineError 是一次引擎调用失败的结构化描述。
//
// Error() 只给人话（日志与兜底用）；Message(i18n) 走词典。厂商原始码与响应片段留在
// Code/Status/Detail 里，供界面的「复制详情」使用，不直接铺在页面上。
type EngineError struct {
	Engine EngineID
	Code   string // 厂商错误码原文；网络类失败为空
	Status int    // HTTP 状态码
	Detail string // 响应片段（已截断），用于排查
	Key    string // i18n 键
	// Fallback 是词典缺失时的中文兜底。
	Fallback string
}

// Error 实现 error；默认给中文，避免日志里只有一串英文码。
func (e *EngineError) Error() string { return e.Fallback }

// Message 返回当前语言下的一句话。
func (e *EngineError) Message(i18n *kit.I18n) string {
	if e == nil {
		return ""
	}
	return text(i18n, e.Key, e.Fallback)
}

// ErrNotConfigured 表示该引擎还没有保存过凭证。
var ErrNotConfigured = errors.New("翻译引擎尚未配置凭证")

// IsNotConfigured 判断错误是否只是「还没配凭证」。
//
// 界面据此显示「去配置」引导，而不是把红字错误铺在页面上；两种形态都算：
// 直接返回的哨兵错误，以及引擎构造时带引擎名的 EngineError。
func IsNotConfigured(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotConfigured) {
		return true
	}
	var ee *EngineError
	return errors.As(err, &ee) && ee.Code == "NotConfigured"
}

// ErrorText 把任意错误翻成界面可用的一句话。
//
// 引擎错误走自己的词典；超时/取消单独说清楚（比 "context deadline exceeded" 有用）；
// 其余交给 kit.Humanize（保留原文，方便用户搜索）。
func ErrorText(i18n *kit.I18n, err error) string {
	if err == nil {
		return ""
	}
	var ee *EngineError
	if errors.As(err, &ee) {
		return ee.Message(i18n)
	}
	switch {
	case errors.Is(err, ErrNotConfigured):
		return text(i18n, "translate.err.notConfigured", "还没有配置该引擎的凭证")
	case errors.Is(err, context.DeadlineExceeded):
		return text(i18n, "translate.err.timeout", "请求超时，请检查网络或代理")
	case errors.Is(err, context.Canceled):
		return text(i18n, "translate.err.canceled", "已取消")
	}
	return kit.Humanize(err)
}

// newClient 返回引擎用的 HTTP 客户端。
//
// 不自定义 Transport：沿用 http.DefaultTransport，这样 HTTP_PROXY/HTTPS_PROXY 与系统代理
// 行为与 AIChat 一致（用户设的代理对两个功能同时生效）。
func newClient(provided *http.Client) *http.Client {
	if provided != nil {
		return provided
	}
	return &http.Client{Timeout: engineTimeout}
}

// normalizeBaseURL 归一化用户覆盖的服务地址：去尾部斜杠、校验 scheme 与 host。
//
// 手改配置写了个坏地址时不抛错，直接回落官方地址——一个错域名不该让整页不可用。
func normalizeBaseURL(raw, fallback string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return fallback
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fallback
	}
	return strings.TrimRight(u.String(), "/")
}

// normalizeEndpoint 在 normalizeBaseURL 之上补一个根路径，用于 RPC 风格接口（阿里云）。
func normalizeEndpoint(raw, fallback string) string {
	return normalizeBaseURL(raw, fallback) + "/"
}

// truncateDetail 截断厂商响应，避免把整页 HTML 塞进界面与日志。
func truncateDetail(raw []byte) string {
	const max = 500
	s := strings.TrimSpace(string(raw))
	if len(s) <= max {
		return s
	}
	// 按字节截断可能切在 UTF-8 中间；多留一点再退到 rune 边界。
	cut := max
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// utf8Start 判断 b 是不是一个 UTF-8 字符的首字节。
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
