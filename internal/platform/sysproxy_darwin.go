package platform

// macOS 的系统代理写在网络服务里（networksetup），需要知道用户当前用的是哪个服务，
// 且部分操作要管理员授权。本期按 D-03 只保证编译：先给「不支持」的降级，
// 界面据此把手动开关置灰并提示手动设置系统代理；实机实现放到后续迭代。

// ReadSystemProxy 在 macOS 上暂不支持自动读取，返回 Supported=false。
func ReadSystemProxy() (SystemProxy, error) { return readSystemProxy() }

// WriteSystemProxy 在 macOS 上暂不支持自动设置，返回 ErrUnsupported。
func WriteSystemProxy(server string) error { return writeSystemProxy(server) }

// RestoreSystemProxy 在 macOS 上暂不支持自动还原，返回 ErrUnsupported。
func RestoreSystemProxy(snap SystemProxy) error { return restoreSystemProxy(snap) }

func readSystemProxy() (SystemProxy, error) { return SystemProxy{}, nil }

func writeSystemProxy(server string) error {
	return wrapErr(ErrUnsupported, "macOS 暂不支持自动设置系统代理，请手动设置代理为 %s", server)
}

func restoreSystemProxy(snap SystemProxy) error {
	return wrapErr(ErrUnsupported, "macOS 暂不支持自动还原系统代理，请手动关闭系统代理")
}
