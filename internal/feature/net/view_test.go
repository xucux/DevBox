package net

import (
	"testing"

	"github.com/xucux/devbox/internal/platform"
)

// 纯逻辑单测：过滤、排序、掩码换算、表格取值。

func portRows() []portRow {
	return []portRow{
		{PortEntry: platform.PortEntry{Proto: "tcp", Local: "0.0.0.0:8080", State: "LISTEN", PID: 100}, ProcName: "python.exe"},
		{PortEntry: platform.PortEntry{Proto: "tcp", Local: "127.0.0.1:5000", State: "ESTABLISHED", PID: 200}, ProcName: "chrome.exe"},
		{PortEntry: platform.PortEntry{Proto: "udp", Local: "0.0.0.0:5353", State: "-", PID: 0}},
		{PortEntry: platform.PortEntry{Proto: "tcp6", Local: "[::]:443", State: "LISTEN", PID: 4}, ProcName: "System"},
	}
}

func TestFilterPortsListenOnly(t *testing.T) {
	rows := filterPorts(portRows(), "", true)
	if len(rows) != 2 {
		t.Fatalf("只看监听应有 2 条，得到 %d", len(rows))
	}
	for _, r := range rows {
		if r.State != "LISTEN" {
			t.Fatalf("出现了非监听态: %s", r.State)
		}
	}
}

func TestFilterPortsMatchesPortAndProcess(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"8080", 1},
		{"CHROME", 1},
		{"udp", 1},
		{"443", 1},
		{"nothing", 0},
	} {
		if got := len(filterPorts(portRows(), tc.query, false)); got != tc.want {
			t.Fatalf("查询 %q 应得到 %d 条，实际 %d", tc.query, tc.want, got)
		}
	}
}

func TestSortPortsPutsListenFirstAndOrdersByPort(t *testing.T) {
	rows := portRows()
	sortPorts(rows)
	// 端口升序：443 < 5000 < 5353 < 8080
	want := []int{443, 5000, 5353, 8080}
	for i, w := range want {
		if got := portOf(rows[i].Local); got != w {
			t.Fatalf("第 %d 行端口应为 %d，得到 %d（顺序 %v）", i, w, got, portsOf(rows))
		}
	}
}

// TestSortPortsSamePortListenFirst 同端口多行时监听态排前面。
func TestSortPortsSamePortListenFirst(t *testing.T) {
	rows := []portRow{
		{PortEntry: platform.PortEntry{Proto: "tcp", Local: "10.0.0.1:80", State: "ESTABLISHED", PID: 9}},
		{PortEntry: platform.PortEntry{Proto: "tcp", Local: "0.0.0.0:80", State: "LISTEN", PID: 8}},
	}
	sortPorts(rows)
	if rows[0].State != "LISTEN" {
		t.Fatalf("同端口时监听态应排第一，得到 %s", rows[0].State)
	}
}

func portsOf(rows []portRow) []int {
	out := make([]int, len(rows))
	for i, r := range rows {
		out[i] = portOf(r.Local)
	}
	return out
}

func TestPortOfHandlesIPv6AndGarbage(t *testing.T) {
	for _, tc := range []struct {
		addr string
		want int
	}{
		{"0.0.0.0:8080", 8080},
		{"[::]:443", 443},
		{"[fe80::1%eth0]:1234", 1234},
		{"no-port", 0},
		{"0.0.0.0:", 0},
	} {
		if got := portOf(tc.addr); got != tc.want {
			t.Fatalf("portOf(%q) = %d，期望 %d", tc.addr, got, tc.want)
		}
	}
}

func TestMaskOf(t *testing.T) {
	for _, tc := range []struct {
		prefix int
		want   string
	}{
		{0, "0.0.0.0"},
		{8, "255.0.0.0"},
		{24, "255.255.255.0"},
		{32, "255.255.255.255"},
		{33, "—"},
	} {
		if got := maskOf(tc.prefix); got != tc.want {
			t.Fatalf("maskOf(%d) = %q，期望 %q", tc.prefix, got, tc.want)
		}
	}
}

func TestSortRoutesDefaultFirst(t *testing.T) {
	routes := []platform.RouteEntry{
		{Destination: "192.168.1.0", PrefixLen: 24, Metric: 20},
		{Destination: "0.0.0.0", PrefixLen: 0, Metric: 25},
		{Destination: "10.0.0.0", PrefixLen: 8, Metric: 5},
	}
	sortRoutes(routes)
	if routes[0].Destination != "0.0.0.0" {
		t.Fatalf("默认路由应排第一，得到 %s", routes[0].Destination)
	}
	if routes[1].Destination != "10.0.0.0" || routes[2].Destination != "192.168.1.0" {
		t.Fatalf("其余按前缀长度升序: %v", routes)
	}
}

func TestPortSourceCell(t *testing.T) {
	rows := portRows()
	source := &portSource{rows: rows}

	if got := source.Cell(0, 5); got != "python.exe" {
		t.Fatalf("进程名列应为 python.exe，得到 %q", got)
	}
	// UDP 行没有 PID：PID 与进程列都显示占位符。
	if got := source.Cell(2, 4); got != "—" {
		t.Fatalf("无属主时 PID 列应显示占位符，得到 %q", got)
	}
	if got := source.Cell(2, 5); got != "—" {
		t.Fatalf("无属主时进程列应显示占位符，得到 %q", got)
	}
	if got := source.Cell(99, 0); got != "" {
		t.Fatalf("越界行应返回空串，得到 %q", got)
	}
}

func TestRouteSourceCell(t *testing.T) {
	routes := []platform.RouteEntry{
		{Destination: "0.0.0.0", PrefixLen: 0, Gateway: "192.168.1.1", Interface: "WLAN", Metric: 25, Proto: "dhcp"},
	}
	source := &routeSource{rows: &routes}

	if got := source.Cell(0, 1); got != "0.0.0.0" {
		t.Fatalf("前缀 0 的掩码应为 0.0.0.0，得到 %q", got)
	}
	if got := source.Cell(0, 5); got != "dhcp" {
		t.Fatalf("来源列应为 dhcp，得到 %q", got)
	}
	if got := source.Cell(5, 0); got != "" {
		t.Fatalf("越界行应返回空串，得到 %q", got)
	}
}
