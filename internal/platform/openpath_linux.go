//go:build linux

package platform

import "os/exec"

// openPath 交给桌面环境的 xdg-open 按默认关联程序打开。
func openPath(path string) error {
	cmd := exec.Command("xdg-open", path)
	HideConsole(cmd)
	return cmd.Start()
}
