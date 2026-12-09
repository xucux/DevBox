//go:build darwin

package platform

import (
	"errors"
	"time"
)

// pickScreenColor 在 macOS 上暂不支持屏幕取色。
//
// macOS 10.15 起有 NSColorSampler（系统吸管面板），但它只能通过 cgo / Objective-C
// 调用，而 internal/platform 的约束是「只依赖 x/sys 与标准库」（AGENTS §3）。
// 等哪天愿意给这一小块开后门（另起 platform/native 子包）再实现。
func pickScreenColor(_ time.Duration) (uint8, uint8, uint8, error) {
	return 0, 0, 0, errors.New("当前平台不支持屏幕取色")
}
