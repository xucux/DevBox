package tools

import (
	"strings"
	"testing"
)

func TestSubnetGoldenCase(t *testing.T) {
	r, err := parseSubnet("192.168.1.1", "255.255.255.0")
	if err != nil {
		t.Fatalf("计算失败: %v", err)
	}
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"IP", r.IP, "192.168.1.1"},
		{"掩码", r.Mask, "255.255.255.0"},
		{"wildcard", r.Wildcard, "0.0.0.255"},
		{"网络地址", r.Network, "192.168.1.0"},
		{"广播地址", r.Broadcast, "192.168.1.255"},
		{"首个可用", r.FirstHost, "192.168.1.1"},
		{"末个可用", r.LastHost, "192.168.1.254"},
		{"类别", r.Class, "C"},
		{"类别区间", r.ClassRange, "192.0.0.0 - 223.255.255.255"},
		{"地址类型", r.AddrType, "tools.subnet.type.private"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %q，想要 %q", tc.name, tc.got, tc.want)
		}
	}
	if r.Prefix != 24 {
		t.Errorf("前缀 = %d", r.Prefix)
	}
	if r.Total != 256 || r.Usable != 254 {
		t.Errorf("总数/可用 = %d/%d", r.Total, r.Usable)
	}
	if r.nonContig {
		t.Error("255.255.255.0 是连续掩码")
	}
}

func TestSubnetPrefixAndMaskForms(t *testing.T) {
	// 三种掩码写法等价。
	for _, mask := range []string{"255.255.255.0", "/24", "24", " 24 "} {
		r, err := parseSubnet("192.168.1.1", mask)
		if err != nil {
			t.Fatalf("%q 解析失败: %v", mask, err)
		}
		if r.Prefix != 24 || r.Network != "192.168.1.0" {
			t.Errorf("%q → 前缀 %d / 网络 %s", mask, r.Prefix, r.Network)
		}
	}
	// IP 里带前缀优先于掩码输入框。
	r, err := parseSubnet("10.1.2.3/16", "255.255.255.0")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if r.Prefix != 16 || r.Network != "10.1.0.0" || r.Broadcast != "10.1.255.255" {
		t.Errorf("CIDR 写法结果 = %+v", r)
	}
}

func TestSubnetEdgePrefixes(t *testing.T) {
	// /32：只有自己一个地址，首末可用都是它。
	r, err := parseSubnet("10.0.0.5/32", "")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if r.Total != 1 || r.Usable != 1 || r.FirstHost != "10.0.0.5" || r.LastHost != "10.0.0.5" {
		t.Errorf("/32 = %+v", r)
	}

	// /31：RFC 3021 点对点，两个地址都可用。
	r, err = parseSubnet("10.0.0.0/31", "")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if r.Total != 2 || r.Usable != 2 || r.FirstHost != "10.0.0.0" || r.LastHost != "10.0.0.1" {
		t.Errorf("/31 = %+v", r)
	}

	// /0：整个 IPv4 空间。
	r, err = parseSubnet("8.8.8.8/0", "")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if r.Total != 1<<32 || r.Usable != 1<<32-2 {
		t.Errorf("/0 总数/可用 = %d/%d", r.Total, r.Usable)
	}
	if r.Network != "0.0.0.0" || r.Broadcast != "255.255.255.255" || r.FirstHost != "0.0.0.1" {
		t.Errorf("/0 地址 = %+v", r)
	}
}

func TestSubnetNonContiguousMask(t *testing.T) {
	r, err := parseSubnet("192.168.1.10", "255.0.255.0")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !r.nonContig {
		t.Fatal("255.0.255.0 应当被判为非连续掩码")
	}
	if r.Prefix != 8 {
		t.Errorf("前导 1 个数 = %d", r.Prefix)
	}
	if r.Network != "192.0.1.0" || r.Broadcast != "192.255.1.255" {
		t.Errorf("网络/广播 = %s/%s", r.Network, r.Broadcast)
	}
	if r.Total != 1<<16 || r.Usable != 1<<16-2 {
		t.Errorf("总数/可用 = %d/%d", r.Total, r.Usable)
	}
}

func TestSubnetAddrTypes(t *testing.T) {
	cases := map[string]string{
		"10.1.2.3":        "tools.subnet.type.private",
		"172.20.0.1":      "tools.subnet.type.private",
		"192.168.0.1":     "tools.subnet.type.private",
		"127.0.0.1":       "tools.subnet.type.loopback",
		"169.254.1.1":     "tools.subnet.type.linkLocal",
		"100.64.0.1":      "tools.subnet.type.cgnat",
		"224.0.0.1":       "tools.subnet.type.multicast",
		"240.0.0.1":       "tools.subnet.type.reserved",
		"255.255.255.255": "tools.subnet.type.limitedBroadcast",
		"0.0.0.0":         "tools.subnet.type.thisNetwork",
		"1.1.1.1":         "tools.subnet.type.public",
	}
	for ip, want := range cases {
		r, err := parseSubnet(ip, "24")
		if err != nil {
			t.Fatalf("%s 解析失败: %v", ip, err)
		}
		if r.AddrType != want {
			t.Errorf("%s 类型 = %s，想要 %s", ip, r.AddrType, want)
		}
	}
}

func TestSubnetInvalidInput(t *testing.T) {
	bad := []struct{ ip, mask string }{
		{"", "24"},
		{"999.1.1.1", "24"},
		{"192.168.1.1", "33"},
		{"192.168.1.1", "255.255.255.256"},
		{"192.168.1.1", ""},
		{"2001:db8::1", "64"},
	}
	for _, tc := range bad {
		if _, err := parseSubnet(tc.ip, tc.mask); err == nil {
			t.Errorf("%q + %q 应当报错", tc.ip, tc.mask)
		}
	}
}

func TestSubnetReport(t *testing.T) {
	r, err := parseSubnet("192.168.1.1", "255.255.255.0")
	if err != nil {
		t.Fatalf("计算失败: %v", err)
	}
	text := r.report(func(key string) string { return key })
	for _, want := range []string{
		"tools.subnet.reportTitle",
		"192.168.1.1", "255.255.255.0", "0.0.0.255",
		"/24", "192.168.1.0", "192.168.1.255",
		"192.168.1.254", "256", "254",
		"11000000.10101000.00000001.00000001",
		"11111111.11111111.11111111.00000000",
		"C (192.0.0.0 - 223.255.255.255)",
		"tools.subnet.type.private",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("报告里缺少 %q\n%s", want, text)
		}
	}
	if lines := strings.Count(text, "\n"); lines < 15 {
		t.Errorf("报告只有 %d 行，看起来不完整", lines)
	}
	// 位权行只需出现一组：四个字节的位权相同。
	if !strings.Contains(text, "128 64 32 16  8  4  2  1") {
		t.Errorf("位权行不完整:\n%s", text)
	}
}

func TestSubnetNilSafety(t *testing.T) {
	var r *subnetResult
	if got := r.report(func(s string) string { return s }); got != "" {
		t.Errorf("空结果报告 = %q", got)
	}
	if got := r.binaryBlock(func(s string) string { return s }); got != "" {
		t.Errorf("空结果二进制块 = %q", got)
	}
	if got := r.addrTypeLabel(func(s string) string { return s }); got != "" {
		t.Errorf("空结果地址类型 = %q", got)
	}
}

func TestDisplayWidthPadsCJK(t *testing.T) {
	if got := displayWidth("IP地址:"); got != 7 {
		t.Errorf("IP地址: 宽度 = %d", got)
	}
	if got := displayWidth("abc"); got != 3 {
		t.Errorf("abc 宽度 = %d", got)
	}
	if pad := padDisplay("ab", 5); pad != "ab   " {
		t.Errorf("padDisplay = %q", pad)
	}
	if pad := padDisplay("IP地址:", 9); pad != "IP地址:  " {
		t.Errorf("CJK 补齐 = %q", pad)
	}
}
