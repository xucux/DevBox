package platform

import (
	"fmt"
	"os/exec"
	"strings"
)

// Windows 的根证书信任走当前用户（HKCU）根存储：不需要管理员权限，
// 但安装时 Windows 会弹出一次「安全警告」确认框（用户点「是」即可，与 certutil 的 -user 一致）。

// RootCASupported 报告当前平台是否支持自动安装/检测用户级根证书（Windows 为 true）。
func RootCASupported() bool { return true }

// RootCATrusted 查询当前用户根存储里是否已有指纹为 thumbSHA1 的证书。
func RootCATrusted(thumbSHA1 string) (bool, error) { return rootCATrusted(thumbSHA1) }

// InstallRootCA 把 certPath（DER/PEM 的 .cer/.crt）安装到当前用户受信任根存储。
// 会弹出系统安全警告确认框；用户取消或失败时返回带 certutil 输出的错误。
func InstallRootCA(certPath string) error { return installRootCA(certPath) }

// UninstallRootCA 从当前用户受信任根存储删除该指纹的证书。
func UninstallRootCA(thumbSHA1 string) error { return uninstallRootCA(thumbSHA1) }

// runCertutil 执行 certutil（不弹控制台窗口）并返回合并输出。
func runCertutil(args ...string) (string, error) {
	cmd := exec.Command("certutil", args...)
	HideConsole(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func rootCATrusted(thumbSHA1 string) (bool, error) {
	thumb := NormalizeThumbprint(thumbSHA1)
	if len(thumb) < 32 {
		return false, fmt.Errorf("证书指纹不合法: %q", thumbSHA1)
	}
	out, err := runCertutil("-user", "-store", "Root", thumb)
	if err != nil {
		if certutilNotFound(err, out) {
			return false, nil
		}
		return false, fmt.Errorf("查询根证书失败: %v（%s）", err, tailText(out, 160))
	}
	return outputContainsThumb(out, thumb), nil
}

func installRootCA(certPath string) error {
	out, err := runCertutil("-user", "-addstore", "-f", "Root", certPath)
	if err != nil {
		return fmt.Errorf("certutil 安装失败: %v（%s）", err, tailText(out, 160))
	}
	return nil
}

func uninstallRootCA(thumbSHA1 string) error {
	thumb := NormalizeThumbprint(thumbSHA1)
	if len(thumb) < 32 {
		return fmt.Errorf("证书指纹不合法: %q", thumbSHA1)
	}
	out, err := runCertutil("-user", "-delstore", "Root", thumb)
	if err != nil {
		if certutilNotFound(err, out) {
			return nil
		}
		return fmt.Errorf("certutil 移除失败: %v（%s）", err, tailText(out, 160))
	}
	return nil
}

// tailText 截取输出末尾若干字符，避免把整段 certutil 输出塞进错误提示。
func tailText(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return "…" + string(r[len(r)-maxLen:])
}
