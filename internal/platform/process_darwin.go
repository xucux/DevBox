//go:build darwin

package platform

import (
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 进程枚举的 macOS 实现：解析 `ps -axo pid=,ppid=,rss=,time=,comm=`。
//
// 不用 sysctl(KERN_PROC) 是因为那套结构体随 macOS 版本变动、还得手算
// proc_bsdinfo 的偏移；ps 是系统自带、输出稳定、且能直接给出可执行文件路径。
// 结束进程走 process_kill_unix.go（POSIX 信号，与 Linux 共用）。

// psFields 是我们向 ps 要的列；末尾的 comm 会带完整路径，所以放最后独占剩余列。
const psFields = "pid=,ppid=,rss=,time=,comm="

// listProcesses 枚举当前全部进程。
func listProcesses() ([]Process, error) {
	out, err := exec.Command("/bin/ps", "-axo", psFields).Output()
	if err != nil {
		return nil, wrapErr(ErrUnsupported, "执行 ps 失败: %v", err)
	}
	procs := parsePSOutput(string(out))
	sort.Slice(procs, func(i, j int) bool { return procs[i].PID < procs[j].PID })
	return procs, nil
}

// parsePSOutput 解析 ps 输出；无法识别的行跳过（进程可能在枚举途中退出）。
func parsePSOutput(raw string) []Process {
	var out []Process
	for _, line := range strings.Split(raw, "\n") {
		if p, ok := parsePSLine(line); ok {
			out = append(out, p)
		}
	}
	return out
}

// parsePSLine 解析一行 `pid ppid rss time comm`。
//
// comm 是**最后**一列且可能含空格（路径里有空格），所以只能把剩余部分整体当路径，
// 不能按空白切成五段。
func parsePSLine(line string) (Process, bool) {
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return Process{}, false
	}
	pid, err1 := strconv.ParseUint(fields[0], 10, 32)
	ppid, err2 := strconv.ParseUint(fields[1], 10, 32)
	rssKB, err3 := strconv.ParseUint(fields[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return Process{}, false
	}
	// 从第 5 个字段起是路径：用原行的偏移量切，保留其中的空格。
	idx := 0
	for i := 0; i < 4; i++ {
		for idx < len(line) && (line[idx] == ' ' || line[idx] == '\t') {
			idx++
		}
		for idx < len(line) && line[idx] != ' ' && line[idx] != '\t' {
			idx++
		}
	}
	full := strings.TrimSpace(line[idx:])

	return Process{
		PID:       uint32(pid),
		ParentPID: uint32(ppid),
		Name:      filepath.Base(full),
		Path:      full,
		// ps 的 rss 单位是 KB。
		Memory:  rssKB * 1024,
		CPUTime: parsePSTime(fields[3]),
		// StartedAt 留零值：ps 的 lstart 受本地化影响（C/POSIX 之外的 locale 会变形），
		// 拿它算时间只会在不同机器上翻车；界面按「取不到就显示 -」处理。
	}, true
}

// parsePSTime 解析 ps 的 time 列：`[[dd-]hh:]mm:ss[.ff]`。
//
// macOS（BSD ps）的秒位带两位小数，实际输出形如 `0:00.05`、`1:23.45`，
// 所以最后一段必须按浮点解析，用 Atoi 会直接失败并返回 0。
func parsePSTime(value string) time.Duration {
	days := 0
	if idx := strings.IndexByte(value, '-'); idx >= 0 {
		parsed, err := strconv.Atoi(value[:idx])
		if err != nil {
			return 0
		}
		days = parsed
		value = value[idx+1:]
	}
	parts := strings.Split(value, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	nums := make([]float64, len(parts))
	for i, part := range parts {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0
		}
		nums[i] = n
	}
	var seconds float64
	switch len(nums) {
	case 2: // mm:ss
		seconds = nums[0]*60 + nums[1]
	case 3: // hh:mm:ss
		seconds = nums[0]*3600 + nums[1]*60 + nums[2]
	}
	total := time.Duration(seconds * float64(time.Second))
	return total + time.Duration(days)*24*time.Hour
}
