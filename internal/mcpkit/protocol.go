// Package mcp 是 MCP（Model Context Protocol）测试台：一个纯 Go 的客户端，
// 用来连上远端 MCP server、列出工具、直接调用并看原始 JSON-RPC 帧。
//
// 实现边界：
//   - 只用标准库（net/http、encoding/json、bufio），**不依赖 node / python / 任何 SDK**；
//   - 覆盖三代传输：2026-07-28 现代（无握手、无 session、每条请求带 _meta）、
//     2025-xx 握手代（initialize + Mcp-Session-Id）、2024-11-05 旧版 HTTP+SSE；
//   - 不做 stdio（那要管子进程与 Windows 控制台闪烁，见 AGENTS 铁律 15），也不做 OAuth。
package mcpkit

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 协议版本。现代代从 2026-07-28 起：没有初始化握手，每条请求都自带版本与能力。
const (
	versionModern       = "2026-07-28"
	versionLatestLegacy = "2025-11-25"
	versionHandshake    = "2025-06-18" // 握手默认请求的版本
	versionSSE          = "2024-11-05"
	// versionFallback 是规范规定的「没有版本头时服务端应假设的版本」。
	versionFallback = "2025-03-26"
)

// Era 是服务器所处的协议代际。
type Era string

const (
	EraModern    Era = "modern"
	EraHandshake Era = "handshake"
	EraSSE       Era = "sse"
)

// TransportKind 是界面上的传输选择。
type TransportKind string

const (
	TransportAuto   TransportKind = "auto"
	TransportStream TransportKind = "stream"
	TransportSSE    TransportKind = "sse"
)

// Header 是一条自定义请求头（鉴权通常在这里）。
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// Config 是一次连接的全部参数。
type Config struct {
	URL       string
	Transport TransportKind
	Headers   []Header
	Timeout   int // 秒
}

// Session 是一次已建立会话的快照，只读给界面。
type Session struct {
	Transport       TransportKind
	Era             Era
	ProtocolVersion string
	SessionID       string // 仅握手代
	ServerName      string
	ServerVersion   string
	Instructions    string
	Capabilities    map[string]json.RawMessage
}

// Has 报告服务器是否声明了某项能力（tools / resources / prompts / logging …）。
func (s Session) Has(capability string) bool {
	_, ok := s.Capabilities[capability]
	return ok
}

// Tool 是 tools/list 的一项。
type Tool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Annotations  map[string]any  `json:"annotations,omitempty"`
}

// Display 返回界面上显示的名字：有 title 用 title，否则用机器名。
func (t Tool) Display() string {
	if name := strings.TrimSpace(t.Title); name != "" {
		return name
	}
	return t.Name
}

// ContentBlock 是 tools/call 结果里 content 数组的一项。
//
// 字段按类型宽松保留：未知类型只填 Raw，界面原样展示，不因新类型报错。
type ContentBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	MIMEType string          `json:"mimeType,omitempty"`
	Data     string          `json:"data,omitempty"`
	URI      string          `json:"uri,omitempty"`
	Resource *ResourceRef    `json:"resource,omitempty"`
	Raw      json.RawMessage `json:"-"`
}

// ResourceRef 是 content 里 type=resource 的内嵌资源。
type ResourceRef struct {
	URI      string `json:"uri,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// CallResult 是一次工具调用的结果。
type CallResult struct {
	Content    []ContentBlock  `json:"content,omitempty"`
	Structured json.RawMessage `json:"structuredContent,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
	ElapsedMS  int64
	Bytes      int
}

// Resource 是 resources/list 的一项。
type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mimeType,omitempty"`
}

// Display 返回界面上显示的名字。
func (r Resource) Display() string {
	return FirstNonEmpty(r.Title, r.Name, r.URI)
}

// ResourceContent 是 resources/read 的结果（文本或 base64 blob）。
type ResourceContent struct {
	URI      string
	MIMEType string
	Text     string
	Blob     string
}

// Prompt 是 prompts/list 的一项。
type Prompt struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// Display 返回界面上显示的名字。
func (p Prompt) Display() string { return FirstNonEmpty(p.Title, p.Name) }

// PromptArgument 是 prompt 模板的一个参数。
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// PromptResult 是 prompts/get 的结果：一段可读的对话。
type PromptResult struct {
	Description string
	Messages    []PromptMessage
}

// PromptMessage 是 prompt 里的一条消息。
type PromptMessage struct {
	Role string
	Text string
}

// Text 把结果里的文本块拼起来，供「复制结果」使用。
func (r CallResult) Text() string {
	var parts []string
	for _, block := range r.Content {
		switch {
		case block.Type == "text" && block.Text != "":
			parts = append(parts, block.Text)
		case block.Resource != nil && block.Resource.Text != "":
			parts = append(parts, block.Resource.Text)
		case block.URI != "":
			parts = append(parts, block.URI)
		}
	}
	return strings.Join(parts, "\n")
}

// rpcError 是 JSON-RPC 层的错误对象。
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%d %s", e.Code, e.Message)
}

// Supported 解析 -32022（UnsupportedProtocolVersionError）里的 supported 列表。
func (e *rpcError) Supported() []string {
	if e == nil || len(e.Data) == 0 {
		return nil
	}
	var data struct {
		Supported []string `json:"supported"`
	}
	if err := json.Unmarshal(e.Data, &data); err != nil {
		return nil
	}
	return data.Supported
}

// isModernError 报告这个错误是不是「现代代服务器」发出的可识别错误。
//
// 自动检测靠它区分「400 是版本/头校验失败（服务器懂现代协议）」与
// 「400 是压根不认识这个请求（老服务器）」——两者都必须当成**不降级**的信号处理。
func (e *rpcError) isModernError() bool {
	if e == nil {
		return false
	}
	switch e.Code {
	case -32022: // UnsupportedProtocolVersionError
		return true
	case -32601: // Method not found：可能是不支持 server/discover 的握手代服务器，不算现代信号
		return false
	case -32602, -32700, -32600: // 参数 / 解析 / 请求非法：现代服务器做头校验失败时也报这些
		return len(e.Data) > 0
	}
	return e.Code <= -32000 && e.Code > -32100
}

// httpError 是「响应不是 JSON-RPC」的传输层错误，自动检测靠 Status 判定降级。
type httpError struct {
	Status int
	Body   string
	Header string
}

func (e *httpError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 200 {
		body = body[:200] + "…"
	}
	if body == "" {
		return fmt.Sprintf("HTTP %d %s", e.Status, e.Header)
	}
	return fmt.Sprintf("HTTP %d %s：%s", e.Status, e.Header, body)
}

// rpcMessage 是线上的一帧（请求 / 通知 / 响应共用）。
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// isResponse 报告这一帧是不是某个请求的响应。
func (m rpcMessage) isResponse() bool {
	return m.Method == "" && (len(m.Result) > 0 || m.Error != nil)
}

// idMatches 比较响应 ID 与请求 ID（ID 是数字或字符串，统一按文本比）。
func (m rpcMessage) idMatches(id string) bool {
	got := strings.Trim(string(m.ID), `"`)
	return got == id
}
