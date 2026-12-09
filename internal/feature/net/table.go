package net

import (
	"fmt"
	"strconv"

	"github.com/xucux/devbox/internal/platform"
)

// 两个表格的数据源。ui.Table 每帧只对可见行调 Cell，
// 所以这里从 model 直接读，不预先铺 [][]string。

// portSource 是端口表的数据源。
type portSource struct {
	rows []portRow
}

// Len 返回行数。
func (s *portSource) Len() int { return len(s.rows) }

// Cell 返回单元格文本。
func (s *portSource) Cell(row, col int) string {
	if row < 0 || row >= len(s.rows) {
		return ""
	}
	r := s.rows[row]
	switch col {
	case 0:
		return r.Proto
	case 1:
		return r.Local
	case 2:
		if r.Remote == "" {
			return "—"
		}
		return r.Remote
	case 3:
		return r.State
	case 4:
		if r.PID == 0 {
			// 系统保留端口没有属主：显示占位符而不是 0，
			// 免得用户以为「PID 0 的进程」占着端口。
			return "—"
		}
		return strconv.FormatUint(uint64(r.PID), 10)
	case 5:
		if r.ProcName == "" {
			if r.PID == 0 {
				return "—"
			}
			return "?"
		}
		return r.ProcName
	}
	return ""
}

// routeSource 是路由表的数据源。
type routeSource struct {
	rows *[]platform.RouteEntry
}

// Len 返回行数。
func (s *routeSource) Len() int {
	if s.rows == nil {
		return 0
	}
	return len(*s.rows)
}

// Cell 返回单元格文本。
func (s *routeSource) Cell(row, col int) string {
	if s.rows == nil || row < 0 || row >= len(*s.rows) {
		return ""
	}
	r := (*s.rows)[row]
	switch col {
	case 0:
		return r.Destination
	case 1:
		return maskOf(r.PrefixLen)
	case 2:
		return r.Gateway
	case 3:
		return r.Interface
	case 4:
		return fmt.Sprintf("%d", r.Metric)
	case 5:
		return r.Proto
	}
	return ""
}
