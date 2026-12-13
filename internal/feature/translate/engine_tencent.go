package translate

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 腾讯云机器翻译（TMT）的固定参数。
//
// 签名是 TC3-HMAC-SHA256：canonical request → string to sign → 逐级派生密钥。
// 最容易错的两点写在 tencentCanonicalRequest 的注释里（content-type 的空格、host 必须与 URL 一致）。
const (
	tencentAPIVersion = "2018-03-21"
	tencentAction     = "TextTranslate"
	tencentService    = "tmt"
	tencentProbeText  = "hi"
	// tencentContentType 必须与真正发出的 Header 完全一致，签名才能通过。
	tencentContentType = "application/json; charset=utf-8"
)

// TencentOptions 是构造腾讯云引擎所需的参数。
type TencentOptions struct {
	SecretID  string
	SecretKey string
	// Region 是机器翻译地域；空值用广州。
	Region string
	// Endpoint 覆盖默认域名；企业网关最好只换 host，签名里的 URI 会用它的路径。
	Endpoint string
	HTTP     *http.Client
	I18n     *kit.I18n
	// Now 用于测试固定时间戳；生产留空。
	Now func() time.Time
}

// tencentEngine 实现 Engine。
type tencentEngine struct {
	o        TencentOptions
	client   *http.Client
	endpoint string // 不带尾部斜杠
	host     string
	uri      string // 参与签名的路径，官方接口是 "/"
	region   string
	now      func() time.Time
	i18n     *kit.I18n
}

// NewTencent 构造腾讯云引擎。
func NewTencent(o TencentOptions) Engine {
	base := normalizeBaseURL(o.Endpoint, strings.TrimRight(tencentEndpoint, "/"))
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		base = strings.TrimRight(tencentEndpoint, "/")
		parsed, _ = url.Parse(base)
	}
	uri := "/"
	if parsed != nil && parsed.Path != "" {
		uri = parsed.Path
		if !strings.HasPrefix(uri, "/") {
			uri = "/" + uri
		}
	}
	region := strings.TrimSpace(o.Region)
	if region == "" {
		region = core.TranslateRegionGuangzhou
	}
	e := &tencentEngine{
		o:        o,
		client:   newClient(o.HTTP),
		endpoint: base,
		host:     parsed.Host,
		uri:      uri,
		region:   region,
		now:      o.Now,
		i18n:     o.I18n,
	}
	if e.now == nil {
		e.now = time.Now
	}
	return e
}

// ID 实现 Engine。
func (e *tencentEngine) ID() EngineID { return EngineTencent }

// Label 实现 Engine。
func (e *tencentEngine) Label() string { return EngineLabel(e.i18n, EngineTencent) }

// tencentRequest 是 TextTranslate 的请求体。
//
// 用结构体而不是 map：字段顺序固定，签名用的字节与测试向量可复现
// （ProjectId/Source/SourceText/Target 恰好也是字母序）。
type tencentRequest struct {
	ProjectID  int    `json:"ProjectId"`
	Source     string `json:"Source"`
	SourceText string `json:"SourceText"`
	Target     string `json:"Target"`
}

// tencentResponse 是 TextTranslate 的响应体。
//
// 腾讯云的业务错误也返回 HTTP 200，错误在 Response.Error 里，所以必须先看 Error。
type tencentResponse struct {
	Response struct {
		Source     string `json:"Source"`
		Target     string `json:"Target"`
		TargetText string `json:"TargetText"`
		RequestID  string `json:"RequestId"`
		Error      *struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
		} `json:"Error"`
	} `json:"Response"`
}

// Translate 实现 Engine。
func (e *tencentEngine) Translate(ctx context.Context, req Request) (Result, error) {
	start := time.Now()
	if strings.TrimSpace(req.Text) == "" {
		return Result{}, emptyTextError()
	}
	src, ok := LangCodeFor(EngineTencent, req.Source)
	if !ok {
		return Result{}, unsupportedLangError(EngineTencent, req.Source)
	}
	dst, ok := LangCodeFor(EngineTencent, req.Target)
	if !ok {
		return Result{}, unsupportedLangError(EngineTencent, req.Target)
	}

	payload, err := json.Marshal(tencentRequest{
		ProjectID:  0,
		Source:     src,
		SourceText: req.Text,
		Target:     dst,
	})
	if err != nil {
		return Result{}, fmt.Errorf("序列化腾讯云请求失败: %w", err)
	}

	ts := e.now().Unix()
	date := time.Unix(ts, 0).UTC().Format("2006-01-02")
	canonical := tencentCanonicalRequest(e.uri, e.host, tencentContentType, payload)
	stringToSign := tencentStringToSign(ts, date, canonical)
	signature := tencentSignature(e.o.SecretKey, date, stringToSign)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint+"/", bytes.NewReader(payload))
	if err != nil {
		return Result{}, networkError(EngineTencent, err)
	}
	httpReq.Host = e.host
	httpReq.Header.Set("Content-Type", tencentContentType)
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("X-TC-Action", tencentAction)
	httpReq.Header.Set("X-TC-Version", tencentAPIVersion)
	httpReq.Header.Set("X-TC-Timestamp", strconv.FormatInt(ts, 10))
	httpReq.Header.Set("X-TC-Region", e.region)
	httpReq.Header.Set("Authorization", tencentAuthorization(e.o.SecretID, date, signature))

	resp, err := e.client.Do(httpReq)
	if err != nil {
		return Result{}, networkError(EngineTencent, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, networkError(EngineTencent, err)
	}

	var body tencentResponse
	if err := json.Unmarshal(raw, &body); err != nil {
		return Result{}, httpError(EngineTencent, resp.StatusCode, raw)
	}
	if body.Response.Error != nil {
		return Result{}, tencentError(resp.StatusCode, body.Response.Error.Code, body.Response.Error.Message, raw)
	}
	if resp.StatusCode != http.StatusOK {
		return Result{}, httpError(EngineTencent, resp.StatusCode, raw)
	}
	if strings.TrimSpace(body.Response.TargetText) == "" {
		return Result{}, badResponseError(EngineTencent, resp.StatusCode, raw)
	}
	return Result{
		Text:     body.Response.TargetText,
		Detected: DetectLang(EngineTencent, body.Response.Source),
		Chars:    utf8.RuneCountInString(req.Text),
		Elapsed:  time.Since(start),
	}, nil
}

// Probe 实现 Engine。
func (e *tencentEngine) Probe(ctx context.Context) (Probe, error) {
	start := time.Now()
	if _, err := e.Translate(ctx, Request{Text: tencentProbeText, Source: LangAuto, Target: LangZH}); err != nil {
		return Probe{}, err
	}
	return Probe{Latency: time.Since(start)}, nil
}

// tencentCanonicalRequest 拼 canonical request。
//
// 两个致命细节：
//  1. content-type 的值必须与请求头**逐字符**一致（含分号后的空格），少一个空格就签名失败；
//  2. host 必须与真实请求的 Host 一致（用 Endpoint 覆盖域名时尤其容易忘）。
func tencentCanonicalRequest(uri, host, contentType string, payload []byte) string {
	return "POST\n" + uri + "\n\n" +
		"content-type:" + contentType + "\n" +
		"host:" + host + "\n\n" +
		"content-type;host\n" +
		sha256Hex(payload)
}

// tencentStringToSign 拼待签名串。
func tencentStringToSign(ts int64, date, canonicalRequest string) string {
	return "TC3-HMAC-SHA256\n" +
		strconv.FormatInt(ts, 10) + "\n" +
		date + "/" + tencentService + "/tc3_request\n" +
		sha256Hex([]byte(canonicalRequest))
}

// tencentSignature 逐级派生密钥后对待签名串做 HMAC-SHA256，输出小写十六进制。
func tencentSignature(secretKey, date, stringToSign string) string {
	secretDate := hmacSHA256([]byte("TC3"+secretKey), date)
	secretService := hmacSHA256(secretDate, tencentService)
	secretSigning := hmacSHA256(secretService, "tc3_request")
	return hex.EncodeToString(hmacSHA256(secretSigning, stringToSign))
}

// tencentAuthorization 拼 Authorization 头。
func tencentAuthorization(secretID, date, signature string) string {
	return "TC3-HMAC-SHA256 Credential=" + secretID + "/" + date + "/" + tencentService + "/tc3_request, " +
		"SignedHeaders=content-type;host, Signature=" + signature
}

// sha256Hex 返回 SHA-256 的小写十六进制。
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// hmacSHA256 返回 HMAC-SHA256 的原始摘要。
func hmacSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}
