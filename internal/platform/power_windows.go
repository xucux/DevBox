//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"strconv"
)

func scheduleShutdown(seconds int) error {
	if seconds <= 0 {
		return fmt.Errorf("关机时间必须大于 0")
	}
	cmd := exec.Command("shutdown", "/s", "/t", strconv.Itoa(seconds))
	// shutdown.exe 是控制台程序，图形进程里直接起会闪一下黑框。
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("计划关机失败: %v: %s", err, string(out))
	}
	return nil
}

func cancelShutdown() error {
	cmd := exec.Command("shutdown", "/a")
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("取消关机失败: %v: %s", err, string(out))
	}
	return nil
}
