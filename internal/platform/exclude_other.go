//go:build !windows

package platform

// ClipboardExcluded 在非 Windows 平台恒为 false：没有对应的系统级「不要记录」约定，
// 排除逻辑交给「忽略应用」与「跳过疑似敏感」两项设置（D-03：Linux 只保证可编译）。
func ClipboardExcluded() bool { return false }
