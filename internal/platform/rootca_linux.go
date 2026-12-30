package platform

// Linux 的根证书要装进各浏览器的 NSS 库或系统信任目录，不同发行版与浏览器策略差异大；
// 本期（按 D-03 与计划 P3 依赖）只给「不支持自动安装」的降级：界面引导导出证书后手动安装。

// RootCASupported 在 Linux 上返回 false（不自动安装）。
func RootCASupported() bool { return false }

// RootCATrusted 在 Linux 上不支持自动检测，返回 ErrUnsupported。
func RootCATrusted(thumbSHA1 string) (bool, error) { return rootCATrusted(thumbSHA1) }

// InstallRootCA 在 Linux 上不支持自动安装，返回 ErrUnsupported。
func InstallRootCA(certPath string) error { return installRootCA(certPath) }

// UninstallRootCA 在 Linux 上不支持自动移除，返回 ErrUnsupported。
func UninstallRootCA(thumbSHA1 string) error { return uninstallRootCA(thumbSHA1) }

func rootCATrusted(thumbSHA1 string) (bool, error) {
	return false, wrapErr(ErrUnsupported, "Linux 暂不支持自动检测根证书信任，请把证书手动装进浏览器/系统信任库")
}

func installRootCA(certPath string) error {
	return wrapErr(ErrUnsupported, "Linux 暂不支持自动安装根证书，请导出证书后手动安装")
}

func uninstallRootCA(thumbSHA1 string) error {
	return wrapErr(ErrUnsupported, "Linux 暂不支持自动移除根证书")
}
