package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// freePort 要一个当前空闲的本机端口（监听后立即释放）。
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// startTestEngine 在随机空闲端口启动一个抓包引擎。
func startTestEngine(t *testing.T, maxRecords, bodyLimitKB int) (*Store, string) {
	t.Helper()
	store := NewStore(maxRecords, bodyLimitKB)
	eng := NewEngine(store, freePort(t), bodyLimitKB, nil)
	addr, err := eng.Start("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Stop)
	return store, addr
}

// proxyClient 是走本地代理的 HTTP 客户端（不走环境代理）。
func proxyClient(t *testing.T, proxyAddr string) *http.Client {
	t.Helper()
	u, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(u)}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

// waitFlow 轮询等待满足条件的记录出现。
func waitFlow(t *testing.T, store *Store, cond func(Flow) bool) Flow {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		for _, fl := range store.Snapshot() {
			if cond(fl) {
				return fl
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待抓包记录超时，当前 %d 条：%+v", store.Count(), store.Snapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHTTPProxyCapturesRequestAndResponse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"got":%q,"method":%q}`, string(body), r.Method)
	}))
	defer upstream.Close()

	store, addr := startTestEngine(t, 100, 64)
	client := proxyClient(t, addr)

	req, err := http.NewRequest(http.MethodPost, upstream.URL+"/api/items?x=1&y=two", strings.NewReader(`{"name":"devbox"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Token", "secret-token")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("经代理请求失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"method":"POST"`) {
		t.Fatalf("客户端拿到的响应不对: %d %s", resp.StatusCode, body)
	}

	fl := waitFlow(t, store, func(f Flow) bool { return f.Status == http.StatusCreated && f.Resp.BodySize > 0 })
	if fl.Method != http.MethodPost || fl.Path != "/api/items" || fl.Query != "x=1&y=two" {
		t.Errorf("请求行记录不对: %+v", fl)
	}
	if fl.Scheme != "http" || !strings.HasPrefix(fl.Host, "127.0.0.1:") || fl.URL != upstream.URL+"/api/items?x=1&y=two" {
		t.Errorf("URL 记录不对: scheme=%q host=%q url=%q", fl.Scheme, fl.Host, fl.URL)
	}
	if !strings.Contains(string(fl.Req.Body), `{"name":"devbox"}`) || fl.Req.BodySize != int64(len(`{"name":"devbox"}`)) {
		t.Errorf("请求正文记录不对: %q size=%d", fl.Req.Body, fl.Req.BodySize)
	}
	if fl.Req.ContentType != "application/json" {
		t.Errorf("请求 Content-Type = %q", fl.Req.ContentType)
	}
	foundToken := false
	for _, h := range fl.Req.Headers {
		if strings.EqualFold(h.Name, "X-Token") && h.Value == "secret-token" {
			foundToken = true
		}
	}
	if !foundToken {
		t.Errorf("请求头里没有记录 X-Token: %+v", fl.Req.Headers)
	}
	if !strings.Contains(string(fl.Resp.Body), `"method":"POST"`) || fl.Resp.ContentType != "application/json" {
		t.Errorf("响应正文/类型记录不对: %q ct=%q", fl.Resp.Body, fl.Resp.ContentType)
	}
	foundUpstream := false
	for _, h := range fl.Resp.Headers {
		if strings.EqualFold(h.Name, "X-Upstream") && h.Value == "yes" {
			foundUpstream = true
		}
	}
	if !foundUpstream {
		t.Errorf("响应头里没有记录 X-Upstream: %+v", fl.Resp.Headers)
	}
	// 不校验 Duration > 0：Windows 上 time.Now 的粒度约 0.5ms，本地回环请求可能测得 0，
	// 断言它会在 Windows 上稳定假失败（fixdoc/2026-12-31-抓包耗时断言在Windows上为0.md）。
	if fl.ClientAddr == "" || fl.RemoteAddr == "" || fl.Proto == "" {
		t.Errorf("地址/协议记录不完整: %+v", fl)
	}
	// 正文展示：JSON 自动缩进并标为文本
	kind, text, _ := displayBody(fl.Resp)
	if kind != bodyKindText || !strings.Contains(text, "\n  \"got\"") {
		t.Errorf("JSON 展示未缩进: kind=%s text=%q", kind, text)
	}
}

func TestHTTPProxyGzipRecordedRawAndDecodedForDisplay(t *testing.T) {
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(`{"message":"hello gzip"}`))
	_ = zw.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", fmt.Sprint(gz.Len()))
		_, _ = w.Write(gz.Bytes())
	}))
	defer upstream.Close()

	store, addr := startTestEngine(t, 100, 64)
	client := proxyClient(t, addr)
	resp, err := client.Get(upstream.URL + "/gz")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	fl := waitFlow(t, store, func(f Flow) bool { return f.Status == 200 && f.Resp.BodySize > 0 })
	if fl.Resp.Encoding != "gzip" {
		t.Fatalf("Encoding 记录 = %q，想要 gzip", fl.Resp.Encoding)
	}
	if bytes.Equal(fl.Resp.Body, []byte(`{"message":"hello gzip"}`)) {
		t.Fatal("记录里应保留上游原始 gzip 字节")
	}
	kind, text, _ := displayBody(fl.Resp)
	if kind != bodyKindText || !strings.Contains(text, `"hello gzip"`) {
		t.Fatalf("gzip 正文展示不对: kind=%s text=%q", kind, text)
	}
}

func TestHTTPProxyBlocksHopByHopAndRecordsError(t *testing.T) {
	dead := freePort(t)
	store, addr := startTestEngine(t, 100, 64)
	client := proxyClient(t, addr)
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/unreachable", dead))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("上游不可达应回 502，得到 %d", resp.StatusCode)
	}
	fl := waitFlow(t, store, func(f Flow) bool { return f.Err != "" })
	if fl.Status != 0 || fl.Path != "/unreachable" {
		t.Errorf("失败记录不对: %+v", fl)
	}
}

func TestHTTPProxyStreamsSSEBeforeResponseEnds(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	releaseFn := func() { once.Do(func() { close(release) }) }
	defer releaseFn()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: one\n\n")
		if fl != nil {
			fl.Flush()
		}
		<-release
		_, _ = io.WriteString(w, "data: two\n\n")
		if fl != nil {
			fl.Flush()
		}
	}))
	defer upstream.Close()

	store, addr := startTestEngine(t, 100, 64)
	client := proxyClient(t, addr)
	resp, err := client.Get(upstream.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	line, err := br.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "data: one" {
		t.Fatalf("流式首条事件未及时到达: %q err=%v", line, err)
	}
	releaseFn()
	rest, _ := io.ReadAll(br)
	if !strings.Contains(string(rest), "data: two") {
		t.Fatalf("第二条事件缺失: %q", rest)
	}
	fl := waitFlow(t, store, func(f Flow) bool { return f.Status == 200 && f.Resp.BodySize > 0 })
	if !strings.Contains(string(fl.Resp.Body), "data: two") {
		t.Errorf("流式响应正文未完整记录: %q", fl.Resp.Body)
	}
}

func TestConnectTunnelPassthrough(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()

	store, addr := startTestEngine(t, 100, 64)
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	target := echo.Addr().String()
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, "200") {
		t.Fatalf("CONNECT 未返回 200: %q err=%v", status, err)
	}
	// 读掉响应头剩余部分
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("隧道回显不对: %q err=%v", buf, err)
	}
	_ = conn.Close()

	fl := waitFlow(t, store, func(f Flow) bool { return f.Tunnel })
	if fl.Method != http.MethodConnect || !fl.TLS || fl.Err != "" {
		t.Errorf("隧道记录字段不对: %+v", fl)
	}
	if fl.Req.BodySize < 4 || fl.Resp.BodySize < 4 {
		t.Errorf("隧道收发字节未记录: up=%d down=%d", fl.Req.BodySize, fl.Resp.BodySize)
	}
	if fl.Host != "127.0.0.1" {
		t.Errorf("隧道 Host = %q，想要 127.0.0.1", fl.Host)
	}
}

func TestPortInUseReported(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	eng := NewEngine(NewStore(10, 64), port, 64, nil)
	if _, err := eng.Start("127.0.0.1"); err == nil {
		eng.Stop()
		t.Fatal("端口已占用时 Start 应失败")
	} else if !errors.Is(err, ErrPortInUse) {
		t.Fatalf("端口占用错误类型不对: %v", err)
	}
}

func TestDirectRequestsServeGuideAndCert(t *testing.T) {
	store := NewStore(10, 64)
	ca, err := LoadOrCreateCA(filepath.Join(t.TempDir(), "ca"))
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, freePort(t), 64, nil)
	eng.SetCA(ca)
	addr, err := eng.Start("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Stop)

	// 引导页：手机扫码打开的页面，含证书下载链接与安装步骤。
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "证书安装引导") ||
		!strings.Contains(string(page), "/devbox-ca.crt") {
		t.Fatalf("引导页内容不对: status=%d body=%s", resp.StatusCode, page)
	}

	// 证书下载：返回根证书 PEM。
	resp2, err := http.Get("http://" + addr + "/devbox-ca.crt")
	if err != nil {
		t.Fatal(err)
	}
	certBody, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || string(certBody) != string(ca.RootPEM()) {
		t.Fatalf("证书下载内容不对: status=%d len=%d", resp2.StatusCode, len(certBody))
	}
	if ct := resp2.Header.Get("Content-Type"); ct != "application/x-x509-ca-cert" {
		t.Fatalf("证书 Content-Type = %q", ct)
	}

	// 其它直连路径 404。
	resp3, err := http.Get("http://" + addr + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusNotFound {
		t.Fatalf("未知直连路径应 404，得到 %d", resp3.StatusCode)
	}
}
