//go:build linux

package platform

import (
	"errors"
	"time"
)

// pickScreenColor 在 Linux 上暂不支持屏幕取色。
func pickScreenColor(_ time.Duration) (uint8, uint8, uint8, error) {
	return 0, 0, 0, errors.New("当前平台不支持屏幕取色")
}
