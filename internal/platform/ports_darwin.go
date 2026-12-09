//go:build darwin

package platform

import (
	"os/exec"
	"strconv"
	"strings"
)

// 端口表的 macOS 实现：解析 `lsof -nP -i -F pcnPT` 的机器可读输出。
//
// 为什么是 lsof：macOS 的 netstat 不报属主 PID（要么另外反查、要么留空），
// 而 lsof 直接给 PID + 协议 + 状态。代价是**非 root 只能看到自己进程的 socket**，
// 系统保留端口会以 PID 0 出现，这一点与 Linux 扫 /proc 的覆盖面不同，界面上要说明。

// lsofPortFields 向 lsof 索取的字段：pid / command / protocol / name / tcp 信息。
const lsofPortFields = "pcnPT"

// listPorts 枚举全部 TCP/UDP（含 v6）端口占用。
func listPorts() ([]PortEntry, error) {
	cmd := exec.Command("/usr/sbin/lsof", "-nP", "-i", "-F", lsofPortFields)
	HideConsole(cmd)
	out, err := cmd.Output()
	// 没有任何匹配时 lsof 以 1 退出且无输出：那是「查到了，结果是空」，不是错误。
	if err != nil && len(out) == 0 {
		return nil, wrapErr(ErrUnsupported, "执行 lsof 失败: %v", err)
	}
	return parseLsofPorts(string(out)), nil
}

// parseLsofPorts 解析 lsof 的 -F 输出。
//
// 输出是「一行一个字段」：p 开头是 PID（同时表示新记录），c 是命令名，
// P 是协议，n 是本地/远端地址，TST= 是 TCP 状态。字段顺序在不同 lsof 版本里
// 略有差异（T 可能在 n 前也可能在后），所以状态先记在 pendingState 里，
// 等遇到 n 时再落到该条目上，两种顺序都能吃。
func parseLsofPorts(raw string) []PortEntry {
	var out []PortEntry
	var pid uint32
	var proto string
	var pendingState string

	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			value, err := strconv.ParseUint(line[1:], 10, 32)
			if err != nil {
				continue
			}
			pid = uint32(value)
			proto = ""
			pendingState = ""
		case 'P':
			proto = strings.ToLower(strings.TrimSpace(line[1:]))
		case 'T':
			if strings.HasPrefix(line, "TST=") {
				pendingState = strings.TrimSpace(line[len("TST="):])
				// T 在 n 之后的情况：直接补到刚生成的条目上。
				if n := len(out); n > 0 && out[n-1].PID == pid && out[n-1].State == "-" {
					out[n-1].State = pendingState
				}
			}
		case 'n':
			if proto == "" {
				continue
			}
			local, remote := splitLsofAddr(line[1:])
			state := pendingState
			if state == "" {
				state = "-" // UDP 没有状态
			}
			out = append(out, PortEntry{
				Proto:  protoWithFamily(proto, local),
				Local:  local,
				Remote: remote,
				State:  state,
				PID:    pid,
			})
		}
	}
	return out
}

// splitLsofAddr 拆 "本地->远端"；没有箭头说明是监听态（UDP 同理）。
func splitLsofAddr(name string) (local, remote string) {
	if idx := strings.Index(name, "->"); idx >= 0 {
		return strings.TrimSpace(name[:idx]), strings.TrimSpace(name[idx+2:])
	}
	return strings.TrimSpace(name), ""
}

// protoWithFamily 按地址形态补 v6 后缀。
//
// lsof 报 IPv6 时用方括号写法（[::1]:8080），据此区分 tcp/tcp6；
// 通配地址 *:8080 两种族都可能，按 v4 处理（识别不出来就不猜）。
func protoWithFamily(proto, addr string) string {
	if strings.HasPrefix(addr, "[") {
		return proto + "6"
	}
	return proto
}
