package net

import (
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// 路由管理：掩码解析、表单校验与权限状态渲染。

func TestParseRouteMask(t *testing.T) {
	good := []struct {
		raw  string
		want int
	}{
		{"24", 24},
		{"/24", 24},
		{" 32 ", 32},
		{"0", 0},
		{"255.255.255.0", 24},
		{"255.255.0.0", 16},
		{"0.0.0.0", 0},
	}
	for _, tc := range good {
		got, ok := parseRouteMask(tc.raw)
		if !ok || got != tc.want {
			t.Fatalf("parseRouteMask(%q) = (%d, %v)，期望 %d", tc.raw, got, ok, tc.want)
		}
	}
	for _, raw := range []string{"", "33", "-1", "abc", "255.0.255.0", "::1", "255.255.255.1"} {
		if got, ok := parseRouteMask(raw); ok {
			t.Fatalf("parseRouteMask(%q) 应失败，得到 %d", raw, got)
		}
	}
}

func TestParseRouteFormValid(t *testing.T) {
	spec, ferr := parseRouteForm(routeForm{
		Dest:    "10.20.0.0",
		Mask:    "255.255.255.0",
		Gateway: "192.168.1.1",
		Metric:  "5",
		Iface:   7,
	})
	if ferr.Key != "" {
		t.Fatalf("合法输入不应报错: %+v", ferr)
	}
	want := platform.RouteSpec{
		Destination:    "10.20.0.0",
		PrefixLen:      24,
		Gateway:        "192.168.1.1",
		InterfaceIndex: 7,
		Metric:         5,
	}
	if spec != want {
		t.Fatalf("解析结果 = %+v，期望 %+v", spec, want)
	}

	// 直连路由与空跃点（默认 1）。
	spec, ferr = parseRouteForm(routeForm{
		Dest:    "10.30.0.0",
		Mask:    "/16",
		Gateway: "0.0.0.0",
		Metric:  "",
		Iface:   3,
	})
	if ferr.Key != "" {
		t.Fatalf("直连路由不应报错: %+v", ferr)
	}
	if spec.PrefixLen != 16 || spec.Gateway != "0.0.0.0" || spec.Metric != 1 {
		t.Fatalf("直连解析结果异常: %+v", spec)
	}
}

func TestParseRouteFormErrors(t *testing.T) {
	base := routeForm{Dest: "10.20.0.0", Mask: "24", Gateway: "192.168.1.1", Metric: "1", Iface: 1}
	cases := []struct {
		name    string
		mutate  func(*routeForm)
		wantKey string
		wantNet string
	}{
		{"目的地址非法", func(f *routeForm) { f.Dest = "10.20.0" }, "net.route.errDest", ""},
		{"IPv6 目的地址", func(f *routeForm) { f.Dest = "::1" }, "net.route.errDest", ""},
		{"主机位非 0", func(f *routeForm) { f.Dest = "10.20.0.5" }, "net.route.errDestNetwork", "10.20.0.0"},
		{"掩码非法", func(f *routeForm) { f.Mask = "33" }, "net.route.errMask", ""},
		{"网关非法", func(f *routeForm) { f.Gateway = "gw" }, "net.route.errGateway", ""},
		{"网关为 IPv6", func(f *routeForm) { f.Gateway = "fe80::1" }, "net.route.errGateway", ""},
		{"未选接口", func(f *routeForm) { f.Iface = 0 }, "net.route.errInterface", ""},
		{"跃点非数字", func(f *routeForm) { f.Metric = "x" }, "net.route.errMetric", ""},
		{"跃点越界", func(f *routeForm) { f.Metric = "10000" }, "net.route.errMetric", ""},
	}
	for _, tc := range cases {
		form := base
		tc.mutate(&form)
		_, ferr := parseRouteForm(form)
		if ferr.Key != tc.wantKey {
			t.Fatalf("%s: 错误键 = %q，期望 %q", tc.name, ferr.Key, tc.wantKey)
		}
		if tc.wantNet != "" && ferr.Net != tc.wantNet {
			t.Fatalf("%s: 建议网络 = %q，期望 %q", tc.name, ferr.Net, tc.wantNet)
		}
	}
}

func TestDefaultRouteInterfacePrefersDefaultRoute(t *testing.T) {
	f := &Feature{}
	f.routeIfaces = []platform.RouteInterface{{Index: 1, Name: "lo"}, {Index: 5, Name: "WLAN"}}
	f.routes = []platform.RouteEntry{
		{Destination: "0.0.0.0", PrefixLen: 0, InterfaceIndex: 5},
		{Destination: "10.0.0.0", PrefixLen: 24, InterfaceIndex: 1},
	}
	if got := f.defaultRouteInterface(); got != 5 {
		t.Fatalf("应选默认路由所在接口 5，得到 %d", got)
	}
	// 默认路由接口不在新列表里时回落第一个。
	f.routeIfaces = []platform.RouteInterface{{Index: 9, Name: "eth9"}}
	if got := f.defaultRouteInterface(); got != 9 {
		t.Fatalf("应回落第一个接口 9，得到 %d", got)
	}
	f.routeIfaces = nil
	if got := f.defaultRouteInterface(); got != 0 {
		t.Fatalf("没有网卡应返回 0，得到 %d", got)
	}
}

// routeTestFeature 构造一个不触发真实平台读取、停在路由 tab 的页面。
func routeTestFeature(t *testing.T, elevated bool, relaunch func()) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n, Elevated: elevated, RelaunchElevated: relaunch})
	f.loaded = true
	f.tab = tabRoutes
	f.routes = []platform.RouteEntry{
		{Destination: "10.20.0.0", PrefixLen: 16, Gateway: "192.168.1.1", Interface: "WLAN", InterfaceIndex: 5, Metric: 25, Proto: "manual"},
	}
	return f
}

func openRouteSession(t *testing.T, f *Feature) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1100).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "net-routes", Width: 1100, Height: 700}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	return session
}

func TestRoutesViewShowsAdminBannerWhenNotElevated(t *testing.T) {
	relaunched := 0
	f := routeTestFeature(t, false, func() { relaunched++ })
	session := openRouteSession(t, f)
	if !session.HasText("增删路由需要管理员权限") {
		t.Fatal("非管理员应显示权限提示条")
	}
	if !session.HasText("以管理员身份重启") {
		t.Fatal("平台支持提权时应显示「以管理员身份重启」")
	}
	if session.HasText("点击任意一行可删除该路由") {
		t.Fatal("非管理员不应显示删除提示")
	}
	// 非管理员点击行不弹删除确认，只提示权限。
	f.askDeleteRoute(f.routes[0])
	if f.routeDeleteOpen {
		t.Fatal("非管理员不应打开删除确认框")
	}
	_ = relaunched
}

func TestRoutesViewHidesBannerWhenElevated(t *testing.T) {
	f := routeTestFeature(t, true, nil)
	session := openRouteSession(t, f)
	if session.HasText("增删路由需要管理员权限") {
		t.Fatal("管理员不应显示权限提示条")
	}
	if !session.HasText("点击任意一行可删除该路由") {
		t.Fatal("管理员应看到删除提示")
	}
	// 管理员点击行打开删除确认框并画出完整条目。
	f.askDeleteRoute(f.routes[0])
	if !f.routeDeleteOpen {
		t.Fatal("管理员应能打开删除确认框")
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("确认删除以下路由？删除后该网段将不再走此路由。") {
		t.Fatal("删除确认框应展示确认说明")
	}
	if !session.HasText("10.20.0.0/16") {
		t.Fatal("删除确认框应展示完整目的网络")
	}
}

func TestRouteAddDialogRendersForm(t *testing.T) {
	f := routeTestFeature(t, true, nil)
	f.routeAddOpen = true
	f.routeForm = routeForm{Mask: "24", Metric: "1", Iface: 5}
	f.routeIfaces = []platform.RouteInterface{{Index: 5, Name: "WLAN"}}
	session := openRouteSession(t, f)
	for _, want := range []string{"新增 IPv4 路由", "目的网络", "出口接口", "添加"} {
		if !session.HasText(want) {
			t.Fatalf("新增弹窗应包含 %q", want)
		}
	}
	if !strings.Contains(strings.Join(session.Texts(), "|"), "WLAN (5)") {
		t.Fatalf("接口下拉应展示名称与索引，实际文本: %v", session.Texts())
	}
}
