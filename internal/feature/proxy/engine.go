package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrPortInUse 表示监听端口已被占用，界面据此提示用户换端口。
var ErrPortInUse = errors.New("端口已被占用")

// notifyInterval 是抓包记录的界面刷新合并间隔：每个记录到达只置脏，
// 由单独的 ticker 合并成一次重绘，避免高频请求打爆 Post 队列（AGENTS §4.5）。
const notifyInterval = 120 * time.Millisecond

// Engine 是本地 HTTP 抓包代理：普通代理请求经上游 Transport 转发并记录，
// CONNECT 做隧道透传（P1 不解密，P2 换 MITM）。
type Engine struct {
	store     *Store
	port      int
	bodyLimit int
	notify    func()

	mu     sync.Mutex
	srv    *http.Server
	ln     net.Listener
	tr     *http.Transport
	stopCh chan struct{}
	dirty  atomic.Bool
}

// NewEngine 构造引擎（未启动）。port 监听端口，bodyLimitKB 是单方向正文保留上限。
func NewEngine(store *Store, port, bodyLimitKB int, notify func()) *Engine {
	return &Engine{store: store, port: port, bodyLimit: bodyLimitKB * 1024, notify: notify}
}

// Start 在 bindHost 上监听；返回实际监听地址。端口被占用时返回包装 ErrPortInUse 的错误。
func (e *Engine) Start(bindHost string) (string, error) {
	addr := net.JoinHostPort(bindHost, strconv.Itoa(e.port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if isAddrInUse(err) {
			return "", fmt.Errorf("%w：%d", ErrPortInUse, e.port)
		}
		return "", err
	}
	tr := &http.Transport{
		Proxy:                 nil, // 绝不套用本机环境代理，避免代理自己抓自己
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true, // 保留原始 Content-Encoding，展示层再解码
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
	}
	srv := &http.Server{
		Handler:  http.HandlerFunc(e.serveHTTP),
		ErrorLog: log.New(io.Discard, "", 0),
	}
	stopCh := make(chan struct{})
	e.mu.Lock()
	e.ln, e.tr, e.srv, e.stopCh = ln, tr, srv, stopCh
	e.mu.Unlock()
	go e.notifyLoop(stopCh)
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), nil
}

// Stop 关闭监听与在途连接；可重复调用。
func (e *Engine) Stop() {
	e.mu.Lock()
	srv, tr, stopCh := e.srv, e.tr, e.stopCh
	e.srv, e.ln, e.tr, e.stopCh = nil, nil, nil, nil
	e.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	if srv != nil {
		_ = srv.Close()
	}
	if tr != nil {
		tr.CloseIdleConnections()
	}
}

// notifyLoop 把「有记录变化」合并成固定节拍的重绘通知。
func (e *Engine) notifyLoop(stopCh <-chan struct{}) {
	t := time.NewTicker(notifyInterval)
	defer t.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-t.C:
			if e.dirty.Swap(false) && e.notify != nil {
				e.notify()
			}
		}
	}
}

// record 把记录写进 Store 并标脏；返回分配好的记录 ID。
func (e *Engine) record(f Flow) uint64 {
	id := e.store.Add(f)
	e.dirty.Store(true)
	return id
}

// serveHTTP 是代理端口的唯一入口：CONNECT 隧道 / 普通代理请求 / 直连提示。
func (e *Engine) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodConnect:
		e.handleConnect(w, r)
	case r.URL != nil && r.URL.IsAbs():
		e.handleHTTP(w, r)
	default:
		// P1 只在这里给一行提示；P2 换成根证书下载与安装引导页。
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "DevBox capture proxy")
	}
}

// handleConnect 处理 HTTPS 隧道：P1 一律透传（不解密），记录连接与收发字节。
func (e *Engine) handleConnect(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	target := r.Host
	flow := Flow{
		Start: start, Method: http.MethodConnect, Scheme: "https",
		Host: splitHostPortLoose(target), URL: "https://" + target,
		Proto: r.Proto, TLS: true, Tunnel: true, ClientAddr: r.RemoteAddr,
	}
	upstream, err := net.DialTimeout("tcp", target, 10*time.Second)
	if err != nil {
		flow.Err = errorSummary(err)
		flow.Duration = time.Since(start)
		e.record(flow)
		http.Error(w, "bad gateway: "+flow.Err, http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		flow.Err = "连接不支持隧道"
		flow.Duration = time.Since(start)
		e.record(flow)
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	client, brw, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		flow.Err = errorSummary(err)
		flow.Duration = time.Since(start)
		e.record(flow)
		return
	}
	flow.RemoteAddr = upstream.RemoteAddr().String()
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = client.Close()
		_ = upstream.Close()
		flow.Err = errorSummary(err)
		flow.Duration = time.Since(start)
		e.record(flow)
		return
	}
	// 上传与下行各一个方向；先结束的一方关掉两端，让另一个方向也退出后再记录。
	upCh := make(chan int64, 1)
	go func() {
		n, _ := io.Copy(upstream, brw.Reader)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		upCh <- n
	}()
	down, _ := io.Copy(client, upstream)
	_ = upstream.Close()
	_ = client.Close()
	up := <-upCh
	flow.Req.BodySize = up
	flow.Resp.BodySize = down
	flow.Duration = time.Since(start)
	e.record(flow)
}

// addrBox 在 httptrace 回调与处理协程之间传一件值。
type addrBox struct {
	mu  sync.Mutex
	val string
}

func (b *addrBox) set(v string) {
	b.mu.Lock()
	b.val = v
	b.mu.Unlock()
}

func (b *addrBox) get() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.val
}

// handleHTTP 转发普通 HTTP 代理请求并记录。
func (e *Engine) handleHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	e.mu.Lock()
	tr := e.tr
	e.mu.Unlock()
	if tr == nil {
		http.Error(w, "proxy not running", http.StatusServiceUnavailable)
		return
	}

	reqHeaders := stripHopHeaders(r.Header)
	if reqHeaders.Get("Host") == "" {
		reqHeaders.Set("Host", r.Host)
	}
	flow := Flow{
		Start: start, Method: r.Method, Scheme: r.URL.Scheme, Host: r.URL.Host,
		Path: requestPath(r.URL), Query: r.URL.RawQuery, URL: r.URL.String(),
		Proto: r.Proto, ClientAddr: r.RemoteAddr,
	}
	if flow.Scheme == "" {
		flow.Scheme = "http"
	}
	if flow.Host == "" {
		flow.Host = r.Host
	}

	// 请求体边转发边旁路采集：Transport 可能在写协程里读 Body，所以录制器内部加锁。
	var rec *recordingBody
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		rec = &recordingBody{r: r.Body, limit: e.bodyLimit}
	}
	outReq := r.Clone(context.Background())
	outReq.RequestURI = ""
	outReq.URL.Scheme = flow.Scheme
	outReq.URL.Host = flow.Host
	outReq.Host = r.Host
	outReq.Header = reqHeaders.Clone()
	if rec != nil {
		outReq.Body = rec
		outReq.ContentLength = r.ContentLength
	} else {
		outReq.Body = http.NoBody
		outReq.ContentLength = 0
	}
	remote := &addrBox{}
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if info.Conn != nil {
			remote.set(info.Conn.RemoteAddr().String())
		}
	}}
	outReq = outReq.WithContext(httptrace.WithClientTrace(context.Background(), trace))

	resp, err := tr.RoundTrip(outReq)
	var reqBody []byte
	var reqSize int64
	var reqTrunc bool
	if rec != nil {
		reqBody, reqSize, reqTrunc = rec.snapshot()
	}
	flow.Req = Message{
		Headers: headerList(reqHeaders), Cookies: requestCookies(r.Header),
		ContentType: r.Header.Get("Content-Type"), Encoding: r.Header.Get("Content-Encoding"),
		Body: reqBody, BodySize: reqSize, Truncated: reqTrunc,
	}
	if err != nil {
		flow.Err = errorSummary(err)
		flow.Duration = time.Since(start)
		e.record(flow)
		http.Error(w, "bad gateway: "+flow.Err, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	respHeaders := stripHopHeaders(resp.Header)
	flow.Status = resp.StatusCode
	flow.RemoteAddr = remote.get()
	flow.Resp = Message{
		Headers: headerList(respHeaders), Cookies: responseCookies(resp),
		ContentType: resp.Header.Get("Content-Type"), Encoding: resp.Header.Get("Content-Encoding"),
	}
	flow.Duration = time.Since(start)
	id := e.record(flow)

	dst := w.Header()
	for k, vals := range respHeaders {
		dst[k] = append([]string(nil), vals...)
	}
	w.WriteHeader(resp.StatusCode)

	body, total, truncated, copyErr := streamResponse(w, resp, e.bodyLimit)
	e.store.Update(id, func(fl *Flow) {
		fl.Resp.Body = body
		fl.Resp.BodySize = total
		fl.Resp.Truncated = truncated
		fl.Duration = time.Since(start)
		if copyErr != nil && fl.Err == "" {
			fl.Err = errorSummary(copyErr)
		}
	})
	e.dirty.Store(true)
}

// streamResponse 把上游响应体流式写回客户端，同时采集前 limit 字节。
//
// 不清空 Content-Length：写回的是完整正文，客户端按原长度读。
// 流式响应（SSE 或长度未知）每块 flush，避免事件被缓冲到连接关闭才到达。
func streamResponse(w http.ResponseWriter, resp *http.Response, limit int) (body []byte, total int64, truncated bool, err error) {
	chunk := make([]byte, 32*1024)
	flusher, _ := w.(http.Flusher)
	stream := resp.ContentLength < 0 ||
		strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	for {
		n, rerr := resp.Body.Read(chunk)
		if n > 0 {
			total += int64(n)
			if len(body) < limit {
				room := limit - len(body)
				if n > room {
					body = append(body, chunk[:room]...)
					truncated = true
				} else {
					body = append(body, chunk[:n]...)
				}
			} else {
				truncated = true
			}
			if _, werr := w.Write(chunk[:n]); werr != nil {
				return body, total, truncated, werr
			}
			if stream && flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return body, total, truncated, nil
			}
			return body, total, truncated, rerr
		}
	}
}

// recordingBody 包装请求体：转发时旁路保留前 limit 字节，多协程读安全。
type recordingBody struct {
	r         io.ReadCloser
	limit     int
	mu        sync.Mutex
	buf       []byte
	total     int64
	truncated bool
}

func (b *recordingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if n > 0 {
		b.mu.Lock()
		b.total += int64(n)
		if len(b.buf) < b.limit {
			room := b.limit - len(b.buf)
			if n > room {
				b.buf = append(b.buf, p[:room]...)
				b.truncated = true
			} else {
				b.buf = append(b.buf, p[:n]...)
			}
		} else {
			b.truncated = true
		}
		b.mu.Unlock()
	}
	return n, err
}

func (b *recordingBody) Close() error { return b.r.Close() }

func (b *recordingBody) snapshot() (body []byte, total int64, truncated bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf...), b.total, b.truncated
}

// isAddrInUse 判断监听失败是否因为端口被占用（跨平台：Windows 的报错文案与 Unix 不同）。
func isAddrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "address already in use") ||
		strings.Contains(msg, "only one usage of each socket address")
}
