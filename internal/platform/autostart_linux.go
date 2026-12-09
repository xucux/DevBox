//go:build linux

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const autoStartFile = "devbox.desktop"

// autoStartPath 返回当前用户的 XDG autostart 文件路径。
func autoStartPath() (string, error) {
	dir, err := os.UserConfigDir() // $XDG_CONFIG_HOME，缺省 ~/.config
	if err != nil {
		return "", fmt.Errorf("读取配置目录失败: %w", err)
	}
	return filepath.Join(dir, "autostart", autoStartFile), nil
}

// desktopExec 按 Desktop Entry 规范给路径加引号并转义反斜杠与双引号。
func desktopExec(path string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path)
	return `"` + escaped + `"`
}

func autoStartEnabled() (bool, error) {
	path, err := autoStartPath()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("读取开机自启文件失败: %w", err)
	}
	return true, nil
}

func setAutoStart(enabled bool) error {
	path, err := autoStartPath()
	if err != nil {
		return err
	}

	if !enabled {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("关闭开机自启失败: %w", err)
		}
		return nil
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("读取程序路径失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建 autostart 目录失败: %w", err)
	}
	entry := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=DevBox\n" +
		"Comment=DevBox developer toolbox\n" +
		"Exec=" + desktopExec(exe) + " --autostart\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
	if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
		return fmt.Errorf("写入开机自启文件失败: %w", err)
	}
	return nil
}
