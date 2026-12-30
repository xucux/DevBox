package platform

import (
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// internetSettingsKey 是当前用户 WinINet 代理设置所在的注册表键。
const internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// ReadSystemProxy 读取当前用户（HKCU）的显式代理设置快照。
func ReadSystemProxy() (SystemProxy, error) { return readSystemProxy() }

// WriteSystemProxy 把当前用户系统代理设为 server（如 127.0.0.1:8888）并立即通知系统生效。
//
// 接管期间会临时清空 AutoConfigURL（PAC 会覆盖手动代理），原值由调用方从快照还原。
func WriteSystemProxy(server string) error { return writeSystemProxy(server) }

// RestoreSystemProxy 把快照原样写回并通知系统生效。
func RestoreSystemProxy(snap SystemProxy) error { return restoreSystemProxy(snap) }

func openInternetSettings(access uint32) (registry.Key, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, access)
	if err != nil {
		return 0, fmt.Errorf("打开系统代理注册表失败: %w", err)
	}
	return k, nil
}

func readSystemProxy() (SystemProxy, error) {
	k, err := openInternetSettings(registry.QUERY_VALUE)
	if err != nil {
		return SystemProxy{}, err
	}
	defer k.Close()
	enable, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil && err != registry.ErrNotExist {
		return SystemProxy{}, fmt.Errorf("读取 ProxyEnable 失败: %w", err)
	}
	server, _, _ := k.GetStringValue("ProxyServer")
	override, _, _ := k.GetStringValue("ProxyOverride")
	auto, _, _ := k.GetStringValue("AutoConfigURL")
	return SystemProxy{
		Enable:     enable != 0,
		Server:     server,
		Override:   override,
		AutoConfig: auto,
		Supported:  true,
	}, nil
}

func writeSystemProxy(server string) error {
	k, err := openInternetSettings(registry.SET_VALUE | registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	override, _, _ := k.GetStringValue("ProxyOverride")
	if err := k.SetStringValue("ProxyOverride", mergeProxyOverride(override)); err != nil {
		return fmt.Errorf("写入 ProxyOverride 失败: %w", err)
	}
	if err := k.SetStringValue("ProxyServer", server); err != nil {
		return fmt.Errorf("写入 ProxyServer 失败: %w", err)
	}
	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return fmt.Errorf("写入 ProxyEnable 失败: %w", err)
	}
	// PAC 优先级高于手动代理：接管期间必须移除，否则请求不会走 DevBox。
	if err := k.DeleteValue("AutoConfigURL"); err != nil && err != registry.ErrNotExist {
		return fmt.Errorf("清除 AutoConfigURL 失败: %w", err)
	}
	return notifyProxyChange()
}

func restoreSystemProxy(snap SystemProxy) error {
	k, err := openInternetSettings(registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := setOrDeleteString(k, "ProxyServer", snap.Server); err != nil {
		return fmt.Errorf("还原 ProxyServer 失败: %w", err)
	}
	if err := setOrDeleteString(k, "ProxyOverride", snap.Override); err != nil {
		return fmt.Errorf("还原 ProxyOverride 失败: %w", err)
	}
	enable := uint32(0)
	if snap.Enable {
		enable = 1
	}
	if err := k.SetDWordValue("ProxyEnable", enable); err != nil {
		return fmt.Errorf("还原 ProxyEnable 失败: %w", err)
	}
	if err := setOrDeleteString(k, "AutoConfigURL", snap.AutoConfig); err != nil {
		return fmt.Errorf("还原 AutoConfigURL 失败: %w", err)
	}
	return notifyProxyChange()
}

// setOrDeleteString 写字符串值；空串表示删掉该值（与快照里的「本来没有」一致）。
func setOrDeleteString(k registry.Key, name, value string) error {
	if value == "" {
		if err := k.DeleteValue(name); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	return k.SetStringValue(name, value)
}

// notifyProxyChange 通过 WinINet 通知正在运行的浏览器刷新代理设置。
//
// 注册表写完不会自动生效：不发这两个 InternetSetOption，Chrome/Edge/IE 要等重新
// 打开代理设置页才认新值。wininet.dll 懒加载（与 ports_windows.go 同一惯例）。
func notifyProxyChange() error {
	proc := windows.NewLazySystemDLL("wininet.dll").NewProc("InternetSetOptionW")
	const (
		internetOptionSettingsChanged = 39
		internetOptionRefresh         = 37
	)
	for _, opt := range []uintptr{internetOptionSettingsChanged, internetOptionRefresh} {
		ok, _, callErr := proc.Call(0, opt, 0, 0)
		if ok == 0 {
			return fmt.Errorf("刷新系统代理设置失败（InternetSetOption %d）: %v", opt, callErr)
		}
	}
	return nil
}
