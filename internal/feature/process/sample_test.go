package process

import (
	"testing"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// 纯逻辑单测：CPU 换算、过滤、排序、字节格式化。
// 进程枚举本身依赖真机，测试放在 platform 包里。

// withCores 固定逻辑核数，让 CPU 占用率的断言可复现。
func withCores(t *testing.T, n int) {
	t.Helper()
	old := numCPU
	numCPU = func() int { return n }
	t.Cleanup(func() { numCPU = old })
}

func TestCPUUsageNeedsPreviousSample(t *testing.T) {
	withCores(t, 4)
	cur := sample{
		At:    time.Now(),
		Procs: []platform.Process{{PID: 1, CPUTime: time.Second}},
	}
	if usage := cpuUsage(sample{}, cur); usage != nil {
		t.Fatalf("没有上一次样本时应返回 nil，得到 %v", usage)
	}
}

func TestCPUUsageUsesDeltaOverCores(t *testing.T) {
	withCores(t, 4)
	base := time.Now()
	prev := sample{At: base, Procs: []platform.Process{{PID: 42, CPUTime: 0}}}
	// 4 核机器上，2 秒墙钟里跑了 4 秒 CPU = 跑满 4 核 = 100%。
	cur := sample{
		At:    base.Add(2 * time.Second),
		Procs: []platform.Process{{PID: 42, CPUTime: 4 * time.Second}},
	}
	usage := cpuUsage(prev, cur)
	got, ok := usage[42]
	if !ok {
		t.Fatal("应当给出 PID 42 的占用率")
	}
	if diff := got - 0.5; diff > 0.001 || diff < -0.001 {
		t.Fatalf("4 核上 2 秒跑 4 秒 CPU 应为 50%%，得到 %.3f", got)
	}
}

func TestCPUUsageSkipsNewAndRestartedProcesses(t *testing.T) {
	withCores(t, 1)
	base := time.Now()
	prev := sample{At: base, Procs: []platform.Process{{PID: 1, CPUTime: 5 * time.Second}}}
	cur := sample{
		At: base.Add(time.Second),
		Procs: []platform.Process{
			{PID: 1, CPUTime: time.Second}, // 重启后累计时间变小
			{PID: 2, CPUTime: time.Second}, // 新出现
		},
	}
	usage := cpuUsage(prev, cur)
	if _, ok := usage[1]; ok {
		t.Fatal("累计时间回退（进程重启）时不应给出占用率")
	}
	if _, ok := usage[2]; ok {
		t.Fatal("新出现的进程没有基线，不应给出占用率")
	}
}

func TestFilterProcsMatchesNamePIDAndPath(t *testing.T) {
	procs := []platform.Process{
		{PID: 10, Name: "chrome.exe", Path: `C:\Program Files\Chrome\chrome.exe`},
		{PID: 20, Name: "notepad.exe", Path: `C:\Windows\notepad.exe`},
		{PID: 314, Name: "code.exe", Path: `C:\VSCode\code.exe`},
	}

	for _, tc := range []struct {
		query string
		want  int
	}{
		{"", 3},
		{"CHROME", 1},
		{"notepad", 1},
		{"Program Files", 1},
		{"314", 1},
		{"nothing", 0},
	} {
		if got := len(filterProcs(procs, tc.query)); got != tc.want {
			t.Fatalf("查询 %q 应得到 %d 条，实际 %d", tc.query, tc.want, got)
		}
	}
}

func TestSortProcsByMemoryDesc(t *testing.T) {
	procs := []platform.Process{
		{PID: 1, Memory: 100},
		{PID: 2, Memory: 900},
		{PID: 3, Memory: 500},
	}
	sortProcs(procs, nil, colMemory, true)
	if procs[0].PID != 2 || procs[2].PID != 1 {
		t.Fatalf("按内存降序排序结果不对: %v", []uint32{procs[0].PID, procs[1].PID, procs[2].PID})
	}
}

func TestSortProcsByNameIsCaseInsensitive(t *testing.T) {
	procs := []platform.Process{
		{PID: 1, Name: "zeta"},
		{PID: 2, Name: "Alpha"},
		{PID: 3, Name: "beta"},
	}
	sortProcs(procs, nil, colName, false)
	if procs[0].Name != "Alpha" || procs[2].Name != "zeta" {
		t.Fatalf("名称应忽略大小写升序: %s, %s, %s", procs[0].Name, procs[1].Name, procs[2].Name)
	}
}

func TestFormatBytes(t *testing.T) {
	for _, tc := range []struct {
		in   uint64
		want string
	}{
		{512, "512 B"},
		{2048, "2.0 KB"},
		{5 * 1024 * 1024, "5.0 MB"},
		{3 * 1024 * 1024 * 1024, "3.0 GB"},
	} {
		if got := formatBytes(tc.in); got != tc.want {
			t.Fatalf("formatBytes(%d) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

// TestProcRowsCellFirstRefresh 验证首次刷新时 CPU 列显示占位符而不是 0%。
func TestProcRowsCellFirstRefresh(t *testing.T) {
	rows := []platform.Process{{PID: 7, Name: "x.exe", Memory: 1024, Path: `C:\x.exe`}}
	source := &procRows{rows: &rows, cpu: nil}

	if got := source.Cell(0, colCPU); got != "—" {
		t.Fatalf("无 CPU 基线时应显示占位符，得到 %q", got)
	}
	if got := source.Cell(0, colPID); got != "7" {
		t.Fatalf("PID 列应显示 7，得到 %q", got)
	}
	if got := source.Cell(0, colMemory); got != "1.0 KB" {
		t.Fatalf("内存列应显示 1.0 KB，得到 %q", got)
	}
	if got := source.Cell(9, colPID); got != "" {
		t.Fatalf("越界行应返回空串，得到 %q", got)
	}
}
