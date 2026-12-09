//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	autoStartRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartValue  = "DevBox"
)

// autoStartCommand 拼出登录时执行的命令行：带引号的 exe 路径 + --autostart。
func autoStartCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("读取程序路径失败: %w", err)
	}
	return `"` + exe + `" --autostart`, nil
}

func autoStartEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, autoStartRunKey, registry.QUERY_VALUE)
	if err != nil {
		return false, fmt.Errorf("打开开机自启注册表失败: %w", err)
	}
	defer key.Close()

	if _, _, err := key.GetStringValue(autoStartValue); err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("读取开机自启项失败: %w", err)
	}
	return true, nil
}

func setAutoStart(enabled bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, autoStartRunKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开开机自启注册表失败: %w", err)
	}
	defer key.Close()

	if !enabled {
		if err := key.DeleteValue(autoStartValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("关闭开机自启失败: %w", err)
		}
		return nil
	}

	cmd, err := autoStartCommand()
	if err != nil {
		return err
	}
	if err := key.SetStringValue(autoStartValue, cmd); err != nil {
		return fmt.Errorf("设置开机自启失败: %w", err)
	}
	return nil
}
