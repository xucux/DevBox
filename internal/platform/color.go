package platform

import (
	"errors"
	"time"
)

// 屏幕取色的跨平台声明。
//
// Windows 支持全局吸管（换系统光标 + 轮询左键）；Linux 暂不支持，调用方应把错误展示给用户。

// 取色流程的可识别结果：调用方可以区分「用户取消」与真正的失败。
var (
	ErrPickCanceled = errors.New("已取消取色")
	ErrPickTimeout  = errors.New("取色超时")
)

// PickScreenColor 等待用户点击屏幕，返回点击位置的 RGB。
//
// 调用期间 Windows 会把系统光标换成十字；Esc、timeout 或失败都会恢复。
func PickScreenColor(timeout time.Duration) (r, g, b uint8, err error) {
	return pickScreenColor(timeout)
}
