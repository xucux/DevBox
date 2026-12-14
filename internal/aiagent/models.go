package aiagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/xucux/devbox/internal/core"
)

// anthropicVersion 是 Anthropic 的 API 版本头。
//
// 缺了它会直接 400（不是 401，容易被误判成密钥问题），所以拉模型与聊天都要带。
const anthropicVersion = "2023-06-01"

// ModelsPath 是模型列表端点相对 base 的路径。
const ModelsPath = "/models"

// ListModels 按供应商协议拉取远端模型清单。
//
// 端点规则与 chatEndpoint 一致：base 去掉尾 `/`，非 raw 且未带 `/v1` 时补 `/v1`，
// 再拼 `/models`。这样「填 https://api.deepseek.com」与「填 .../v1」两种写法都对。
//
// custom 协议直接报错：自建网关的模型清单格式千差万别，猜错的表现是 404 或
// 返回一段 HTML，比不支持更难解释。
func ListModels(ctx context.Context, client *http.Client, p core.AIProvider, key string) ([]core.AIModel, error) {
	if p.Type != core.AIProtocolOpenAI && p.Type != core.AIProtocolAnthropic {
		return nil, fmt.Errorf("这个协议不支持自动拉取模型")
	}
	endpoint := modelsEndpoint(p)
	if endpoint == "" {
		return nil, fmt.Errorf("供应商未配置 Base URL")
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	applyAuth(req, p, key)
	req.Header.Set("Accept", "application/json")
	if p.Type == core.AIProtocolAnthropic {
		req.Header.Set("anthropic-version", anthropicVersion)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, responseError(resp)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	models, err := parseModels(p.Type, raw)
	if err != nil {
		return nil, err
	}
	return models, nil
}

// modelsEndpoint 拼出模型列表地址；规则与 chatEndpoint 保持一致。
func modelsEndpoint(p core.AIProvider) string {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		return ""
	}
	// 用户可能直接把文档里的完整地址（含 /models）粘进来。
	if strings.HasSuffix(base, ModelsPath) {
		return base
	}
	// 已带 chat 端点时把最后一段换掉：.../chat/completions → .../models。
	for _, suffix := range []string{"/chat/completions", "/messages"} {
		if strings.HasSuffix(base, suffix) {
			return strings.TrimSuffix(base, suffix) + ModelsPath
		}
	}
	if !p.UseRawBaseURL && !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base + ModelsPath
}

// parseModels 解析两家协议的模型列表响应。
//
// 两家格式都是 `{"data":[{...}]}`，差别只在 OpenAI 有 `created`、Anthropic 有 `display_name`。
func parseModels(protocol string, raw []byte) ([]core.AIModel, error) {
	var body struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
			Created     int64  `json:"created"`
		} `json:"data"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("响应不是合法的模型列表（可能不是这个协议的端点）")
	}
	if body.Error != nil && strings.TrimSpace(body.Error.Message) != "" {
		return nil, fmt.Errorf("%s", body.Error.Message)
	}
	out := make([]core.AIModel, 0, len(body.Data))
	seen := make(map[string]bool, len(body.Data))
	type ranked struct {
		model   core.AIModel
		created int64
	}
	items := make([]ranked, 0, len(body.Data))
	for _, item := range body.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, ranked{
			model: core.AIModel{
				ID:   id,
				Name: strings.TrimSpace(item.DisplayName),
			},
			created: item.Created,
		})
	}
	// OpenAI 的 created 有值：新的在前；没有 created 时保持服务端顺序（Anthropic 按发布时间）。
	if protocol == core.AIProtocolOpenAI {
		sort.SliceStable(items, func(i, j int) bool { return items[i].created > items[j].created })
	}
	for _, item := range items {
		out = append(out, item.model)
	}
	return out, nil
}

// MergeModels 把远端清单合并进本地：保留本地已有的元信息，只新增缺的。
//
// 三条规则（对应「拉取不该破坏用户已有配置」）：
//   - 同 ID：**保留本地**——ContextMax/OutputMax/Stream/Temperature 是用户调过的，
//     远端只给 ID 与名字，覆盖等于把用户的手工设置冲掉；
//   - 远端有、本地没有：追加（Name 空则留空，界面回落到显示 ID）；
//   - 本地有、远端没有：**不删**——远端可能只是分页或权限不同。
//
// ID 比较忽略大小写与首尾空白：用户手填时容易多打空格或改大小写，
// 那种「看起来重复、实际存了两条」的清单最难排查。
//
// 返回值 added 是真正新增的条数（界面用来提示「添加了 N 个」）。
func MergeModels(local, remote []core.AIModel) (merged []core.AIModel, added int) {
	merged = append([]core.AIModel(nil), local...)
	known := make(map[string]bool, len(local))
	for _, m := range local {
		known[modelKey(m.ID)] = true
	}
	for _, m := range remote {
		id := strings.TrimSpace(m.ID)
		key := modelKey(id)
		if id == "" || known[key] {
			continue
		}
		known[key] = true
		merged = append(merged, core.AIModel{ID: id, Name: strings.TrimSpace(m.Name)})
		added++
	}
	return merged, added
}

// modelKey 是模型 ID 的比较键。
func modelKey(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}
