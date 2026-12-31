package proxy

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newQuietTLSServer 是不打日志的 TLS 测试服务器（避免测试输出刷屏）。
func newQuietTLSServer(handler http.Handler) *httptest.Server {
	s := httptest.NewUnstartedServer(handler)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	return s
}

// startMITMEngine 起一个带根证书、开启 HTTPS 解密的引擎。
func startMITMEngine(t *testing.T, patterns []string) (*Store, string, *CA) {
	t.Helper()
	store := NewStore(100, 64)
	ca, err := LoadOrCreateCA(filepath.Join(t.TempDir(), "ca"))
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, freePort(t), 64, nil)
	eng.SetCA(ca)
	eng.SetHTTPS(true)
	eng.SetPassthrough(patterns)
	addr, err := eng.Start("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Stop)
	return store, addr, ca
}

// caPool 把抓包根证书放进客户端信任池（模拟装了根证书的浏览器/手机）。
func caPool(t *testing.T, ca *CA) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	block, _ := pem.Decode(ca.RootPEM())
	if block == nil {
		t.Fatal("根证书 PEM 解码失败")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pool.AddCert(cert)
	return pool
}

// mitmClient 是信任抓包根证书、经代理访问 HTTPS 的客户端。
func mitmClient(t *testing.T, proxyAddr string, ca *CA) *http.Client {
	t.Helper()
	u, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{
		Proxy:           http.ProxyURL(u),
		TLSClientConfig: &tls.Config{RootCAs: caPool(t, ca)},
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

func TestHTTPSMITMCapturesDecryptedTraffic(t *testing.T) {
	upstream := newQuietTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Secure", "yes")
		_, _ = fmt.Fprintf(w, `{"path":%q,"method":%q,"got":%q}`, r.URL.Path, r.Method, string(body))
	}))
	defer upstream.Close()

	store, addr, ca := startMITMEngine(t, nil)
	client := mitmClient(t, addr, ca)

	// 同一条客户端连接（keep-alive）上发两次请求：GET 与带正文的 POST。
	resp, err := client.Get(upstream.URL + "/api/secret?k=v")
	if err != nil {
		t.Fatalf("经 MITM 访问 HTTPS 失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"/api/secret"`) {
		t.Fatalf("客户端响应不对: %d %s", resp.StatusCode, body)
	}
	postReq, _ := http.NewRequest(http.MethodPost, upstream.URL+"/api/login", strings.NewReader(`{"user":"devbox"}`))
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("X-Token", "t-123")
	resp2, err := client.Do(postReq)
	if err != nil {
		t.Fatalf("MITM POST 失败: %v", err)
	}
	_, _ = io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()

	getFlow := waitFlow(t, store, func(f Flow) bool {
		return f.Decrypted && f.Status == 200 && f.Path == "/api/secret" && f.Resp.BodySize > 0
	})
	if !getFlow.TLS || getFlow.Tunnel || getFlow.Method != http.MethodGet || getFlow.Query != "k=v" {
		t.Errorf("MITM 记录字段不对: %+v", getFlow)
	}
	if getFlow.Host != strings.TrimPrefix(upstream.URL, "https://") && !strings.HasPrefix(upstream.URL, "https://"+getFlow.Host) {
		t.Errorf("MITM 记录的 Host 不对: %q (upstream %s)", getFlow.Host, upstream.URL)
	}
	if !strings.Contains(string(getFlow.Resp.Body), `"method":"GET"`) {
		t.Errorf("响应正文未解密记录: %q", getFlow.Resp.Body)
	}
	if getFlow.Upstream == nil {
		t.Fatal("应记录上游证书摘要")
	}
	if getFlow.Upstream.Trusted {
		t.Errorf("httptest 自签上游证书不应判为受系统信任: %+v", getFlow.Upstream)
	}
	if getFlow.Upstream.Subject == "" || getFlow.Upstream.Issuer == "" || getFlow.Upstream.NotAfter.IsZero() {
		t.Errorf("上游证书摘要字段不全: %+v", getFlow.Upstream)
	}
	if getFlow.RemoteAddr == "" {
		t.Error("应记录上游远端地址")
	}

	postFlow := waitFlow(t, store, func(f Flow) bool {
		return f.Decrypted && f.Method == http.MethodPost && f.Path == "/api/login" && f.Resp.BodySize > 0
	})
	if !strings.Contains(string(postFlow.Req.Body), `{"user":"devbox"}`) || postFlow.Req.ContentType != "application/json" {
		t.Errorf("MITM 请求正文未记录: %q ct=%q", postFlow.Req.Body, postFlow.Req.ContentType)
	}
	foundToken := false
	for _, h := range postFlow.Req.Headers {
		if strings.EqualFold(h.Name, "X-Token") && h.Value == "t-123" {
			foundToken = true
		}
	}
	if !foundToken {
		t.Errorf("MITM 请求头未记录 X-Token: %+v", postFlow.Req.Headers)
	}
}

func TestHTTPSPassthroughRuleAndDisabledDecrypt(t *testing.T) {
	upstream := newQuietTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tunnel-ok")
	}))
	defer upstream.Close()

	// 1) 透传规则命中：只做隧道，不解密。
	store, addr, _ := startMITMEngine(t, []string{"127.0.0.1"})
	u, _ := url.Parse("http://" + addr)
	tr := &http.Transport{Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := client.Get(upstream.URL + "/x")
	if err != nil {
		t.Fatalf("透传访问失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "tunnel-ok" {
		t.Fatalf("透传响应不对: %q", body)
	}
	// 隧道记录在连接关闭时落盘：关掉客户端空闲连接再等记录。
	tr.CloseIdleConnections()
	fl := waitFlow(t, store, func(f Flow) bool { return f.Tunnel })
	if fl.Decrypted || !fl.TLS || len(fl.Resp.Body) != 0 {
		t.Errorf("透传记录不应有解密内容: %+v", fl)
	}

	// 2) 关闭 HTTPS 解密：同样只透传。
	store2 := NewStore(100, 64)
	ca, _ := LoadOrCreateCA(filepath.Join(t.TempDir(), "ca"))
	eng := NewEngine(store2, freePort(t), 64, nil)
	eng.SetCA(ca)
	eng.SetHTTPS(false)
	addr2, err := eng.Start("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Stop)
	u2, _ := url.Parse("http://" + addr2)
	tr2 := &http.Transport{Proxy: http.ProxyURL(u2), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	defer tr2.CloseIdleConnections()
	resp2, err := (&http.Client{Transport: tr2, Timeout: 5 * time.Second}).Get(upstream.URL + "/y")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	tr2.CloseIdleConnections()
	fl2 := waitFlow(t, store2, func(f Flow) bool { return f.Tunnel })
	if fl2.Decrypted {
		t.Errorf("关闭解密后不应出现解密记录: %+v", fl2)
	}
}

func TestHTTPSMITMHandshakeFailureRecorded(t *testing.T) {
	upstream := newQuietTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()

	store, addr, _ := startMITMEngine(t, nil)
	// 不信任抓包根证书的客户端：TLS 握手会在代理侧失败。
	client := proxyClient(t, addr)
	req, _ := http.NewRequest(http.MethodGet, upstream.URL+"/blocked", nil)
	_, err := client.Do(req)
	if err == nil {
		t.Fatal("不信任根证书的客户端不应成功")
	}
	fl := waitFlow(t, store, func(f Flow) bool { return strings.Contains(f.Err, "TLS 握手失败") })
	if fl.Decrypted || fl.Status != 0 {
		t.Errorf("握手失败记录字段不对: %+v", fl)
	}
	if fl.Host == "" || !fl.TLS {
		t.Errorf("握手失败也应记录主机与 TLS 标记: %+v", fl)
	}
}

func TestHTTPSMITMWebSocketBridging(t *testing.T) {
	upstream := newQuietTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		conn, brw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		buf := make([]byte, 1024)
		for {
			n, err := brw.Read(buf)
			if n > 0 {
				if _, werr := conn.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}))
	defer upstream.Close()
	target := strings.TrimPrefix(upstream.URL, "https://")

	store, addr, ca := startMITMEngine(t, nil)
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, "200") {
		t.Fatalf("CONNECT 未返回 200: %q err=%v", status, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	tlsConn := tls.Client(conn, &tls.Config{RootCAs: caPool(t, ca), ServerName: "127.0.0.1"})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("与 MITM 的 TLS 握手失败: %v", err)
	}
	reqText := fmt.Sprintf("GET /ws HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n", target)
	if _, err := io.WriteString(tlsConn, reqText); err != nil {
		t.Fatal(err)
	}
	tr := bufio.NewReader(tlsConn)
	wsStatus, err := tr.ReadString('\n')
	if err != nil || !strings.Contains(wsStatus, "101") {
		t.Fatalf("WebSocket 升级未返回 101: %q err=%v", wsStatus, err)
	}
	for {
		line, err := tr.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	if _, err := tlsConn.Write([]byte("frame1")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 6)
	if _, err := io.ReadFull(tr, got); err != nil || string(got) != "frame1" {
		t.Fatalf("WebSocket 帧回显不对: %q err=%v", got, err)
	}
	_ = tlsConn.Close()

	fl := waitFlow(t, store, func(f Flow) bool {
		return f.WebSocket && f.Req.BodySize >= 6 && f.Resp.BodySize >= 6
	})
	if fl.Status != http.StatusSwitchingProtocols || !fl.TLS || fl.Decrypted {
		t.Errorf("WebSocket 记录字段不对: %+v", fl)
	}
	if fl.Req.BodySize < 6 || fl.Resp.BodySize < 6 {
		t.Errorf("WebSocket 收发字节未记录: up=%d down=%d", fl.Req.BodySize, fl.Resp.BodySize)
	}
	hasUpgrade := false
	for _, h := range fl.Req.Headers {
		if strings.EqualFold(h.Name, "Upgrade") && strings.EqualFold(h.Value, "websocket") {
			hasUpgrade = true
		}
	}
	if !hasUpgrade {
		t.Errorf("WebSocket 握手头未记录: %+v", fl.Req.Headers)
	}
}

func TestHTTPSStrictUpstreamVerification(t *testing.T) {
	upstream := newQuietTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()

	store := NewStore(100, 64)
	ca, err := LoadOrCreateCA(filepath.Join(t.TempDir(), "ca"))
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, freePort(t), 64, nil)
	eng.SetCA(ca)
	eng.SetHTTPS(true)
	eng.SetStrictUpstream(true)
	addr, err := eng.Start("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Stop)

	// 客户端信任抓包根证书，但上游站点是自签证书：严格模式下请求应被代理拒绝（返回 502）。
	client := mitmClient(t, addr, ca)
	resp, err := client.Get(upstream.URL + "/strict")
	if err != nil {
		t.Fatalf("客户端与代理之间应能完成请求（代理回 502）: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("严格模式对不受信任上游应回 502，得到 %d", resp.StatusCode)
	}
	fl := waitFlow(t, store, func(f Flow) bool { return f.Decrypted && f.Err != "" })
	if fl.Status != 0 {
		t.Errorf("失败记录不应带状态码: %+v", fl)
	}
	lower := strings.ToLower(fl.Err)
	if !strings.Contains(lower, "x509") && !strings.Contains(lower, "certificate") && !strings.Contains(lower, "tls") {
		t.Errorf("严格模式失败原因不像证书校验失败: %q", fl.Err)
	}
}
