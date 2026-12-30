package proxy

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// testEnv 记录假平台回调的调用，测试不碰真实系统代理。
type testEnv struct {
	f           *Feature
	written     []string
	restored    []platform.SystemProxy
	saveCalls   int
	restoreErr  error
	unsupported bool

	caSupported    bool
	caTrusted      bool
	installCalls   []string
	uninstallCalls []string
	lanIPs         []string
}

func newTestFeature(t *testing.T) *testEnv {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.Proxy.Port = freePort(t)
	env := &testEnv{caSupported: true, lanIPs: []string{"192.168.1.20"}}
	f := New(Deps{
		I18n:       i18n,
		Cfg:        cfg,
		DataDir:    t.TempDir(),
		SaveConfig: func() error { env.saveCalls++; return nil },
		ReadSysProxy: func() (platform.SystemProxy, error) {
			if env.unsupported {
				return platform.SystemProxy{}, nil
			}
			return platform.SystemProxy{Enable: true, Server: "corp:3128", Override: "", Supported: true}, nil
		},
		WriteSysProxy: func(server string) error {
			env.written = append(env.written, server)
			return nil
		},
		RestoreSysProxy: func(snap platform.SystemProxy) error {
			env.restored = append(env.restored, snap)
			return env.restoreErr
		},
		RootCASupported: func() bool { return env.caSupported },
		RootCATrusted: func(thumbSHA1 string) (bool, error) {
			return env.caTrusted, nil
		},
		InstallRootCA: func(certPath string) error {
			env.installCalls = append(env.installCalls, certPath)
			env.caTrusted = true
			return nil
		},
		UninstallRootCA: func(thumbSHA1 string) error {
			env.uninstallCalls = append(env.uninstallCalls, thumbSHA1)
			env.caTrusted = false
			return nil
		},
		LanIPs: func() []string { return env.lanIPs },
	})
	env.f = f
	t.Cleanup(f.Close)
	return env
}

func openProxyPage(t *testing.T, f *Feature, dark bool, width, height int) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, dark)
	page := ui.NewPage(ui.PageConfig{Theme: &theme, View: func(c ui.C) {
		ui.Column(c).Fill().Background(kit.PageSurface(kit.ThemeDeepSeek, dark)).Children(func() { f.View(c) })
	}})
	cfg := ui.Configure(page, app.Config{Title: "proxy", Width: width, Height: height})
	s, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// sampleFlow 是一条有请求/响应头与正文的记录。
func sampleFlow() Flow {
	return Flow{
		Start:  time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
		Method: "GET", Scheme: "http", Host: "api.example.com", Path: "/v1/users", Query: "page=2",
		URL: "http://api.example.com/v1/users?page=2", Proto: "HTTP/1.1", Status: 200,
		Duration: 86 * time.Millisecond, RemoteAddr: "93.184.216.34:80", ClientAddr: "127.0.0.1:50000",
		Req: Message{
			Headers: []Header{{Name: "Host", Value: "api.example.com"}, {Name: "X-Token", Value: "abc"}},
			Cookies: []Cookie{{Name: "sid", Value: "s1"}},
		},
		Resp: Message{
			Headers:     []Header{{Name: "Content-Type", Value: "application/json"}},
			ContentType: "application/json",
			Body:        []byte(`{"users":["a","b"]}`), BodySize: 20,
		},
	}
}

func TestProxyPageStartStopAndSystemProxySwitch(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1100, 720)

	if !s.HasText("未启动") || !s.HasText("本地抓包代理（HTTP）") {
		t.Fatal("初始应显示未启动空态")
	}
	// 未启动时系统代理开关是禁用的：点了也不接管。
	if err := s.ClickLabel("系统代理"); err == nil {
		_ = s.Frame()
	}
	if len(env.written) != 0 || f.takeover {
		t.Fatal("未开始抓包时不应接管系统代理")
	}

	if err := s.ClickLabel("开始抓包"); err != nil {
		t.Fatal(err)
	}
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	if !f.running || f.addr == "" {
		t.Fatalf("开始抓包后应运行: running=%v addr=%q", f.running, f.addr)
	}
	if len(env.written) != 0 {
		t.Fatal("开始抓包不应自动接管系统代理")
	}
	if !s.HasText("监听 "+f.addr) || !s.HasText("等待请求…") {
		t.Fatal("运行中应显示监听地址与等待请求提示")
	}

	// 打开系统代理开关：写入系统代理并落快照文件。
	if err := s.ClickLabel("系统代理"); err != nil {
		t.Fatal(err)
	}
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	if len(env.written) != 1 || env.written[0] != f.addr || !f.takeover {
		t.Fatalf("打开开关应接管系统代理: written=%v takeover=%v", env.written, f.takeover)
	}
	if _, err := os.Stat(f.sessionPath()); err != nil {
		t.Fatalf("接管后应落 session.json: %v", err)
	}

	// 关闭开关：写回原值并删除快照。
	if err := s.ClickLabel("系统代理"); err != nil {
		t.Fatal(err)
	}
	if err := s.Frame(); err != nil {
		t.Fatal(err)
	}
	if f.takeover || len(env.restored) != 1 || env.restored[0].Server != "corp:3128" {
		t.Fatalf("关闭开关应还原系统代理: takeover=%v restored=%+v", f.takeover, env.restored)
	}
	if _, err := os.Stat(f.sessionPath()); !os.IsNotExist(err) {
		t.Fatal("关闭开关后应删除 session.json")
	}

	// 再次打开后停止抓包：自动还原并把开关复位。
	if err := s.ClickLabel("系统代理"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if !f.takeover {
		t.Fatal("第二次打开开关未接管")
	}
	if err := s.ClickLabel("停止抓包"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.running || f.takeover || len(env.restored) < 2 {
		t.Fatalf("停止抓包应还原系统代理并复位开关: running=%v takeover=%v restored=%d", f.running, f.takeover, len(env.restored))
	}
}

func TestProxyPageListDetailSearchAndClear(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, false, 1100, 760)

	if err := s.ClickLabel("开始抓包"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	f.store.Add(sampleFlow())
	_ = s.Frame()

	if !s.HasText("api.example.com/v1/users") || !s.HasText("200") && !s.HasText("86 ms") {
		t.Fatal("列表应显示请求行")
	}
	if !s.HasText("选择左侧请求查看详情") {
		t.Fatal("未选中时应提示选择请求")
	}

	// 选中一行 → 右侧显示 General 详情。
	if err := s.ClickLabel("GET http://api.example.com/v1/users?page=2"); err != nil {
		t.Fatalf("点击请求行失败: %v", err)
	}
	_ = s.Frame()
	if f.selectedID == 0 {
		t.Fatal("点击行后应记录选中 ID")
	}
	for _, want := range []string{"http://api.example.com/v1/users?page=2", "HTTP 明文"} {
		if !s.HasText(want) {
			t.Errorf("General 详情缺少 %q", want)
		}
	}

	// 切到 Request / Response / Cookies tab。
	if err := s.ClickLabel("Request"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.detailTab != detailRequest || !s.HasText("X-Token") || !s.HasText("abc") {
		t.Fatal("Request tab 应显示请求头")
	}
	if err := s.ClickLabel("Response"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.detailTab != detailResponse {
		t.Fatal("应切到 Response tab")
	}
	if err := s.ClickLabel("Cookies"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.detailTab != detailCookies || !s.HasText("sid") {
		t.Fatal("Cookies tab 应显示请求 Cookie")
	}

	// 搜索过滤：不匹配时显示空提示，清空后恢复。
	f.search = "no-such-url"
	_ = s.Frame()
	if !s.HasText("没有匹配的请求") {
		t.Fatal("搜索过滤应显示空结果提示")
	}
	f.search = ""
	f.typeFilter = typeImage
	_ = s.Frame()
	if !s.HasText("没有匹配的请求") {
		t.Fatal("类型过滤应生效")
	}
	f.typeFilter = typeAll
	_ = s.Frame()

	// 域名列表 tab：点击 host 回到全部请求并按该域名过滤。
	if err := s.ClickLabel("域名列表"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.listTab != listTabHosts || !s.HasText("api.example.com") {
		t.Fatal("域名列表应显示聚合 host")
	}
	if err := s.ClickLabel("api.example.com"); err != nil {
		t.Fatalf("点击 host 失败: %v", err)
	}
	_ = s.Frame()
	if f.listTab != listTabAll || f.hostFilter != "api.example.com" {
		t.Fatalf("点击 host 应切回全部请求并设置域名筛选: tab=%d host=%q", f.listTab, f.hostFilter)
	}
	if !s.HasText("域名：api.example.com") {
		t.Fatal("应显示域名筛选条")
	}

	// 清空：记录消失、回到空态（仍在运行则显示等待请求）。
	if err := s.ClickLabel("清空"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.store.Count() != 0 || f.selectedID != 0 {
		t.Fatal("清空后记录与选中应复位")
	}
	if err := s.ClickLabel("停止抓包"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.running {
		t.Fatal("停止后应不在运行")
	}
	if !s.HasText("本地抓包代理（HTTP）") {
		t.Fatal("停止且无记录时应回到空态")
	}
}

func TestProxySettingsValidationAndSave(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1000, 700)

	if err := s.ClickLabel("设置"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if !f.settingsOpen || !s.HasText("抓包设置") {
		t.Fatal("点设置应打开弹窗")
	}
	// 非法值：提示错误、弹窗不关、不写配置。
	f.formMax = "50"
	f.saveSettings()
	_ = s.Frame()
	if f.formErr == "" || !f.settingsOpen || env.saveCalls != 0 {
		t.Fatalf("非法记录数应被拒绝: err=%q open=%v saves=%d", f.formErr, f.settingsOpen, env.saveCalls)
	}
	if !s.HasText("请输入合法数值") {
		t.Fatal("应显示校验错误文案")
	}
	// 合法值：写回配置、落盘回调、关闭弹窗。
	f.formPort = "8899"
	f.formMax = "800"
	f.formBody = "128"
	f.saveSettings()
	_ = s.Frame()
	if f.settingsOpen || f.formErr != "" || env.saveCalls != 1 {
		t.Fatalf("保存失败: open=%v err=%q saves=%d", f.settingsOpen, f.formErr, env.saveCalls)
	}
	if got := f.deps.Cfg.Proxy; got.Port != 8899 || got.MaxRecords != 800 || got.BodyLimitKB != 128 {
		t.Fatalf("配置未更新: %+v", got)
	}
	if max, limit := f.store.Limits(); max != 800 || limit != 128 {
		t.Fatalf("Store 限制未更新: %d %d", max, limit)
	}
}

func TestProxyResidualSessionWarningAndRestore(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	// 模拟上次异常退出遗留的快照文件。
	if err := os.MkdirAll(f.deps.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.writeSession(proxySession{
		Snapshot: platform.SystemProxy{Enable: true, Server: "old-proxy:8080", Supported: true},
		Addr:     "127.0.0.1:8888",
	}); err != nil {
		t.Fatal(err)
	}
	s := openProxyPage(t, f, true, 1100, 720)
	if f.residual == nil || !s.HasText("上次抓包未正常结束") {
		t.Fatal("有残留快照时应显示警告条")
	}
	if err := s.ClickLabel("还原系统代理"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.residual != nil || len(env.restored) != 1 || env.restored[0].Server != "old-proxy:8080" {
		t.Fatalf("还原残留失败: residual=%v restored=%+v", f.residual, env.restored)
	}
	if _, err := os.Stat(f.sessionPath()); !os.IsNotExist(err) {
		t.Fatal("还原后应删除 session.json")
	}
	if s.HasText("上次抓包未正常结束") {
		t.Fatal("还原后警告条应消失")
	}
}

func TestProxyUnsupportedSystemProxyShowsToastAndKeepsSwitchOff(t *testing.T) {
	env := newTestFeature(t)
	env.unsupported = true
	f := env.f
	s := openProxyPage(t, f, true, 1100, 720)
	if err := s.ClickLabel("开始抓包"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if err := s.ClickLabel("系统代理"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.takeover || len(env.written) != 0 {
		t.Fatal("平台不支持时不应接管，开关应回到关闭")
	}
	if !s.HasText("当前系统不支持自动接管系统代理") {
		t.Fatal("应提示手动配置系统代理")
	}
}

func TestProxyTunnelFlowDetail(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	f.running = true
	f.addr = "127.0.0.1:8888"
	f.store.Add(Flow{
		Start: time.Now(), Method: "CONNECT", Scheme: "https", Host: "bank.example.com",
		URL: "https://bank.example.com:443", Proto: "HTTP/1.1", TLS: true, Tunnel: true,
		Duration: 2 * time.Second, Req: Message{BodySize: 1024}, Resp: Message{BodySize: 4096},
	})
	s := openProxyPage(t, f, true, 1100, 720)
	_ = s.Frame()
	if !s.HasText("隧道") {
		t.Fatal("隧道行应显示「隧道」标记")
	}
	if err := s.ClickLabel("CONNECT https://bank.example.com:443"); err != nil {
		t.Fatalf("点击隧道行失败: %v", err)
	}
	_ = s.Frame()
	if !s.HasText("HTTPS 隧道（透传，未解密）") || !s.HasText("↑ 1.0 KB / ↓ 4.0 KB") {
		t.Fatalf("隧道 General 详情不对: %s", strings.Join(s.Texts(), " | "))
	}
}
