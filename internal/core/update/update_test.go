package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	vivaupdate "github.com/vivaui/viva/update"

	"github.com/xucux/devbox/internal/core"
)

// sampleFeed 造一份合法 feed；资产按当前测试平台生成。
func sampleFeed(version, channel string) []byte {
	format := "zip"
	if runtime.GOOS == "linux" {
		format = "tar.gz"
	}
	return []byte(fmt.Sprintf(`{
  "schema": 1,
  "app": %q,
  "channel": %q,
  "latest": {
    "version": %q,
    "date": "2026-12-10T00:00:00Z",
    "notes_url": "https://example.com/release",
    "description": "### 新增\n\n- 一条说明",
    "description_en": "### Added\n\n- A note",
    "assets": [
      {"os": %q, "arch": %q, "format": %q, "url": "https://example.com/a", "size": 1, "sha256": %q}
    ]
  }
}`, AppID, channel, version, runtime.GOOS, runtime.GOARCH, format, strings.Repeat("a", 64)))
}

// serveFeed 起一个只服务 latest.json 与 .sig 的 HTTPS 测试服务器。
func serveFeed(t *testing.T, body []byte, signature string) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write(body)
		case "/latest.json.sig":
			_, _ = w.Write([]byte(signature))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func newTestManager(t *testing.T, server *httptest.Server, current, channel string, pub ed25519.PublicKey) *Manager {
	t.Helper()
	return &Manager{
		current:    current,
		channel:    channel,
		feedURL:    server.URL + "/latest.json",
		keys:       []ed25519.PublicKey{pub},
		httpClient: server.Client(),
	}
}

func TestCheckFindsNewerRelease(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := sampleFeed("0.2.0", "stable")
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body))
	server := serveFeed(t, body, signature)
	manager := newTestManager(t, server, "0.1.4", "stable", pub)

	release, err := manager.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if release == nil {
		t.Fatal("更新的版本没有返回 release")
	}
	if release.Version != "0.2.0" {
		t.Fatalf("version = %q", release.Version)
	}
	if !strings.Contains(release.Description, "一条说明") {
		t.Fatalf("description = %q", release.Description)
	}
	if release.Asset.OS != runtime.GOOS || release.Asset.Arch != runtime.GOARCH {
		t.Fatalf("asset = %+v", release.Asset)
	}
}

func TestCheckReportsUpToDate(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := sampleFeed("0.1.4", "stable")
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body))
	server := serveFeed(t, body, signature)
	manager := newTestManager(t, server, "0.1.4", "stable", pub)

	release, err := manager.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if release != nil {
		t.Fatalf("同版本不应返回更新，得到 %+v", release)
	}
}

func TestCheckRejectsWrongChannel(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := sampleFeed("0.2.0", "beta")
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body))
	server := serveFeed(t, body, signature)
	manager := newTestManager(t, server, "0.1.4", "stable", pub)

	if _, err := manager.Check(context.Background()); err == nil {
		t.Fatal("稳定通道不应接受 beta feed")
	}
}

func TestCheckRejectsBadSignature(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := sampleFeed("0.2.0", "stable")
	server := serveFeed(t, body, base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)))
	manager := newTestManager(t, server, "0.1.4", "stable", pub)

	if _, err := manager.Check(context.Background()); err == nil {
		t.Fatal("签名不匹配应当报错")
	}
}

// 防止 feed 字段改动后测试数据悄悄失去代表性。
func TestSampleFeedIsValidJSON(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(sampleFeed("0.2.0", "stable"), &doc); err != nil {
		t.Fatal(err)
	}
}

// 镜像源：feed 与资产地址都加前缀，且不叠加用户配置的网络代理。
func TestMirrorSourceBuildsPrefixedURLsAndSkipsProxy(t *testing.T) {
	manager, err := New(Settings{
		Current: "0.1.4",
		Source:  core.UpdateSourceMirror,
		Mirror:  "https://gh-proxy.org",
		Proxy:   "socks5://127.0.0.1:1080",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "https://gh-proxy.org/https://github.com/xucux/DevBox/releases/latest/download/latest.json"
	if manager.feedURL != want {
		t.Fatalf("feedURL = %q", manager.feedURL)
	}
	transport, ok := manager.httpClient.Transport.(*http.Transport)
	if !ok || transport.Proxy == nil {
		t.Fatal("缺少 Transport 代理函数")
	}
	request, _ := http.NewRequest(http.MethodGet, "https://github.com", nil)
	if target, err := transport.Proxy(request); err != nil || target != nil {
		t.Fatalf("镜像源应当直连，代理结果 = %v / %v", target, err)
	}

	asset := mirrorAsset(
		vivaupdate.Asset{URL: "https://github.com/x/releases/download/v1/a.exe"},
		"https://gh-proxy.org/",
	)
	if asset.URL != "https://gh-proxy.org/https://github.com/x/releases/download/v1/a.exe" {
		t.Fatalf("资产地址 = %q", asset.URL)
	}

	if _, err := New(Settings{Current: "0.1.4", Source: core.UpdateSourceMirror, Mirror: "http://gh-proxy.org/"}); err == nil {
		t.Fatal("镜像源必须拒绝非 HTTPS 地址")
	}
}

// GitHub 源不加前缀，用户配置的代理照常生效。
func TestGitHubSourceKeepsDirectURLAndProxy(t *testing.T) {
	manager, err := New(Settings{
		Current: "0.1.4",
		Source:  core.UpdateSourceGitHub,
		Proxy:   "socks5://127.0.0.1:1080",
	})
	if err != nil {
		t.Fatal(err)
	}
	if manager.feedURL != stableFeedURL {
		t.Fatalf("feedURL = %q", manager.feedURL)
	}
	transport := manager.httpClient.Transport.(*http.Transport)
	request, _ := http.NewRequest(http.MethodGet, "https://github.com", nil)
	target, err := transport.Proxy(request)
	if err != nil || target == nil || target.Scheme != "socks5" {
		t.Fatalf("GitHub 源应使用自定义代理：%v / %v", target, err)
	}
}

// 代理三态：跟随系统时不改 Transport（Proxy 为 nil，走环境变量），
// none 显式返回 nil URL，自定义地址交给 http.ProxyURL。
func TestProxyTransportModes(t *testing.T) {
	// 跟随系统：保留 DefaultTransport 的 ProxyFromEnvironment（克隆不会丢掉它），
	// 这样 HTTP_PROXY/HTTPS_PROXY 仍按环境变量生效——与加代理之前的行为一致。
	system, err := proxyTransport("")
	if err != nil {
		t.Fatal(err)
	}
	if system.Proxy == nil {
		t.Fatal("跟随系统时应当保留 ProxyFromEnvironment")
	}

	none, err := proxyTransport("none")
	if err != nil {
		t.Fatal(err)
	}
	if none.Proxy == nil {
		t.Fatal("不使用代理时也要显式返回 nil，才能盖掉环境变量")
	}
	request, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if target, err := none.Proxy(request); err != nil || target != nil {
		t.Fatalf("none 应当直连，得到 %v / %v", target, err)
	}

	custom, err := proxyTransport("socks5://127.0.0.1:1080")
	if err != nil {
		t.Fatal(err)
	}
	if custom.Proxy == nil {
		t.Fatal("自定义代理必须设置 Proxy")
	}
	target, err := custom.Proxy(request)
	if err != nil || target == nil || target.Scheme != "socks5" || target.Host != "127.0.0.1:1080" {
		t.Fatalf("代理地址解析错误: %v / %v", target, err)
	}

	if _, err := proxyTransport("ftp://x:1"); err == nil {
		t.Fatal("非法代理协议应当报错")
	}
}
