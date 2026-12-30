package platform

// macOS 的根证书信任需要「系统钥匙串」授权（security add-trusted-cert 会弹密码框）；
// 本期只保证编译：给「不支持自动安装」的降级，界面引导导出证书后手动安装（P3 再实机完善）。

// RootCASupported 在 macOS 上返回 false（不自动安装）。
func RootCASupported() bool { return false }

// RootCATrusted 在 macOS 上不支持自动检测，返回 ErrUnsupported。
func RootCATrusted(thumbSHA1 string) (bool, error) { return rootCATrusted(thumbSHA1) }

// InstallRootCA 在 macOS 上不支持自动安装，返回 ErrUnsupported。
func InstallRootCA(certPath string) error { return installRootCA(certPath) }

// UninstallRootCA 在 macOS 上不支持自动移除，返回 ErrUnsupported。
func UninstallRootCA(thumbSHA1 string) error { return uninstallRootCA(thumbSHA1) }

func rootCATrusted(thumbSHA1 string) (bool, error) {
	return false, wrapErr(ErrUnsupported, "macOS 暂不支持自动检测根证书信任，请导出证书后手动安装并信任")
}

func installRootCA(certPath string) error {
	return wrapErr(ErrUnsupported, "macOS 暂不支持自动安装根证书，请导出证书后手动安装")
}

func uninstallRootCA(thumbSHA1 string) error {
	return wrapErr(ErrUnsupported, "macOS 暂不支持自动移除根证书")
}
