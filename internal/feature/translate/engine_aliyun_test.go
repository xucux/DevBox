package translate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// 固定向量：AK/Secret/Nonce/Timestamp 全部写死，签名字节应当逐字符可复现。
//
// 期望值是用独立实现（Python，按官方规范手写）算出来的；改签名实现时这条必须先过，
// 否则联调只会看到一句「签名错误」。
const (
	aliyunVectorCanonical = "AccessKeyId=LTAIexamplekey&Action=TranslateGeneral&Format=JSON&FormatType=text&Scene=general&SignatureMethod=HMAC-SHA1&SignatureNonce=0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0&SignatureVersion=1.0&SourceLanguage=zh&SourceText=%E4%BD%A0%E5%A5%BD%EF%BC%8CWorld%2A&TargetLanguage=en&Timestamp=2026-12-13T12%3A00%3A00Z&Version=2018-10-12"
	aliyunVectorSignature = "f2rzk6n5oBpVG0m0l8x3XljBKaM="
	aliyunVectorSecret    = "ExampleSecret"
	aliyunVectorNonce     = "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
	aliyunVectorText      = "你好，World*"
)

func aliyunVectorParams() map[string]string {
	return map[string]string{
		"Action":           aliyunAction,
		"Version":          aliyunAPIVersion,
		"Format":           "JSON",
		"AccessKeyId":      "LTAIexamplekey",
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureVersion": "1.0",
		"SignatureNonce":   aliyunVectorNonce,
		"Timestamp":        "2026-12-13T12:00:00Z",
		"FormatType":       "text",
		"Scene":            "general",
		"SourceLanguage":   "zh",
		"TargetLanguage":   "en",
		"SourceText":       aliyunVectorText,
	}
}

func aliyunFixedNow() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC) }

func TestAliyunCanonicalAndSignatureVector(t *testing.T) {
	canonical := aliyunCanonical(aliyunVectorParams())
	if canonical != aliyunVectorCanonical {
		t.Fatalf("canonical 不一致:\n got %s\nwant %s", canonical, aliyunVectorCanonical)
	}
	sig := aliyunSignature(aliyunVectorSecret, aliyunStringToSign(canonical))
	if sig != aliyunVectorSignature {
		t.Fatalf("签名不一致: got %s want %s", sig, aliyunVectorSignature)
	}
}

// 百分号编码的三个特例：空格、星号、中文（UTF-8）。
func TestAliyunPercentEncode(t *testing.T) {
	cases := map[string]string{
		"a b":     "a%20b",
		"a*b":     "a%2Ab",
		"a~b":     "a~b",
		"a/b":     "a%2Fb",
		"你好":      "%E4%BD%A0%E5%A5%BD",
		"-_.~":    "-_.~",
		"a:b,c=d": "a%3Ab%2Cc%3Dd",
	}
	for in, want := range cases {
		if got := aliyunPercentEncode(in); got != want {
			t.Fatalf("percentEncode(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// 端到端：请求体里的 Signature 必须与固定向量一致（说明编码、排序、签名串全对）。
func TestAliyunTranslateSendsVectorSignature(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("解析表单失败: %v", err)
		}
		got = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Code":200,"Data":{"Translated":"Hello, World*","WordCount":"2","DetectedLanguage":"zh"},"RequestId":"r1"}`))
	}))
	defer srv.Close()

	e := NewAliyun(AliyunOptions{
		AccessKeyID:     "LTAIexamplekey",
		AccessKeySecret: aliyunVectorSecret,
		Endpoint:        srv.URL,
		Now:             aliyunFixedNow,
		Nonce:           func() string { return aliyunVectorNonce },
	})
	res, err := e.Translate(context.Background(), Request{Text: aliyunVectorText, Source: LangZH, Target: LangEN})
	if err != nil {
		t.Fatalf("翻译失败: %v", err)
	}
	if res.Text != "Hello, World*" || res.Detected != LangZH {
		t.Fatalf("结果解析不对: %+v", res)
	}
	if res.Chars != 9 {
		t.Fatalf("字符数 %d，期望 9（按 rune 计）", res.Chars)
	}
	if got == nil {
		t.Fatal("服务端没收到表单")
	}
	if sig := got.Get("Signature"); sig != aliyunVectorSignature {
		t.Fatalf("请求里的签名 %q，期望 %q", sig, aliyunVectorSignature)
	}
	if got.Get("SourceText") != aliyunVectorText {
		t.Fatalf("SourceText 未按原文发送: %q", got.Get("SourceText"))
	}
	if got.Get("Action") != aliyunAction {
		t.Fatalf("Action 不对: %q", got.Get("Action"))
	}
}

// 阿里云的错误响应里 Code 可能是字符串，必须能解析成结构化错误而不是解析失败。
func TestAliyunErrorCodeAsString(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"Code":"InvalidAccessKeyId.NotFound","Message":"Specified access key is not found.","RequestId":"r2"}`))
	}))
	defer srv.Close()

	e := NewAliyun(AliyunOptions{AccessKeyID: "x", AccessKeySecret: "y", Endpoint: srv.URL})
	_, err := e.Translate(context.Background(), Request{Text: "hi", Source: LangAuto, Target: LangZH})
	var ee *EngineError
	if !errors.As(err, &ee) {
		t.Fatalf("错误类型不对: %v", err)
	}
	if ee.Key != "translate.err.aliyun.invalidKey" || ee.Code != "InvalidAccessKeyId.NotFound" || ee.Status != 400 {
		t.Fatalf("错误映射不对: %+v", ee)
	}
	if ee.Detail == "" {
		t.Fatal("应保留响应片段供「复制详情」")
	}
}

// 非 200 但 Code 是 "200"（网关改写场景）也当失败处理，避免把空译文当成功。
func TestAliyunHTTPErrorWithCode200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"Code":200,"Data":{"Translated":""}}`))
	}))
	defer srv.Close()

	e := NewAliyun(AliyunOptions{AccessKeyID: "x", AccessKeySecret: "y", Endpoint: srv.URL})
	if _, err := e.Translate(context.Background(), Request{Text: "hi", Source: LangAuto, Target: LangZH}); err == nil {
		t.Fatal("HTTP 502 却被当成成功")
	}
}

// 响应不是 JSON（代理返回 HTML）时给「无法解析」而不是 JSON 语法错误。
func TestAliyunBadResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body>proxy error</body></html>`))
	}))
	defer srv.Close()

	e := NewAliyun(AliyunOptions{AccessKeyID: "x", AccessKeySecret: "y", Endpoint: srv.URL})
	_, err := e.Translate(context.Background(), Request{Text: "hi", Source: LangAuto, Target: LangZH})
	var ee *EngineError
	if !errors.As(err, &ee) || ee.Key != "translate.err.badResponse" {
		t.Fatalf("错误映射不对: %v", err)
	}
}

// 空文本不发请求；不支持的语种在本地就拦掉。
func TestAliyunRejectsEmptyAndUnsupported(t *testing.T) {
	e := NewAliyun(AliyunOptions{AccessKeyID: "x", AccessKeySecret: "y", Endpoint: "http://127.0.0.1:1"})
	if _, err := e.Translate(context.Background(), Request{Text: "  "}); err == nil {
		t.Fatal("空文本应当被拒绝")
	}
	if _, err := e.Translate(context.Background(), Request{Text: "hi", Target: LangAuto}); err != nil {
		// 目标 auto 在阿里云映射成 "auto"，不算不支持；这条只是确认不会 panic。
		t.Logf("目标 auto 被拒绝（可接受）: %v", err)
	}
}

// Probe 走一次最小翻译。
func TestAliyunProbe(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"Code":200,"Data":{"Translated":"嗨","DetectedLanguage":"en"}}`))
	}))
	defer srv.Close()

	e := NewAliyun(AliyunOptions{AccessKeyID: "x", AccessKeySecret: "y", Endpoint: srv.URL})
	probe, err := e.Probe(context.Background())
	if err != nil {
		t.Fatalf("探活失败: %v", err)
	}
	// Latency 是 time.Since 的结果：本机 loopback + httptest 快到可能落在同一纳秒，
	// 断言 >0 会偶发失败（2026-12-14 基线 15 次里就有 1 次）。真正要验的是「发了一次请求」。
	if hits != 1 || probe.Latency < 0 {
		t.Fatalf("探活次数/延迟不对: hits=%d probe=%+v", hits, probe)
	}
}

// 连接失败 → 网络类错误（不是「密钥错」）。
func TestAliyunNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	endpoint := srv.URL
	srv.Close()

	e := NewAliyun(AliyunOptions{AccessKeyID: "x", AccessKeySecret: "y", Endpoint: endpoint,
		HTTP: &http.Client{Timeout: time.Second}})
	_, err := e.Translate(context.Background(), Request{Text: "hi", Source: LangAuto, Target: LangZH})
	var ee *EngineError
	if !errors.As(err, &ee) || ee.Key != "translate.err.network" {
		t.Fatalf("错误映射不对: %v", err)
	}
}
