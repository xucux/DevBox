//go:build darwin

package platform

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// IPv4 路由表的 macOS 实现：解析 `netstat -rn -f inet`。
//
// 与 Linux 的 /proc/net/route 完全不同：那边是一张定长的十六进制表，
// 这边是**给人看的表格**，所以全部靠字符串解析，且必须容忍：
//   - 目的地址缩写（127 表示 127.0.0.0/8，192.168.1 表示 /24）；
//   - 网关列可能是 link#4（直连）或 MAC 地址（邻居缓存条目）；
//   - 多出来的 Expire 列（只有部分行有）。
//
// netstat 不给 metric，Metric 恒为 0（界面按 0 显示，不要伪造顺序）。

// listRoutes 枚举 IPv4 路由。
func listRoutes() ([]RouteEntry, error) {
	cmd := exec.Command("/usr/sbin/netstat", "-rn", "-f", "inet")
	HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, wrapErr(ErrUnsupported, "执行 netstat 失败: %v", err)
	}
	entries := parseNetstatRoutes(string(out))
	if indexes := interfaceIndexByName(); indexes != nil {
		for i := range entries {
			entries[i].InterfaceIndex = indexes[entries[i].Interface]
		}
	}
	return entries, nil
}

// addRoute 新增一条 IPv4 路由（非持久，重启后失效）。
func addRoute(spec RouteSpec) error {
	dest, gateway, err := validateRouteSpec(spec)
	if err != nil {
		return fmt.Errorf("添加路由失败: %w", err)
	}
	if os.Geteuid() != 0 {
		return wrapErr(ErrPermission, "添加路由失败: 需要 root 权限")
	}
	iface, err := net.InterfaceByIndex(spec.InterfaceIndex)
	if err != nil {
		return fmt.Errorf("添加路由失败: 找不到接口 %d", spec.InterfaceIndex)
	}
	args := darwinRouteArgs("add", dest.String(), spec.PrefixLen, gateway.String(), iface.Name)
	if out, err := runRouteCmd("/sbin/route", args...); err != nil {
		return routeCmdErr("添加路由失败", out, err)
	}
	return nil
}

// deleteRoute 删除一条 IPv4 路由。macOS 的 netstat 不提供跃点，metric 不参与匹配。
func deleteRoute(entry RouteEntry) error {
	if os.Geteuid() != 0 {
		return wrapErr(ErrPermission, "删除路由失败: 需要 root 权限")
	}
	if _, ok := parseIPv4(entry.Destination); !ok {
		return fmt.Errorf("删除路由失败: 目的网络格式不正确: %q", entry.Destination)
	}
	if entry.PrefixLen < 0 || entry.PrefixLen > 32 {
		return fmt.Errorf("删除路由失败: 前缀长度超出范围: %d", entry.PrefixLen)
	}
	if _, ok := parseIPv4(entry.Gateway); !ok {
		return fmt.Errorf("删除路由失败: 网关格式不正确: %q", entry.Gateway)
	}
	ifaceName := entry.Interface
	if entry.InterfaceIndex > 0 {
		if iface, err := net.InterfaceByIndex(entry.InterfaceIndex); err == nil {
			ifaceName = iface.Name
		}
	}
	args := darwinRouteArgs("delete", entry.Destination, entry.PrefixLen, entry.Gateway, ifaceName)
	if out, err := runRouteCmd("/sbin/route", args...); err != nil {
		return routeCmdErr("删除路由失败", out, err)
	}
	return nil
}

// darwinRouteArgs 拼 `route -n <add|delete> -net dest/prefix <gw|-interface iface>`。
func darwinRouteArgs(action, dest string, prefix int, gateway, iface string) []string {
	args := []string{"-n", action, "-net", fmt.Sprintf("%s/%d", dest, prefix)}
	if gateway != "" && gateway != "0.0.0.0" {
		args = append(args, gateway)
	} else {
		args = append(args, "-interface", iface)
	}
	return args
}

// parseNetstatRoutes 解析 netstat -rn 的正文，跳过标题与表头。
func parseNetstatRoutes(raw string) []RouteEntry {
	var out []RouteEntry
	for _, line := range strings.Split(raw, "\n") {
		if entry, ok := parseNetstatRoute(line); ok {
			out = append(out, entry)
		}
	}
	return out
}

// parseNetstatRoute 解析一行 `Destination Gateway Flags Netif [Expire]`。
func parseNetstatRoute(line string) (RouteEntry, bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 {
		return RouteEntry{}, false
	}
	switch fields[0] {
	case "Routing", "Destination", "Internet:", "Internet6:":
		return RouteEntry{}, false
	}
	prefix, dest, ok := routeDestinationPrefix(fields[0])
	if !ok {
		return RouteEntry{}, false
	}
	// 网关列不能直接看「像不像 IP」：环回路由写的是 127.0.0.1（本机地址），
	// 邻居缓存条目写的是 MAC，都可能被误判。真正的判据是 flags 里的 G（gateway）。
	flags := fields[2]
	gateway := "0.0.0.0"
	proto := "direct"
	if strings.Contains(flags, "G") {
		gateway = fields[1]
		proto = "gateway"
	}
	return RouteEntry{
		Destination: dest,
		PrefixLen:   prefix,
		Gateway:     gateway,
		Interface:   fields[3],
		Metric:      0,
		Proto:       proto,
	}, true
}

// routeDestinationPrefix 把 netstat 的目的地址还原成「完整地址 + 前缀长度」。
//
// 规则来自 netstat 的缩写习惯：省略的尾部八位组按 0 补齐，
// 前缀长度等于写出来的八位组数 × 8；显式写了 /N 就以 N 为准（N 位仍要补零）。
func routeDestinationPrefix(value string) (prefix int, dest string, ok bool) {
	if value == "default" {
		return 0, "0.0.0.0", true
	}
	addr, mask := value, ""
	if idx := strings.IndexByte(value, '/'); idx >= 0 {
		addr, mask = value[:idx], value[idx+1:]
	}
	octets := strings.Split(addr, ".")
	if len(octets) < 1 || len(octets) > 4 {
		return 0, "", false
	}
	for _, octet := range octets {
		if _, err := strconv.Atoi(octet); err != nil {
			return 0, "", false
		}
	}
	prefix = len(octets) * 8
	if mask != "" {
		bits, err := strconv.Atoi(mask)
		if err != nil || bits < 0 || bits > 32 {
			return 0, "", false
		}
		prefix = bits
	}
	for len(octets) < 4 {
		octets = append(octets, "0")
	}
	return prefix, strings.Join(octets, "."), true
}
