package aiagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
)

// 端点拼接：与 chatEndpoint 同一套规则（补 /v1、已带 /v1 不重复、完整地址不再拼）。
func TestModelsEndpoint(t *testing.T) {
	cases := []struct {
		name     string
		provider core.AIProvider
		want     string
	}{
		{"裸域名补 /v1", core.AIProvider{BaseURL: "https://api.deepseek.com"}, "https://api.deepseek.com/v1/models"},
		{"已带 /v1", core.AIProvider{BaseURL: "https://api.openai.com/v1"}, "https://api.openai.com/v1/models"},
		{"尾斜杠", core.AIProvider{BaseURL: "https://api.x.com/v1/"}, "https://api.x.com/v1/models"},
		{"已带 /models", core.AIProvider{BaseURL: "https://api.x.com/v1/models"}, "https://api.x.com/v1/models"},
		{"chat 端点换成 models", core.AIProvider{BaseURL: "https://api.x.com/v1/chat/completions"}, "https://api.x.com/v1/models"},
		{"anthropic messages 换成 models", core.AIProvider{BaseURL: "https://api.anthropic.com/v1/messages"}, "https://api.anthropic.com/v1/models"},
		{"raw 不补 /v1", core.AIProvider{BaseURL: "https://gw.local/api", UseRawBaseURL: true}, "https://gw.local/api/models"},
		{"空地址", core.AIProvider{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := modelsEndpoint(tc.provider); got != tc.want {
				t.Fatalf("endpoint = %q, want %q", got, tc.want)
			}
		})
	}
}

// OpenAI：按 created 倒序（新的在前），并带上 Bearer。
func TestListModelsOpenAI(t *testing.T) {
	var auth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":"old-model","created":100},
			{"id":"new-model","created":300},
			{"id":"mid-model","created":200}
		]}`))
	}))
	defer server.Close()

	models, err := ListModels(context.Background(), server.Client(), core.AIProvider{
		Type: core.AIProtocolOpenAI, BaseURL: server.URL,
	}, "sk-test")
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer sk-test" {
		t.Fatalf("认证头 = %q", auth)
	}
	if len(models) != 3 {
		t.Fatalf("模型数 = %d", len(models))
	}
	if models[0].ID != "new-model" || models[2].ID != "old-model" {
		t.Fatalf("应按 created 倒序: %+v", models)
	}
}

// Anthropic：读 display_name，带版本头，保持服务端顺序。
func TestListModelsAnthropic(t *testing.T) {
	var version, key string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version = r.Header.Get("anthropic-version")
		key = r.Header.Get("x-api-key")
		_, _ = w.Write([]byte(`{"data":[
			{"id":"claude-3-5-sonnet","display_name":"Claude 3.5 Sonnet"},
			{"id":"claude-3-haiku","display_name":"Claude 3 Haiku"}
		]}`))
	}))
	defer server.Close()

	models, err := ListModels(context.Background(), server.Client(), core.AIProvider{
		Type: core.AIProtocolAnthropic, BaseURL: server.URL,
	}, "sk-ant")
	if err != nil {
		t.Fatal(err)
	}
	if version != anthropicVersion {
		t.Fatalf("anthropic-version = %q（缺了会 400）", version)
	}
	if key != "sk-ant" {
		t.Fatalf("x-api-key = %q", key)
	}
	if len(models) != 2 || models[0].Name != "Claude 3.5 Sonnet" {
		t.Fatalf("应读 display_name: %+v", models)
	}
}

// 旧的 custom 值已归一为 OpenAI Chat Completions，三种协议都允许拉取模型；
// 只有 Base URL 为空时才直接报错。
func TestListModelsRequiresBaseURL(t *testing.T) {
	_, err := ListModels(context.Background(), nil, core.AIProvider{
		Type: core.AIProtocolCustom, BaseURL: "",
	}, "k")
	if err == nil || !strings.Contains(err.Error(), "Base URL") {
		t.Fatalf("空 Base URL 应被拒绝，实际 %v", err)
	}
}

// 401 要带服务端原文，而不是一句「请求失败」。
func TestListModelsHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid API key"}}`))
	}))
	defer server.Close()

	_, err := ListModels(context.Background(), server.Client(), core.AIProvider{
		Type: core.AIProtocolOpenAI, BaseURL: server.URL,
	}, "bad")
	if err == nil || !strings.Contains(err.Error(), "Invalid API key") {
		t.Fatalf("应带服务端原文，实际 %v", err)
	}
}

// 返回 HTML / 非 JSON 时给「可能不是这个协议的端点」，而不是一个 JSON 语法错误。
func TestListModelsBadBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>not found</html>`))
	}))
	defer server.Close()

	_, err := ListModels(context.Background(), server.Client(), core.AIProvider{
		Type: core.AIProtocolOpenAI, BaseURL: server.URL,
	}, "k")
	if err == nil || !strings.Contains(err.Error(), "模型列表") {
		t.Fatalf("应提示不是模型列表，实际 %v", err)
	}
}

// 空清单：不算错误，返回空切片（界面给「服务器没有返回任何模型」）。
func TestListModelsEmpty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()

	models, err := ListModels(context.Background(), server.Client(), core.AIProvider{
		Type: core.AIProtocolOpenAI, BaseURL: server.URL,
	}, "k")
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 0 {
		t.Fatalf("应为空，实际 %+v", models)
	}
}

// 合并规则：同 ID 保留本地元信息、远端多的追加、本地多的不删。
func TestMergeModels(t *testing.T) {
	local := []core.AIModel{
		{ID: "keep", Name: "本地名", ContextMax: 128000, Temperature: 0.3, Stream: true},
		{ID: "local-only", Name: "只有本地有"},
	}
	remote := []core.AIModel{
		{ID: "keep", Name: "远端名"},
		{ID: "new-one", Name: "新模型"},
		{ID: "", Name: "空 ID 应丢弃"},
	}
	merged, added := MergeModels(local, remote)
	if added != 1 {
		t.Fatalf("应只新增 1 个，实际 %d", added)
	}
	if len(merged) != 3 {
		t.Fatalf("合并后应为 3 个，实际 %d: %+v", len(merged), merged)
	}
	// 同 ID：保留本地（用户调过的值不能被远端冲掉）。
	if merged[0].ContextMax != 128000 || merged[0].Temperature != 0.3 || merged[0].Name != "本地名" {
		t.Fatalf("同 ID 应保留本地元信息: %+v", merged[0])
	}
	// 本地独有：不删。
	if merged[1].ID != "local-only" {
		t.Fatalf("本地独有模型被删了: %+v", merged)
	}
	// 远端新增：追加。
	if merged[2].ID != "new-one" || merged[2].Name != "新模型" {
		t.Fatalf("新增模型不对: %+v", merged[2])
	}
}

// 合并时 ID 比较要忽略大小写与空白（用户手填时容易多打空格）。
func TestMergeModelsIgnoresCaseAndSpace(t *testing.T) {
	local := []core.AIModel{{ID: "GPT-4o"}}
	merged, added := MergeModels(local, []core.AIModel{{ID: " gpt-4o "}})
	if added != 0 || len(merged) != 1 {
		t.Fatalf("大小写/空白不同应视为同一个: added=%d merged=%+v", added, merged)
	}
}

// parseModels 去重：同一个 ID 只留一条。
func TestParseModelsDedup(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"data": []map[string]any{
		{"id": "a"}, {"id": "a"}, {"id": "b"},
	}})
	models, err := parseModels(core.AIProtocolOpenAI, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("应去重为 2 条，实际 %+v", models)
	}
}
