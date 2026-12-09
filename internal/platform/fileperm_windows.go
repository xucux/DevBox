//go:build windows

package platform

import (
	"fmt"
	"os"
	"os/exec"
)

// RestrictPrivateFile 把私钥文件收紧到「仅当前用户」。
//
// Windows 上 os.Chmod 只能改只读位，必须用 icacls 移除继承并只授予当前用户。
func RestrictPrivateFile(path string) error {
	return icaclsRestrict(path)
}

// EnsurePrivateDir 创建目录（如 ~/.ssh）并收紧权限。
func EnsurePrivateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", path, err)
	}
	return icaclsRestrict(path)
}

// icaclsRestrict 移除继承权限，只保留当前用户完全控制。
func icaclsRestrict(path string) error {
	user := os.Getenv("USERNAME")
	if user == "" {
		return nil // 取不到用户名时不做破坏性权限操作，生成流程仍可继续。
	}
	who := user
	if domain := os.Getenv("USERDOMAIN"); domain != "" {
		who = domain + `\` + user
	}
	cmd := exec.Command("icacls", path, "/inheritance:r", "/grant:r", who+":F")
	// icacls 是控制台程序；生成密钥/收紧权限时不该让窗口闪一下。
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("收紧 %s 权限失败: %v: %s", path, err, string(out))
	}
	return nil
}
