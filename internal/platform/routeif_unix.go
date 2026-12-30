//go:build !windows

package platform

import (
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strings"
)

// listRouteInterfaces 枚举可用作路由出口的网卡（Linux / macOS 共用）。
//
// 直接用标准库 net.Interfaces：Linux 的索引就是内核 ifindex，
// macOS 的索引也对应 netstat / route 使用的接口名，不需要额外的系统调用。
func listRouteInterfaces() ([]RouteInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("枚举网卡失败: %w", err)
	}
	out := make([]RouteInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		out = append(out, RouteInterface{Index: iface.Index, Name: iface.Name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out, nil
}

// interfaceIndexByName 建「网卡名 → 索引」映射，供 /proc/net/route 与 netstat 解析后回填。
func interfaceIndexByName() map[string]int {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	names := make(map[string]int, len(ifaces))
	for _, iface := range ifaces {
		names[iface.Name] = iface.Index
	}
	return names
}

// runRouteCmd 执行系统路由命令并合并输出（错误信息常写在 stdout 或 stderr 任一）。
func runRouteCmd(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	HideConsole(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// routeCmdErr 把 ip / route 的输出映射成平台错误类型。
func routeCmdErr(prefix, out string, err error) error {
	lower := strings.ToLower(out)
	switch {
	case strings.Contains(lower, "operation not permitted"),
		strings.Contains(lower, "permission denied"),
		strings.Contains(lower, "must be root"),
		strings.Contains(lower, "requires root"):
		return wrapErr(ErrPermission, "%s: 需要 root 权限", prefix)
	case strings.Contains(lower, "file exists"):
		return wrapErr(ErrExists, "%s: 路由已存在", prefix)
	case strings.Contains(lower, "cannot find device"),
		strings.Contains(lower, "no such process"),
		strings.Contains(lower, "no such device"),
		strings.Contains(lower, "not in table"):
		return wrapErr(ErrNotFound, "%s: 路由或接口不存在", prefix)
	}
	if out != "" {
		return fmt.Errorf("%s: %s", prefix, out)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}
