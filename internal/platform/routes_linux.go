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

// IPv4 路由表的非 Windows 实现：解析 /proc/net/route。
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
