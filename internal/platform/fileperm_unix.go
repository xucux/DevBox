//go:build !windows

package platform

import (
	"fmt"
	"os"
)

// RestrictPrivateFile 把私钥文件设为 0600。
func RestrictPrivateFile(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("收紧 %s 权限失败: %w", path, err)
	}
	return nil
}

// EnsurePrivateDir 创建目录并设为 0700。
func EnsurePrivateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", path, err)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("收紧 %s 权限失败: %w", path, err)
	}
	return nil
}
