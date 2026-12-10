//go:build windows

package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	vivaupdate "github.com/vivaui/viva/update"

	"github.com/xucux/devbox/internal/platform"
)

// installPlatform 在 Windows 上运行 NSIS 安装包。
//
// 不走 viva 的 update.Install：它替换前会检查安装目录是否可写，而 DevBox 默认装在
// Program Files 这类普通用户不可写的目录，检查必然失败；并且它的 helper 用
// Start-Process 直接跑安装包，没有 -Verb RunAs，管理员清单的安装包也无法静默启动。
// 这里改成「等当前进程退出 → 提权静默安装 → 重启程序」，与用户手动双击安装包一致。
func installPlatform(release *Release, artifact string, quit func()) error {
	if release.Asset.Format != vivaupdate.FormatNSIS {
		return fmt.Errorf("Windows 自动更新只支持安装包，当前资产是 %q", release.Asset.Format)
	}
	installer, err := filepath.Abs(artifact)
	if err != nil {
		return fmt.Errorf("解析安装包路径失败: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位当前程序失败: %w", err)
	}
	if executable, err = filepath.Abs(executable); err != nil {
		return fmt.Errorf("解析当前程序路径失败: %w", err)
	}

	script := fmt.Sprintf(
		"Wait-Process -Id %d -ErrorAction SilentlyContinue; "+
			"Start-Process -FilePath %s -ArgumentList '/S' -Verb RunAs -Wait; "+
			"Start-Process -FilePath %s",
		os.Getpid(), powerShellQuote(installer), powerShellQuote(executable),
	)
	command := exec.Command("powershell.exe",
		"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	platform.HideConsole(command)
	if err := command.Start(); err != nil {
		return fmt.Errorf("启动安装程序失败: %w", err)
	}
	// 句柄只属于当前进程；释放失败不能把「已经启动」当成失败。
	_ = command.Process.Release()
	quit()
	return nil
}

// powerShellQuote 把路径写成 PowerShell 单引号字面量。
func powerShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
