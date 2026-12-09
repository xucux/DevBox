//go:build darwin

package platform

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// 文件占用查询的 macOS 实现：`lsof -nP -F pc -- <path>`。
//
// lsof 报的是**打开着**这个路径的进程（与 ebpf/fcntl 锁不同），
// 对「删除时提示被占用」这个主要场景已经够用；纯 flock 而无打开的进程查不到。
// 非 root 时看不到别的用户的进程，与 Linux 扫 /proc 的覆盖面一致。

// fileLocks 列出打开着 path 的进程。
func fileLocks(path string) ([]FileUser, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, wrapErr(ErrNotFound, "解析路径 %s 失败: %v", path, err)
	}
	if _, err := os.Stat(abs); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, wrapErr(ErrNotFound, "路径 %s 不存在", abs)
		}
		return nil, wrapErr(ErrPermission, "读取路径 %s 失败: %v", abs, err)
	}

	cmd := exec.Command("/usr/sbin/lsof", "-nP", "-F", "pc", "--", abs)
	HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		// 没有进程打开该路径时 lsof 以 1 退出且无输出：查到了，结果是空。
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return nil, nil
		}
		return nil, wrapErr(ErrUnsupported, "执行 lsof 失败: %v", err)
	}
	return parseLsofFileUsers(string(out)), nil
}

// parseLsofFileUsers 解析 `-F pc` 输出：p 开头是 PID，c 是命令名。
//
// Path 留空：lsof 不报进程的可执行文件路径，硬凑只能再为每个 PID 起一次 ps，
// 代价与收益不匹配；界面该列显示空即可（与 Windows 上受保护进程的处理一致）。
func parseLsofFileUsers(raw string) []FileUser {
	var out []FileUser
	var pid uint32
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
			out = append(out, FileUser{PID: pid})
		case 'c':
			if len(out) > 0 && out[len(out)-1].PID == pid {
				out[len(out)-1].Name = strings.TrimSpace(line[1:])
			}
		}
	}
	return out
}
