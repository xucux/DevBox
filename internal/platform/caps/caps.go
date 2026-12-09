// Package caps 探测 Viva 提供的平台能力，供界面决定是否渲染/是否降级。
//
// 独立成包的原因见 fixdoc/2026-12-06-平台包测试二进制异常退出.md：
// 同一个包内同时 import viva/app 与 golang.org/x/sys/windows 时，
// Go 1.27 的 PIE 测试二进制会在 init 阶段以 0xffffffff 退出。
// 拆开后 internal/platform 只依赖 x/sys，本包只依赖 viva，两边都能正常测试。
package caps

import vivaapp "github.com/vivaui/viva/app"

// Caps 是运行期探测到的平台能力，界面据此决定是否渲染/是否降级。
type Caps struct {
	MultiWindow        bool // 多窗口
	TransparentWindow  bool // 窗口逐像素透明（mini 面板依赖）
	ElevatedLaunch     bool // 以管理员身份重启自身（路由表、系统 Path 依赖）
	ClipboardSensitive bool // 剪贴板内容可标记为敏感（不入历史）
}

// Detect 探测当前平台能力。
func Detect() Caps {
	return Caps{
		MultiWindow:        vivaapp.Supports(vivaapp.CapabilityMultiWindow),
		TransparentWindow:  vivaapp.Supports(vivaapp.CapabilityTransparentWindow),
		ElevatedLaunch:     vivaapp.Supports(vivaapp.CapabilityElevatedLaunch),
		ClipboardSensitive: vivaapp.Supports(vivaapp.CapabilityClipboardSensitive),
	}
}
