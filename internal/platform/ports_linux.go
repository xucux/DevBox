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
	"sync"
)

// 端口表的非 Windows 实现：解析 /proc/net/{tcp,tcp6,udp,udp6}。
//
// 与 /proc/net/route 不同，这里的地址与端口都是**大端**十六进制
// （"0100007F:1F90" = 127.0.0.1:8080），两处解析不能复用。
//
// PID 不在端口表里，只有 socket inode；要靠扫 /proc/<pid>/fd 的
// "socket:[inode]" 链接反查，见 socketOwners。

// socketScanWorkers 限制扫 fd 的并发数，理由同 filelock_linux.go。
const socketScanWorkers = 8

// tcpStateNames 是 /proc/net/tcp 里 st 字段（十六进制）的名字。
//
// 值来自 include/net/tcp_states.h。
var tcpStateNames = map[string]string{
	"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1",
	"05": "FIN_WAIT2", "06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT",
	"09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING",
}

// portSources 是四张表的路径与协议名。
var portSources = []struct {
	Path  string
	Proto string
	UDP   bool
}{
	{"/proc/net/tcp", "tcp", false},
	{"/proc/net/tcp6", "tcp6", false},
	{"/proc/net/udp", "udp", true},
	{"/proc/net/udp6", "udp6", true},
}

// listPorts 依次读四张表，再统一按 inode 反查属主进程。
func listPorts() ([]PortEntry, error) {
	var (
		out     []PortEntry
		wanted  = make(map[uint64]bool, 256)
		lastErr error
		read    int
	)
	for _, src := range portSources {
		entries, err := readPortFile(src.Path, src.Proto, src.UDP)
		if err != nil {
			lastErr = err
			continue
		}
		read++
		for _, e := range entries {
			if e.inode != 0 {
				wanted[e.inode] = true
			}
		}
		out = append(out, entries...)
	}
	if read == 0 {
		return nil, wrapErr(ErrUnsupported, "读取 /proc/net 端口表失败: %v", lastErr)
	}
	if len(wanted) == 0 {
		return out, nil
	}

	owners := socketOwners(wanted)
	for i := range out {
		out[i].PID = owners[out[i].inode]
	}
	return out, nil
}

// readPortFile 解析一张端口表。
func readPortFile(path, proto string, udp bool) ([]PortEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var out []PortEntry
	scanner := bufio.NewScanner(file)
	first := true
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if first { // 表头
			first = false
			continue
		}
		if entry, ok := parsePortLine(line, proto, udp); ok {
			out = append(out, entry)
		}
	}
	return out, scanner.Err()
}

// parsePortLine 解析 /proc/net/tcp 的一行。
//
// 字段：sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid timeout inode
// inode 是第 10 个字段（下标 9）。
func parsePortLine(line, proto string, udp bool) (PortEntry, bool) {
	fields := strings.Fields(line)
	if len(fields) < 10 {
		return PortEntry{}, false
	}
	local, ok := parseProcAddr(fields[1], proto)
	if !ok {
		return PortEntry{}, false
	}
	entry := PortEntry{Proto: proto, Local: local, State: "-"}
	if inode, err := strconv.ParseUint(fields[9], 10, 64); err == nil {
		entry.inode = inode
	}
	if !udp {
		if remote, ok := parseProcAddr(fields[2], proto); ok {
			entry.Remote = remote
		}
		entry.State = tcpStateNames[strings.ToUpper(fields[3])]
		if entry.State == "" {
			entry.State = "state-" + fields[3]
		}
	}
	return entry, true
}

// parseProcAddr 解析 "0100007F:1F90" 或 IPv6 的 32 位十六进制形式。
func parseProcAddr(field, proto string) (string, bool) {
	parts := strings.SplitN(field, ":", 2)
	if len(parts) != 2 {
		return "", false
	}
	hexAddr, hexPort := parts[0], parts[1]
	portValue, err := strconv.ParseUint(hexPort, 16, 32)
	if err != nil {
		return "", false
	}
	raw, err := hexToBytes(hexAddr)
	if err != nil {
		return "", false
	}

	ip := net.IP(raw)
	if strings.HasSuffix(proto, "6") {
		if len(raw) != 16 {
			return "", false
		}
		// /proc 里的 IPv6 是 4 个 32 位字、每个字按主机字节序存放，
		// 与标准 16 字节顺序不同，必须逐字翻转。
		return fmt.Sprintf("[%s]:%d", ip.String(), portValue), true
	}
	if len(raw) != 4 {
		return "", false
	}
	return fmt.Sprintf("%s:%d", ip.String(), portValue), true
}

// hexToBytes 把十六进制串解成字节；IPv6 的每个 32 位字要按小端重排。
func hexToBytes(hex string) ([]byte, error) {
	if len(hex)%8 != 0 {
		return nil, fmt.Errorf("地址长度不是 4 字节的整数倍: %s", hex)
	}
	out := make([]byte, 0, len(hex)/2)
	for i := 0; i < len(hex); i += 8 {
		word, err := strconv.ParseUint(hex[i:i+8], 16, 32)
		if err != nil {
			return nil, err
		}
		var raw [4]byte
		binary.LittleEndian.PutUint32(raw[:], uint32(word))
		out = append(out, raw[:]...)
	}
	return out, nil
}

// socketOwners 建「socket inode → PID」映射。
//
// 只关心 wanted 里的 inode（端口表里出现过的）；同一 inode 被多个进程
// 共享（fork 后子进程继承）时取第一个，够用。
func socketOwners(wanted map[uint64]bool) map[uint64]uint32 {
	owners := make(map[uint64]uint32, len(wanted))
	var mu sync.Mutex

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return owners
	}
	pids := make([]uint32, 0, len(entries))
	for _, entry := range entries {
		if pid, err := strconv.ParseUint(entry.Name(), 10, 32); err == nil && entry.IsDir() {
			pids = append(pids, uint32(pid))
		}
	}

	jobs := make(chan uint32)
	var wg sync.WaitGroup
	for i := 0; i < socketScanWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for pid := range jobs {
				dir := "/proc/" + strconv.FormatUint(uint64(pid), 10) + "/fd"
				fds, err := os.ReadDir(dir)
				if err != nil {
					continue
				}
				for _, fd := range fds {
					target, err := os.Readlink(dir + "/" + fd.Name())
					if err != nil || !strings.HasPrefix(target, "socket:[") {
						continue
					}
					inode, err := strconv.ParseUint(strings.TrimSuffix(target[len("socket:["):], "]"), 10, 64)
					if err != nil || !wanted[inode] {
						continue
					}
					mu.Lock()
					if _, seen := owners[inode]; !seen {
						owners[inode] = pid
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, pid := range pids {
		jobs <- pid
	}
	close(jobs)
	wg.Wait()
	return owners
}
