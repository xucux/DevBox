//go:build linux

package platform

// extraToolDirs 在 Linux 上没有额外目录：PATH 已经覆盖常见安装位置。
func extraToolDirs() []string { return nil }
