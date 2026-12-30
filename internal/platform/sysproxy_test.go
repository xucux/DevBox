package platform

import "testing"

func TestMergeProxyOverride(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"空串补全默认跳过表", "", "localhost;127.*;[::1];<local>"},
		{"已有条目保留并去重", "corp.local;localhost", "corp.local;localhost;127.*;[::1];<local>"},
		{"空白与重复项清理", " a.local ;; A.LOCAL; ; ", "a.local;A.LOCAL;localhost;127.*;[::1];<local>"},
		{"大小写不重复追加", "LOCALHOST;127.*", "LOCALHOST;127.*;[::1];<local>"},
	}
	for _, tc := range cases {
		if got := mergeProxyOverride(tc.in); got != tc.want {
			t.Errorf("%s: mergeProxyOverride(%q) = %q, 想要 %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestSplitOverride(t *testing.T) {
	got := splitOverride("localhost; 127.* ;; <local> ")
	want := []string{"localhost", "127.*", "<local>"}
	if len(got) != len(want) {
		t.Fatalf("splitOverride = %v, 想要 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("splitOverride[%d] = %q, 想要 %q", i, got[i], want[i])
		}
	}
}

func TestSplitHostPort(t *testing.T) {
	host, port, err := splitHostPort("127.0.0.1:8888")
	if err != nil || host != "127.0.0.1" || port != "8888" {
		t.Fatalf("splitHostPort = %q %q %v", host, port, err)
	}
	if host, port, err := splitHostPort("[::1]:8888"); err != nil || host != "::1" || port != "8888" {
		t.Fatalf("IPv6 splitHostPort = %q %q %v", host, port, err)
	}
	for _, bad := range []string{"", "127.0.0.1", ":8888", "127.0.0.1:abc"} {
		if _, _, err := splitHostPort(bad); err == nil {
			t.Errorf("splitHostPort(%q) 应报错", bad)
		}
	}
}

func TestParseNetworkSetupProxy(t *testing.T) {
	out := "Enabled: Yes\nServer: 127.0.0.1\nPort: 8888\nAuthenticated Proxy Enabled: 0\n"
	enabled, server := parseNetworkSetupProxy(out)
	if !enabled || server != "127.0.0.1:8888" {
		t.Fatalf("parseNetworkSetupProxy = %v %q", enabled, server)
	}
	enabled, server = parseNetworkSetupProxy("Enabled: No\nServer: 192.168.1.1\nPort: 8080\n")
	if enabled || server != "" {
		t.Fatalf("未启用时应返回 false 与空地址: %v %q", enabled, server)
	}
}

func TestPickNetworkService(t *testing.T) {
	out := "An asterisk (*) denotes that a network service is disabled.\n*Bluetooth PAN\nWi-Fi\nUSB 10/100/1000 LAN\n"
	if got := pickNetworkService(out); got != "Wi-Fi" {
		t.Fatalf("pickNetworkService = %q，想要 Wi-Fi", got)
	}
	if got := pickNetworkService("An asterisk (*) denotes that a network service is disabled.\n*Bluetooth PAN\n"); got != "" {
		t.Fatalf("没有可用服务时应返回空串，得到 %q", got)
	}
}
