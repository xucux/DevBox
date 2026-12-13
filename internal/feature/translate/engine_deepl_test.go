package translate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Free/Pro 域名选择：显式 Plan > 密钥 :fx 后缀 > 默认 Pro。
func TestDeepLBaseURLSelection(t *testing.T) {
	cases := []struct {
		name string
		opts DeepLOptions
		want string
	}{
		{"fx 后缀走 Free", DeepLOptions{AuthKey: "abc:fx"}, deeplFreeURL},
		{"无后缀走 Pro", DeepLOptions{AuthKey: "abc"}, deeplEndpoint},
		{"显式 free 覆盖后缀", DeepLOptions{AuthKey: "abc", Plan: "free"}, deeplFreeURL},
		{"显式 pro 覆盖后缀", DeepLOptions{AuthKey: "abc:fx", Plan: "pro"}, deeplEndpoint},
		{"Endpoint 覆盖一切", DeepLOptions{AuthKey: "abc:fx", Plan: "free", Endpoint: "https://gw.example.com/deepl"}, "https://gw.example.com/deepl"},
	}
	for _, tc := range cases {
		e := NewDeepL(tc.opts).(*deeplEngine)
		if e.base != tc.want {
			t.Fatalf("%s: base = %q，期望 %q", tc.name, e.base, tc.want)
		}
	}
}

// 请求形状：auto 不传 source_lang（不是传空串），中文目标是大写 ZH。
func TestDeepLTranslateRequestShape(t *testing.T) {
	var (
		gotPath string
		gotAuth string
		gotBody map[string]any
		gotCT   string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = w.Write([]byte(`{"translations":[{"detected_source_language":"EN","text":"你好"}]}`))
	}))
	defer srv.Close()

	e := NewDeepL(DeepLOptions{AuthKey: "secret-key:fx", Endpoint: srv.URL})
	res, err := e.Translate(context.Background(), Request{Text: "Hello", Source: LangAuto, Target: LangZH})
	if err != nil {
		t.Fatalf("翻译失败: %v", err)
	}
	if gotPath != "/v2/translate" {
		t.Fatalf("路径 %q，期望 /v2/translate", gotPath)
	}
	if gotCT != "application/json" {
		t.Fatalf("Content-Type 不对: %q", gotCT)
	}
	if gotAuth != "DeepL-Auth-Key secret-key:fx" {
		t.Fatalf("鉴权头不对: %q", gotAuth)
	}
	if _, exists := gotBody["source_lang"]; exists {
		t.Fatalf("auto 时不应出现 source_lang 字段: %v", gotBody)
	}
	if gotBody["target_lang"] != "ZH" {
		t.Fatalf("目标语种应为 ZH: %v", gotBody["target_lang"])
	}
	if res.Text != "你好" || res.Detected != LangEN {
		t.Fatalf("结果解析不对: %+v", res)
	}
}

// 指定源语言时要真的带上 source_lang（大写码）。
func TestDeepLTranslateSendsSourceLang(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{"translations":[{"detected_source_language":"ZH","text":"hello"}]}`))
	}))
	defer srv.Close()

	e := NewDeepL(DeepLOptions{AuthKey: "k", Endpoint: srv.URL})
	if _, err := e.Translate(context.Background(), Request{Text: "你好", Source: LangZH, Target: LangEN}); err != nil {
		t.Fatalf("翻译失败: %v", err)
	}
	if body["source_lang"] != "ZH" {
		t.Fatalf("source_lang 应为 ZH: %v", body["source_lang"])
	}
	if body["target_lang"] != "EN" {
		t.Fatalf("target_lang 应为 EN: %v", body["target_lang"])
	}
}

// DeepL 的状态码映射：456 额度、403 密钥、429 限流。
func TestDeepLErrorStatuses(t *testing.T) {
	cases := map[int]string{
		403: "translate.err.deepl.key",
		456: "translate.err.deepl.quota",
		429: "translate.err.rate",
		400: "translate.err.deepl.request",
	}
	for status, wantKey := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"nope"}`))
		}))
		e := NewDeepL(DeepLOptions{AuthKey: "k", Endpoint: srv.URL})
		_, err := e.Translate(context.Background(), Request{Text: "hi", Source: LangAuto, Target: LangZH})
		srv.Close()

		var ee *EngineError
		if !errors.As(err, &ee) || ee.Key != wantKey {
			t.Fatalf("HTTP %d 映射为 %v，期望 %q", status, err, wantKey)
		}
	}
}

// /v2/usage 既验证密钥，又带回「已翻译 / 本月配额」。
func TestDeepLProbeUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/usage" || r.Method != http.MethodGet {
			t.Errorf("探活应打 GET /v2/usage，实际 %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"character_count":1204331,"character_limit":500000}`))
	}))
	defer srv.Close()

	e := NewDeepL(DeepLOptions{AuthKey: "k", Endpoint: srv.URL})
	probe, err := e.Probe(context.Background())
	if err != nil {
		t.Fatalf("探活失败: %v", err)
	}
	if probe.Used != 1204331 || probe.Limit != 500000 {
		t.Fatalf("用量解析不对: %+v", probe)
	}
}

// 没密钥时在本地拦下，别发一个必然 403 的请求。
func TestDeepLNotConfigured(t *testing.T) {
	e := NewDeepL(DeepLOptions{})
	_, err := e.Translate(context.Background(), Request{Text: "hi", Target: LangZH})
	if !IsNotConfigured(err) {
		t.Fatalf("应判定为未配置: %v", err)
	}
	if _, err := e.Probe(context.Background()); !IsNotConfigured(err) {
		t.Fatalf("探活也应判定为未配置: %v", err)
	}
}

// 目标语种为 auto（空码值）必须拒绝，不能给 DeepL 发空 target_lang。
func TestDeepLRejectsAutoTarget(t *testing.T) {
	e := NewDeepL(DeepLOptions{AuthKey: "k", Endpoint: "http://127.0.0.1:1"})
	_, err := e.Translate(context.Background(), Request{Text: "hi", Source: LangAuto, Target: LangAuto})
	if err == nil || !strings.Contains(ErrorText(nil, err), "不支持") {
		t.Fatalf("应拒绝 auto 目标语种: %v", err)
	}
}
