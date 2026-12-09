//go:build windows

package platform

import (
	"fmt"
	"net"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IPv4 路由表的 Windows 实现（只读，本期不做增删）。
//
// GetIpForwardTable2 在 x/sys/windows 里已导出，但网卡「索引 → 友好名」
// 需要另外调 GetAdaptersAddresses 建映射。

// listRoutes 枚举 IPv4 路由。
func listRoutes() ([]RouteEntry, error) {
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_INET, &table); err != nil {
		return nil, wrapErr(ErrPermission, "读取路由表失败: %v", err)
	}
	if table == nil {
		return nil, nil
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))

	names := adapterNames()
	rows := table.Rows()
	out := make([]RouteEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, RouteEntry{
			Destination: ipv4Of(row.DestinationPrefix.Prefix),
			PrefixLen:   int(row.DestinationPrefix.PrefixLength),
			Gateway:     ipv4Of(row.NextHop),
			Interface:   adapterName(names, row.InterfaceIndex),
			Metric:      int(row.Metric),
			Proto:       routeProto(row.Origin),
		})
	}
	return out, nil
}

// ipv4Of 从 sockaddr 联合体里取出 IPv4 地址。
//
// RawSockaddrInet 是 IPv4/IPv6 的联合体：前 2 字节是 family、2 字节端口，
// 之后是地址。IPv4 时地址只有 4 字节，必须按 RawSockaddrInet4 解释，
// 直接读 Data 会把后面的填充也读进来。
func ipv4Of(addr windows.RawSockaddrInet) string {
	if addr.Family == 0 {
		return "0.0.0.0"
	}
	v4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(&addr))
	return net.IP(v4.Addr[:]).String()
}

// adapterNames 建「接口索引 → 友好名」映射。
//
// 友好名（"以太网"、"WLAN"）比索引可读得多；GetAdaptersAddresses 失败时
// 调用方回落成索引字符串，不影响路由条目本身。
func adapterNames() map[uint32]string {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	var size uint32
	// 第一次调用只为拿所需缓冲区大小，返回 ERROR_BUFFER_OVERFLOW 属正常。
	_ = windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, nil, &size)
	if size == 0 {
		return nil
	}
	buf := make([]byte, size)
	first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
	if err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, first, &size); err != nil {
		return nil
	}

	names := make(map[uint32]string, 8)
	for cur := first; cur != nil; cur = cur.Next {
		name := windows.UTF16PtrToString(cur.FriendlyName)
		if name == "" {
			name = windows.UTF16PtrToString(cur.Description)
		}
		names[cur.IfIndex] = name
	}
	return names
}

// adapterName 查接口名，查不到时回落成索引字符串。
func adapterName(names map[uint32]string, index uint32) string {
	if name, ok := names[index]; ok && name != "" {
		return name
	}
	return strconv.FormatUint(uint64(index), 10)
}

// routeProto 把 NL_ROUTE_ORIGIN 翻成可读来源。
func routeProto(origin uint32) string {
	switch origin {
	case windows.NlroManual:
		return "manual"
	case windows.NlroDHCP:
		return "dhcp"
	case windows.NlroRouterAdvertisement:
		return "ra"
	}
	return fmt.Sprintf("origin-%d", origin)
}
