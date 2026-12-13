package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/kit"
)

// DeepL 的探活文本与接口版本。
const (
	deeplProbeText = "hi"
	deeplAPI       = "/v2"
)

// DeepLOptions 是构造 DeepL 引擎所需的参数。
type DeepLOptions struct {
	AuthKey string
	// Plan 是 free | pro；空值按密钥后缀 :fx 自动判定。
	Plan string
	// Endpoint 覆盖完整服务地址（企业网关）；空值按 Plan/密钥选官方地址。
	Endpoint string
	HTTP     *http.Client
	I18n     *kit.I18n
}

// deeplEngine 实现 Engine。
type deeplEngine struct {
	authKey string
	base    string
	client  *http.Client
	i18n    *kit.I18n
}

// NewDeepL 构造 DeepL 引擎。
func NewDeepL(o DeepLOptions) Engine {
	return &deeplEngine{
		authKey: strings.TrimSpace(o.AuthKey),
		base:    deeplBaseURL(o),
		client:  newClient(o.HTTP),
		i18n:    o.I18n,
	}
}

// deeplBaseURL 决定用 Free 还是 Pro 域名。
//
// Free 版密钥以 :fx 结尾（官方约定）；用户显式配了 Plan 或 Endpoint 时以配置为准，
// 因为自建网关/代理的密钥不一定带后缀。
func deeplBaseURL(o DeepLOptions) string {
	if override := normalizeBaseURL(o.Endpoint, ""); override != "" {
		return override
	}
	switch strings.ToLower(strings.TrimSpace(o.Plan)) {
	case "free":
		return deeplFreeURL
	case "pro":
		return deeplEndpoint
	}
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(o.AuthKey)), ":fx") {
		return deeplFreeURL
	}
	return deeplEndpoint
}

// ID 实现 Engine。
func (e *deeplEngine) ID() EngineID { return EngineDeepL }

// Label 实现 Engine。
func (e *deeplEngine) Label() string { return EngineLabel(e.i18n, EngineDeepL) }

// deeplRequest 是 /v2/translate 的请求体。
//
// source_lang 为空时整个字段不出现，这就是 DeepL 的「自动检测」：
// 它没有 "auto" 这个字面值，传空串会被当成非法语种。
type deeplRequest struct {
	Text       []string `json:"text"`
	TargetLang string   `json:"target_lang"`
	SourceLang string   `json:"source_lang,omitempty"`
}

// deeplResponse 是 /v2/translate 的响应体。
type deeplResponse struct {
	Translations []struct {
		DetectedSourceLanguage string `json:"detected_source_language"`
		Text                   string `json:"text"`
	} `json:"translations"`
}

// deeplUsage 是 /v2/usage 的响应体。
type deeplUsage struct {
	CharacterCount int64 `json:"character_count"`
	CharacterLimit int64 `json:"character_limit"`
}

// Translate 实现 Engine。
func (e *deeplEngine) Translate(ctx context.Context, req Request) (Result, error) {
	start := time.Now()
	if strings.TrimSpace(req.Text) == "" {
		return Result{}, emptyTextError()
	}
	if e.authKey == "" {
		return Result{}, notConfiguredError(EngineDeepL)
	}

	payload := deeplRequest{Text: []string{req.Text}}
	if code, ok := LangCodeFor(EngineDeepL, req.Source); ok {
		payload.SourceLang = code // auto → ""，字段被 omitempty 去掉
	} else {
		return Result{}, unsupportedLangError(EngineDeepL, req.Source)
	}
	target, ok := LangCodeFor(EngineDeepL, req.Target)
	if !ok || target == "" {
		// target 为 LangAuto 时码值是空串，这里一并拒绝：DeepL 没有「翻译成自动」。
		return Result{}, unsupportedLangError(EngineDeepL, req.Target)
	}
	payload.TargetLang = target

	raw, err := json.Marshal(payload)
	if err != nil {
		return Result{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, e.base+deeplAPI+"/translate", bytes.NewReader(raw))
	if err != nil {
		return Result{}, networkError(EngineDeepL, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "DeepL-Auth-Key "+e.authKey)

	body, status, err := e.do(httpReq)
	if err != nil {
		return Result{}, err
	}
	if status != http.StatusOK {
		return Result{}, deeplError(status, body)
	}
	var resp deeplResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return Result{}, httpError(EngineDeepL, status, body)
	}
	if len(resp.Translations) == 0 || strings.TrimSpace(resp.Translations[0].Text) == "" {
		return Result{}, badResponseError(EngineDeepL, status, body)
	}
	return Result{
		Text:     resp.Translations[0].Text,
		Detected: DetectLang(EngineDeepL, resp.Translations[0].DetectedSourceLanguage),
		Chars:    utf8.RuneCountInString(req.Text),
		Elapsed:  time.Since(start),
	}, nil
}

// Probe 实现 Engine：/v2/usage 既验证密钥，又拿到已翻译字符与配额。
func (e *deeplEngine) Probe(ctx context.Context) (Probe, error) {
	start := time.Now()
	if e.authKey == "" {
		return Probe{}, notConfiguredError(EngineDeepL)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+deeplAPI+"/usage", nil)
	if err != nil {
		return Probe{}, networkError(EngineDeepL, err)
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "DeepL-Auth-Key "+e.authKey)

	body, status, err := e.do(httpReq)
	if err != nil {
		return Probe{}, err
	}
	if status != http.StatusOK {
		return Probe{}, deeplError(status, body)
	}
	var usage deeplUsage
	if err := json.Unmarshal(body, &usage); err != nil {
		return Probe{}, httpError(EngineDeepL, status, body)
	}
	return Probe{Latency: time.Since(start), Used: usage.CharacterCount, Limit: usage.CharacterLimit}, nil
}

// do 发请求并读回响应体（限制 1MB）。
func (e *deeplEngine) do(req *http.Request) ([]byte, int, error) {
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, 0, networkError(EngineDeepL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, networkError(EngineDeepL, err)
	}
	return body, resp.StatusCode, nil
}
