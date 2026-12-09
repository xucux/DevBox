//go:build windows

package platform

import (
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 进程枚举与结束的 Windows 实现。
//
// 内存：psapi 的 GetProcessMemoryInfo 在 x/sys/windows 里没有导出，
// 这里用 NewLazySystemDLL 自己取 proc。注意 **DLL 句柄必须延迟初始化**：
// 在包级变量里调 NewLazySystemDLL 会让 go test 的 PIE 测试二进制在 init 阶段
// 以 -1 退出（fixdoc/2026-12-06-平台包测试二进制异常退出.md），
// 所以这里用 sync.Once 在首次使用时才建。

var (
	procMemoryOnce sync.Once
	procMemoryInfo *windows.LazyProc
	procPostMsg    *windows.LazyProc
)

// winProcs 懒加载两个需要手写绑定的 Win32 函数。
func winProcs() (memoryInfo, postMessage *windows.LazyProc) {
	procMemoryOnce.Do(func() {
		procMemoryInfo = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
		procPostMsg = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")
	})
	return procMemoryInfo, procPostMsg
}

// processMemoryCounters 对应 PROCESS_MEMORY_COUNTERS（Size 字段必须自己填）。
type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

// listProcesses 用 ToolHelp32 快照枚举进程。
//
// 逐字段尽力而为：路径/内存/启动时间取不到就留零值，不因为一个受保护进程
// 让整张表失败（系统进程占多数时会大量失败，这不是错误）。
func listProcesses() ([]Process, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, wrapErr(ErrPermission, "创建进程快照失败: %v", err)
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))

	out := make([]Process, 0, 256)
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		p := Process{
			PID:       entry.ProcessID,
			ParentPID: entry.ParentProcessID,
			Name:      windows.UTF16ToString(entry.ExeFile[:]),
		}
		fillProcessDetails(&p)
		out = append(out, p)
	}
	// Process32Next 在枚举结束时返回 ERROR_NO_MORE_FILES，属正常终止。
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

// fillProcessDetails 补全路径、内存、启动时间与累计 CPU。
func fillProcessDetails(p *Process) {
	// PROCESS_QUERY_LIMITED_INFORMATION 对受保护进程也可能成功，
	// 比 PROCESS_QUERY_INFORMATION 成功率高。
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err == nil && size > 0 {
		p.Path = windows.UTF16ToString(buf[:size])
		if p.Name == "" {
			if idx := strings.LastIndexAny(p.Path, `\/`); idx >= 0 {
				p.Name = p.Path[idx+1:]
			}
		}
	}

	memoryInfo, _ := winProcs()
	var counters processMemoryCounters
	counters.CB = uint32(unsafe.Sizeof(counters))
	if r, _, _ := memoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&counters)), uintptr(counters.CB)); r != 0 {
		p.Memory = uint64(counters.WorkingSetSize)
	}

	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err == nil {
		// FILETIME 是 100ns 单位、自 1601-01-01 UTC 起算。
		if created.HighDateTime != 0 || created.LowDateTime != 0 {
			p.StartedAt = time.Unix(0, created.Nanoseconds()).Local()
		}
		p.CPUTime = time.Duration(kernel.Nanoseconds() + user.Nanoseconds())
	}
}

// killProcess 结束进程。
//
// 温和模式先向该进程的顶层窗口发 WM_CLOSE（让它有机会保存），
// 等 1.5 秒还在就直接 TerminateProcess；强制模式直接终止。
func killProcess(pid uint32, force bool) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		if err == windows.ERROR_ACCESS_DENIED {
			return wrapErr(ErrPermission, "结束进程 %d 失败（需要管理员权限）", pid)
		}
		if err == windows.ERROR_INVALID_PARAMETER {
			return wrapErr(ErrNotFound, "进程 %d 不存在", pid)
		}
		return wrapErr(ErrPermission, "打开进程 %d 失败: %v", pid, err)
	}
	defer windows.CloseHandle(h)

	if !force {
		closeWindows(pid)
		// 等它自己退出；超时后落到下面的强制终止。
		if event, waitErr := windows.WaitForSingleObject(h, 1500); waitErr == nil && event == windows.WAIT_OBJECT_0 {
			return nil
		}
	}

	if err := windows.TerminateProcess(h, 1); err != nil {
		if err == windows.ERROR_ACCESS_DENIED {
			return wrapErr(ErrPermission, "结束进程 %d 失败（需要管理员权限）", pid)
		}
		return wrapErr(ErrPermission, "结束进程 %d 失败: %v", pid, err)
	}
	return nil
}

// closeWindows 向进程的可见顶层窗口投递 WM_CLOSE。
//
// 用 EnumWindows 按 PID 过滤：不注入、不发消息给子窗口，
// 避免误关子对话框导致进程半死。
func closeWindows(pid uint32) {
	_, postMessage := winProcs()
	cb := windows.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		var owner uint32
		if _, err := windows.GetWindowThreadProcessId(hwnd, &owner); err != nil || owner != pid {
			return 1
		}
		if !windows.IsWindowVisible(hwnd) {
			return 1
		}
		// WM_CLOSE = 0x0010
		postMessage.Call(uintptr(hwnd), 0x0010, 0, 0)
		return 1
	})
	_ = windows.EnumWindows(cb, nil)
}
