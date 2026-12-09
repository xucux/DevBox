package process

import (
	"fmt"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// procRows 是 ui.Table 的数据源。
//
// 用指针持有「行切片 + CPU 表」，因为 ui.Table 每帧对可见行调 Cell，
// 让它自己从 model 读，避免每帧重建一份 [][]string。
type procRows struct {
	rows *[]platform.Process
	cpu  map[uint32]float64
}

// Len 返回行数。
func (p *procRows) Len() int {
	if p.rows == nil {
		return 0
	}
	return len(*p.rows)
}

// Cell 返回第 row 行第 col 列的文本。列顺序与 view.go 的 columns 一致。
func (p *procRows) Cell(row, col int) string {
	if p.rows == nil || row < 0 || row >= len(*p.rows) {
		return ""
	}
	proc := (*p.rows)[row]
	switch col {
	case colPID:
		return fmt.Sprintf("%d", proc.PID)
	case colName:
		return proc.Name
	case colCPU:
		if p.cpu == nil {
			// 首次刷新没有基线：显示占位符而不是 0%，
			// 否则「全 0%」会被误读成「都没在跑」。
			return "—"
		}
		usage, ok := p.cpu[proc.PID]
		if !ok {
			return "—"
		}
		return fmt.Sprintf("%.1f%%", usage*100)
	case colMemory:
		if proc.Memory == 0 {
			return "—"
		}
		return formatBytes(proc.Memory)
	case colStarted:
		if proc.StartedAt.IsZero() {
			return "—"
		}
		return proc.StartedAt.Format("2006-01-02 15:04")
	case colPath:
		if proc.Path == "" {
			return "—"
		}
		return proc.Path
	}
	return ""
}

// formatBytes 把字节数转成人类可读（B / KB / MB / GB）。
//
// 1024 进制而不是 1000：进程内存的惯例单位是 MiB，
// 与任务管理器显示的量级一致才不容易被当成「数字不对」。
func formatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	units := []string{"KB", "MB", "GB", "TB"}
	for _, name := range units {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, name)
		}
	}
	return fmt.Sprintf("%.1f PB", value/unit)
}

// ageOf 把时间差转成「3 分钟前」这类相对描述。
func ageOf(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时", int(d.Hours()))
	}
	return fmt.Sprintf("%d 天", int(d.Hours()/24))
}
