//go:build windows

package platform

import (
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 端口表的 Windows 实现：iphlpapi 的 GetExtendedTcpTable / GetExtendedUdpTable。
//
// x/sys/windows 没有导出这两个函数，也没有 MIB_TCPROW_OWNER_PID 等结构，
// 这里自己取 proc 并声明结构体。**结构体字段必须与官方定义逐字段对齐**：
// 返回的是「DWORD 数组」形式的内存块，对齐错一位整张表就错位。
//
// DLL 句柄必须懒加载：包级 NewLazySystemDLL 会让 go test 的 PIE 测试二进制
// 在 init 阶段以 -1 退出（fixdoc/2026-12-06-平台包测试二进制异常退出.md）。
//
// 解析逻辑拆到 parseTcpRows / parseUdpRows，用固定字节样本做单测，
// 这样即使本机没有对应端口也能验证解码正确性。

var (
	iphlpapiOnce sync.Once
	procTcpTable *windows.LazyProc
	procUdpTable *windows.LazyProc
)

// portProcs 懒加载两个表查询函数。
func portProcs() (tcp, udp *windows.LazyProc) {
	iphlpapiOnce.Do(func() {
		dll := windows.NewLazySystemDLL("iphlpapi.dll")
		procTcpTable = dll.NewProc("GetExtendedTcpTable")
		procUdpTable = dll.NewProc("GetExtendedUdpTable")
	})
	return procTcpTable, procUdpTable
}

// TCP_TABLE_CLASS / UDP_TABLE_CLASS 取值。
const (
	tcpTableOwnerPIDListener = 3 // TCP_TABLE_OWNER_PID_LISTENER
	tcpTableOwnerPIDAll      = 5 // TCP_TABLE_OWNER_PID_ALL
	udpTableOwnerPID         = 1 // UDP_TABLE_OWNER_PID
)

// mibTCPRowOwnerPID 对应 MIB_TCPROW_OWNER_PID（5 个 DWORD）。
type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

// mibTCP6RowOwnerPID 对应 MIB_TCP6ROW_OWNER_PID。
type mibTCP6RowOwnerPID struct {
	LocalAddr     [16]byte
	LocalScopeID  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeID uint32
	RemotePort    uint32
	State         uint32
	OwningPID     uint32
}

// mibUDPRowOwnerPID 对应 MIB_UDPROW_OWNER_PID。
type mibUDPRowOwnerPID struct {
	LocalAddr uint32
	LocalPort uint32
	OwningPID uint32
}

// mibUDP6RowOwnerPID 对应 MIB_UDP6ROW_OWNER_PID。
type mibUDP6RowOwnerPID struct {
	LocalAddr    [16]byte
	LocalScopeID uint32
	LocalPort    uint32
	OwningPID    uint32
}

// tcpStates 是 MIB_TCP_STATE 的字符串名。
var tcpStates = map[uint32]string{
	1: "CLOSED", 2: "LISTEN", 3: "SYN_SENT", 4: "SYN_RCVD", 5: "ESTABLISHED",
	6: "FIN_WAIT1", 7: "FIN_WAIT2", 8: "CLOSE_WAIT", 9: "CLOSING", 10: "LAST_ACK",
	11: "TIME_WAIT", 12: "DELETE_TCB",
}

// listPorts 枚举 TCP（v4/v6，全部状态）与 UDP（v4/v6）。
func listPorts() ([]PortEntry, error) {
	out := make([]PortEntry, 0, 256)

	tcp4, err := tcpTable(windows.AF_INET, tcpTableOwnerPIDAll)
	if err != nil {
		return nil, err
	}
	out = append(out, parseTCPRows(tcp4, "tcp")...)

	tcp6, err := tcpTable(windows.AF_INET6, tcpTableOwnerPIDAll)
	if err == nil { // v6 不可用（极少）时不影响 v4
		out = append(out, parseTCP6Rows(tcp6)...)
	}

	udp4, err := udpTable(windows.AF_INET)
	if err != nil {
		return nil, err
	}
	out = append(out, parseUDPRows(udp4, "udp")...)

	udp6, err := udpTable(windows.AF_INET6)
	if err == nil {
		out = append(out, parseUDP6Rows(udp6)...)
	}
	return out, nil
}

// tcpTable 取一次 TCP 表原始字节。
func tcpTable(family uint16, class uint32) ([]byte, error) {
	tcp, _ := portProcs()
	return callPortTable(tcp, family, class)
}

// udpTable 取一次 UDP 表原始字节。
func udpTable(family uint16) ([]byte, error) {
	_, udp := portProcs()
	return callPortTable(udp, family, udpTableOwnerPID)
}

// callPortTable 处理两段式调用：先问大小，再按大小取。
func callPortTable(proc *windows.LazyProc, family uint16, class uint32) ([]byte, error) {
	var size uint32
	// 第一次只为拿 size，返回 ERROR_INSUFFICIENT_BUFFER 属正常。
	proc.Call(0, uintptr(unsafe.Pointer(&size)), 1 /* sorted */, uintptr(family), uintptr(class), 0)
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	rc, _, _ := proc.Call(
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)),
		1, uintptr(family), uintptr(class), 0,
	)
	if rc != 0 {
		return nil, wrapErr(ErrPermission, "读取端口表失败（错误码 %d）", rc)
	}
	return buf[:size], nil
}

// parseTCPRows 解析 MIB_TCPTABLE_OWNER_PID：前 4 字节是行数，之后是定长行。
func parseTCPRows(raw []byte, proto string) []PortEntry {
	rowSize := int(unsafe.Sizeof(mibTCPRowOwnerPID{}))
	count, body := tableBody(raw, rowSize)
	out := make([]PortEntry, 0, count)
	for i := 0; i < count; i++ {
		var row mibTCPRowOwnerPID
		copyStruct(&row, body[i*rowSize:])
		out = append(out, PortEntry{
			Proto:  proto,
			Local:  joinHostPort(uint32ToIPv4(row.LocalAddr), row.LocalPort),
			Remote: joinHostPort(uint32ToIPv4(row.RemoteAddr), row.RemotePort),
			State:  tcpStateName(row.State),
			PID:    row.OwningPID,
		})
	}
	return out
}

// parseTCP6Rows 解析 MIB_TCP6TABLE_OWNER_PID。
func parseTCP6Rows(raw []byte) []PortEntry {
	rowSize := int(unsafe.Sizeof(mibTCP6RowOwnerPID{}))
	count, body := tableBody(raw, rowSize)
	out := make([]PortEntry, 0, count)
	for i := 0; i < count; i++ {
		var row mibTCP6RowOwnerPID
		copyStruct(&row, body[i*rowSize:])
		out = append(out, PortEntry{
			Proto:  "tcp6",
			Local:  joinHostPort6(net.IP(row.LocalAddr[:]).String(), row.LocalPort),
			Remote: joinHostPort6(net.IP(row.RemoteAddr[:]).String(), row.RemotePort),
			State:  tcpStateName(row.State),
			PID:    row.OwningPID,
		})
	}
	return out
}

// parseUDPRows 解析 MIB_UDPTABLE_OWNER_PID。
func parseUDPRows(raw []byte, proto string) []PortEntry {
	rowSize := int(unsafe.Sizeof(mibUDPRowOwnerPID{}))
	count, body := tableBody(raw, rowSize)
	out := make([]PortEntry, 0, count)
	for i := 0; i < count; i++ {
		var row mibUDPRowOwnerPID
		copyStruct(&row, body[i*rowSize:])
		out = append(out, PortEntry{
			Proto: proto,
			Local: joinHostPort(uint32ToIPv4(row.LocalAddr), row.LocalPort),
			State: "-",
			PID:   row.OwningPID,
		})
	}
	return out
}

// parseUDP6Rows 解析 MIB_UDP6TABLE_OWNER_PID。
func parseUDP6Rows(raw []byte) []PortEntry {
	rowSize := int(unsafe.Sizeof(mibUDP6RowOwnerPID{}))
	count, body := tableBody(raw, rowSize)
	out := make([]PortEntry, 0, count)
	for i := 0; i < count; i++ {
		var row mibUDP6RowOwnerPID
		copyStruct(&row, body[i*rowSize:])
		out = append(out, PortEntry{
			Proto: "udp6",
			Local: joinHostPort6(net.IP(row.LocalAddr[:]).String(), row.LocalPort),
			State: "-",
			PID:   row.OwningPID,
		})
	}
	return out
}

// tableBody 拆出「行数 + 行数据」，并按实际长度收敛行数（防御截断的缓冲区）。
func tableBody(raw []byte, rowSize int) (int, []byte) {
	if len(raw) < 4 || rowSize <= 0 {
		return 0, nil
	}
	count := int(binary.LittleEndian.Uint32(raw[:4]))
	body := raw[4:]
	if max := len(body) / rowSize; count > max {
		count = max
	}
	return count, body
}

// copyStruct 把一段字节按内存布局拷进结构体。
//
// 用泛型而不是 unsafe.Pointer 传参：长度由 T 自己决定，
// 调用点写成 copyStruct(&row, chunk) 就不会把类型和长度搞错。
func copyStruct[T any](dst *T, src []byte) {
	size := int(unsafe.Sizeof(*dst))
	raw := unsafe.Slice((*byte)(unsafe.Pointer(dst)), size)
	copy(raw, src)
}

// uint32ToIPv4 把 Windows 返回的地址字段转成点分地址。
//
// 字段里存的是**网络序的 4 个字节**（127.0.0.1 = 7F 00 00 01），
// Go 侧按 uint32 读出来是小端解释的结果（0x0100007F），
// 所以要用 LittleEndian 写回这 4 个字节才能还原成 7F 00 00 01。
//
// 写成 BigEndian 不会报错，只会把每个地址显示成反的（192.168.123.179 → 179.123.168.192），
// 由 TestUint32ToIPv4 守。
func uint32ToIPv4(v uint32) string {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], v)
	return net.IP(raw[:]).String()
}

// portOfDword 从 Windows 的端口字段里取端口号。
//
// 端口在 DWORD 的低 16 位、且是网络序：真实端口 7680（0x1E00）在内存里是
// 1E 00，读成 uint32 就是 30。所以必须把两个字节交换回来，
// 直接用 %d 打印会得到 30 这种「看着像端口但全错」的数字。
func portOfDword(v uint32) uint16 {
	low := uint16(v & 0xFFFF)
	return low<<8 | low>>8
}

// joinHostPort 拼 IPv4 的 host:port。
func joinHostPort(host string, port uint32) string {
	return fmt.Sprintf("%s:%d", host, portOfDword(port))
}

// joinHostPort6 拼 IPv6 的 [host]:port。
func joinHostPort6(host string, port uint32) string {
	return fmt.Sprintf("[%s]:%d", host, portOfDword(port))
}

// tcpStateName 把状态码翻成名字，未知返回数字。
func tcpStateName(state uint32) string {
	if name, ok := tcpStates[state]; ok {
		return name
	}
	return fmt.Sprintf("state-%d", state)
}
