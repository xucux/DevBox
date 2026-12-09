package platform

import (
	"os/exec"
)

// HideConsole 让 cmd 启动的子进程不弹控制台窗口。
//
// 发行版是 GUI 程序（Windows 下带 `-H windowsgui`，进程没有控制台），
// 此时用 os/exec 起任何控制台子进程（java -version、cmd、mvn…）都会闪一个黑框；
// 批量探测时还会连闪，观感像程序在闪屏。业务代码里所有「顺手跑一下」的外部命令都应套上它。
//
// 非 Windows 平台是空操作。
func HideConsole(cmd *exec.Cmd) {
	hideConsole(cmd)
}
