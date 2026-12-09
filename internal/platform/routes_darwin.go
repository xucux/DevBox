//go:build darwin

package platform

import (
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
	return parseNetstatRoutes(string(out)), nil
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
