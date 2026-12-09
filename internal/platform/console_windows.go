//go:build windows

package platform

import (
	"os/exec"
	"syscall"
)

// createNoWindow 是 CreateProcess 的 CREATE_NO_WINDOW 标志。
const createNoWindow = 0x08000000

// hideConsole 关掉子进程的控制台窗口：GUI 进程本身没有控制台，
// 起控制台子进程时系统会新建一个窗口，即使进程只活 100ms 也会闪一下。
func hideConsole(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	// 其它平台实现可能是空操作，这里必须保留调用方已有的 SysProcAttr 内容。
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
