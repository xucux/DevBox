package tools

import (
	"net"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestParsePortSpec(t *testing.T) {
	cases := []struct {
		spec string
		want []int
	}{
		{"80,443,22", []int{22, 80, 443}},
		{"1-3", []int{1, 2, 3}},
		{"80 443", []int{80, 443}},
		{"5-3", []int{3, 4, 5}},
		{"80,80,79", []int{79, 80}},
		{"22, 80-82, 443", []int{22, 80, 81, 82, 443}},
	}
	for _, tc := range cases {
		got, err := parsePortSpec(tc.spec)
		if err != nil {
			t.Fatalf("%q 解析失败: %v", tc.spec, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q = %v，想要 %v", tc.spec, got, tc.want)
		}
	}

	for _, bad := range []string{"", "0", "65536", "abc", "80-", "1-2-3", "80,,x"} {
		if _, err := parsePortSpec(bad); err == nil {
			t.Errorf("%q 应当报错", bad)
		}
	}

	// 单条区间超过上限要拒绝；多条凑起来超限也要拒绝。
	if _, err := parsePortSpec("1-2000"); err == nil {
		t.Error("超过 1024 个端口的区间应当报错")
	}
	if _, err := parsePortSpec("1-600,700-1400"); err == nil {
		t.Error("合计超过 1024 个端口应当报错")
	}
}

func TestDialPortOpenAndClosed(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	defer func() { _ = listener.Close() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		_, _ = conn.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n"))
		time.Sleep(100 * time.Millisecond)
		_ = conn.Close()
	}()

	open := dialPort("127.0.0.1", port, time.Second, false)
	if open.Status != portStatusOpen {
		t.Fatalf("开放端口状态 = %s（%s）", open.Status, open.Detail)
	}
	if open.LatencyMS < 0 {
		t.Errorf("耗时 = %d ms", open.LatencyMS)
	}
	<-done

	// 关掉监听后同一个端口应当明确是「关闭」，不是「出错」。
	_ = listener.Close()
	closed := dialPort("127.0.0.1", port, time.Second, false)
	if closed.Status != portStatusClosed {
		t.Fatalf("关闭端口状态 = %s（%s）", closed.Status, closed.Detail)
	}
}

func TestDialPortBanner(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	defer func() { _ = listener.Close() }()
	port := listener.Addr().(*net.TCPAddr).Port

	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		_, _ = conn.Write([]byte("220 smtp.example ESMTP\r\n"))
		time.Sleep(50 * time.Millisecond)
		_ = conn.Close()
	}()

	res := dialPort("127.0.0.1", port, time.Second, true)
	if res.Status != portStatusOpen {
		t.Fatalf("状态 = %s", res.Status)
	}
	if res.Banner != "220 smtp.example ESMTP" {
		t.Errorf("banner = %q", res.Banner)
	}
}

func TestPortServiceNames(t *testing.T) {
	if got := portService(22); got != "SSH" {
		t.Errorf("22 = %q", got)
	}
	if got := portService(65000); got != "" {
		t.Errorf("未知端口应返回空，得到 %q", got)
	}
}

func TestPortCheckSourceCells(t *testing.T) {
	src := &portCheckSource{
		rows: []portProbeResult{
			{Port: 22, Status: portStatusOpen, LatencyMS: 3, Banner: "SSH-2.0"},
			{Port: 80, Status: portStatusClosed, LatencyMS: 12},
		},
		statusf: func(key string) string { return key },
	}
	if src.Len() != 2 {
		t.Fatalf("Len = %d", src.Len())
	}
	if got := src.Cell(0, 0); got != "22" {
		t.Errorf("端口列 = %q", got)
	}
	if got := src.Cell(0, 1); got != "● tools.port.status.open" {
		t.Errorf("状态列 = %q", got)
	}
	if got := src.Cell(0, 2); got != "3 ms" {
		t.Errorf("耗队列 = %q", got)
	}
	if got := src.Cell(1, 3); got != "HTTP" {
		t.Errorf("服务列 = %q", got)
	}
	if got := src.Cell(0, 4); got != "SSH-2.0" {
		t.Errorf("banner 列 = %q", got)
	}
	if got := src.Cell(1, 4); got != "—" {
		t.Errorf("空 banner 应显示占位符，得到 %q", got)
	}
}

// 端口上限的常量若被调大，扫描会明显变慢；这里钉住它，改的时候必须同步改文档。
func TestPortCheckLimit(t *testing.T) {
	if portCheckMaxPorts != 1024 {
		t.Errorf("端口上限 = %s", strconv.Itoa(portCheckMaxPorts))
	}
}
