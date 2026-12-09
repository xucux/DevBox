package process

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// 进程表的纯逻辑部分：CPU 占用率换算、过滤、排序。
//
// 全部是无副作用函数，便于单测——进程列表本身依赖真机状态，
// 只有这些计算能稳定断言。

// numCPU 单独包一层，测试里可以替换成固定值。
var numCPU = runtime.NumCPU

// sample 是一次进程快照，外加采样时刻。
type sample struct {
	At   time.Time
	Procs []platform.Process
}

// cpuUsage 用两次快照的差值算占用率（0..1，可超过 1 表示多核）。
//
// 第一次刷新没有前一次样本，返回 nil（界面显示「—」）。
// 逻辑核数取 runtime.NumCPU()：8 核机器上一个进程跑满单核是 12.5%。
func cpuUsage(prev, cur sample) map[uint32]float64 {
	if prev.At.IsZero() || len(prev.Procs) == 0 {
		return nil
	}
	elapsed := cur.At.Sub(prev.At).Seconds()
	if elapsed <= 0 {
		return nil
	}

	before := make(map[uint32]time.Duration, len(prev.Procs))
	for _, p := range prev.Procs {
		before[p.PID] = p.CPUTime
	}

	out := make(map[uint32]float64, len(cur.Procs))
	cores := float64(numCPU())
	for _, p := range cur.Procs {
		prevCPU, ok := before[p.PID]
		if !ok {
			// 新出现的进程：没有基线，这一轮不给数值，避免把「累计 CPU」
			// 当成「刚跑满」显示成 100%。
			continue
		}
		delta := p.CPUTime - prevCPU
		if delta < 0 { // 时间回绕/进程重启，忽略
			continue
		}
		out[p.PID] = delta.Seconds() / elapsed / cores
	}
	return out
}

// filterProcs 按查询串过滤：名称、PID、路径任一命中即可（忽略大小写）。
func filterProcs(procs []platform.Process, query string) []platform.Process {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return procs
	}
	out := make([]platform.Process, 0, len(procs))
	for _, p := range procs {
		if strings.Contains(strings.ToLower(p.Name), q) ||
			strings.Contains(strings.ToLower(p.Path), q) ||
			strings.Contains(fmt.Sprintf("%d", p.PID), q) {
			out = append(out, p)
		}
	}
	return out
}

// sortColumn 是进程表的列索引，与 view.go 里的 columns 顺序一一对应。
const (
	colPID = iota
	colName
	colCPU
	colMemory
	colStarted
	colPath
)

// sortProcs 按列排序。cpu 为 nil（首次刷新）时该列按 PID 兜底，避免「排序了但没变化」。
func sortProcs(procs []platform.Process, cpu map[uint32]float64, column int, desc bool) {
	if column < 0 {
		return
	}
	less := func(i, j int) bool { return procs[i].PID < procs[j].PID }
	switch column {
	case colName:
		less = func(i, j int) bool {
			return strings.ToLower(procs[i].Name) < strings.ToLower(procs[j].Name)
		}
	case colCPU:
		less = func(i, j int) bool { return cpu[procs[i].PID] < cpu[procs[j].PID] }
	case colMemory:
		less = func(i, j int) bool { return procs[i].Memory < procs[j].Memory }
	case colStarted:
		less = func(i, j int) bool { return procs[i].StartedAt.Before(procs[j].StartedAt) }
	case colPath:
		less = func(i, j int) bool {
			return strings.ToLower(procs[i].Path) < strings.ToLower(procs[j].Path)
		}
	}
	sort.SliceStable(procs, func(i, j int) bool {
		if desc {
			return less(j, i)
		}
		return less(i, j)
	})
}
