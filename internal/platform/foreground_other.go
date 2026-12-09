//go:build !windows

package platform

// ForegroundApp 在非 Windows 平台暂不取来源应用：X11 要读 _NET_ACTIVE_WINDOW，
// Wayland 下做不到；按 D-03（Linux 只保证可编译）留空而不是假装成功。
func ForegroundApp() string { return "" }
