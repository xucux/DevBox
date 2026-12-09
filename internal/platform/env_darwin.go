//go:build darwin

package platform

import (
	"os"
	"os/exec"
	"strings"
)

// 环境变量的 macOS 实现。
//
// macOS 没有「用户环境变量注册表」这种东西：要让从 Finder / Dock 启动的 GUI 应用
// 看到某个变量，只能写进当前用户的 launchd 域（launchctl setenv）。
// 这份环境**重启后失效**——这是 macOS 的系统行为，不是本实现的偷懒；
// 要真正持久化得装 LaunchAgent，属于另一个量级的改动，暂不做。
//
// 系统级（EnvSystem）不支持：macOS 没有整机环境变量的概念。

func readEnv(scope EnvScope, name string) (EnvVar, error) {
	if scope == EnvSystem {
		return EnvVar{}, wrapErr(ErrUnsupported, "macOS 没有整机环境变量的概念")
	}
	if out, err := runLaunchctl("getenv", name); err == nil {
		if value := strings.TrimRight(out, "\n"); value != "" {
			return EnvVar{Name: name, Value: value}, nil
		}
	}
	// launchd 域里没有时回落到当前进程环境，展示用户实际生效的值（与 Linux 实现一致）。
	if value, ok := os.LookupEnv(name); ok {
		return EnvVar{Name: name, Value: value}, nil
	}
	return EnvVar{Name: name, Missing: true}, nil
}

func writeEnv(scope EnvScope, name, value string, _ bool) error {
	if scope == EnvSystem {
		return wrapErr(ErrUnsupported, "macOS 没有整机环境变量的概念")
	}
	if _, err := runLaunchctl("setenv", name, value); err != nil {
		return wrapErr(ErrPermission, "写入 %s 失败: %v", name, err)
	}
	return nil
}

func deleteEnv(scope EnvScope, name string) error {
	if scope == EnvSystem {
		return wrapErr(ErrUnsupported, "macOS 没有整机环境变量的概念")
	}
	if _, err := runLaunchctl("unsetenv", name); err != nil {
		return wrapErr(ErrPermission, "删除 %s 失败: %v", name, err)
	}
	return nil
}

func isElevated() bool { return os.Geteuid() == 0 }

func pathListSeparator() string { return ":" }

// expandVariables 展开 $NAME / ${NAME}，与 shell 语义一致（未知变量为空）。
func expandVariables(s string, vars map[string]string) string {
	return os.Expand(s, func(name string) string { return vars[name] })
}

// runLaunchctl 执行 launchctl 并返回 stdout。
//
// 统一走 HideConsole：非 Windows 上是空实现，但调用点保持一致，
// 将来把这段逻辑搬去别的平台时才不会漏（AGENTS §4 第 15 条）。
func runLaunchctl(args ...string) (string, error) {
	cmd := exec.Command("/bin/launchctl", args...)
	HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}
