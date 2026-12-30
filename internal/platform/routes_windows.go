//go:build windows

package platform

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IPv4 路由表的 Windows 实现：查询 + 增删。
//
// 列表走 GetIpForwardTable2；增删走 CreateIpForwardEntry2 / DeleteIpForwardEntry2。
// 后两个函数 x/sys/windows 没有导出，按 ports_windows.go 的惯例用
// NewLazySystemDLL 懒加载（包级初始化会让 PIE 测试二进制在 init 阶段异常退出）。
//
// 新增/删除是管理员操作，非管理员时系统返回 ERROR_ACCESS_DENIED，
// 这里统一映射成 ErrPermission，由界面提示「需要管理员权限」。

// adapterSet 是一次 GetAdaptersAddresses 的结果。
type adapterSet struct {
	names map[uint32]string // 索引 → 友好名（列表用）
	luids map[uint32]uint64 // 索引 → LUID（新增路由用）
	list  []RouteInterface
}

var (
	routeDLLOnce      sync.Once
	procCreateForward *windows.LazyProc
	procDeleteForward *windows.LazyProc
)

// routeProcs 懒加载 Create/DeleteIpForwardEntry2。
func routeProcs() (create, del *windows.LazyProc) {
	routeDLLOnce.Do(func() {
		dll := windows.NewLazySystemDLL("iphlpapi.dll")
		procCreateForward = dll.NewProc("CreateIpForwardEntry2")
		procDeleteForward = dll.NewProc("DeleteIpForwardEntry2")
	})
	return procCreateForward, procDeleteForward
}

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

	set, _ := readAdapters()
	rows := table.Rows()
	out := make([]RouteEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, RouteEntry{
			Destination:    ipv4Of(row.DestinationPrefix.Prefix),
			PrefixLen:      int(row.DestinationPrefix.PrefixLength),
			Gateway:        ipv4Of(row.NextHop),
			Interface:      adapterName(set.names, row.InterfaceIndex),
			InterfaceIndex: int(row.InterfaceIndex),
			Metric:         int(row.Metric),
			Proto:          routeProto(row.Origin),
		})
	}
	return out, nil
}

// listRouteInterfaces 列出可用作路由出口的网卡。
func listRouteInterfaces() ([]RouteInterface, error) {
	set, err := readAdapters()
	if err != nil {
		return nil, fmt.Errorf("枚举网卡失败: %v", err)
	}
	return set.list, nil
}

// addRoute 新增一条 IPv4 路由（立即生效的静态路由）。
func addRoute(spec RouteSpec) error {
	dest, gateway, err := validateRouteSpec(spec)
	if err != nil {
		return fmt.Errorf("添加路由失败: %w", err)
	}
	set, err := readAdapters()
	if err != nil {
		return fmt.Errorf("添加路由失败: 读取网卡失败: %v", err)
	}
	luid, ok := set.luids[uint32(spec.InterfaceIndex)]
	if !ok {
		return fmt.Errorf("添加路由失败: 找不到接口 %d", spec.InterfaceIndex)
	}
	row := routeRowFor(spec, dest, gateway)
	row.InterfaceLuid = luid
	create, _ := routeProcs()
	r0, _, _ := create.Call(uintptr(unsafe.Pointer(&row)))
	if r0 != 0 {
		return routeOpErr("添加路由失败", syscall.Errno(r0))
	}
	return nil
}

// deleteRoute 删除一条 IPv4 路由。
//
// 先把全表读出来按字段找到完整的一行（带 LUID 与准确的前缀结构），
// 再把这一行原样交给 DeleteIpForwardEntry2；比手工拼行更不容易因字段不全失败。
func deleteRoute(entry RouteEntry) error {
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_INET, &table); err != nil {
		return fmt.Errorf("删除路由失败: %v", err)
	}
	if table == nil {
		return wrapErr(ErrNotFound, "删除路由失败: 路由不存在")
	}
	var target windows.MibIpForwardRow2
	found := false
	for _, row := range table.Rows() {
		if matchRouteRow(row, entry) {
			target = row
			found = true
			break
		}
	}
	windows.FreeMibTable(unsafe.Pointer(table))
	if !found {
		return wrapErr(ErrNotFound, "删除路由失败: 路由不存在（可能已被修改或删除）")
	}
	_, del := routeProcs()
	r0, _, _ := del.Call(uintptr(unsafe.Pointer(&target)))
	if r0 != 0 {
		return routeOpErr("删除路由失败", syscall.Errno(r0))
	}
	return nil
}

// matchRouteRow 判断表行是否与界面上的条目一致。
//
// 目的网络/前缀/网关/接口/跃点共同定位；Metric 设成负数可忽略跃点匹配。
func matchRouteRow(row windows.MibIpForwardRow2, entry RouteEntry) bool {
	if ipv4Of(row.DestinationPrefix.Prefix) != entry.Destination ||
		int(row.DestinationPrefix.PrefixLength) != entry.PrefixLen ||
		ipv4Of(row.NextHop) != entry.Gateway {
		return false
	}
	if entry.InterfaceIndex > 0 && int(row.InterfaceIndex) != entry.InterfaceIndex {
		return false
	}
	if entry.Metric >= 0 && int(row.Metric) != entry.Metric {
		return false
	}
	return true
}

// routeRowFor 把参数拼成 MIB_IPFORWARD_ROW2（不含 InterfaceLuid）。
func routeRowFor(spec RouteSpec, dest, gateway net.IP) windows.MibIpForwardRow2 {
	var row windows.MibIpForwardRow2
	row.InterfaceIndex = uint32(spec.InterfaceIndex)
	row.DestinationPrefix.Prefix = ipv4Sockaddr(dest)
	row.DestinationPrefix.PrefixLength = uint8(spec.PrefixLen)
	row.NextHop = ipv4Sockaddr(gateway)
	row.Metric = uint32(spec.Metric)
	row.Protocol = windows.MIB_IPPROTO_NETMGMT
	return row
}

// routeOpErr 把 Win32 错误码翻成平台错误类型。
func routeOpErr(prefix string, errno syscall.Errno) error {
	switch errno {
	case windows.ERROR_ACCESS_DENIED:
		return wrapErr(ErrPermission, "%s: 需要管理员权限", prefix)
	case windows.ERROR_OBJECT_ALREADY_EXISTS:
		return wrapErr(ErrExists, "%s: 路由已存在", prefix)
	case windows.ERROR_NOT_FOUND:
		return wrapErr(ErrNotFound, "%s: 路由不存在", prefix)
	case windows.ERROR_INVALID_PARAMETER:
		return fmt.Errorf("%s: 参数无效（检查目的网络、掩码、网关与接口）", prefix)
	}
	return fmt.Errorf("%s: %v", prefix, errno)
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

// ipv4Sockaddr 把 IPv4 地址填成 RawSockaddrInet 联合体（family=AF_INET、端口 0）。
func ipv4Sockaddr(ip net.IP) windows.RawSockaddrInet {
	var raw windows.RawSockaddrInet
	v4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(&raw))
	v4.Family = windows.AF_INET
	copy(v4.Addr[:], ip.To4())
	return raw
}

// readAdapters 读取网卡信息：友好名、接口索引、LUID 与列表一次拿齐。
func readAdapters() (adapterSet, error) {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	var size uint32
	// 第一次调用只为拿所需缓冲区大小，返回 ERROR_BUFFER_OVERFLOW 属正常。
	_ = windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, nil, &size)
	if size == 0 {
		return adapterSet{}, fmt.Errorf("没有读到网卡信息")
	}
	buf := make([]byte, size)
	first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
	if err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, first, &size); err != nil {
		return adapterSet{}, err
	}

	set := adapterSet{
		names: make(map[uint32]string, 8),
		luids: make(map[uint32]uint64, 8),
	}
	for cur := first; cur != nil; cur = cur.Next {
		name := windows.UTF16PtrToString(cur.FriendlyName)
		if name == "" {
			name = windows.UTF16PtrToString(cur.Description)
		}
		if name == "" {
			name = strconv.FormatUint(uint64(cur.IfIndex), 10)
		}
		set.names[cur.IfIndex] = name
		set.luids[cur.IfIndex] = cur.Luid
		set.list = append(set.list, RouteInterface{Index: int(cur.IfIndex), Name: name})
	}
	sort.Slice(set.list, func(i, j int) bool { return set.list[i].Index < set.list[j].Index })
	return set, nil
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
