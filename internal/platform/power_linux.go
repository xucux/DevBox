//go:build linux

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
	minutes := (seconds + 59) / 60
	out, err := exec.Command("shutdown", "-h", "+"+strconv.Itoa(minutes)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("计划关机失败: %v: %s", err, string(out))
	}
	return nil
}

func cancelShutdown() error {
	out, err := exec.Command("shutdown", "-c").CombinedOutput()
	if err != nil {
		return fmt.Errorf("取消关机失败: %v: %s", err, string(out))
	}
	return nil
}
