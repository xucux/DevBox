//go:build windows

package platform

import (
	"errors"
	"net"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRouteRowForBuildsIPv4PrefixAndNextHop(t *testing.T) {
	spec := RouteSpec{
		Destination:    "10.77.0.0",
		PrefixLen:      24,
		Gateway:        "0.0.0.0",
		InterfaceIndex: 12,
		Metric:         7,
	}
	dest, gw, err := validateRouteSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	row := routeRowFor(spec, dest, gw)
	if row.InterfaceIndex != 12 || row.Metric != 7 {
		t.Fatalf("接口/跃点未写入: %+v", row)
	}
	if row.Protocol != windows.MIB_IPPROTO_NETMGMT {
		t.Fatalf("协议应为静态路由 NETMGMT，得到 %d", row.Protocol)
	}
	if got := ipv4Of(row.DestinationPrefix.Prefix); got != "10.77.0.0" {
		t.Fatalf("目的地址 = %s", got)
	}
	if row.DestinationPrefix.PrefixLength != 24 {
		t.Fatalf("前缀长度 = %d", row.DestinationPrefix.PrefixLength)
	}
	if got := ipv4Of(row.NextHop); got != "0.0.0.0" {
		t.Fatalf("直连网关应为 0.0.0.0，得到 %s", got)
	}
	if row.DestinationPrefix.Prefix.Family != windows.AF_INET || row.NextHop.Family != windows.AF_INET {
		t.Fatal("sockaddr family 应为 AF_INET")
	}
}

func TestIpv4SockaddrRoundTrip(t *testing.T) {
	for _, s := range []string{"0.0.0.0", "10.20.30.40", "255.255.255.255"} {
		raw := ipv4Sockaddr(net.ParseIP(s).To4())
		if got := ipv4Of(raw); got != s {
			t.Fatalf("往返后 %s → %s", s, got)
		}
	}
}

func TestMatchRouteRow(t *testing.T) {
	spec := RouteSpec{
		Destination:    "10.77.0.0",
		PrefixLen:      24,
		Gateway:        "192.168.1.1",
		InterfaceIndex: 5,
		Metric:         9,
	}
	dest, gw, err := validateRouteSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	row := routeRowFor(spec, dest, gw)
	entry := RouteEntry{
		Destination:    "10.77.0.0",
		PrefixLen:      24,
		Gateway:        "192.168.1.1",
		InterfaceIndex: 5,
		Metric:         9,
	}
	if !matchRouteRow(row, entry) {
		t.Fatal("完全一致的条目应匹配")
	}
	for _, mutate := range []func(*RouteEntry){
		func(e *RouteEntry) { e.Destination = "10.78.0.0" },
		func(e *RouteEntry) { e.PrefixLen = 16 },
		func(e *RouteEntry) { e.Gateway = "192.168.1.2" },
		func(e *RouteEntry) { e.InterfaceIndex = 6 },
		func(e *RouteEntry) { e.Metric = 10 },
	} {
		m := entry
		mutate(&m)
		if matchRouteRow(row, m) {
			t.Fatalf("字段不同不应匹配: %+v", m)
		}
	}
}

func TestRouteOpErrMapsKinds(t *testing.T) {
	cases := []struct {
		errno syscall.Errno
		kind  error
	}{
		{windows.ERROR_ACCESS_DENIED, ErrPermission},
		{windows.ERROR_OBJECT_ALREADY_EXISTS, ErrExists},
		{windows.ERROR_NOT_FOUND, ErrNotFound},
	}
	for _, tc := range cases {
		err := routeOpErr("操作失败", tc.errno)
		if !errors.Is(err, tc.kind) {
			t.Fatalf("errno %d 应映射为 %v，得到 %v", tc.errno, tc.kind, err)
		}
	}
}
