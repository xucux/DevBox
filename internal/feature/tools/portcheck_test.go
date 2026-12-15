package tools

import (
	"fmt"
	"net"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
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

func TestPortAppServiceNames(t *testing.T) {
	cases := map[int]string{
		5672:  "RabbitMQ",
		15672: "RabbitMQ Mgmt",
		9000:  "MinIO",
		9001:  "MinIO Console",
		9200:  "Elasticsearch",
		9300:  "Elasticsearch transport",
		5601:  "Kibana",
		2181:  "ZooKeeper",
		9092:  "Kafka",
		8848:  "Nacos",
	}
	for port, want := range cases {
		if got := portService(port); got != want {
			t.Errorf("portService(%d) = %q，想要 %q", port, got, want)
		}
	}
}

func TestPortHistoryTrimRestoreAndApply(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	defer func() { _ = db.Close() }()

	feature := New(Deps{I18n: mustI18n(t), DB: db})
	base := time.Now().UnixMilli()
	for i := 0; i < portHistoryMax+5; i++ {
		feature.recordPortHistory(portHistoryEntry{
			AtUnixMS: base + int64(i), Host: "192.168.31.106",
			Ports: fmt.Sprintf("22,%d", i), TimeoutS: 3, Banner: i%2 == 0,
			Open: 2, Total: 5, ElapsedMS: 120,
		})
	}
	if len(feature.pc.history) != portHistoryMax {
		t.Fatalf("内存历史条数 = %d，想要 %d", len(feature.pc.history), portHistoryMax)
	}
	if got := feature.pc.history[0].Ports; got != fmt.Sprintf("22,%d", portHistoryMax+4) {
		t.Fatalf("最新的历史应在最前: %q", got)
	}

	// 重启后另一份 Feature 从库里读回同样 50 条。
	restarted := New(Deps{I18n: mustI18n(t), DB: db})
	restarted.loadPortHistory()
	if len(restarted.pc.history) != portHistoryMax {
		t.Fatalf("重启后历史条数 = %d", len(restarted.pc.history))
	}
	if restarted.pc.history[0].Ports != fmt.Sprintf("22,%d", portHistoryMax+4) {
		t.Fatalf("重启后历史顺序 = %q", restarted.pc.history[0].Ports)
	}

	// 点历史回填：主机/端口/超时/banner 全部带回，切回检测页并清掉旧结果。
	restarted.pc.tab = portTabHistory
	restarted.pc.rows = []portProbeResult{{Port: 22, Status: portStatusOpen}}
	restarted.pc.done = 1
	entry := portHistoryEntry{Host: "10.0.0.8", Ports: "5672,9000,9200,5601", TimeoutS: 5, Banner: true}
	restarted.applyPortHistory(entry)
	if restarted.pc.tab != portTabCheck {
		t.Fatalf("回填后应切回检测页: tab=%d", restarted.pc.tab)
	}
	if restarted.pc.host != entry.Host || restarted.pc.ports != entry.Ports ||
		restarted.pc.timeoutS != entry.TimeoutS || !restarted.pc.banner {
		t.Fatalf("回填参数不符: %+v", restarted.pc)
	}
	if restarted.pc.rows != nil || restarted.pc.done != 0 || restarted.pc.open != 0 {
		t.Fatalf("回填后应清空旧结果: rows=%v done=%d open=%d", restarted.pc.rows, restarted.pc.done, restarted.pc.open)
	}

	src := &portHistorySource{
		rows: feature.pc.history[:1],
		resultf: func(e portHistoryEntry) string {
			return fmt.Sprintf("%d/%d open", e.Open, e.Total)
		},
	}
	if got := src.Cell(0, 1); got != "192.168.31.106" {
		t.Errorf("host 列 = %q", got)
	}
	if got := src.Cell(0, 3); got != "2/5 open" {
		t.Errorf("结果列 = %q", got)
	}
	if got := src.Cell(0, 4); got != "120 ms" {
		t.Errorf("耗时列 = %q", got)
	}

	restarted.clearPortHistory()
	if len(restarted.pc.history) != 0 {
		t.Fatalf("清空后内存仍有 %d 条", len(restarted.pc.history))
	}
	after, err := readPortHistory(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("清空后库里仍有 %d 条", len(after))
	}
}

func TestPortHistoryTabRendersAndFills(t *testing.T) {
	f := New(Deps{I18n: mustI18n(t)})
	f.active = toolPort
	f.pc.loaded = true
	f.pc.tab = portTabHistory
	f.pc.history = []portHistoryEntry{{
		AtUnixMS: time.Now().UnixMilli(), Host: "192.168.31.106", Ports: "22,80,443",
		TimeoutS: 5, Banner: true, Open: 3, Total: 3, ElapsedMS: 42,
	}}
	s := openToolPage(t, f, kit.ThemeDeepSeek, true, 1040, 720)
	for i := 0; i < 2; i++ {
		if err := s.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"检测历史", "192.168.31.106", "22,80,443", "3 / 3 开放", "42 ms"} {
		if !s.HasText(want) {
			t.Fatalf("历史页缺少文案 %q", want)
		}
	}
	clicked := false
	for _, text := range s.Snapshot().Texts {
		if text.Value == "192.168.31.106" {
			if err := s.Click(text.Bounds.X+text.Bounds.Width/2, text.Bounds.Y+text.Bounds.Height/2); err != nil {
				t.Fatalf("点击历史记录: %v", err)
			}
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatal("找不到历史记录行")
	}
	for i := 0; i < 2; i++ {
		if err := s.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if f.pc.tab != portTabCheck || f.pc.host != "192.168.31.106" || f.pc.ports != "22,80,443" || f.pc.timeoutS != 5 || !f.pc.banner {
		t.Fatalf("点击历史未回填: %+v", f.pc)
	}
}

func TestMergePortSpec(t *testing.T) {
	cases := []struct {
		existing string
		add      []int
		wantSpec string
		wantAdd  []int
	}{
		{"", []int{22}, "22", []int{22}},
		{"  ", []int{9001, 9000}, "9000,9001", []int{9000, 9001}},
		{"80,443", []int{80, 443}, "80,443", nil},
		{"1-100", []int{80}, "1-100", nil},
		{"1-100", []int{80, 443}, "1-100,443", []int{443}},
		{"3306", []int{5672, 15672}, "3306,5672,15672", []int{5672, 15672}},
		{"5672,15672", []int{5672, 15672}, "5672,15672", nil},
		{"80,abc", []int{22}, "80,abc,22", []int{22}},
		{"80", []int{80, 80, 443}, "80,443", []int{443}},
	}
	for _, tc := range cases {
		spec, added := mergePortSpec(tc.existing, tc.add)
		if spec != tc.wantSpec || !reflect.DeepEqual(added, tc.wantAdd) {
			t.Errorf("mergePortSpec(%q, %v) = %q, %v；想要 %q, %v",
				tc.existing, tc.add, spec, added, tc.wantSpec, tc.wantAdd)
		}
	}
}

func TestPortPresetsCoverApps(t *testing.T) {
	for _, tc := range []struct {
		id    string
		ports []int
	}{
		{"rabbitmq", []int{5672, 15672}},
		{"minio", []int{9000, 9001}},
		{"elasticsearch", []int{9200, 9300}},
		{"kibana", []int{5601}},
	} {
		preset, ok := portPresetByID(tc.id)
		if !ok {
			t.Fatalf("缺少预设 %s", tc.id)
		}
		if !reflect.DeepEqual(preset.Ports, tc.ports) {
			t.Errorf("%s 端口 = %v，想要 %v", tc.id, preset.Ports, tc.ports)
		}
	}
	for _, preset := range portPresets {
		for _, port := range preset.Ports {
			if portService(port) == "" {
				t.Errorf("预设 %s 的端口 %d 未在常见服务表中", preset.ID, port)
			}
		}
	}
}

func TestPortQuickAddButton(t *testing.T) {
	f := New(Deps{I18n: mustI18n(t)})
	f.active = toolPort
	f.pc.loaded = true
	f.pc.ports = "80"
	f.pc.preset = "rabbitmq"
	s := openToolPage(t, f, kit.ThemeDeepSeek, true, 1040, 720)
	for i := 0; i < 2; i++ {
		if err := s.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"快捷添加", "RabbitMQ (5672,15672)", "添加"} {
		if !s.HasText(want) {
			t.Fatalf("快捷添加行缺少文案 %q", want)
		}
	}
	if err := s.ClickLabel("添加"); err != nil {
		t.Fatalf("点击添加快捷应用: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := s.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if f.pc.ports != "80,5672,15672" {
		t.Fatalf("快捷添加后端口 = %q，想要 %q", f.pc.ports, "80,5672,15672")
	}
}
