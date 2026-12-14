package aiagent

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

// 模型侧函数名有硬约束：OpenAI 与 Anthropic 都要求 ^[a-zA-Z0-9_-]{1,64}$。
// MCP 工具名可能带 "."、"/"、中文，所以统一映射成 mcp__<serverSlug>__<toolName>，
// 反向表在建表时一次算好，不在每次调用时猜。
const (
	exposedPrefix   = "mcp__"
	exposedMaxRunes = 64
)

// ToolDef 是发给模型的一个函数定义。
type ToolDef struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

// ToolCall 是模型要发起的一次调用。
type ToolCall struct {
	ID        string
	Name      string // 模型侧名字（mcp__slug__tool）
	Arguments json.RawMessage
}

// MCPTool 是「某个 MCP 工具」与「模型侧名字」的绑定。
type MCPTool struct {
	ServerID   string
	ServerName string
	Tool       mcpkit.Tool
	Exposed    string
}

// Toolset 是一次请求可用的工具集合：有序列表 + 名字反查表。
type Toolset struct {
	Tools  []MCPTool
	byName map[string]MCPTool
}

// Len 返回工具数。
func (s Toolset) Len() int { return len(s.Tools) }

// Lookup 按模型侧名字找工具。
func (s Toolset) Lookup(name string) (MCPTool, bool) {
	if s.byName == nil {
		return MCPTool{}, false
	}
	tool, ok := s.byName[name]
	return tool, ok
}

// Pick 是「已选定工具」的稳定键：serverID + 工具名。
//
// 不用模型侧的 mcp__slug__tool：slug 来自服务器名，用户改名后所有选择都会静默失效。
func Pick(serverID, toolName string) string { return serverID + ":" + toolName }

// Filter 只保留 picks 里的工具；picks 为空时原样返回（= 全量）。
func (s Toolset) Filter(picks []string) Toolset {
	if len(picks) == 0 {
		return s
	}
	keep := make(map[string]bool, len(picks))
	for _, pick := range picks {
		keep[pick] = true
	}
	out := Toolset{byName: make(map[string]MCPTool, len(picks))}
	for _, item := range s.Tools {
		if !keep[Pick(item.ServerID, item.Tool.Name)] {
			continue
		}
		out.Tools = append(out.Tools, item)
		out.byName[item.Exposed] = item
	}
	return out
}

// Names 返回所有工具的稳定键（给选择器回填用）。
func (s Toolset) Names() []string {
	out := make([]string, 0, len(s.Tools))
	for _, item := range s.Tools {
		out = append(out, Pick(item.ServerID, item.Tool.Name))
	}
	return out
}

// Defs 转成请求里要发的函数定义。
func (s Toolset) Defs() []ToolDef {
	if len(s.Tools) == 0 {
		return nil
	}
	out := make([]ToolDef, 0, len(s.Tools))
	for _, item := range s.Tools {
		out = append(out, ToolDef{
			Name:        item.Exposed,
			Description: toolDescription(item),
			Schema:      cleanSchema(item.Tool.InputSchema),
		})
	}
	return out
}

// toolDescription 拼一句给人看的描述：MCP 的描述常常只有一句，补上服务器名便于模型区分同类工具。
func toolDescription(item MCPTool) string {
	desc := strings.TrimSpace(item.Tool.Description)
	if desc == "" {
		desc = item.Tool.Name
	}
	if name := strings.TrimSpace(item.ServerName); name != "" {
		return desc + "（来自 " + name + "）"
	}
	return desc
}

// cleanSchema 直接透传 inputSchema，但剥掉 $schema：
// 部分兼容网关会因为多出来这个键直接 400，而它对模型没有任何信息量。
func cleanSchema(raw json.RawMessage) json.RawMessage {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	if _, ok := object["$schema"]; ok {
		delete(object, "$schema")
		if cleaned, err := json.Marshal(object); err == nil {
			return cleaned
		}
	}
	return raw
}

// BuildToolset 把已启用的服务器与目录里的工具拼成一次请求的工具集。
//
// 过滤规则（与「MCP 服务」页一致）：
//   - 服务器已启用才参与；ToolAllow 非空时只带白名单里的，否则排除 ToolDeny 里的；
//   - 目录里没有该服务器的工具（还没拉过）就跳过——发一个没有定义的工具只会让模型乱试。
func BuildToolset(servers []core.MCPServer, catalog *Catalog) Toolset {
	set := Toolset{byName: map[string]MCPTool{}}
	if catalog == nil {
		return set
	}
	usedSlug := map[string]int{}
	for _, server := range servers {
		if !server.Enabled || strings.TrimSpace(server.URL) == "" {
			continue
		}
		tools := catalog.Tools(server.ID)
		if len(tools) == 0 {
			continue
		}
		slug := serverSlug(server, usedSlug)
		for _, tool := range tools {
			if !toolAllowed(server, tool.Name) {
				continue
			}
			item := MCPTool{
				ServerID:   server.ID,
				ServerName: server.Name,
				Tool:       tool,
				Exposed:    exposeName(slug, tool.Name),
			}
			if _, exists := set.byName[item.Exposed]; exists {
				// 名字撞了（两台服务器同名工具 + 同样的 slug）：跳过后者，别让模型调到错的那台。
				continue
			}
			set.Tools = append(set.Tools, item)
			set.byName[item.Exposed] = item
		}
	}
	sort.SliceStable(set.Tools, func(i, j int) bool { return set.Tools[i].Exposed < set.Tools[j].Exposed })
	return set
}

// CountTools 只数数量，不建名字表。
//
// 给「聊天页顶栏显示工具数」用：每帧都跑，不能顺手建 map 与拼字符串。
func CountTools(servers []core.MCPServer, catalog *Catalog) int {
	if catalog == nil {
		return 0
	}
	total := 0
	for _, server := range servers {
		if !server.Enabled || strings.TrimSpace(server.URL) == "" {
			continue
		}
		for _, tool := range catalog.Tools(server.ID) {
			if toolAllowed(server, tool.Name) {
				total++
			}
		}
	}
	return total
}

// toolAllowed 按服务器配置判断某条工具是否要带给模型。
func toolAllowed(server core.MCPServer, tool string) bool {
	if len(server.ToolAllow) > 0 {
		for _, name := range server.ToolAllow {
			if name == tool {
				return true
			}
		}
		return false
	}
	for _, name := range server.ToolDeny {
		if name == tool {
			return false
		}
	}
	return true
}

// serverSlug 生成模型侧名字里的服务器段；同名服务器依次加 _2、_3。
func serverSlug(server core.MCPServer, used map[string]int) string {
	base := sanitizeName(server.Name)
	if base == "" {
		base = sanitizeName(server.ID)
	}
	if base == "" {
		base = "server"
	}
	if len(base) > 20 {
		base = base[:20]
	}
	used[base]++
	if count := used[base]; count > 1 {
		return base + "_" + strconv.Itoa(count)
	}
	return base
}

// exposeName 拼出模型侧名字；超长时中间换成短哈希，保证可逆查表与不撞名。
func exposeName(slug, tool string) string {
	name := exposedPrefix + sanitizeName(slug) + "__" + sanitizeName(tool)
	if len([]rune(name)) <= exposedMaxRunes {
		return name
	}
	sum := sha1.Sum([]byte(name))
	tail := hex.EncodeToString(sum[:4])
	toolRunes := []rune(sanitizeName(tool))
	if len(toolRunes) > 24 {
		toolRunes = toolRunes[len(toolRunes)-24:]
	}
	head := exposedPrefix + sanitizeName(slug)
	if len([]rune(head)) > 20 {
		head = string([]rune(head)[:20])
	}
	return head + "__" + string(toolRunes) + "_" + tail
}

// sanitizeName 把任意字符串变成 [A-Za-z0-9_-]，其余字符换成下划线。
func sanitizeName(raw string) string {
	var out strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			out.WriteRune(r)
		case r == '.', r == '/', r == ' ', r == ':':
			out.WriteRune('_')
		default:
			if r > 127 {
				// 中文等非 ASCII 字符用下划线占位，避免变成「看起来一样但拼不回来」的名字。
				out.WriteRune('_')
			}
		}
	}
	return strings.Trim(out.String(), "_")
}
