package mcpkit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// sseTransport 是 2024-11-05 的旧版 HTTP+SSE 传输：
//
//	GET <url>  → 事件流，首帧 event: endpoint 给出 POST 地址（可能是相对路径）
//	POST <endpoint> 送 JSON-RPC，响应从上面那条流里回来（也可能直接在 POST 的 2xx 正文里）
//
// 会话期间那条 GET 流一直开着，服务端主动推的通知也在里面；读取在独立 goroutine，
// 响应按 id 投递给等待的调用方。
type sseTransport struct {
	baseURL string
	headers []Header
	client  *http.Client
	logf    func(LogEntry)
	version string

	endpoint string
	cancel   context.CancelFunc
	done     chan struct{}
	// body 是 GET 事件流的响应体：close 时必须主动关掉它，
	// 否则读 goroutine 卡在 Read 上，永远不会看到 context 已取消。
	body io.ReadCloser

	mu      sync.Mutex
	pending map[string]chan *reply
	closed  bool
}

func newSSETransport(cfg Config, client *http.Client, logf func(LogEntry)) *sseTransport {
	return &sseTransport{
		baseURL: strings.TrimSpace(cfg.URL),
		headers: cfg.Headers,
		client:  client,
		logf:    logf,
		version: versionSSE,
		pending: map[string]chan *reply{},
		done:    make(chan struct{}),
	}
}

// open 建立事件流并等首帧 endpoint。
func (t *sseTransport) open(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.baseURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", acceptSSE)
	for _, h := range t.headers {
		if name := strings.TrimSpace(h.Name); name != "" {
			req.Header.Set(name, h.Value)
		}
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		return &httpError{Status: resp.StatusCode, Body: readSnippet(resp.Body), Header: resp.Status}
	}
	if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		_ = resp.Body.Close()
		return &httpError{Status: resp.StatusCode, Body: "响应不是 text/event-stream", Header: resp.Status}
	}

	streamCtx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.body = resp.Body
	endpointCh := make(chan string, 1)
	streamErr := make(chan error, 1)

	go func() {
		defer close(t.done)
		defer func() { _ = resp.Body.Close() }()
		err := readSSE(streamCtx, resp.Body, func(ev sseEvent) bool {
			if ev.Type == "endpoint" {
				target := resolveURL(t.baseURL, strings.TrimSpace(ev.Data))
				select {
				case endpointCh <- target:
				default:
				}
				t.log(LogEntry{At: time.Now(), Dir: DirNotify, Method: "endpoint", Payload: target})
				return true
			}
			msg, ok := parseRPCMessage(ev.Data)
			if !ok {
				t.log(LogEntry{At: time.Now(), Dir: DirNotify, Payload: ev.Data})
				return true
			}
			if msg.isResponse() {
				id := strings.Trim(string(msg.ID), `"`)
				t.mu.Lock()
				waiter := t.pending[id]
				t.mu.Unlock()
				if waiter != nil {
					select {
					case waiter <- &reply{Result: msg.Result, Error: msg.Error}:
					default:
					}
				} else {
					t.log(LogEntry{At: time.Now(), Dir: DirNotify, ID: id, Payload: ev.Data})
				}
				return true
			}
			// 服务端的请求/通知：只记录。旧版协议允许 server 发起 sampling 等请求，
			// 测试台不实现那些能力，回错误帧反而会让对端挂住，静默记录最安全。
			t.log(LogEntry{At: time.Now(), Dir: DirNotify, Method: msg.Method,
				ID: strings.Trim(string(msg.ID), `"`), Payload: ev.Data})
			return true
		})
		if err != nil {
			select {
			case streamErr <- err:
			default:
			}
		}
		t.failPending(err)
	}()

	select {
	case target := <-endpointCh:
		t.endpoint = target
		return nil
	case err := <-streamErr:
		cancel()
		if err == nil {
			err = fmt.Errorf("事件流在 endpoint 事件前结束")
		}
		return err
	case <-ctx.Done():
		cancel()
		return ctx.Err()
	}
}

// send 发一帧。旧版协议里通知也要 POST（服务端回 202）。
func (t *sseTransport) send(ctx context.Context, method, id string, body []byte) (*reply, error) {
	if t.endpoint == "" {
		return nil, fmt.Errorf("SSE 会话尚未建立")
	}
	var waiter chan *reply
	if id != "" {
		waiter = make(chan *reply, 1)
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			return nil, fmt.Errorf("SSE 会话已关闭")
		}
		t.pending[id] = waiter
		t.mu.Unlock()
		defer func() {
			t.mu.Lock()
			delete(t.pending, id)
			t.mu.Unlock()
		}()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, strings.NewReader(string(body)))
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
	started := time.Now()
	resp, err := t.client.Do(req)
	if err != nil {
		t.log(LogEntry{At: started, Dir: DirError, Method: method, Err: err.Error()})
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
		var msg rpcMessage
		if json.Unmarshal(raw, &msg) == nil && msg.Error != nil {
			t.log(LogEntry{At: started, Dir: DirResponse, Method: method, ID: id,
				HTTP: resp.StatusCode, ElapsedMS: time.Since(started).Milliseconds(), Payload: string(raw)})
			return &reply{Error: msg.Error}, nil
		}
		t.log(LogEntry{At: started, Dir: DirError, Method: method, HTTP: resp.StatusCode,
			ElapsedMS: time.Since(started).Milliseconds(), Payload: string(raw)})
		return nil, &httpError{Status: resp.StatusCode, Body: string(raw), Header: resp.Status}
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") {
		var out *reply
		readErr := readSSE(ctx, resp.Body, func(ev sseEvent) bool {
			msg, ok := parseRPCMessage(ev.Data)
			if !ok {
				t.log(LogEntry{At: started, Dir: DirNotify, Payload: ev.Data})
				return true
			}
			if msg.isResponse() && msg.idMatches(id) {
				out = &reply{Result: msg.Result, Error: msg.Error}
				return false
			}
			t.log(LogEntry{At: started, Dir: DirNotify, Method: msg.Method, Payload: ev.Data})
			return true
		})
		if out != nil {
			t.log(LogEntry{At: started, Dir: DirResponse, Method: method, ID: id,
				ElapsedMS: time.Since(started).Milliseconds()})
			return out, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	} else if resp.StatusCode == http.StatusOK {
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
		if readErr != nil {
			return nil, readErr
		}
		if msg, ok := parseRPCMessage(string(raw)); ok {
			t.log(LogEntry{At: started, Dir: DirResponse, Method: method, ID: id,
				HTTP: resp.StatusCode, Bytes: len(raw), ElapsedMS: time.Since(started).Milliseconds(), Payload: string(raw)})
			return &reply{Result: msg.Result, Error: msg.Error}, nil
		}
	} else {
		drain(resp.Body)
	}

	if waiter == nil {
		return nil, nil
	}
	t.log(LogEntry{At: started, Dir: DirResponse, Method: method, ID: id,
		HTTP: resp.StatusCode, ElapsedMS: time.Since(started).Milliseconds()})
	select {
	case result := <-waiter:
		return result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.done:
		return nil, fmt.Errorf("SSE 事件流已结束")
	}
}

func (t *sseTransport) close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	body := t.body
	t.mu.Unlock()
	// 先关响应体把阻塞中的 Read 打断，再取消 context。
	if body != nil {
		_ = body.Close()
	}
	if t.cancel != nil {
		t.cancel()
	}
	t.failPending(fmt.Errorf("SSE 会话已关闭"))
}

// failPending 让所有等待中的调用立即返回，避免关页面后 goroutine 卡着。
func (t *sseTransport) failPending(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, waiter := range t.pending {
		select {
		case waiter <- &reply{Error: &rpcError{Code: -32000, Message: "连接已关闭"}}:
		default:
		}
		delete(t.pending, id)
	}
	_ = err
}

func (t *sseTransport) log(entry LogEntry) {
	if t.logf != nil {
		t.logf(entry)
	}
}
