//go:build !windows

package platform

import (
	"os/exec"
)

// hideConsole 在非 Windows 平台没有意义：图形程序不会因为起子进程而多出一个控制台窗口。
func hideConsole(cmd *exec.Cmd) {}
