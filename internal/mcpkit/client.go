package mcpkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Client 是一次 MCP 连接。
//
// 传输无关：上层只发 JSON-RPC 方法名与参数，具体怎么发由 transport 决定。
// 调用是串行的（mu）：测试台同时只会有一个「运行」，串行能保证日志与结果不错序。
type Client struct {
	cfg           Config
	http          *http.Client
	logf          func(LogEntry)
	clientName    string
	clientVersion string

	mu        sync.Mutex
	tr        transport
	sess      Session
	nextID    atomic.Int64
	closed    atomic.Bool
	connected atomic.Bool
}

// ErrNotConnected 表示还没有连上服务器。
var ErrNotConnected = errors.New("尚未连接 MCP 服务器")

// NewClient 构造一个客户端；logf 可为 nil（不记日志）。
func NewClient(cfg Config, appVersion string, logf func(LogEntry)) *Client {
	cfg.URL = trimSpace(cfg.URL)
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	rt := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{
		cfg:           cfg,
		http:          &http.Client{Transport: rt},
		logf:          logf,
		clientName:    "DevBox",
		clientVersion: appVersion,
	}
}

// Session 返回当前会话快照。
func (c *Client) Session() Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sess
}

// Connected 报告是否已有可用会话。
func (c *Client) Connected() bool { return c.connected.Load() }

// Connect 建立会话：按配置走自动检测、只走 Streamable HTTP，或只走旧版 SSE。
func (c *Client) Connect(ctx context.Context) (Session, error) {
	cfg := c.cfg
	switch cfg.Transport {
	case TransportSSE:
		return c.connectSSE(ctx)
	case TransportStream:
		return c.connectStream(ctx)
	default:
		return c.connectAuto(ctx)
	}
}

// connectStream 只试 Streamable HTTP 的两代（不降级到旧版 SSE）。
func (c *Client) connectStream(ctx context.Context) (Session, error) {
	sess, tr, modernErr := c.tryModern(ctx, versionModern)
	if modernErr == nil {
		return c.install(sess, tr)
	}
	if signal, ok := modernErr.(*legacySignal); ok {
		_ = signal
		sess, tr, handshakeErr := c.tryHandshake(ctx, versionHandshake)
		if handshakeErr == nil {
			return c.install(sess, tr)
		}
		return Session{}, joinErrors("Streamable HTTP（握手代）", handshakeErr, modernErr)
	}
	// 现代探测失败在传输层（网络 / 405 / 非 JSON-RPC）：仍然试一次握手代。
	sess, tr, handshakeErr := c.tryHandshake(ctx, versionHandshake)
	if handshakeErr == nil {
		return c.install(sess, tr)
	}
	return Session{}, joinErrors("Streamable HTTP", handshakeErr, modernErr)
}

// connectAuto 依次试：现代 → 握手 → 旧版 SSE。
func (c *Client) connectAuto(ctx context.Context) (Session, error) {
	sess, tr, modernErr := c.tryModern(ctx, versionModern)
	if modernErr == nil {
		return c.install(sess, tr)
	}
	if _, ok := modernErr.(*legacySignal); !ok {
		// 不是「服务器明确说只支持旧版本」的信号，也可能是 405/404（老服务器）：
		// 两条路都还要试，错误最后一起报。
	}
	if sess, tr, handshakeErr := c.tryHandshake(ctx, versionHandshake); handshakeErr == nil {
		return c.install(sess, tr)
	} else {
		modernErr = joinErrors("现代协议", handshakeErr, modernErr)
	}
	if sess, err := c.connectSSE(ctx); err == nil {
		return sess, nil
	} else {
		return Session{}, joinErrors("自动检测", err, modernErr)
	}
}

func (c *Client) install(sess Session, tr transport) (Session, error) {
	c.mu.Lock()
	c.tr = tr
	c.sess = sess
	c.mu.Unlock()
	c.connected.Store(true)
	c.closed.Store(false)
	return sess, nil
}

// Close 断开当前会话（幂等）。
func (c *Client) Close() {
	c.connected.Store(false)
	c.mu.Lock()
	tr := c.tr
	c.tr = nil
	c.sess = Session{}
	c.mu.Unlock()
	if tr != nil {
		tr.close()
	}
}

// legacySignal 表示「服务器是现代协议，但只支持非现代版本」——自动检测要改走握手代。
type legacySignal struct{ supported []string }

func (e *legacySignal) Error() string {
	return "服务器只支持握手代版本：" + joinStrings(e.supported)
}

// tryModern 用 server/discover 探测现代代。
func (c *Client) tryModern(ctx context.Context, version string) (Session, transport, error) {
	tr := newHTTPTransport(c.cfg, EraModern, version, c.http, c.logf)
	body, err := c.buildBody(EraModern, version, "server/discover", "probe-modern", nil)
	if err != nil {
		return Session{}, nil, err
	}
	rep, err := tr.send(ctx, "server/discover", "probe-modern", body)
	if err != nil {
		return Session{}, nil, err
	}
	if rep.Error != nil {
		if supported := rep.Error.Supported(); len(supported) > 0 {
			if picked := pickModern(supported); picked != "" && picked != version {
				// 同一个现代服务器，换它支持的版本再探一次。
				return c.tryModern(ctx, picked)
			}
			return Session{}, nil, &legacySignal{supported: supported}
		}
		return Session{}, nil, rep.Error
	}

	var result struct {
		SupportedVersions []string                   `json:"supportedVersions"`
		Capabilities      map[string]json.RawMessage `json:"capabilities"`
		Instructions      string                     `json:"instructions"`
		Meta              struct {
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"io.modelcontextprotocol/serverInfo"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(rep.Result, &result); err != nil {
		return Session{}, nil, fmt.Errorf("server/discover 结果无法解析: %w", err)
	}
	picked := version
	if len(result.SupportedVersions) > 0 {
		if p := pickModern(result.SupportedVersions); p != "" {
			picked = p
		} else {
			return Session{}, nil, &legacySignal{supported: result.SupportedVersions}
		}
	}
	tr.version = picked
	sess := Session{
		Transport:       TransportStream,
		Era:             EraModern,
		ProtocolVersion: picked,
		ServerName:      result.Meta.ServerInfo.Name,
		ServerVersion:   result.Meta.ServerInfo.Version,
		Instructions:    result.Instructions,
		Capabilities:    result.Capabilities,
	}
	return sess, tr, nil
}

// tryHandshake 走 initialize 握手（2025 代）。
func (c *Client) tryHandshake(ctx context.Context, version string) (Session, transport, error) {
	tr := newHTTPTransport(c.cfg, EraHandshake, version, c.http, c.logf)
	params := map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": c.clientName, "version": c.clientVersion},
	}
	body, err := c.buildBody(EraHandshake, version, "initialize", "probe-handshake", params)
	if err != nil {
		return Session{}, nil, err
	}
	rep, err := tr.send(ctx, "initialize", "probe-handshake", body)
	if err != nil {
		return Session{}, nil, err
	}
	if rep.Error != nil {
		// 现代代服务器会拒绝 initialize：拿它的 supported 列表回到现代路径。
		if supported := rep.Error.Supported(); len(supported) > 0 && pickModern(supported) != "" {
			return Session{}, nil, rep.Error
		}
		return Session{}, nil, rep.Error
	}

	var result struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal(rep.Result, &result); err != nil {
		return Session{}, nil, fmt.Errorf("initialize 结果无法解析: %w", err)
	}
	negotiated := result.ProtocolVersion
	if negotiated == "" {
		negotiated = version
	}
	if negotiated > versionLatestLegacy {
		negotiated = versionLatestLegacy
	}
	tr.version = negotiated
	tr.session = rep.SessionID

	// notifications/initialized：手握手必须补这一步，很多 server 不收到就不回工具列表。
	if body, err := c.buildBody(EraHandshake, negotiated, "notifications/initialized", "", nil); err == nil {
		if rep, err := tr.send(ctx, "notifications/initialized", "", body); err == nil && rep != nil && rep.Error != nil {
			_ = rep
		}
	}

	sess := Session{
		Transport:       TransportStream,
		Era:             EraHandshake,
		ProtocolVersion: negotiated,
		SessionID:       rep.SessionID,
		ServerName:      result.ServerInfo.Name,
		ServerVersion:   result.ServerInfo.Version,
		Instructions:    result.Instructions,
		Capabilities:    result.Capabilities,
	}
	return sess, tr, nil
}

// connectSSE 走旧版 HTTP+SSE（2024-11-05）。
func (c *Client) connectSSE(ctx context.Context) (Session, error) {
	tr := newSSETransport(c.cfg, c.http, c.logf)
	if err := tr.open(ctx); err != nil {
		return Session{}, err
	}
	params := map[string]any{
		"protocolVersion": versionSSE,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": c.clientName, "version": c.clientVersion},
	}
	body, err := c.buildBody(EraSSE, versionSSE, "initialize", "probe-sse", params)
	if err != nil {
		tr.close()
		return Session{}, err
	}
	rep, err := tr.send(ctx, "initialize", "probe-sse", body)
	if err != nil {
		tr.close()
		return Session{}, err
	}
	if rep.Error != nil {
		tr.close()
		return Session{}, rep.Error
	}
	var result struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal(rep.Result, &result); err != nil {
		tr.close()
		return Session{}, fmt.Errorf("initialize 结果无法解析: %w", err)
	}
	if body, err := c.buildBody(EraSSE, versionSSE, "notifications/initialized", "", nil); err == nil {
		_, _ = tr.send(ctx, "notifications/initialized", "", body)
	}
	sess := Session{
		Transport:       TransportSSE,
		Era:             EraSSE,
		ProtocolVersion: FirstNonEmpty(result.ProtocolVersion, versionSSE),
		ServerName:      result.ServerInfo.Name,
		ServerVersion:   result.ServerInfo.Version,
		Instructions:    result.Instructions,
		Capabilities:    result.Capabilities,
	}
	return c.install(sess, tr)
}

// buildBody 组一帧 JSON-RPC。现代代还会把版本/客户端信息塞进 params._meta。
func (c *Client) buildBody(era Era, version, method, id string, params map[string]any) ([]byte, error) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != "" {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil && !hasPrefixLetter(id) {
			msg["id"] = n
		} else {
			msg["id"] = id
		}
	}
	if era == EraModern {
		if params == nil {
			params = map[string]any{}
		}
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion": version,
			"io.modelcontextprotocol/clientInfo": map[string]string{
				"name": c.clientName, "version": c.clientVersion,
			},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}
	}
	if params != nil {
		msg["params"] = params
	}
	return json.Marshal(msg)
}

// call 发一个请求并等响应。串行执行：参数里允许带 map，禁止并发调用。
func (c *Client) call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	c.mu.Lock()
	tr, sess := c.tr, c.sess
	c.mu.Unlock()
	if c.closed.Load() || tr == nil {
		return nil, ErrNotConnected
	}
	id := strconv.FormatInt(c.nextID.Add(1)+100, 10)
	body, err := c.buildBody(sess.Era, sess.ProtocolVersion, method, id, params)
	if err != nil {
		return nil, err
	}
	// transport.send 自身会做日志；这里的 ctx 由调用方带超时。
	rep, err := tr.send(ctx, method, id, body)
	if err != nil {
		return nil, err
	}
	if rep == nil {
		return nil, fmt.Errorf("%s 没有返回结果", method)
	}
	if rep.Error != nil {
		return nil, rep.Error
	}
	return rep.Result, nil
}

// Tools 分页拉全工具列表（上限 20 页 / 500 个，防止对端 cursor 死循环）。
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	const maxPages, maxTools = 20, 500
	var tools []Tool
	cursor := ""
	for page := 0; page < maxPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return tools, err
		}
		var result struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return tools, fmt.Errorf("tools/list 结果格式异常: %w", err)
		}
		tools = append(tools, result.Tools...)
		if result.NextCursor == "" || len(tools) >= maxTools {
			break
		}
		cursor = result.NextCursor
	}
	return tools, nil
}

// CallTool 调一个工具。
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (CallResult, error) {
	params := map[string]any{"name": name}
	if len(arguments) > 0 {
		params["arguments"] = arguments
	}
	started := time.Now()
	raw, err := c.call(ctx, "tools/call", params)
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		return CallResult{ElapsedMS: elapsed}, err
	}
	var wire struct {
		Content    []json.RawMessage `json:"content"`
		Structured json.RawMessage   `json:"structuredContent"`
		IsError    bool              `json:"isError"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return CallResult{ElapsedMS: elapsed}, fmt.Errorf("tools/call 结果格式异常: %w", err)
	}
	result := CallResult{Structured: wire.Structured, IsError: wire.IsError, ElapsedMS: elapsed, Bytes: len(raw)}
	for _, block := range wire.Content {
		var parsed ContentBlock
		if json.Unmarshal(block, &parsed) == nil {
			parsed.Raw = block
			result.Content = append(result.Content, parsed)
		}
	}
	return result, nil
}

// Ping 发一次 ping（2025 代有这个方法；现代代已移除，调用会返回 -32601）。
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.call(ctx, "ping", nil)
	return err
}

// Resources 分页拉全资源列表（上限 20 页 / 500 个）。
func (c *Client) Resources(ctx context.Context) ([]Resource, error) {
	const maxPages, maxItems = 20, 500
	var out []Resource
	cursor := ""
	for page := 0; page < maxPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := c.call(ctx, "resources/list", params)
		if err != nil {
			return out, err
		}
		var result struct {
			Resources  []Resource `json:"resources"`
			NextCursor string     `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return out, fmt.Errorf("resources/list 结果格式异常: %w", err)
		}
		out = append(out, result.Resources...)
		if result.NextCursor == "" || len(out) >= maxItems {
			break
		}
		cursor = result.NextCursor
	}
	return out, nil
}

// ReadResource 读一个资源；多个 contents 块的文本按行拼接。
func (c *Client) ReadResource(ctx context.Context, uri string) (ResourceContent, error) {
	raw, err := c.call(ctx, "resources/read", map[string]any{"uri": uri})
	if err != nil {
		return ResourceContent{}, err
	}
	var result struct {
		Contents []struct {
			URI      string `json:"uri"`
			MIMEType string `json:"mimeType"`
			Text     string `json:"text"`
			Blob     string `json:"blob"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return ResourceContent{}, fmt.Errorf("resources/read 结果格式异常: %w", err)
	}
	out := ResourceContent{URI: uri}
	var texts []string
	for _, item := range result.Contents {
		if out.MIMEType == "" {
			out.MIMEType = item.MIMEType
		}
		if out.Blob == "" && item.Blob != "" {
			out.Blob = item.Blob
			out.MIMEType = FirstNonEmpty(item.MIMEType, out.MIMEType)
		}
		if item.Text != "" {
			texts = append(texts, item.Text)
		}
		if out.URI == "" {
			out.URI = item.URI
		}
	}
	out.Text = strings.Join(texts, "\n")
	return out, nil
}

// Prompts 分页拉全提示词列表（上限 20 页 / 500 个）。
func (c *Client) Prompts(ctx context.Context) ([]Prompt, error) {
	const maxPages, maxItems = 20, 500
	var out []Prompt
	cursor := ""
	for page := 0; page < maxPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := c.call(ctx, "prompts/list", params)
		if err != nil {
			return out, err
		}
		var result struct {
			Prompts    []Prompt `json:"prompts"`
			NextCursor string   `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return out, fmt.Errorf("prompts/list 结果格式异常: %w", err)
		}
		out = append(out, result.Prompts...)
		if result.NextCursor == "" || len(out) >= maxItems {
			break
		}
		cursor = result.NextCursor
	}
	return out, nil
}

// GetPrompt 取一个提示词模板展开后的对话。
func (c *Client) GetPrompt(ctx context.Context, name string, arguments map[string]string) (PromptResult, error) {
	params := map[string]any{"name": name}
	if len(arguments) > 0 {
		params["arguments"] = arguments
	}
	raw, err := c.call(ctx, "prompts/get", params)
	if err != nil {
		return PromptResult{}, err
	}
	var result struct {
		Description string `json:"description"`
		Messages    []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return PromptResult{}, fmt.Errorf("prompts/get 结果格式异常: %w", err)
	}
	out := PromptResult{Description: result.Description}
	for _, message := range result.Messages {
		out.Messages = append(out.Messages, PromptMessage{
			Role: message.Role,
			Text: contentText(message.Content),
		})
	}
	return out, nil
}

// contentText 把 prompt 消息里的 content（单块 / 块数组 / 裸字符串）拍成纯文本。
func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []ContentBlock
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, block := range blocks {
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	var block ContentBlock
	if json.Unmarshal(raw, &block) == nil {
		if block.Text != "" {
			return block.Text
		}
		if block.Resource != nil && block.Resource.Text != "" {
			return block.Resource.Text
		}
	}
	return ClipPayload(string(raw))
}

// joinErrors 把多条探测失败合成一条可读的错误。
func joinErrors(label string, primary, previous error) error {
	if previous == nil {
		return fmt.Errorf("%s：%w", label, primary)
	}
	return fmt.Errorf("%s：%v（先前的探测也失败：%v）", label, primary, previous)
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func joinStrings(list []string) string {
	out := ""
	for i, item := range list {
		if i > 0 {
			out += " / "
		}
		out += item
	}
	if out == "" {
		return "（未列出）"
	}
	return out
}

func FirstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func hasPrefixLetter(id string) bool {
	if id == "" {
		return false
	}
	return id[0] < '0' || id[0] > '9'
}
