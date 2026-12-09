//go:build windows

package platform

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// 用户/系统环境变量的 Windows 实现。
//
// 用户级 = HKCU\Environment，系统级 = HKLM\...\Environment。
// 写完必须广播 WM_SETTINGCHANGE，否则已经运行的 Explorer 不会刷新环境块，
// 新开的终端仍继承旧值。SendMessageTimeoutW 在 x/sys 里没有导出，
// 按 fixdoc/2026-12-06-平台包测试二进制异常退出.md 的教训用 sync.Once 延迟绑定。

var (
	envNotifyOnce sync.Once
	procNotifyEnv *windows.LazyProc
)

// envKeyPath 返回作用域对应的注册表路径。
func envKeyPath(scope EnvScope) string {
	if scope == EnvSystem {
		return `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	}
	return `Environment`
}

// envRootKey 返回作用域对应的根键。
func envRootKey(scope EnvScope) registry.Key {
	if scope == EnvSystem {
		return registry.LOCAL_MACHINE
	}
	return registry.CURRENT_USER
}

// openEnvKey 打开环境变量键；权限不足统一翻成 ErrPermission。
func openEnvKey(scope EnvScope, access uint32) (registry.Key, error) {
	key, err := registry.OpenKey(envRootKey(scope), envKeyPath(scope), access)
	if err == nil {
		return key, nil
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return 0, wrapErr(ErrPermission, "没有权限访问%s环境变量", scopeLabel(scope))
	}
	return 0, fmt.Errorf("打开%s环境变量失败: %w", scopeLabel(scope), err)
}

func scopeLabel(scope EnvScope) string {
	if scope == EnvSystem {
		return "系统级"
	}
	return "用户级"
}

func readEnv(scope EnvScope, name string) (EnvVar, error) {
	key, err := openEnvKey(scope, registry.QUERY_VALUE)
	if err != nil {
		return EnvVar{}, err
	}
	defer key.Close()

	value, typ, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return EnvVar{Name: name, Missing: true}, nil
	}
	if err != nil {
		// 非字符串类型（极端情况下被其它工具写坏）按「读不到」处理，
		// 但保留错误让界面能给出可复制的详情。
		return EnvVar{}, fmt.Errorf("读取环境变量 %s 失败: %w", name, err)
	}
	return EnvVar{
		Name:       name,
		Value:      value,
		Expandable: typ == windows.REG_EXPAND_SZ,
	}, nil
}

func writeEnv(scope EnvScope, name, value string, expandable bool) error {
	key, err := openEnvKey(scope, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	if expandable {
		err = key.SetExpandStringValue(name, value)
	} else {
		err = key.SetStringValue(name, value)
	}
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return wrapErr(ErrPermission, "没有权限写入%s环境变量 %s", scopeLabel(scope), name)
		}
		return fmt.Errorf("写入环境变量 %s 失败: %w", name, err)
	}
	notifyEnvChange()
	return nil
}

func deleteEnv(scope EnvScope, name string) error {
	key, err := openEnvKey(scope, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	err = key.DeleteValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return wrapErr(ErrPermission, "没有权限删除%s环境变量 %s", scopeLabel(scope), name)
		}
		return fmt.Errorf("删除环境变量 %s 失败: %w", name, err)
	}
	notifyEnvChange()
	return nil
}

func isElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func pathListSeparator() string { return ";" }

// expandVariables 展开 Windows 风格的 %NAME%（不区分大小写）。
func expandVariables(s string, vars map[string]string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '%' {
			out.WriteByte(s[i])
			i++
			continue
		}
		end := strings.IndexByte(s[i+1:], '%')
		if end < 0 {
			out.WriteString(s[i:])
			break
		}
		name := s[i+1 : i+1+end]
		if name == "" {
			out.WriteString("%%")
			i += 2
			continue
		}
		if value, ok := lookupFold(vars, name); ok {
			out.WriteString(value)
		} else {
			// 未知变量保留原样：用户能看出是变量名，而不是被静默吞掉。
			out.WriteString(s[i : i+end+2])
		}
		i += end + 2
	}
	return out.String()
}

// lookupFold 按 Windows 的「变量名不区分大小写」规则查表。
func lookupFold(vars map[string]string, name string) (string, bool) {
	if value, ok := vars[name]; ok {
		return value, true
	}
	for key, value := range vars {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return "", false
}

// notifyEnvChange 广播环境变量变更，让 Explorer 刷新环境块。
func notifyEnvChange() {
	envNotifyOnce.Do(func() {
		procNotifyEnv = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	})
	if procNotifyEnv == nil || procNotifyEnv.Find() != nil {
		return
	}
	param, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001a
		smtoAbortIfHung = 0x0002
	)
	var result uintptr
	_, _, _ = procNotifyEnv.Call(
		hwndBroadcast,
		wmSettingChange,
		0,
		uintptr(unsafe.Pointer(param)),
		smtoAbortIfHung,
		2000,
		uintptr(unsafe.Pointer(&result)),
	)
}
