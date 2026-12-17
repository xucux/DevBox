package aichat

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func TestDecodeExportBase64Variants(t *testing.T) {
	raw := []byte(`{"version":"1.1","provider":{"slug":"x","displayName":"X"}}`)
	standard := base64.StdEncoding.EncodeToString(raw)
	urlSafe := base64.URLEncoding.EncodeToString(raw)
	rawURL := base64.RawURLEncoding.EncodeToString(raw)

	for name, text := range map[string]string{
		"json":        string(raw),
		"standard":    standard,
		"url-safe":    urlSafe,
		"url-no-pad":  rawURL,
		"with-spaces": " \n\t" + standard + " \n",
	} {
		got, err := decodeExportBytes(text)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != string(raw) {
			t.Fatalf("%s: got %q", name, got)
		}
	}
}

func TestBuildImportV11WithSecret(t *testing.T) {
	pv, err := buildImport(fixture(t, "icode-v11-secret.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := pv.Provider
	if p.Slug != "deepseek" || p.Name != "DeepSeek" || p.Type != core.AIProtocolOpenAI {
		t.Fatalf("供应商映射不对: %+v", p)
	}
	if p.BaseURL != "https://api.deepseek.com" || p.UseRawBaseURL {
		t.Fatalf("Base URL 映射不对: %+v", p)
	}
	if len(p.Models) != 2 || p.Models[0].ID != "deepseek-chat" || p.Models[0].ContextMax != 65536 {
		t.Fatalf("模型映射不对: %+v", p.Models)
	}
	if p.Models[0].Name != "DeepSeek Chat" || !p.Models[1].Stream {
		t.Fatalf("模型名称/流式不对: %+v", p.Models)
	}
	if pv.Key != "sk-test-123" {
		t.Fatalf("密钥未提取: %q", pv.Key)
	}
	if p.Headers["X-Title"] != "DevBox" || p.Body["top_p"] != float64(1) {
		t.Fatalf("附加头/体映射不对: %+v %+v", p.Headers, p.Body)
	}
	if len(pv.Warnings) != 0 {
		t.Fatalf("不应有警告: %+v", pv.Warnings)
	}
	if strings.Contains(string(p.ICodeRaw), "sk-test-123") {
		t.Fatal("ICodeRaw 不能把 apiKey 明文写进 config.json")
	}
}

func TestBuildImportMissingKeyWarns(t *testing.T) {
	pv, err := buildImport(fixture(t, "icode-v11-nokey.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Key != "" {
		t.Fatalf("空密钥应保持为空: %q", pv.Key)
	}
	if !hasWarning(pv.Warnings, warnMissingKey) {
		t.Fatalf("应提示缺少密钥: %+v", pv.Warnings)
	}
}

func TestBuildImportLegacyV10(t *testing.T) {
	pv, err := buildImport(fixture(t, "icode-v10.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Provider.Type != core.AIProtocolAnthropic {
		t.Fatalf("协议应为 anthropic: %+v", pv.Provider)
	}
	if len(pv.Warnings) != 0 {
		t.Fatalf("1.0 是已验证版本，不应警告: %+v", pv.Warnings)
	}
	if pv.Provider.Models[0].ContextMax != 200000 {
		t.Fatalf("上下文上限不对: %+v", pv.Provider.Models[0])
	}
}

func TestBuildImportUnknownVersionAndSlugConflict(t *testing.T) {
	raw := []byte(`{"version":"9.9","provider":{"slug":"deepseek","displayName":"D","providerType":"openai","baseUrl":"https://x","isEnabled":true},"models":[]}`)
	existing := []core.AIProvider{{ID: "a", Slug: "deepseek"}}
	pv, err := buildImport(base64.StdEncoding.EncodeToString(raw), existing)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Provider.Slug != "deepseek-imported" {
		t.Fatalf("冲突 slug 未重命名: %q", pv.Provider.Slug)
	}
	if !hasWarning(pv.Warnings, warnUnknownVersion) || !hasWarning(pv.Warnings, warnSlugRenamed) {
		t.Fatalf("缺少警告: %+v", pv.Warnings)
	}
}

func TestBuildImportUnsupportedAuth(t *testing.T) {
	raw := []byte(`{"version":"1.1","provider":{"slug":"g","displayName":"G","providerType":"google","baseUrl":"https://x","authJson":"{\"method\":\"oauth2\"}","isEnabled":true},"models":[]}`)
	pv, err := buildImport(base64.StdEncoding.EncodeToString(raw), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(pv.Warnings, warnUnsupportedAuth) {
		t.Fatalf("应提示认证方式不支持: %+v", pv.Warnings)
	}
	if pv.Provider.Type != core.AIProtocolOpenAIChat {
		t.Fatalf("未知协议应落到 OpenAI Chat Completions: %q", pv.Provider.Type)
	}
	if !hasWarning(pv.Warnings, warnUnknownType) {
		t.Fatalf("应提示未知协议: %+v", pv.Warnings)
	}
}

func TestExportRoundTripKeepsFidelity(t *testing.T) {
	pv, err := buildImport(fixture(t, "icode-v11-secret.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	text, err := encodeExport(pv.Provider, pv.Key, true)
	if err != nil {
		t.Fatal(err)
	}
	again, err := buildImport(text, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Provider.Slug != "deepseek" || len(again.Provider.Models) != 2 {
		t.Fatalf("往返后结构不对: %+v", again.Provider)
	}
	if again.Key != "sk-test-123" {
		t.Fatalf("往返后密钥丢失: %q", again.Key)
	}
	if again.Provider.Headers["X-Title"] != "DevBox" {
		t.Fatalf("往返后附加头丢失: %+v", again.Provider.Headers)
	}

	// 未映射字段（transport / tokenizer / timeoutJson）应保留。
	raw, err := decodeExportBytes(text)
	if err != nil {
		t.Fatal(err)
	}
	var exported map[string]any
	if err := json.Unmarshal(raw, &exported); err != nil {
		t.Fatal(err)
	}
	provider := exported["provider"].(map[string]any)
	if provider["transport"] != "http" {
		t.Fatalf("transport 丢失: %v", provider["transport"])
	}
	if provider["timeoutJson"] == nil {
		t.Fatalf("timeoutJson 丢失: %v", provider["timeoutJson"])
	}
	models := exported["models"].([]any)
	config := models[0].(map[string]any)["modelConfig"].(map[string]any)
	if config["tokenizer"] != "cl100k_base" {
		t.Fatalf("tokenizer 丢失: %v", config["tokenizer"])
	}
}

func TestExportWithoutSecretsStripsKey(t *testing.T) {
	pv, err := buildImport(fixture(t, "icode-v11-secret.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	text, err := encodeExport(pv.Provider, pv.Key, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decodeExportBytes(text)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-test-123") {
		t.Fatal("不带密钥导出仍然包含明文密钥")
	}
}

func TestExportFreshProviderHasRequiredFields(t *testing.T) {
	p := core.AIProvider{
		ID:      "p",
		Slug:    "fresh",
		Name:    "Fresh",
		Type:    core.AIProtocolOpenAI,
		BaseURL: "https://x",
		Enabled: true,
		Models:  []core.AIModel{{ID: "m1", Name: "M1", Stream: true}},
	}
	text, err := encodeExport(p, "", false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decodeExportBytes(text)
	if err != nil {
		t.Fatal(err)
	}
	var exported map[string]any
	if err := json.Unmarshal(raw, &exported); err != nil {
		t.Fatal(err)
	}
	provider := exported["provider"].(map[string]any)
	if provider["autoFetchOfficialModels"] == nil {
		t.Fatal("缺少 autoFetchOfficialModels，i-code 反序列化会失败")
	}
	models := exported["models"].([]any)
	config := models[0].(map[string]any)["modelConfig"].(map[string]any)
	if config["tokenCountMultiplier"] == nil {
		t.Fatal("缺少 tokenCountMultiplier，i-code 反序列化会失败")
	}
}

func hasWarning(warnings []Warning, code string) bool {
	for _, w := range warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}
