//go:build !windows

package platform

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// IPv4 路由表的非 Windows 实现：解析 /proc/net/route，增删走 ip 命令。
//
// 该文件的地址是**小端**的 32 位整数（例如 0100007F = 127.0.0.1），
// 这一点和端口表里的大端不同，两处解析必须分开写，别想着复用。

// listRoutes 枚举 IPv4 路由。
func listRoutes() ([]RouteEntry, error) {
	file, err := os.Open("/proc/net/route")
	if err != nil {
		return nil, wrapErr(ErrUnsupported, "读取 /proc/net/route 失败: %v", err)
	}
	defer file.Close()

	indexes := interfaceIndexByName()
	var out []RouteEntry
	scanner := bufio.NewScanner(file)
	first := true
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if first { // 表头
			first = false
			continue
		}
		if entry, ok := parseRouteLine(line); ok {
			if indexes != nil {
				entry.InterfaceIndex = indexes[entry.Interface]
			}
			out = append(out, entry)
		}
	}
	if err := scanner.Err(); err != nil {
		return out, fmt.Errorf("解析 /proc/net/route 失败: %w", err)
	}
	return out, nil
}

// parseRouteLine 解析一行 /proc/net/route。
//
// 字段：Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT
func parseRouteLine(line string) (RouteEntry, bool) {
	fields := strings.Fields(line)
	if len(fields) < 8 {
		return RouteEntry{}, false
	}
	dest, ok1 := leIPv4(fields[1])
	gateway, ok2 := leIPv4(fields[2])
	mask, ok3 := leIPv4(fields[7])
	flags, err1 := strconv.ParseUint(fields[3], 16, 32)
	metric, err2 := strconv.Atoi(fields[6])
	if !ok1 || !ok2 || !ok3 || err1 != nil || err2 != nil {
		return RouteEntry{}, false
	}
	return RouteEntry{
		Destination: dest,
		PrefixLen:   maskBits(net.ParseIP(mask)),
		Gateway:     gateway,
		Interface:   fields[0],
		Metric:      metric,
		Proto:       routeFlags(uint32(flags)),
	}, true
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
	args := linuxAddRouteArgs(dest.String(), spec.PrefixLen, gateway.String(), iface.Name, spec.Metric)
	if out, err := runRouteCmd("ip", args...); err != nil {
		return routeCmdErr("添加路由失败", out, err)
	}
	return nil
}

// deleteRoute 删除一条 IPv4 路由。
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
	if ifaceName == "" {
		return fmt.Errorf("删除路由失败: 缺少接口")
	}
	args := linuxDelRouteArgs(entry.Destination, entry.PrefixLen, entry.Gateway, ifaceName, entry.Metric)
	if out, err := runRouteCmd("ip", args...); err != nil {
		return routeCmdErr("删除路由失败", out, err)
	}
	return nil
}

// linuxAddRouteArgs 拼 `ip route add` 参数（直连路由 omit via）。
func linuxAddRouteArgs(dest string, prefix int, gateway, iface string, metric int) []string {
	args := []string{"route", "add", fmt.Sprintf("%s/%d", dest, prefix)}
	if gateway != "" && gateway != "0.0.0.0" {
		args = append(args, "via", gateway)
	}
	args = append(args, "dev", iface)
	if metric > 0 {
		args = append(args, "metric", strconv.Itoa(metric))
	}
	return args
}

// linuxDelRouteArgs 拼 `ip route del` 参数。
func linuxDelRouteArgs(dest string, prefix int, gateway, iface string, metric int) []string {
	args := []string{"route", "del", fmt.Sprintf("%s/%d", dest, prefix)}
	if gateway != "" && gateway != "0.0.0.0" {
		args = append(args, "via", gateway)
	}
	args = append(args, "dev", iface)
	if metric > 0 {
		args = append(args, "metric", strconv.Itoa(metric))
	}
	return args
}

// leIPv4 把小端十六进制地址转成点分字符串。
func leIPv4(hex string) (string, bool) {
	value, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return "", false
	}
	var raw [4]byte
	// /proc/net/route 的数值在 x86 上按主机字节序（小端）存放，
	// 用 LittleEndian 解出后就是网络序的字节数组。
	binary.LittleEndian.PutUint32(raw[:], uint32(value))
	return net.IP(raw[:]).String(), true
}

// maskBits 把子网掩码数成前缀长度（255.255.255.0 → 24）。
func maskBits(mask net.IP) int {
	bits := 0
	for _, b := range mask.To4() {
		for b != 0 {
			bits += int(b & 1)
			b >>= 1
		}
	}
	return bits
}

// routeFlags 按 RTF_UP / RTF_GATEWAY 粗分来源。
//
// /proc/net/route 没有「谁加的路由」这一信息，只能给「直连 / 经网关」这种
// 有意义的区分，不假装能分出 dhcp 与 manual。
func routeFlags(flags uint32) string {
	const (
		rtfUp      = 0x0001
		rtfGateway = 0x0002
	)
	switch {
	case flags&rtfGateway != 0:
		return "gateway"
	case flags&rtfUp != 0:
		return "direct"
	}
	return "-"
}
