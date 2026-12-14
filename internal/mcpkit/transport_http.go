package mcpkit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// httpTransport 是 Streamable HTTP 的实现，同一套 POST 逻辑按代际分支：
//
//   - 现代代（2026-07-28+）：每条请求带 MCP-Protocol-Version / Mcp-Method（tools/call 还要 Mcp-Name），
//     body 的 params._meta 里带版本、客户端信息与能力；没有 session，没有 GET 流；
//   - 握手代（2025-03-26 ~ 2025-11-25）：initialize 之后带 Mcp-Session-Id，GET 流可选（我们不订阅）。
//
// 只依赖 net/http 与标准库——不引任何 MCP SDK。
const (
	acceptBoth    = "application/json, text/event-stream"
	acceptSSE     = "text/event-stream"
	maxBodyBytes  = 8 << 20
	maxErrorBytes = 64 << 10

	headerProtocol = "MCP-Protocol-Version"
	headerSession  = "Mcp-Session-Id"
	headerMethod   = "Mcp-Method"
	headerName     = "Mcp-Name"
)

// reply 是一次请求的结果。通知返回 nil。
type reply struct {
	Result    json.RawMessage
	Error     *rpcError
	SessionID string
}

type transport interface {
	send(ctx context.Context, method, id string, body []byte) (*reply, error)
	close()
}

// httpTransport 是一次连接里的 HTTP 传输状态。
type httpTransport struct {
	baseURL string
	headers []Header
	client  *http.Client
	era     Era
	version string
	session string
	logf    func(LogEntry)
}

func newHTTPTransport(cfg Config, era Era, version string, client *http.Client, logf func(LogEntry)) *httpTransport {
	return &httpTransport{
		baseURL: strings.TrimSpace(cfg.URL),
		headers: cfg.Headers,
		client:  client,
		era:     era,
		version: version,
		logf:    logf,
	}
}

func (t *httpTransport) close() {
	// 现代代/握手代没有需要主动关闭的资源；握手代理论上应 DELETE 结束会话，
	// 但很多 server 直接返回 405，删不删都不影响下一次连接，这里不做。
}

// send 发一帧。id 为空表示通知（期望 202 无正文）。
func (t *httpTransport) send(ctx context.Context, method, id string, body []byte) (*reply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", acceptBoth)
	for _, h := range t.headers {
		if name := strings.TrimSpace(h.Name); name != "" {
			req.Header.Set(name, h.Value)
		}
	}
	if t.era == EraModern {
		req.Header.Set(headerProtocol, t.version)
		req.Header.Set(headerMethod, method)
		if name := paramsName(body); name != "" {
			// 规范要求非 ASCII 名称用 Base64 哨兵编码，但主流实现普遍原样接受 UTF-8；
			// 真遇到拒绝时再补编码（这里先把原文发出去，日志里能看见）。
			req.Header.Set(headerName, name)
		}
	} else if t.session != "" {
		req.Header.Set(headerSession, t.session)
		req.Header.Set(headerProtocol, t.version)
	}

	started := time.Now()
	entry := LogEntry{At: started, Dir: DirRequest, Method: method, ID: id, Payload: string(body)}
	resp, err := t.client.Do(req)
	if err != nil {
		entry.Dir, entry.Err, entry.ElapsedMS = DirError, err.Error(), time.Since(started).Milliseconds()
		t.log(entry)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	sessionID := resp.Header.Get(headerSession)
	if id == "" {
		defer drain(resp.Body)
		t.log(LogEntry{At: started, Dir: DirResponse, Method: method, HTTP: resp.StatusCode,
			ElapsedMS: time.Since(started).Milliseconds()})
		if resp.StatusCode >= 400 {
			return nil, &httpError{Status: resp.StatusCode, Body: readSnippet(resp.Body), Header: resp.Status}
		}
		return nil, nil
	}

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
		result := &reply{SessionID: sessionID}
		var msg rpcMessage
		if json.Unmarshal(raw, &msg) == nil && msg.Error != nil {
			result.Error = msg.Error
		} else {
			t.log(LogEntry{At: started, Dir: DirError, Method: method, HTTP: resp.StatusCode,
				ElapsedMS: time.Since(started).Milliseconds(), Payload: string(raw)})
			return nil, &httpError{Status: resp.StatusCode, Body: string(raw), Header: resp.Status}
		}
		t.log(LogEntry{At: started, Dir: DirResponse, Method: method, ID: id, HTTP: resp.StatusCode,
			ElapsedMS: time.Since(started).Milliseconds(), Payload: string(raw)})
		return result, nil
	}

	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		var out *reply
		err := readSSE(ctx, resp.Body, func(ev sseEvent) bool {
			if strings.TrimSpace(ev.Data) == "" {
				return true
			}
			msg, ok := parseRPCMessage(ev.Data)
			if !ok {
				t.log(LogEntry{At: started, Dir: DirNotify, Method: method, Payload: ev.Data})
				return true
			}
			if msg.isResponse() && msg.idMatches(id) {
				out = &reply{Result: msg.Result, Error: msg.Error, SessionID: sessionID}
				t.log(LogEntry{At: started, Dir: DirResponse, Method: method, ID: id, HTTP: resp.StatusCode,
					ElapsedMS: time.Since(started).Milliseconds(), Payload: ev.Data})
				return false
			}
			t.log(LogEntry{At: started, Dir: DirNotify, Method: msg.Method, ID: strings.Trim(string(msg.ID), `"`),
				HTTP: resp.StatusCode, Payload: ev.Data})
			return true
		})
		if err != nil && out == nil {
			t.log(LogEntry{At: started, Dir: DirError, Method: method, HTTP: resp.StatusCode,
				ElapsedMS: time.Since(started).Milliseconds(), Err: err.Error()})
			return nil, err
		}
		if out == nil {
			return nil, fmt.Errorf("流在返回结果前结束了（%s）", method)
		}
		return out, nil
	}

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if readErr != nil {
		t.log(LogEntry{At: started, Dir: DirError, Method: method, Err: readErr.Error()})
		return nil, readErr
	}
	t.log(LogEntry{At: started, Dir: DirResponse, Method: method, ID: id, HTTP: resp.StatusCode,
		Bytes: len(raw), ElapsedMS: time.Since(started).Milliseconds(), Payload: string(raw)})
	msg, ok := parseRPCMessage(string(raw))
	if !ok {
		return nil, fmt.Errorf("响应不是 JSON-RPC：%s", ClipPayload(string(raw)))
	}
	return &reply{Result: msg.Result, Error: msg.Error, SessionID: sessionID}, nil
}

// paramsName 从请求 body 里取 params.name（Mcp-Name 头的来源）。
func paramsName(body []byte) string {
	var msg struct {
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &msg) != nil {
		return ""
	}
	return msg.Params.Name
}

// parseRPCMessage 解析一帧。
func parseRPCMessage(data string) (rpcMessage, bool) {
	var msg rpcMessage
	if err := json.Unmarshal([]byte(data), &msg); err != nil {
		return rpcMessage{}, false
	}
	return msg, true
}

// resolveURL 把相对地址拼到 base 上（旧版 SSE 的 endpoint 事件常给相对路径）。
func resolveURL(base, ref string) string {
	baseURL, err := url.Parse(base)
	if err != nil {
		return ref
	}
	refURL, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return baseURL.ResolveReference(refURL).String()
}

// drain 把响应体读到尾（小上限），让连接可以复用。
func drain(body io.Reader) { _, _ = io.Copy(io.Discard, io.LimitReader(body, 4<<10)) }

// readSnippet 读一小段正文用于错误提示。
func readSnippet(body io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(body, 512))
	return string(raw)
}

func (t *httpTransport) log(entry LogEntry) {
	if t.logf != nil {
		t.logf(entry)
	}
}

// pickModern 从服务器支持的版本里挑一个「现代代」的：ISO 日期字符串比较即可。
func pickModern(supported []string) string {
	var modern []string
	for _, v := range supported {
		if v >= versionModern {
			modern = append(modern, v)
		}
	}
	if len(modern) == 0 {
		return ""
	}
	sort.Strings(modern)
	return modern[0]
}

// pickLegacy 从服务器支持的版本里挑一个握手代里最新的。
func pickLegacy(supported []string) string {
	best := ""
	for _, v := range supported {
		if v > versionModern || v < "2025-03-26" {
			continue
		}
		if v > best {
			best = v
		}
	}
	if best == "" {
		return versionHandshake
	}
	if best > versionLatestLegacy {
		best = versionLatestLegacy
	}
	return best
}
