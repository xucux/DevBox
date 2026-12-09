//go:build !windows

package platform

import (
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// 进程枚举与结束的非 Windows 实现（以 Linux 为准，D-03 只保证可编译）。
//
// 数据来源全部是 /proc，不引第三方库；解析函数拆成 parseStat / parseStatus
// 这样的纯函数，便于用固定样本做单测（进程表在 CI 上没有稳定内容）。

// clockTicks 是内核 USER_HZ，Linux 上几乎恒为 100。
//
// 不读 sysconf：cgo 被禁用，而 /proc 的时间字段单位就是 USER_HZ。
const clockTicks = 100

// listProcesses 遍历 /proc 下的数字目录。
func listProcesses() ([]Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, wrapErr(ErrUnsupported, "读取 /proc 失败: %v", err)
	}
	boot := bootTime()

	out := make([]Process, 0, len(entries))
	for _, entry := range entries {
		pid, err := strconv.ParseUint(entry.Name(), 10, 32)
		if err != nil || !entry.IsDir() {
			continue
		}
		if p, ok := readProcess(uint32(pid), boot); ok {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

// readProcess 读一个进程；进程在枚举途中退出时返回 false（不是错误）。
func readProcess(pid uint32, boot time.Time) (Process, bool) {
	dir := "/proc/" + strconv.FormatUint(uint64(pid), 10)

	statRaw, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return Process{}, false
	}
	stat, ok := parseStat(string(statRaw))
	if !ok {
		return Process{}, false
	}
	p := Process{
		PID:       pid,
		ParentPID: stat.ppid,
		Name:      stat.name,
		CPUTime:   time.Duration((stat.utime + stat.stime) * int64(time.Second) / clockTicks),
	}
	if !boot.IsZero() && stat.startTicks > 0 {
		p.StartedAt = boot.Add(time.Duration(stat.startTicks) * time.Second / clockTicks)
	}

	if statusRaw, err := os.ReadFile(dir + "/status"); err == nil {
		if rss, ok := parseStatusRSS(string(statusRaw)); ok {
			p.Memory = rss
		}
	}
	if exe, err := os.Readlink(dir + "/exe"); err == nil {
		// 已删除的可执行文件会带 " (deleted)" 后缀，展示时去掉。
		p.Path = strings.TrimSuffix(exe, " (deleted)")
	}
	return p, true
}

// procStat 是 /proc/<pid>/stat 里我们关心的字段。
type procStat struct {
	name       string
	ppid       uint32
	utime      int64
	stime      int64
	startTicks int64
}

// parseStat 解析 /proc/<pid>/stat。
//
// 第 2 个字段是括号包起来的进程名，**名字里可以有空格和括号**
// （如 "(sd-pam)"），所以不能按空格切分整行，必须从最后一个 ')' 之后开始切。
func parseStat(raw string) (procStat, bool) {
	open := strings.IndexByte(raw, '(')
	closeIdx := strings.LastIndexByte(raw, ')')
	if open < 0 || closeIdx <= open {
		return procStat{}, false
	}
	name := raw[open+1 : closeIdx]
	rest := strings.Fields(raw[closeIdx+1:])
	// rest[0] 是 state（第 3 字段），之后：ppid=1, ..., utime=11, stime=12, starttime=19（相对 rest 下标）。
	if len(rest) < 20 {
		return procStat{}, false
	}
	ppid, err1 := strconv.ParseUint(rest[1], 10, 32)
	utime, err2 := strconv.ParseInt(rest[11], 10, 64)
	stime, err3 := strconv.ParseInt(rest[12], 10, 64)
	start, err4 := strconv.ParseInt(rest[19], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return procStat{}, false
	}
	return procStat{name: name, ppid: uint32(ppid), utime: utime, stime: stime, startTicks: start}, true
}

// parseStatusRSS 从 /proc/<pid>/status 里取 VmRSS（kB → 字节）。
func parseStatusRSS(raw string) (uint64, bool) {
	for _, line := range strings.Split(raw, "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		fields := strings.Fields(line[len("VmRSS:"):])
		if len(fields) == 0 {
			return 0, false
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, false
		}
		return kb * 1024, true
	}
	return 0, false
}

// bootTime 从 /proc/stat 的 btime 行取开机时刻（秒级 Unix 时间）。
func bootTime() time.Time {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "btime ") {
			continue
		}
		sec, err := strconv.ParseInt(strings.TrimSpace(line[len("btime "):]), 10, 64)
		if err != nil {
			return time.Time{}
		}
		return time.Unix(sec, 0)
	}
	return time.Time{}
}

// killProcess 结束进程：温和模式 SIGTERM 后等 1.5 秒，仍未退出则 SIGKILL。
func killProcess(pid uint32, force bool) error {
	if pid == 0 {
		return wrapErr(ErrNotFound, "进程 0 不是可结束的目标")
	}
	if err := syscall.Kill(int(pid), syscall.SIGTERM); err != nil {
		return mapKillErr(pid, err)
	}
	if force {
		return escalateKill(pid)
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if !processAlive(pid) {
			return nil
		}
	}
	return escalateKill(pid)
}

// escalateKill 在温和失败后发 SIGKILL。
func escalateKill(pid uint32) error {
	if err := syscall.Kill(int(pid), syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return mapKillErr(pid, err)
	}
	return nil
}

// processAlive 报告进程是否还在（signal 0 只做权限/存在性检查）。
func processAlive(pid uint32) bool {
	return syscall.Kill(int(pid), 0) == nil
}

// mapKillErr 把 errno 翻成共享错误类型。
func mapKillErr(pid uint32, err error) error {
	switch {
	case errors.Is(err, syscall.EPERM):
		return wrapErr(ErrPermission, "结束进程 %d 失败（需要 root）", pid)
	case errors.Is(err, syscall.ESRCH):
		return wrapErr(ErrNotFound, "进程 %d 不存在", pid)
	}
	return wrapErr(ErrPermission, "结束进程 %d 失败: %v", pid, err)
}
