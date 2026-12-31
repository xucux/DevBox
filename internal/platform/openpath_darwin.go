//go:build darwin

package platform

import "os/exec"

// openPath 交给 macOS 的 open 按默认关联程序打开。
func openPath(path string) error {
	return exec.Command("open", path).Start()
}
