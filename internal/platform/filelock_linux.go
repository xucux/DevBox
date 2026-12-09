//go:build !windows

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// 文件占用查询的非 Windows 实现：扫 /proc/<pid>/fd 的符号链接。
//
// Linux 没有「谁锁着这个文件」的统一接口（flock/fcntl 锁不体现在 fd 上），
// 这里退而求其次：把**打开着的**文件算作占用。对「删除时提示被占用」这个
// 主要场景足够；纯 flock 而无打开的进程查不到，界面上要说清楚。

// fdScanWorkers 限制并发：进程多时 readlink 次数是「进程数 × fd 数」，
// 单线程会明显拖慢，全并发又会打满 IO。
const fdScanWorkers = 8

// fileLocks 列出打开着 path 的进程。
func fileLocks(path string) ([]FileUser, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, wrapErr(ErrNotFound, "解析路径 %s 失败: %v", path, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, wrapErr(ErrNotFound, "路径不存在: %s", abs)
	}
	isDir := info.IsDir()

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, wrapErr(ErrUnsupported, "读取 /proc 失败: %v", err)
	}

	pids := make([]uint32, 0, len(entries))
	for _, entry := range entries {
		if pid, err := strconv.ParseUint(entry.Name(), 10, 32); err == nil && entry.IsDir() {
			pids = append(pids, uint32(pid))
		}
	}

	var (
		mu  sync.Mutex
		out []FileUser
		wg  sync.WaitGroup
	)
	jobs := make(chan uint32)

	for i := 0; i < fdScanWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for pid := range jobs {
				if user, ok := processHoldsPath(pid, abs, isDir); ok {
					mu.Lock()
					out = append(out, user)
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

	return out, nil
}

// processHoldsPath 检查一个进程是否有 fd 指向目标路径。
//
// 目录按前缀匹配（子文件被打开也算「目录被占用」）；文件按绝对路径精确匹配。
func processHoldsPath(pid uint32, abs string, isDir bool) (FileUser, bool) {
	dir := "/proc/" + strconv.FormatUint(uint64(pid), 10) + "/fd"
	fds, err := os.ReadDir(dir)
	if err != nil {
		return FileUser{}, false // 权限不足或进程已退出：跳过
	}
	for _, fd := range fds {
		target, err := os.Readlink(dir + "/" + fd.Name())
		if err != nil {
			continue
		}
		target = strings.TrimSuffix(target, " (deleted)")
		if isDir {
			if target != abs && !strings.HasPrefix(target, abs+string(filepath.Separator)) {
				continue
			}
		} else if target != abs {
			continue
		}
		return FileUser{PID: pid, Name: processName(pid), Path: processExe(pid)}, true
	}
	return FileUser{}, false
}

// processName 读 /proc/<pid>/comm（内核给的短名，最多 15 字符）。
func processName(pid uint32) string {
	raw, err := os.ReadFile("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// processExe 读可执行文件路径；内核线程没有 exe，返回空串。
func processExe(pid uint32) string {
	exe, err := os.Readlink("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/exe")
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(exe, " (deleted)")
}
