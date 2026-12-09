//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// 定时关机的 macOS 实现。
//
// macOS 的 /sbin/shutdown 与 Linux 同源（-h +N，分钟为单位），但**必须 root**。
// 非 root 时把错误翻成 ErrPermission，让界面提示「需要管理员权限」，
// 而不是把 "must be root" 原样丢给用户。
//
// 取消：macOS 没有 shutdown -c。定时关机是 shutdown 进程自己守着计时器，
// 结束它即取消（pkill -x shutdown）。

func scheduleShutdown(seconds int) error {
	if seconds <= 0 {
		return fmt.Errorf("关机时间必须大于 0")
	}
	minutes := (seconds + 59) / 60
	cmd := exec.Command("/sbin/shutdown", "-h", "+"+strconv.Itoa(minutes))
	HideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(out))
		if errors.Is(err, os.ErrPermission) || strings.Contains(strings.ToLower(detail), "must be root") {
			return wrapErr(ErrPermission, "定时关机需要 root：%s", detail)
		}
		return fmt.Errorf("计划关机失败: %v: %s", err, detail)
	}
	return nil
}

func cancelShutdown() error {
	cmd := exec.Command("/usr/bin/pkill", "-x", "shutdown")
	HideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// exit code 1 表示没有匹配进程：本来就没安排关机，视为成功。
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return nil
		}
		return fmt.Errorf("取消关机失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
