package proxy

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vivaui/viva/headless"
)

// waitFor 反复重绘并检查条件（后台安装/移除根证书的 goroutine 完成后界面才变）。
func waitFor(t *testing.T, s *headless.Session, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		_ = s.Frame()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("等待条件超时")
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestDeviceDialogCAInstallAndUninstall(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1120, 820)

	if err := s.ClickLabel("连接设备"); err != nil {
		t.Fatalf("找不到连接设备按钮: %v", err)
	}
	_ = s.Frame()
	if !f.deviceOpen {
		t.Fatal("点连接设备应打开弹窗")
	}
	if f.ca == nil {
		t.Fatal("打开连接设备应准备根证书")
	}
	if _, err := os.Stat(filepath.Join(f.deps.DataDir, "ca", caCertFileName)); err != nil {
		t.Fatalf("根证书文件未落盘: %v", err)
	}
	if !s.HasText("尚未安装到本机受信任根证书") || !s.HasText("SHA-256 指纹") {
		t.Fatalf("未安装时弹窗内容不对: %v", s.Texts())
	}

	// 安装：后台协程调用假安装回调 → 状态变为已信任。
	if err := s.ClickLabel("安装根证书到本机"); err != nil {
		t.Fatalf("找不到安装按钮: %v", err)
	}
	waitFor(t, s, func() bool { return len(env.installCalls) == 1 && f.caState == caStateTrusted && !f.caBusy })
	if env.installCalls[0] != f.ca.CertPath() {
		t.Fatalf("安装应传入证书文件路径，得到 %q", env.installCalls[0])
	}
	if !s.HasText("已安装到本机受信任根证书") {
		t.Fatal("安装后应显示已信任状态")
	}

	// 移除：调用假移除回调（传 SHA-1 指纹）→ 状态回到未安装。
	if err := s.ClickLabel("移除本机信任"); err != nil {
		t.Fatalf("找不到移除按钮: %v", err)
	}
	waitFor(t, s, func() bool { return len(env.uninstallCalls) == 1 && f.caState == caStateUntrusted })
	if env.uninstallCalls[0] != f.ca.ThumbSHA1() {
		t.Fatalf("移除应传入 SHA-1 指纹，得到 %q", env.uninstallCalls[0])
	}
	if !s.HasText("尚未安装到本机受信任根证书") {
		t.Fatal("移除后应回到未安装状态")
	}
}

func TestDeviceDialogLANAccessAndQR(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1120, 900)

	if err := s.ClickLabel("开始抓包"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if err := s.ClickLabel("连接设备"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.qrBitmap != nil || f.qrURL != "" {
		t.Fatal("未开启局域网时不应生成二维码")
	}
	if !s.HasText("开始抓包并开启「允许局域网设备连接」") {
		t.Fatal("应提示开启局域网后显示二维码")
	}

	// 打开「允许局域网设备连接」：写配置、重启监听（仍运行）、生成二维码与局域网地址。
	saves := env.saveCalls
	if err := s.ClickLabel("允许局域网设备连接"); err != nil {
		t.Fatalf("找不到局域网开关: %v", err)
	}
	_ = s.Frame()
	waitFor(t, s, func() bool { return f.cfg().LANAccess && f.qrBitmap != nil && f.running })
	if env.saveCalls == saves {
		t.Fatal("切换局域网开关应落盘配置")
	}
	hostport := "192.168.1.20:" + strconv.Itoa(f.cfg().Port)
	if f.qrURL != "http://"+hostport+"/" {
		t.Fatalf("二维码地址 = %q，想要 http://%s/", f.qrURL, hostport)
	}
	if !s.HasText("局域网代理地址："+hostport) || !s.HasText("http://"+hostport+"/") {
		t.Fatalf("弹窗应显示局域网地址与引导页地址: %v", s.Texts())
	}
	if !f.running || f.addr == "" {
		t.Fatal("切换监听范围后应仍在运行")
	}

	// 关掉：配置回落、二维码消失。
	if err := s.ClickLabel("允许局域网设备连接"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	waitFor(t, s, func() bool { return !f.cfg().LANAccess && f.qrBitmap == nil })
}

func TestProxyHTTPSSwitchAndPassthroughSettings(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1120, 760)

	if !f.httpsOn || f.deps.Cfg.Proxy.DisableHTTPS {
		t.Fatal("默认应开启 HTTPS 解密")
	}
	// 工具条「HTTPS 解密」开关：关 → 写配置 disableHttps=true；再开 → 恢复。
	if err := s.ClickLabel("HTTPS 解密"); err != nil {
		t.Fatalf("找不到 HTTPS 解密开关: %v", err)
	}
	_ = s.Frame()
	if f.httpsOn || !f.deps.Cfg.Proxy.DisableHTTPS || env.saveCalls != 1 {
		t.Fatalf("关闭 HTTPS 解密未生效: httpsOn=%v disable=%v saves=%d", f.httpsOn, f.deps.Cfg.Proxy.DisableHTTPS, env.saveCalls)
	}
	if err := s.ClickLabel("HTTPS 解密"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if !f.httpsOn || f.deps.Cfg.Proxy.DisableHTTPS {
		t.Fatalf("重新开启 HTTPS 解密失败: httpsOn=%v disable=%v", f.httpsOn, f.deps.Cfg.Proxy.DisableHTTPS)
	}

	// 设置弹窗的透传域名：去空白、跳过空行、去重后写回配置。
	if err := s.ClickLabel("设置"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	f.formPass = "*.apple.com\n example.com \n\n*.apple.com\n"
	f.saveSettings()
	_ = s.Frame()
	got := f.deps.Cfg.Proxy.Passthrough
	if len(got) != 2 || got[0] != "*.apple.com" || got[1] != "example.com" {
		t.Fatalf("透传域名解析不对: %v", got)
	}
}

func TestDeviceDialogUnsupportedPlatformShowsExportOnly(t *testing.T) {
	env := newTestFeature(t)
	env.caSupported = false
	f := env.f
	s := openProxyPage(t, f, true, 1120, 820)

	if err := s.ClickLabel("连接设备"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if !s.HasText("当前系统不支持自动安装根证书") {
		t.Fatalf("不支持的平台应提示手动安装: %v", s.Texts())
	}
	if _, ok := s.Hit("安装根证书到本机"); ok {
		t.Fatal("不支持的平台不应显示自动安装按钮")
	}
	if _, ok := s.Hit("导出证书…"); !ok {
		t.Fatal("应保留导出证书按钮")
	}
}

func TestMatchPassthrough(t *testing.T) {
	patterns := []string{"*.apple.com", "Example.com", " *.microsoft.com "}
	for host, want := range map[string]bool{
		"api.apple.com":       true,
		"apple.com":           false, // *.apple.com 只匹配子域
		"example.com":         true,
		"EXAMPLE.COM":         true,
		"sub.example.com":     false,
		"login.microsoft.com": true,
		"other.com":           false,
		"":                    false,
	} {
		if got := matchPassthrough(host, patterns); got != want {
			t.Errorf("matchPassthrough(%q) = %v，想要 %v", host, got, want)
		}
	}
	if matchPassthrough("anything.com", nil) {
		t.Error("空规则不应匹配")
	}
}

func TestParsePassthrough(t *testing.T) {
	got := parsePassthrough(" *.apple.com \n\n*.apple.com\nexample.com\n")
	if len(got) != 2 || got[0] != "*.apple.com" || got[1] != "example.com" {
		t.Fatalf("parsePassthrough 不对: %v", got)
	}
}
