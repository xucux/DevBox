package platform

// 开机自启的跨平台声明。
//
// 只管理当前用户（Windows HKCU 的 Run 项 / Linux XDG autostart），不需要管理员权限；
// 状态以系统为准，不在 config.json 里另存一份，避免两处不一致。

// AutoStartEnabled 报告当前用户是否已开启 DevBox 开机自启。
func AutoStartEnabled() (bool, error) { return autoStartEnabled() }

// SetAutoStart 开启或关闭当前用户的 DevBox 开机自启。
//
// 开启时按当前可执行文件路径重写（用户移动过程序目录后再开一次即可）。
func SetAutoStart(enabled bool) error { return setAutoStart(enabled) }
