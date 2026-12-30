package platform

import (
	"strings"
	"testing"
)

func TestValidateRouteSpec(t *testing.T) {
	good := RouteSpec{
		Destination:    "10.20.0.0",
		PrefixLen:      16,
		Gateway:        "192.168.1.1",
		InterfaceIndex: 3,
		Metric:         5,
	}
	dest, gw, err := validateRouteSpec(good)
	if err != nil {
		t.Fatalf("合法参数不应报错: %v", err)
	}
	if dest.String() != "10.20.0.0" || gw.String() != "192.168.1.1" {
		t.Fatalf("解析结果错误: dest=%s gateway=%s", dest, gw)
	}

	// 直连路由网关为 0.0.0.0，前缀 0（默认路由）都应合法。
	if _, _, err := validateRouteSpec(RouteSpec{
		Destination: "0.0.0.0", PrefixLen: 0, Gateway: "0.0.0.0", InterfaceIndex: 1,
	}); err != nil {
		t.Fatalf("默认直连路由应合法: %v", err)
	}

	bad := []struct {
		name string
		spec RouteSpec
		want string
	}{
		{"目的地址非法", RouteSpec{Destination: "not-ip", PrefixLen: 24, Gateway: "0.0.0.0", InterfaceIndex: 1}, "目的网络"},
		{"IPv6 目的地址", RouteSpec{Destination: "::1", PrefixLen: 128, Gateway: "0.0.0.0", InterfaceIndex: 1}, "目的网络"},
		{"前缀越界", RouteSpec{Destination: "10.0.0.0", PrefixLen: 33, Gateway: "0.0.0.0", InterfaceIndex: 1}, "前缀"},
		{"主机位非 0", RouteSpec{Destination: "10.0.0.5", PrefixLen: 24, Gateway: "0.0.0.0", InterfaceIndex: 1}, "主机位"},
		{"网关非法", RouteSpec{Destination: "10.0.0.0", PrefixLen: 24, Gateway: "1.2.3", InterfaceIndex: 1}, "网关"},
		{"缺少接口", RouteSpec{Destination: "10.0.0.0", PrefixLen: 24, Gateway: "0.0.0.0", InterfaceIndex: 0}, "接口"},
		{"跃点为负", RouteSpec{Destination: "10.0.0.0", PrefixLen: 24, Gateway: "0.0.0.0", InterfaceIndex: 1, Metric: -1}, "跃点"},
		{"跃点过大", RouteSpec{Destination: "10.0.0.0", PrefixLen: 24, Gateway: "0.0.0.0", InterfaceIndex: 1, Metric: 10000}, "跃点"},
	}
	for _, tc := range bad {
		_, _, err := validateRouteSpec(tc.spec)
		if err == nil {
			t.Fatalf("%s: 应报错", tc.name)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: 错误信息应含 %q，得到 %q", tc.name, tc.want, err.Error())
		}
	}
}
