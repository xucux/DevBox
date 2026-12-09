package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// LookTool 查找可执行文件：先走 PATH，再查各平台的常见安装目录。
//
// Windows 的 OpenSSH 在 System32\OpenSSH 下，通常不在用户 PATH 里；
// 由平台实现补上这些目录，业务代码不用知道 Windows 的路径长什么样。
func LookTool(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	for _, dir := range extraToolDirs() {
		candidate := filepath.Join(dir, toolExeName(name))
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("未找到 %s", name)
}

// toolExeName 给 Windows 补 .exe 后缀；其它平台保持原名。
func toolExeName(name string) string {
	if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
		return name + ".exe"
	}
	return name
}

// SSHDir 返回用户的 ~/.ssh 目录（不保证存在）。
func SSHDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法确定用户目录: %w", err)
	}
	return filepath.Join(home, ".ssh"), nil
}
