package aichat

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/xucux/devbox/internal/core"
)

// i-code 导出包（ProviderExportData v1.0 / v1.1）的 JSON 结构。
//
// 只声明导入需要的字段；未声明的字段原样留在 ICodeRaw 里，导出时合并回去。
type icodeExport struct {
	Version    string        `json:"version"`
	ExportedAt string        `json:"exportedAt"`
	Provider   icodeProvider `json:"provider"`
	Models     []icodeModel  `json:"models"`
}

type icodeProvider struct {
	Slug          string            `json:"slug"`
	DisplayName   string            `json:"displayName"`
	ProviderType  string            `json:"providerType"`
	BaseURL       string            `json:"baseUrl"`
	UseRawBaseURL bool              `json:"useRawBaseUrl"`
	Remark        *string           `json:"remark"`
	AuthJSON      *string           `json:"authJson"`
	IsEnabled     bool              `json:"isEnabled"`
	SortOrder     int               `json:"sortOrder"`
	ExtraHeaders  map[string]string `json:"extraHeaders"`
	ExtraBody     map[string]any    `json:"extraBody"`
}

type icodeModel struct {
	GatewayModel struct {
		ModelID     string `json:"modelId"`
		DisplayName string `json:"displayName"`
	} `json:"gatewayModel"`
	ModelConfig struct {
		Name             string              `json:"name"`
		MaxInputTokens   *int                `json:"maxInputTokens"`
		MaxOutputTokens  *int                `json:"maxOutputTokens"`
		PricePer1MTokens *float64            `json:"pricePer1mTokens"`
		Stream           *bool               `json:"stream"`
		ThinkingJSON     *string             `json:"thinkingJson"`
		Thinking         *core.ModelThinking `json:"thinking"`
	} `json:"modelConfig"`
}

// 导入警告码，UI 负责翻译；Detail 是原始值（如认证方式名、冲突后的 slug）。
const (
	warnUnsupportedAuth = "unsupportedAuth"
	warnMissingKey      = "missingKey"
	warnUnknownVersion  = "unknownVersion"
	warnSlugRenamed     = "slugRenamed"
	warnUnknownType     = "unknownType"
)

// Warning 是一条导入警告。
type Warning struct {
	Code   string
	Detail string
}

// ImportPreview 是「解析预览」的结果：确认后才写配置与密钥链。
type ImportPreview struct {
	Provider core.AIProvider
	Key      string
	Warnings []Warning
}

// ModelCount 返回导入的模型数。
func (p *ImportPreview) ModelCount() int { return len(p.Provider.Models) }

// decodeExport 把粘贴文本/文件内容解析成导出包。
//
// 输入可能是裸 JSON，也可能是 JSON 的 base64；base64 依次尝试 STANDARD、
// URL_SAFE、URL_SAFE_NO_PAD（与 i-code 导入侧一致）。
func decodeExport(text string) (icodeExport, json.RawMessage, error) {
	var out icodeExport
	raw, err := decodeExportBytes(text)
	if err != nil {
		return out, nil, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, raw, fmt.Errorf("导出数据 JSON 解析失败: %w", err)
	}
	if strings.TrimSpace(out.Provider.Slug) == "" && strings.TrimSpace(out.Provider.DisplayName) == "" {
		return out, raw, fmt.Errorf("JSON 结构不正确（缺少 provider）")
	}
	return out, raw, nil
}

// decodeExportBytes 返回导出包的原始 JSON 字节。
func decodeExportBytes(text string) ([]byte, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("导出内容为空")
	}
	if strings.HasPrefix(text, "{") {
		return []byte(text), nil
	}
	compact := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, text)
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if raw, err := enc.DecodeString(compact); err == nil {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("不是有效的导出文本（base64 解码失败）")
}

// buildImport 把导出包映射成 DevBox 供应商，并给出预览警告。
func buildImport(text string, existing []core.AIProvider) (*ImportPreview, error) {
	exported, raw, err := decodeExport(text)
	if err != nil {
		return nil, err
	}
	warnings := make([]Warning, 0, 4)
	if exported.Version != "" && exported.Version != "1.0" && exported.Version != "1.1" {
		warnings = append(warnings, Warning{Code: warnUnknownVersion, Detail: exported.Version})
	}

	originalType := strings.TrimSpace(exported.Provider.ProviderType)
	protocol := core.NormalizeAIProtocol(originalType)
	if originalType == "" {
		originalType = protocol
	}
	if !core.KnownAIProtocol(originalType) {
		warnings = append(warnings, Warning{Code: warnUnknownType, Detail: originalType})
	}

	slug, renamed := uniqueSlug(exported.Provider.Slug, existing)
	if renamed {
		warnings = append(warnings, Warning{Code: warnSlugRenamed, Detail: slug})
	}

	key, method := extractAuthKey(exported.Provider.AuthJSON)
	if method != "" && method != "api-key" {
		warnings = append(warnings, Warning{Code: warnUnsupportedAuth, Detail: method})
	} else if method == "api-key" && key == "" {
		warnings = append(warnings, Warning{Code: warnMissingKey})
	}

	name := strings.TrimSpace(exported.Provider.DisplayName)
	if name == "" {
		name = slug
	}
	models := make([]core.AIModel, 0, len(exported.Models))
	seen := make(map[string]bool, len(exported.Models))
	for _, em := range exported.Models {
		id := strings.TrimSpace(em.GatewayModel.ModelID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		model := core.AIModel{
			ID:     id,
			Name:   strings.TrimSpace(em.GatewayModel.DisplayName),
			Stream: true,
		}
		if model.Name == "" {
			model.Name = strings.TrimSpace(em.ModelConfig.Name)
		}
		if model.Name == "" {
			model.Name = id
		}
		if em.ModelConfig.MaxInputTokens != nil {
			model.ContextMax = *em.ModelConfig.MaxInputTokens
		}
		if em.ModelConfig.MaxOutputTokens != nil {
			model.OutputMax = *em.ModelConfig.MaxOutputTokens
		}
		if em.ModelConfig.PricePer1MTokens != nil {
			model.PricePer1M = *em.ModelConfig.PricePer1MTokens
		}
		if em.ModelConfig.Stream != nil {
			model.Stream = *em.ModelConfig.Stream
		}
		// 思考配置：优先 thinkingJson 字符串，其次 thinking 对象；解析失败按未声明处理。
		if em.ModelConfig.ThinkingJSON != nil && strings.TrimSpace(*em.ModelConfig.ThinkingJSON) != "" {
			if parsed, err := parseThinkingJSON(*em.ModelConfig.ThinkingJSON); err == nil {
				model.Thinking = parsed
			}
		} else if em.ModelConfig.Thinking != nil {
			model.Thinking = em.ModelConfig.Thinking.WithDefaults()
		}
		models = append(models, model)
	}

	provider := core.AIProvider{
		ID:            newID("p"),
		Slug:          slug,
		Name:          name,
		Type:          protocol,
		BaseURL:       strings.TrimRight(strings.TrimSpace(exported.Provider.BaseURL), "/"),
		UseRawBaseURL: exported.Provider.UseRawBaseURL,
		KeyRef:        slug,
		Headers:       exported.Provider.ExtraHeaders,
		Body:          exported.Provider.ExtraBody,
		Enabled:       exported.Provider.IsEnabled,
		SortOrder:     len(existing),
		Models:        models,
		// ICodeRaw 会随 config.json 落盘：先清空 authJson 里的敏感值，
		// apiKey 只保存在系统密钥链里。
		ICodeRaw: sanitizeRawExport(raw),
	}
	if exported.Provider.Remark != nil {
		provider.Remark = strings.TrimSpace(*exported.Provider.Remark)
	}
	return &ImportPreview{Provider: provider, Key: key, Warnings: warnings}, nil
}

// sensitiveAuthKeys 是 authJson 里需要脱敏的字段（与 i-code 导出一致）。
var sensitiveAuthKeys = map[string]bool{
	"apiKey":           true,
	"token":            true,
	"clientSecret":     true,
	"keyFilePath":      true,
	"identityId":       true,
	"projectId":        true,
	"managedProjectId": true,
	"tierId":           true,
	"email":            true,
	"accountId":        true,
}

// sanitizeRawExport 清空导出包里 authJson 的敏感值，其余字段原样保留。
//
// ICodeRaw 会写进 config.json；不清空就等于把 apiKey 明文落盘，
// 绕过「密钥只进系统密钥链」的约定。
func sanitizeRawExport(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return raw
	}
	provider, _ := root["provider"].(map[string]any)
	if provider == nil {
		return raw
	}
	authJSON, _ := provider["authJson"].(string)
	if strings.TrimSpace(authJSON) != "" {
		var auth map[string]any
		if json.Unmarshal([]byte(authJSON), &auth) == nil {
			stripSensitive(auth)
			if cleaned, err := json.Marshal(auth); err == nil {
				provider["authJson"] = string(cleaned)
			}
		}
	}
	cleaned, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return cleaned
}

// stripSensitive 递归清空敏感字段的字符串值。
func stripSensitive(value any) {
	switch node := value.(type) {
	case map[string]any:
		for key, item := range node {
			if sensitiveAuthKeys[key] {
				if _, isString := item.(string); isString {
					node[key] = ""
					continue
				}
			}
			stripSensitive(item)
		}
	case []any:
		for _, item := range node {
			stripSensitive(item)
		}
	}
}

// extractAuthKey 从字符串化的 authJson 里取密钥与认证方式。
func extractAuthKey(authJSON *string) (key, method string) {
	if authJSON == nil || strings.TrimSpace(*authJSON) == "" {
		return "", ""
	}
	var auth map[string]any
	if err := json.Unmarshal([]byte(*authJSON), &auth); err != nil {
		return "", ""
	}
	if v, ok := auth["method"].(string); ok {
		method = strings.TrimSpace(v)
	}
	if v, ok := auth["apiKey"].(string); ok {
		key = strings.TrimSpace(v)
	}
	if key == "" {
		if v, ok := auth["token"].(string); ok {
			key = strings.TrimSpace(v)
		}
	}
	// 导出时未解析的 $SECRET 引用等同于「未包含密钥」。
	if strings.HasPrefix(key, "$SECRET:") {
		key = ""
	}
	return key, method
}

// uniqueSlug 处理 slug 冲突：base → base-imported → base-imported-2…
func uniqueSlug(base string, existing []core.AIProvider) (string, bool) {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "provider"
	}
	used := make(map[string]bool, len(existing))
	for _, p := range existing {
		used[p.Slug] = true
	}
	if !used[base] {
		return base, false
	}
	candidate := base + "-imported"
	if !used[candidate] {
		return candidate, true
	}
	for i := 2; ; i++ {
		candidate = fmt.Sprintf("%s-imported-%d", base, i)
		if !used[candidate] {
			return candidate, true
		}
	}
}

// encodeExport 把供应商还原成 i-code 导出包（base64 文本）。
//
// includeSecrets 为真时写入明文 apiKey；为假时保留认证结构、把 apiKey 置空。
// 原始 ICodeRaw 里的未映射字段（transport、tokenizer 等）会合并回去。
func encodeExport(p core.AIProvider, apiKey string, includeSecrets bool) (string, error) {
	root := map[string]any{}
	if len(p.ICodeRaw) > 0 {
		var raw map[string]any
		if err := json.Unmarshal(p.ICodeRaw, &raw); err == nil && raw != nil {
			root = raw
		}
	}
	root["version"] = "1.1"
	root["exportedAt"] = time.Now().UTC().Format(time.RFC3339)

	provider, _ := root["provider"].(map[string]any)
	if provider == nil {
		provider = map[string]any{}
	}
	provider["slug"] = p.Slug
	provider["displayName"] = p.Name
	if strings.TrimSpace(p.Type) != "" {
		if _, ok := provider["providerType"].(string); !ok {
			provider["providerType"] = p.Type
		}
	}
	provider["baseUrl"] = p.BaseURL
	provider["useRawBaseUrl"] = p.UseRawBaseURL
	provider["isEnabled"] = p.Enabled
	provider["sortOrder"] = p.SortOrder
	if _, ok := provider["autoFetchOfficialModels"]; !ok {
		provider["autoFetchOfficialModels"] = false
	}
	if _, ok := provider["isMediaGeneration"]; !ok {
		provider["isMediaGeneration"] = false
	}
	if p.Remark != "" {
		provider["remark"] = p.Remark
	} else {
		delete(provider, "remark")
	}
	if len(p.Headers) > 0 {
		provider["extraHeaders"] = p.Headers
	} else {
		delete(provider, "extraHeaders")
	}
	if len(p.Body) > 0 {
		provider["extraBody"] = p.Body
	} else {
		delete(provider, "extraBody")
	}

	auth := map[string]any{}
	if rawAuth, ok := provider["authJson"].(string); ok && strings.TrimSpace(rawAuth) != "" {
		_ = json.Unmarshal([]byte(rawAuth), &auth)
	}
	if auth == nil {
		auth = map[string]any{}
	}
	if method, _ := auth["method"].(string); strings.TrimSpace(method) == "" {
		auth["method"] = "api-key"
	}
	if _, ok := auth["label"]; !ok {
		auth["label"] = "API Key"
	}
	// 只对 api-key 认证写入/清空 apiKey；oauth2 等结构保持不变，避免污染其字段。
	if method, _ := auth["method"].(string); method == "api-key" {
		if includeSecrets && apiKey != "" {
			auth["apiKey"] = apiKey
		} else {
			auth["apiKey"] = ""
		}
	}
	authJSON, err := json.Marshal(auth)
	if err != nil {
		return "", fmt.Errorf("序列化认证配置失败: %w", err)
	}
	provider["authJson"] = string(authJSON)
	root["provider"] = provider

	root["models"] = mergeModels(root["models"], p.Models)
	raw, err := json.Marshal(root)
	if err != nil {
		return "", fmt.Errorf("序列化导出包失败: %w", err)
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// mergeModels 把本地模型合并进原始导出模型数组，保留未知字段。
func mergeModels(rawModels any, models []core.AIModel) []any {
	rawList, _ := rawModels.([]any)
	if len(models) == 0 {
		if rawList == nil {
			return []any{}
		}
		return rawList
	}
	byID := make(map[string]map[string]any, len(rawList))
	for _, item := range rawList {
		entry, _ := item.(map[string]any)
		if entry == nil {
			continue
		}
		gm, _ := entry["gatewayModel"].(map[string]any)
		if gm == nil {
			continue
		}
		id, _ := gm["modelId"].(string)
		if id != "" {
			byID[id] = entry
		}
	}

	out := make([]any, 0, len(models))
	for _, m := range models {
		entry := map[string]any{}
		if existing := byID[m.ID]; existing != nil {
			clone, _ := deepClone(existing).(map[string]any)
			if clone != nil {
				entry = clone
			}
		}
		gm, _ := entry["gatewayModel"].(map[string]any)
		if gm == nil {
			gm = map[string]any{}
		}
		gm["modelId"] = m.ID
		gm["displayName"] = m.Name
		if _, ok := gm["source"]; !ok {
			gm["source"] = "manual"
		}
		if _, ok := gm["isExposed"]; !ok {
			gm["isExposed"] = true
		}
		entry["gatewayModel"] = gm

		conf, _ := entry["modelConfig"].(map[string]any)
		if conf == nil {
			conf = map[string]any{}
		}
		conf["name"] = m.ID
		conf["stream"] = m.Stream
		if _, ok := conf["tokenCountMultiplier"]; !ok {
			conf["tokenCountMultiplier"] = 1.0
		}
		if m.ContextMax > 0 {
			conf["maxInputTokens"] = m.ContextMax
		}
		if m.OutputMax > 0 {
			conf["maxOutputTokens"] = m.OutputMax
		}
		if m.PricePer1M > 0 {
			conf["pricePer1mTokens"] = m.PricePer1M
		}
		// 导出不再携带温度；思考配置按 i-code 的 thinkingJson / thinking 字段写回。
		delete(conf, "temperature")
		if m.Thinking != nil {
			compact, err := json.Marshal(m.Thinking)
			if err == nil {
				conf["thinkingJson"] = string(compact)
			}
			conf["thinking"] = m.Thinking
		} else {
			delete(conf, "thinkingJson")
			delete(conf, "thinking")
		}
		entry["modelConfig"] = conf
		out = append(out, entry)
	}
	return out
}

// deepClone 用 JSON 往返复制一个值，避免修改原始 ICodeRaw 的嵌套 map。
func deepClone(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}
