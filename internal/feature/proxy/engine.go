package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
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

// Engine 是本地抓包代理：普通 HTTP 代理请求经上游 Transport 转发并记录；
// CONNECT 按证书与开关决定「中间人解密」还是「隧道透传」。
type Engine struct {
	store     *Store
	port      int
	bodyLimit int
	notify    func()

	mu         sync.Mutex
	srv        *http.Server
	ln         net.Listener
	tr         *http.Transport
	mitmTr     *http.Transport // HTTPS 中间人转发（不校验上游，兼容自签）
	mitmStrict *http.Transport // 严格校验上游证书时使用
	stopCh     chan struct{}
	ca         *CA
	decrypt    bool
	strict     bool
	pass       []string

	certMu    sync.Mutex
	certCache map[string]CertInfo

	dirty atomic.Bool
}

// NewEngine 构造引擎（未启动）。port 监听端口，bodyLimitKB 是单方向正文保留上限。
func NewEngine(store *Store, port, bodyLimitKB int, notify func()) *Engine {
	return &Engine{store: store, port: port, bodyLimit: bodyLimitKB * 1024, notify: notify}
}

// SetCA 设置用于 HTTPS 解密的根证书；nil（或未开启解密）时 CONNECT 一律隧道透传。
func (e *Engine) SetCA(ca *CA) {
	e.mu.Lock()
	e.ca = ca
	e.mu.Unlock()
}

// SetHTTPS 开关 HTTPS 解密：对之后的新 CONNECT 生效，已建立的连接不受影响。
func (e *Engine) SetHTTPS(on bool) {
	e.mu.Lock()
	e.decrypt = on
	e.mu.Unlock()
}

// SetStrictUpstream 开关「严格校验上游证书」：开启后上游证书不受信任的请求会失败（默认关闭）。
func (e *Engine) SetStrictUpstream(on bool) {
	e.mu.Lock()
	e.strict = on
	e.mu.Unlock()
}

// SetPassthrough 设置不解密的域名规则（命中时只做隧道透传）。
func (e *Engine) SetPassthrough(patterns []string) {
	e.mu.Lock()
	e.pass = append([]string(nil), patterns...)
	e.mu.Unlock()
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
	// HTTPS 中间人转发用：上游证书不做默认校验（并自行验证后记录 Trusted 供界面展示），
	// 上游也固定 HTTP/1.1，响应语义与记录一致。
	mitmTr := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
	}
	// 严格校验模式：上游证书按系统根正常校验（自签/过期/域名不符都会失败）。
	mitmStrict := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		TLSClientConfig:       &tls.Config{NextProtos: []string{"http/1.1"}},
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
	e.ln, e.tr, e.mitmTr, e.mitmStrict, e.srv, e.stopCh = ln, tr, mitmTr, mitmStrict, srv, stopCh
	e.mu.Unlock()
	go e.notifyLoop(stopCh)
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), nil
}

// Stop 关闭监听与在途连接；可重复调用。
func (e *Engine) Stop() {
	e.mu.Lock()
	srv, tr, mitmTr, mitmStrict, stopCh := e.srv, e.tr, e.mitmTr, e.mitmStrict, e.stopCh
	e.srv, e.ln, e.tr, e.mitmTr, e.mitmStrict, e.stopCh = nil, nil, nil, nil, nil, nil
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
	if mitmTr != nil {
		mitmTr.CloseIdleConnections()
	}
	if mitmStrict != nil {
		mitmStrict.CloseIdleConnections()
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

// serveHTTP 是代理端口的唯一入口：CONNECT / 普通代理请求 / 直连（证书下载引导页）。
func (e *Engine) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodConnect:
		e.handleConnect(w, r)
	case r.URL != nil && r.URL.IsAbs():
		e.handleHTTP(w, r)
	default:
		e.serveDirect(w, r)
	}
}

// serveDirect 处理直接访问代理端口（不带绝对 URL）的请求：
// 手机扫码会打开这里 —— `/` 给证书安装引导页，`/devbox-ca.crt` 下载根证书。
func (e *Engine) serveDirect(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	ca := e.ca
	port := e.port
	e.mu.Unlock()
	switch {
	case r.URL.Path == "/devbox-ca.crt", r.URL.Path == "/devbox-ca.cer":
		if ca == nil {
			http.Error(w, "root certificate is not generated yet", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="devbox-ca.crt"`)
		_, _ = w.Write(ca.RootPEM())
	case r.URL.Path == "/" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fp := ""
		if ca != nil {
			fp = ca.ThumbSHA256()
		}
		_, _ = io.WriteString(w, caGuidePage(r.Host, port, ca != nil, fp))
	default:
		http.NotFound(w, r)
	}
}

// handleHTTP 转发普通 HTTP 代理请求并记录。
func (e *Engine) handleHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Host
	if host == "" {
		host = r.Host
	}
	scheme := r.URL.Scheme
	if scheme == "" {
		scheme = "http"
	}
	e.forward(w, r, forwardOpt{
		scheme: scheme, urlHost: host, hostHeader: r.Host,
		displayURL: r.URL.String(),
	})
}

// forwardOpt 是「把一个请求转发到上游并记录」的参数（HTTP 代理请求与 MITM 内的请求共用）。
type forwardOpt struct {
	scheme     string // http / https
	urlHost    string // 上游地址（URL.Host，含端口）
	hostHeader string // 发给上游的 Host 头
	displayURL string // 记录与界面展示用的完整 URL
	tls        bool
	decrypted  bool
}

// forward 执行一次转发：剥逐跳头、边转发边采集正文、流式写回、记录 Flow。
func (e *Engine) forward(w http.ResponseWriter, r *http.Request, opt forwardOpt) {
	start := time.Now()
	e.mu.Lock()
	tr := e.tr
	if opt.tls {
		tr = e.mitmTr
		if e.strict {
			tr = e.mitmStrict
		}
	}
	e.mu.Unlock()
	if tr == nil {
		http.Error(w, "proxy not running", http.StatusServiceUnavailable)
		return
	}

	u, _ := url.Parse(opt.displayURL)
	if u == nil {
		u = &url.URL{}
	}
	flow := Flow{
		Start: start, Method: r.Method, Scheme: opt.scheme, Host: u.Host,
		Path: requestPath(u), Query: u.RawQuery, URL: opt.displayURL,
		Proto: r.Proto, TLS: opt.tls, Decrypted: opt.decrypted, ClientAddr: r.RemoteAddr,
	}
	hostHeader := opt.hostHeader
	if hostHeader == "" {
		hostHeader = opt.urlHost
	}

	reqHeaders := stripHopHeaders(r.Header)
	if reqHeaders.Get("Host") == "" {
		reqHeaders.Set("Host", hostHeader)
	}

	// 请求体边转发边旁路采集：Transport 可能在写协程里读 Body，所以录制器内部加锁。
	var rec *recordingBody
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		rec = &recordingBody{r: r.Body, limit: e.bodyLimit}
	}
	outReq := r.Clone(context.Background())
	outReq.RequestURI = ""
	outReq.URL.Scheme = opt.scheme
	outReq.URL.Host = opt.urlHost
	outReq.Host = hostHeader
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
	var cb *certHolder
	if opt.tls {
		cb = &certHolder{}
		trace.TLSHandshakeDone = func(state tls.ConnectionState, err error) {
			if err == nil && len(state.PeerCertificates) > 0 {
				ci := describeCert(state.PeerCertificates[0], opt.urlHost)
				cb.set(ci)
				e.rememberCert(opt.urlHost, ci)
			}
		}
	}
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
	if opt.tls && cb != nil {
		if ci, ok := cb.get(); ok {
			flow.Upstream = &ci
		} else if ci, ok := e.lookupCert(opt.urlHost); ok {
			flow.Upstream = &ci
		}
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

// handleConnect 处理 CONNECT：能解密就 MITM，否则隧道透传。
func (e *Engine) handleConnect(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	target := r.Host
	host := splitHostPortLoose(target)
	e.mu.Lock()
	ca, decrypt, pass, mitmTr := e.ca, e.decrypt, e.pass, e.mitmTr
	e.mu.Unlock()
	useMITM := ca != nil && decrypt && mitmTr != nil && target != "" && !matchPassthrough(host, pass)

	// 先拨上游：拨不通就直接 502，不必再劫持客户端。
	upstream, err := net.DialTimeout("tcp", target, 10*time.Second)
	if err != nil {
		flow := Flow{
			Start: start, Method: http.MethodConnect, Scheme: "https",
			Host: host, URL: "https://" + target, Proto: r.Proto,
			TLS: true, Tunnel: !useMITM, ClientAddr: r.RemoteAddr,
			Err: errorSummary(err), Duration: time.Since(start),
		}
		e.record(flow)
		http.Error(w, "bad gateway: "+flow.Err, http.StatusBadGateway)
		return
	}
	if !useMITM {
		e.tunnelConnect(w, r, upstream, start, target, host)
		return
	}
	_ = upstream.Close()
	e.mitmConnect(w, r, start, target, host, ca)
}

// tunnelConnect 是 CONNECT 透传：劫持客户端连接后双向拷贝，只记连接与收发字节。
func (e *Engine) tunnelConnect(w http.ResponseWriter, r *http.Request, upstream net.Conn, start time.Time, target, host string) {
	flow := Flow{
		Start: start, Method: http.MethodConnect, Scheme: "https",
		Host: host, URL: "https://" + target, Proto: r.Proto,
		TLS: true, Tunnel: true, ClientAddr: r.RemoteAddr,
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

// mitmConnect 是 HTTPS 中间人：用根证书签发的叶子证书与客户端握手，
// 之后把这条 TLS 连接当作 HTTP/1.1 连接交给 http.Server 处理（keep-alive 天然支持）。
func (e *Engine) mitmConnect(w http.ResponseWriter, r *http.Request, start time.Time, target, host string, ca *CA) {
	base := Flow{
		Start: start, Method: http.MethodConnect, Scheme: "https",
		Host: host, URL: "https://" + target, Proto: r.Proto,
		TLS: true, ClientAddr: r.RemoteAddr,
	}
	leaf, err := ca.Issue(host)
	if err != nil {
		base.Err = "签发站点证书失败: " + errorSummary(err)
		base.Duration = time.Since(start)
		e.record(base)
		http.Error(w, base.Err, http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		base.Err = "连接不支持隧道"
		base.Duration = time.Since(start)
		e.record(base)
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, brw, err := hj.Hijack()
	if err != nil {
		base.Err = errorSummary(err)
		base.Duration = time.Since(start)
		e.record(base)
		return
	}
	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = clientConn.Close()
		base.Err = errorSummary(err)
		base.Duration = time.Since(start)
		e.record(base)
		return
	}
	tlsConn := tls.Server(&bufferedConn{Conn: clientConn, r: brw.Reader}, &tls.Config{
		Certificates: []tls.Certificate{leaf},
		NextProtos:   []string{"http/1.1"},
		MinVersion:   tls.VersionTLS12,
	})
	_ = tlsConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := tlsConn.Handshake(); err != nil {
		_ = tlsConn.Close()
		base.Err = "TLS 握手失败：" + errorSummary(err)
		base.Duration = time.Since(start)
		e.record(base)
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			e.serveMITMRequest(w, req, target, host)
		}),
		ErrorLog: log.New(io.Discard, "", 0),
	}
	_ = srv.Serve(&oneConnListener{conn: tlsConn})
}

// serveMITMRequest 处理解密后的一条请求：WebSocket 升级单独桥接，其余走普通转发。
func (e *Engine) serveMITMRequest(w http.ResponseWriter, r *http.Request, target, host string) {
	if isWebSocketUpgrade(r) {
		e.handleWebSocket(w, r, target, host)
		return
	}
	displayHost := r.Host
	if displayHost == "" {
		displayHost = host
	}
	e.forward(w, r, forwardOpt{
		scheme: "https", urlHost: target, hostHeader: r.Host,
		displayURL: "https://" + displayHost + r.URL.RequestURI(),
		tls:        true, decrypted: true,
	})
}

// isWebSocketUpgrade 判断请求是不是 WebSocket 升级（Upgrade: websocket + Connection: Upgrade）。
func isWebSocketUpgrade(r *http.Request) bool {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "upgrade") {
				return true
			}
		}
	}
	return false
}

// handleWebSocket 桥接 WebSocket 升级：把升级请求转发给上游 TLS，101 之后双向透传帧，
// 只记录握手头与收发字节（不解析帧内容）。
func (e *Engine) handleWebSocket(w http.ResponseWriter, r *http.Request, target, host string) {
	start := time.Now()
	displayHost := r.Host
	if displayHost == "" {
		displayHost = host
	}
	displayURL := "https://" + displayHost + r.URL.RequestURI()
	u, _ := url.Parse(displayURL)
	if u == nil {
		u = &url.URL{}
	}
	flow := Flow{
		Start: start, Method: r.Method, Scheme: "https", Host: u.Host,
		Path: requestPath(u), Query: u.RawQuery, URL: displayURL,
		Proto: r.Proto, TLS: true, WebSocket: true, ClientAddr: r.RemoteAddr,
		Req: Message{
			Headers: headerList(r.Header), ContentType: r.Header.Get("Content-Type"),
		},
	}
	fail := func(msg string) {
		flow.Err = msg
		flow.Duration = time.Since(start)
		e.record(flow)
		http.Error(w, msg, http.StatusBadGateway)
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	upstream, err := tls.DialWithDialer(dialer, "tcp", target, &tls.Config{
		InsecureSkipVerify: true,
		NextProtos:         []string{"http/1.1"},
		ServerName:         host,
	})
	if err != nil {
		fail("连接上游失败: " + errorSummary(err))
		return
	}
	defer upstream.Close()
	flow.RemoteAddr = upstream.RemoteAddr().String()

	// 转发升级请求：WebSocket 握手必须保留 Connection / Upgrade 头，只清代理专用头。
	outReq := r.Clone(context.Background())
	outReq.RequestURI = ""
	outReq.URL.Scheme = ""
	outReq.URL.Host = ""
	outReq.Host = displayHost
	outReq.Header = r.Header.Clone()
	outReq.Header.Del("Proxy-Connection")
	outReq.Header.Del("Proxy-Authorization")
	outReq.Header.Del("Keep-Alive")
	if err := outReq.Write(upstream); err != nil {
		fail("发送升级请求失败: " + errorSummary(err))
		return
	}
	upBr := bufio.NewReaderSize(upstream, 4096)
	resp, err := http.ReadResponse(upBr, outReq)
	if err != nil {
		fail("读取升级响应失败: " + errorSummary(err))
		return
	}
	flow.Status = resp.StatusCode
	flow.Resp = Message{
		Headers: headerList(resp.Header), ContentType: resp.Header.Get("Content-Type"),
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		// 上游没同意升级：按普通响应回给客户端并记录。
		body, total, truncated, copyErr := streamResponse(w, resp, e.bodyLimit)
		flow.Resp.Body = body
		flow.Resp.BodySize = total
		flow.Resp.Truncated = truncated
		flow.Duration = time.Since(start)
		if copyErr != nil {
			flow.Err = errorSummary(copyErr)
		}
		e.record(flow)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		fail("连接不支持 WebSocket 桥接")
		return
	}
	clientConn, brw, err := hj.Hijack()
	if err != nil {
		fail(errorSummary(err))
		return
	}
	var sb strings.Builder
	sb.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	for k, vals := range resp.Header {
		for _, v := range vals {
			sb.WriteString(k + ": " + v + "\r\n")
		}
	}
	sb.WriteString("\r\n")
	if _, err := clientConn.Write([]byte(sb.String())); err != nil {
		_ = clientConn.Close()
		flow.Err = errorSummary(err)
		flow.Duration = time.Since(start)
		e.record(flow)
		return
	}
	flow.Duration = time.Since(start)
	id := e.record(flow)

	upCh := make(chan int64, 1)
	go func() {
		n, _ := io.Copy(upstream, brw.Reader)
		// 客户端关闭上行后关掉上游写端，让上游也结束、下行拷贝随之返回。
		_ = upstream.CloseWrite()
		upCh <- n
	}()
	down, _ := io.Copy(clientConn, upBr)
	_ = upstream.Close()
	_ = clientConn.Close()
	up := <-upCh
	e.store.Update(id, func(fl *Flow) {
		fl.Req.BodySize = up
		fl.Resp.BodySize = down
		fl.Duration = time.Since(start)
	})
	e.dirty.Store(true)
}

// bufferedConn 先读劫持时缓冲里已有的字节，再落到连接本身（CONNECT 后客户端已发数据时不能丢）。
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// oneConnListener 把一条已建立的连接交给 http.Server 处理一次（MITM 连接复用）。
type oneConnListener struct {
	conn  net.Conn
	taken bool
}

func (l *oneConnListener) Accept() (net.Conn, error) {
	if l.taken {
		return nil, io.EOF
	}
	l.taken = true
	return l.conn, nil
}

func (l *oneConnListener) Close() error   { return nil }
func (l *oneConnListener) Addr() net.Addr { return l.conn.LocalAddr() }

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

// certHolder 保存一次请求里 TLS 握手拿到的上游证书摘要。
type certHolder struct {
	mu  sync.Mutex
	ci  CertInfo
	got bool
}

func (b *certHolder) set(ci CertInfo) {
	b.mu.Lock()
	b.ci, b.got = ci, true
	b.mu.Unlock()
}

func (b *certHolder) get() (CertInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ci, b.got
}

// describeCert 把上游叶子证书压成界面展示的摘要，并自行做一次系统根校验（展示用）。
func describeCert(cert *x509.Certificate, hostport string) CertInfo {
	host := splitHostPortLoose(hostport)
	subj := cert.Subject.CommonName
	if subj == "" {
		subj = cert.Subject.String()
	}
	issuer := cert.Issuer.CommonName
	if issuer == "" {
		issuer = cert.Issuer.String()
	}
	trusted := false
	if pool, err := x509.SystemCertPool(); err == nil {
		if _, err := cert.Verify(x509.VerifyOptions{DNSName: host, Roots: pool}); err == nil {
			trusted = true
		}
	}
	return CertInfo{Subject: subj, Issuer: issuer, NotAfter: cert.NotAfter, Trusted: trusted}
}

// rememberCert / lookupCert 按上游地址缓存证书摘要：连接复用后 TLSHandshakeDone 不再触发，
// 同一目标的后续请求仍能展示上次握手看到的证书。
func (e *Engine) rememberCert(hostport string, ci CertInfo) {
	e.certMu.Lock()
	if e.certCache == nil {
		e.certCache = map[string]CertInfo{}
	}
	e.certCache[hostport] = ci
	e.certMu.Unlock()
}

func (e *Engine) lookupCert(hostport string) (CertInfo, bool) {
	e.certMu.Lock()
	defer e.certMu.Unlock()
	ci, ok := e.certCache[hostport]
	return ci, ok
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
