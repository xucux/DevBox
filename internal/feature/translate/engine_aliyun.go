package translate

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/kit"
)

// 阿里云机器翻译（通用版）的固定参数。
//
// 走 RPC 风格的签名 v1.0（HMAC-SHA1）：实现短、可向量化测试；若将来该服务强制 ACS3，
// 只换本文件的签名函数，Request/Result 与上层不动。
const (
	aliyunAPIVersion = "2018-10-12"
	aliyunAction     = "TranslateGeneral"
	// aliyunProbeText 是探活用的最小文本（1 个词，计费可忽略）。
	aliyunProbeText = "hi"
)

// AliyunOptions 是构造阿里云引擎所需的参数。
type AliyunOptions struct {
	AccessKeyID     string
	AccessKeySecret string
	// Endpoint 覆盖默认域名（企业网关）；空值用 https://mt.aliyuncs.com/。
	Endpoint string
	HTTP     *http.Client
	I18n     *kit.I18n
	// Now / Nonce 用于测试固定时间戳与随机串；生产留空。
	Now   func() time.Time
	Nonce func() string
}

// aliyunEngine 实现 Engine。
type aliyunEngine struct {
	o        AliyunOptions
	client   *http.Client
	endpoint string
	now      func() time.Time
	nonce    func() string
	i18n     *kit.I18n
}

// NewAliyun 构造阿里云引擎。
func NewAliyun(o AliyunOptions) Engine {
	e := &aliyunEngine{
		o:        o,
		client:   newClient(o.HTTP),
		endpoint: normalizeEndpoint(o.Endpoint, aliyunEndpoint),
		now:      o.Now,
		nonce:    o.Nonce,
		i18n:     o.I18n,
	}
	if e.now == nil {
		e.now = time.Now
	}
	if e.nonce == nil {
		e.nonce = randomNonce
	}
	return e
}

// ID 实现 Engine。
func (e *aliyunEngine) ID() EngineID { return EngineAliyun }

// Label 实现 Engine。
func (e *aliyunEngine) Label() string { return EngineLabel(e.i18n, EngineAliyun) }

// aliyunResponse 是 TranslateGeneral 的响应体。
//
// Code 既可能是 200（数字）也可能是 "InvalidAccessKeyId.NotFound"（字符串），
// 用 RawMessage 收下再判断——只按 int 解会在错误分支直接失败。
type aliyunResponse struct {
	Code      json.RawMessage `json:"Code"`
	Message   string          `json:"Message"`
	RequestID string          `json:"RequestId"`
	Data      struct {
		Translated       string `json:"Translated"`
		WordCount        string `json:"WordCount"`
		DetectedLanguage string `json:"DetectedLanguage"`
	} `json:"Data"`
}

// codeText 返回 Code 的字符串形式；缺失返回空串。
func (r aliyunResponse) codeText() string {
	raw := strings.TrimSpace(string(r.Code))
	if raw == "" || raw == "null" {
		return ""
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(r.Code, &s); err == nil {
			return s
		}
	}
	return raw
}

// Translate 实现 Engine。
func (e *aliyunEngine) Translate(ctx context.Context, req Request) (Result, error) {
	start := time.Now()
	if strings.TrimSpace(req.Text) == "" {
		return Result{}, emptyTextError()
	}
	src, ok := LangCodeFor(EngineAliyun, req.Source)
	if !ok {
		return Result{}, unsupportedLangError(EngineAliyun, req.Source)
	}
	dst, ok := LangCodeFor(EngineAliyun, req.Target)
	if !ok {
		return Result{}, unsupportedLangError(EngineAliyun, req.Target)
	}

	params := map[string]string{
		"Action":           aliyunAction,
		"Version":          aliyunAPIVersion,
		"Format":           "JSON",
		"AccessKeyId":      e.o.AccessKeyID,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureVersion": "1.0",
		"SignatureNonce":   e.nonce(),
		"Timestamp":        e.now().UTC().Format("2006-01-02T15:04:05Z"),
		"FormatType":       "text",
		"Scene":            "general",
		"SourceLanguage":   src,
		"TargetLanguage":   dst,
		"SourceText":       req.Text,
	}
	canonical := aliyunCanonical(params)
	params["Signature"] = aliyunSignature(e.o.AccessKeySecret, aliyunStringToSign(canonical))

	form := make(url.Values, len(params))
	for k, v := range params {
		form.Set(k, v)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Result{}, networkError(EngineAliyun, err)
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := e.client.Do(httpReq)
	if err != nil {
		return Result{}, networkError(EngineAliyun, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, networkError(EngineAliyun, err)
	}

	var payload aliyunResponse
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Result{}, httpError(EngineAliyun, resp.StatusCode, raw)
	}
	code := payload.codeText()
	if resp.StatusCode != http.StatusOK || (code != "" && code != "200") {
		return Result{}, aliyunError(resp.StatusCode, code, payload.Message, raw)
	}
	if strings.TrimSpace(payload.Data.Translated) == "" {
		return Result{}, badResponseError(EngineAliyun, resp.StatusCode, raw)
	}
	return Result{
		Text:     payload.Data.Translated,
		Detected: DetectLang(EngineAliyun, payload.Data.DetectedLanguage),
		Chars:    utf8.RuneCountInString(req.Text),
		Elapsed:  time.Since(start),
	}, nil
}

// Probe 实现 Engine：用最小文本验证 AK 是否可用。
func (e *aliyunEngine) Probe(ctx context.Context) (Probe, error) {
	start := time.Now()
	if _, err := e.Translate(ctx, Request{Text: aliyunProbeText, Source: LangAuto, Target: LangZH}); err != nil {
		return Probe{}, err
	}
	return Probe{Latency: time.Since(start)}, nil
}

// aliyunPercentEncode 按阿里云 RPC 规范编码：RFC3986 之后把 + 换回 %20、* 换 %2A、%7E 换 ~。
//
// Go 的 url.QueryEscape 把空格编成 '+'、把 * 编成 %2A、把 ~ 原样保留，
// 所以这里只需要补第一处；后两条保留是为了以后换实现时不出偏差。
func aliyunPercentEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

// aliyunCanonical 把参数按名字 ASCII 排序后拼成 name=value&… 的形式。
func aliyunCanonical(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliyunPercentEncode(k)+"="+aliyunPercentEncode(params[k]))
	}
	return strings.Join(parts, "&")
}

// aliyunStringToSign 是 "POST&%2F&" + 编码后的 canonical。
func aliyunStringToSign(canonical string) string {
	return "POST&" + aliyunPercentEncode("/") + "&" + aliyunPercentEncode(canonical)
}

// aliyunSignature 是 Base64(HMAC-SHA1(Secret+"&", StringToSign))。
func aliyunSignature(secret, stringToSign string) string {
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// randomNonce 生成签名随机串（32 位十六进制）。
func randomNonce() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// crypto/rand 失败极罕见；用时间戳兜底，至少不会让签名重放到同一串。
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}
