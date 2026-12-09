//go:build windows

package platform

import (
	"encoding/binary"
	"testing"
	"unsafe"
)

// 端口表解析的单测：用固定字节样本验证结构体解码与字节序。
//
// 这条链路最容易错的地方是字节序（地址是大端、端口在 DWORD 低 16 位且是网络序），
// 而真机上很难碰到「恰好能看出错」的端口，所以必须用构造样本测。

// TestPortOfDword 验证端口字节交换。
func TestPortOfDword(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  uint32
		want uint16
	}{
		// 真实端口 7680（0x1E00），内存里是 1E 00，读成 DWORD 是 0x0000001E。
		{"7680", 0x0000001E, 7680},
		// 真实端口 80（0x0050），内存里是 00 50，读成 DWORD 是 0x00005000。
		{"80", 0x00005000, 80},
		// 真实端口 443（0x01BB），内存里是 01 BB，读成 DWORD 是 0x0000BB01。
		{"443", 0x0000BB01, 443},
		{"0", 0, 0},
		{"65535", 0x0000FFFF, 65535},
	} {
		if got := portOfDword(tc.raw); got != tc.want {
			t.Fatalf("%s: portOfDword(0x%08X) = %d，期望 %d", tc.name, tc.raw, got, tc.want)
		}
	}
}

// TestUint32ToIPv4 验证地址解码。
func TestUint32ToIPv4(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  uint32
		want string
	}{
		// 127.0.0.1 的网络序字节 7F 00 00 01 按小端读成 uint32 是 0x0100007F。
		{"loopback", 0x0100007F, "127.0.0.1"},
		{"any", 0, "0.0.0.0"},
		// 192.168.1.1 → C0 A8 01 01 → 小端 0x0101A8C0
		{"lan", 0x0101A8C0, "192.168.1.1"},
	} {
		if got := uint32ToIPv4(tc.raw); got != tc.want {
			t.Fatalf("%s: uint32ToIPv4(0x%08X) = %q，期望 %q", tc.name, tc.raw, got, tc.want)
		}
	}
}

// TestParseTCPRows 用构造的 MIB_TCPTABLE_OWNER_PID 字节验证解码。
func TestParseTCPRows(t *testing.T) {
	rowSize := int(unsafe.Sizeof(mibTCPRowOwnerPID{}))

	// 两行：0.0.0.0:7680 LISTEN pid=1234；127.0.0.1:5000 ESTABLISHED pid=5678
	raw := make([]byte, 4+2*rowSize)
	binary.LittleEndian.PutUint32(raw[:4], 2)

	put := func(index int, row mibTCPRowOwnerPID) {
		offset := 4 + index*rowSize
		slice := unsafe.Slice((*byte)(unsafe.Pointer(&row)), rowSize)
		copy(raw[offset:], slice)
	}
	// 端口字段按「内存里的样子」写：7680 的字节是 1E 00，读成 DWORD 是 0x1E。
	put(0, mibTCPRowOwnerPID{
		State:     2, // LISTEN
		LocalAddr: 0,
		LocalPort: 0x1E,
		OwningPID: 1234,
	})
	put(1, mibTCPRowOwnerPID{
		State:      5, // ESTABLISHED
		LocalAddr:  0x0100007F,
		LocalPort:  0x8813, // 5000 → 0x1388 → 小端 0x8813
		RemoteAddr: 0x0100007F,
		RemotePort: 0x9C40, // 40000 → 0x9C40 → 小端 0x409C... 用 0x409C 反推
		OwningPID:  5678,
	})

	rows := parseTCPRows(raw, "tcp")
	if len(rows) != 2 {
		t.Fatalf("应解析出 2 行，得到 %d", len(rows))
	}
	if rows[0].Local != "0.0.0.0:7680" {
		t.Fatalf("第 1 行本地地址应为 0.0.0.0:7680，得到 %q", rows[0].Local)
	}
	if rows[0].State != "LISTEN" || rows[0].PID != 1234 {
		t.Fatalf("第 1 行状态/PID 不对: %s %d", rows[0].State, rows[0].PID)
	}
	if rows[1].Local != "127.0.0.1:5000" {
		t.Fatalf("第 2 行本地地址应为 127.0.0.1:5000，得到 %q", rows[1].Local)
	}
	if rows[1].State != "ESTABLISHED" || rows[1].PID != 5678 {
		t.Fatalf("第 2 行状态/PID 不对: %s %d", rows[1].State, rows[1].PID)
	}
}

// TestTableBodyTruncated 验证被截断的缓冲区不会越界。
func TestTableBodyTruncated(t *testing.T) {
	rowSize := int(unsafe.Sizeof(mibUDPRowOwnerPID{}))
	raw := make([]byte, 4+rowSize/2) // 只够半行
	binary.LittleEndian.PutUint32(raw[:4], 99)

	count, body := tableBody(raw, rowSize)
	if count != 0 {
		t.Fatalf("半行数据应解析出 0 行，得到 %d", count)
	}
	if len(body) != rowSize/2 {
		t.Fatalf("body 长度应保持原样，得到 %d", len(body))
	}
}
