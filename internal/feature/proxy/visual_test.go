//go:build visual

package proxy

import (
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vivaui/viva/headless"
)

// TestRenderProxyRunning 截运行中的抓包页：工具条、列表与详情 tab 都要画出来。
func TestRenderProxyRunning(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	f.running = true
	f.addr = "127.0.0.1:8888"
	f.store.Add(sampleFlow())
	f.store.Add(Flow{
		Start: time.Now(), Method: "POST", Scheme: "https", Host: "api.example.com",
		Path: "/v1/login", URL: "https://api.example.com/v1/login", Proto: "HTTP/1.1",
		Status: 200, Duration: 312 * time.Millisecond, TLS: true, Decrypted: true,
		Upstream: &CertInfo{Subject: "api.example.com", Issuer: "R3", NotAfter: time.Now().AddDate(0, 3, 0), Trusted: true},
		Req: Message{
			Headers:     []Header{{Name: "Content-Type", Value: "application/json"}, {Name: "Authorization", Value: "Bearer ••••"}},
			ContentType: "application/json", Body: []byte(`{"user":"octocat"}`), BodySize: 18,
		},
		Resp: Message{ContentType: "application/json", Body: []byte(`{"ok":true}`), BodySize: 11},
	})
	f.store.Add(Flow{
		Start: time.Now(), Method: "CONNECT", Scheme: "https", Host: "bank.example.com",
		URL: "https://bank.example.com:443", Proto: "HTTP/1.1", TLS: true, Tunnel: true,
		Duration: 1800 * time.Millisecond, Req: Message{BodySize: 2048}, Resp: Message{BodySize: 8192},
	})
	// 选中最近一条普通请求，展示 General 详情。
	for _, fl := range f.store.Snapshot() {
		if fl.Path == "/v1/login" {
			f.selectedID = fl.ID
		}
	}
	s := openProxyPage(t, f, true, 1120, 760)
	if err := s.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"监听 127.0.0.1:8888", "全部请求 (3)", "api.example.com/v1/users", "HTTPS 已解密（中间人）"} {
		if !s.HasText(want) {
			t.Errorf("运行中截图缺少 %q", want)
		}
	}
	writeProxyShot(t, s, "proxy-running.png")

	// 切换到 Request tab 再截一张，确认头与正文展示。
	f.detailTab = detailRequest
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	writeProxyShot(t, s, "proxy-running-request.png")
}

// TestRenderProxyEmpty 截未启动空态。
func TestRenderProxyEmpty(t *testing.T) {
	env := newTestFeature(t)
	s := openProxyPage(t, env.f, false, 1120, 700)
	if err := s.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !s.HasText("本地抓包代理（HTTP）") || !s.HasText("开始抓包") {
		t.Fatal("空态文案缺失")
	}
	writeProxyShot(t, s, "proxy-empty.png")
}

// writeProxyShot 把截图写到仓库 build/ 目录（与其它功能视觉测试一致）。
func writeProxyShot(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
}

// TestRenderProxyDeviceDialog 截「连接设备」弹窗：根证书状态、安装/导出按钮、局域网开关与二维码。
func TestRenderProxyDeviceDialog(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	f.running = true
	port := f.cfg().Port
	f.addr = "127.0.0.1:" + strconv.Itoa(port)
	if err := f.ensureCA(); err != nil {
		t.Fatal(err)
	}
	f.openDevice()
	f.setLANAccess(true)
	s := openProxyPage(t, f, true, 1120, 900)
	if err := s.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	qrURL := "http://192.168.1.20:" + strconv.Itoa(port) + "/"
	for _, want := range []string{"连接设备", "根证书（CA）", "尚未安装到本机受信任根证书", "扫码打开证书安装引导页", qrURL} {
		if !s.HasText(want) {
			t.Errorf("连接设备弹窗缺少 %q", want)
		}
	}
	writeProxyShot(t, s, "proxy-device.png")
}
