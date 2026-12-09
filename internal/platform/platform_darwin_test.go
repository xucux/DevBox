//go:build darwin

package platform

import (
	"testing"
	"time"
)

// 本文件的样本都取自 macOS 上工具的真实输出格式；解析器没有 golden case 就等于没写
// （AGENTS §8「解析器必须有 golden case」）。

func TestParsePSLine(t *testing.T) {
	// tab/多空格混合是 ps 右对齐列的常态；comm 里带空格（路径）必须整段保留。
	line := "  1234   1  20480     0:00.05 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	p, ok := parsePSLine(line)
	if !ok {
		t.Fatal("parsePSLine rejected a normal row")
	}
	if p.PID != 1234 || p.ParentPID != 1 {
		t.Fatalf("pid/parent = %d/%d", p.PID, p.ParentPID)
	}
	if p.Memory != 20480*1024 {
		t.Fatalf("memory = %d, want %d", p.Memory, 20480*1024)
	}
	// 带空格的路径不能被切成 "Google"。
	if p.Path != "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" {
		t.Fatalf("path = %q", p.Path)
	}
	if p.Name != "Google Chrome" {
		t.Fatalf("name = %q", p.Name)
	}
	if p.CPUTime != 50*time.Millisecond {
		t.Fatalf("cputime = %v, want 50ms", p.CPUTime)
	}
}

func TestParsePSTime(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"0:00.05", 50 * time.Millisecond},
		{"1:23.45", 83*time.Second + 450*time.Millisecond},
		{"2:03:04", 2*time.Hour + 3*time.Minute + 4*time.Second},
		{"3-01:02:03", 3*24*time.Hour + time.Hour + 2*time.Minute + 3*time.Second},
		{"bogus", 0},
	}
	for _, c := range cases {
		if got := parsePSTime(c.in); got != c.want {
			t.Errorf("parsePSTime(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseLsofPorts(t *testing.T) {
	raw := `p1234
cGoogle Chrome
PTCP
n127.0.0.1:8080
TST=LISTEN
p1234
cGoogle Chrome
PTCP
n127.0.0.1:8080->127.0.0.1:54321
TST=ESTABLISHED
p987
cnode
PUDP
n*:5353
p42
claunchd
PTCP
n[::1]:631
TST=LISTEN
`
	got := parseLsofPorts(raw)
	if len(got) != 4 {
		t.Fatalf("entries = %d, want 4: %+v", len(got), got)
	}
	want := []PortEntry{
		{Proto: "tcp", Local: "127.0.0.1:8080", Remote: "", State: "LISTEN", PID: 1234},
		{Proto: "tcp", Local: "127.0.0.1:8080", Remote: "127.0.0.1:54321", State: "ESTABLISHED", PID: 1234},
		// UDP 没有状态：lsof 不给 TST，保持 "-"（与 Linux 实现的约定一致）。
		{Proto: "udp", Local: "*:5353", Remote: "", State: "-", PID: 987},
		{Proto: "tcp6", Local: "[::1]:631", Remote: "", State: "LISTEN", PID: 42},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseNetstatRoutes(t *testing.T) {
	raw := `Routing tables

Internet:
Destination        Gateway            Flags        Netif Expire
default            192.168.1.1        UGScg          en0
127                127.0.0.1          UCS            lo0
192.168.1          link#4             UCS            en0
192.168.1.1/32     0:1a:2b:3c:4d:5e   UHLWIir        en0    1180
224.0.0/4          link#4             UmCS           en0
`
	got := parseNetstatRoutes(raw)
	if len(got) != 5 {
		t.Fatalf("routes = %d, want 5: %+v", len(got), got)
	}
	checks := []struct {
		dest   string
		prefix int
		gatew  string
		proto  string
	}{
		{"0.0.0.0", 0, "192.168.1.1", "gateway"},
		// 缩写地址要补零。环回一行网关是 127.0.0.1，但 flags 没有 G —— 它是直连路由。
		{"127.0.0.0", 8, "0.0.0.0", "direct"},
		{"192.168.1.0", 24, "0.0.0.0", "direct"},
		// 邻居缓存条目的「网关」是 MAC，没有 G 也算直连，按约定归零。
		{"192.168.1.1", 32, "0.0.0.0", "direct"},
		{"224.0.0.0", 4, "0.0.0.0", "direct"},
	}
	for i, c := range checks {
		r := got[i]
		if r.Destination != c.dest || r.PrefixLen != c.prefix || r.Gateway != c.gatew || r.Proto != c.proto {
			t.Errorf("route %d = %+v, want dest=%s/%d gw=%s proto=%s", i, r, c.dest, c.prefix, c.gatew, c.proto)
		}
	}
	if got[0].Interface != "en0" {
		t.Errorf("interface = %q, want en0", got[0].Interface)
	}
}

func TestParseLsofFileUsers(t *testing.T) {
	raw := `p1234
cGoogle Chrome
p5678
cFinder
`
	got := parseLsofFileUsers(raw)
	if len(got) != 2 {
		t.Fatalf("users = %d, want 2: %+v", len(got), got)
	}
	if got[0].PID != 1234 || got[0].Name != "Google Chrome" {
		t.Errorf("user 0 = %+v", got[0])
	}
	if got[1].PID != 5678 || got[1].Name != "Finder" {
		t.Errorf("user 1 = %+v", got[1])
	}
}

func TestParseIOPlatformUUID(t *testing.T) {
	raw := `+-o Root  <class IORegistryEntry, id 0x100000100, retain 15>
  {
    "IOPlatformSerialNumber" = "C02ABCDEFGH"
    "IOPlatformUUID" = "0A1B2C3D-4E5F-6789-ABCD-EF0123456789"
  }
`
	if got := parseIOPlatformUUID(raw); got != "0A1B2C3D-4E5F-6789-ABCD-EF0123456789" {
		t.Fatalf("uuid = %q", got)
	}
	if got := parseIOPlatformUUID("no uuid here"); got != "" {
		t.Fatalf("missing uuid = %q, want empty", got)
	}
}
