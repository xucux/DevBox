//go:build windows

package platform

import (
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// winPoint 对应 Win32 POINT。
type winPoint struct {
	X, Y int32
}

// Win32 常量。
const (
	idcCross                = 32515 // IDC_CROSS
	ocrNormal               = 32512 // OCR_NORMAL
	spiSetCursors           = 0x0057
	spifSendChange          = 0x0002
	vkLeftButton            = 0x01
	vkEscape                = 0x1B
	clrInvalid              = 0xFFFFFFFF
	pickPollInterval        = 15 * time.Millisecond
	pickReleasePollInterval = 20 * time.Millisecond
)

// DLL 句柄懒加载：包级 NewLazySystemDLL 会让 go test 的 PIE 测试二进制在 init
// 阶段以 0xffffffff 退出（fixdoc/2026-12-06-平台包测试二进制异常退出.md）。
var (
	pickOnce sync.Once
	procCursor,
	procDC,
	procPixel,
	procReleaseDC,
	procLoadCursor,
	procCopyIcon,
	procSetSystemCursor,
	procSystemParameters,
	procAsyncKey *windows.LazyProc
)

func loadPickProcs() {
	pickOnce.Do(func() {
		user32 := windows.NewLazySystemDLL("user32.dll")
		gdi32 := windows.NewLazySystemDLL("gdi32.dll")
		procCursor = user32.NewProc("GetCursorPos")
		procDC = user32.NewProc("GetDC")
		procReleaseDC = user32.NewProc("ReleaseDC")
		procLoadCursor = user32.NewProc("LoadCursorW")
		procSetSystemCursor = user32.NewProc("SetSystemCursor")
		procSystemParameters = user32.NewProc("SystemParametersInfoW")
		procAsyncKey = user32.NewProc("GetAsyncKeyState")
		procPixel = gdi32.NewProc("GetPixel")
		procCopyIcon = user32.NewProc("CopyIcon")
	})
}

// pickScreenColor 换十字光标、等用户点击，然后读取该点颜色。
func pickScreenColor(timeout time.Duration) (uint8, uint8, uint8, error) {
	loadPickProcs()
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	// 换光标失败也继续：没有十字至少还能取色。
	_ = setScreenCursor(true)
	defer func() { _ = setScreenCursor(false) }()

	deadline := time.Now().Add(timeout)

	// 启动取色的那次点击可能还没松开，先等它松开，避免立刻读到按钮自身。
	for time.Now().Before(deadline) {
		if escapeDown() {
			return 0, 0, 0, ErrPickCanceled
		}
		if !primaryDown() {
			break
		}
		time.Sleep(pickReleasePollInterval)
	}

	for time.Now().Before(deadline) {
		if escapeDown() {
			return 0, 0, 0, ErrPickCanceled
		}
		if primaryDown() {
			x, y, err := cursorPosition()
			if err != nil {
				return 0, 0, 0, err
			}
			return screenColorAt(x, y)
		}
		time.Sleep(pickPollInterval)
	}
	return 0, 0, 0, ErrPickTimeout
}

// setScreenCursor 把系统箭头换成十字；on=false 时恢复系统默认光标。
func setScreenCursor(on bool) error {
	loadPickProcs()
	if !on {
		// SPI_SETCURSORS 让系统重新加载全部默认光标。
		procSystemParameters.Call(spiSetCursors, 0, 0, spifSendChange)
		return nil
	}
	hCursor, _, _ := procLoadCursor.Call(0, idcCross)
	if hCursor == 0 {
		return fmt.Errorf("加载十字光标失败")
	}
	copied, _, _ := procCopyIcon.Call(hCursor)
	if copied == 0 {
		return fmt.Errorf("复制光标失败")
	}
	ok, _, err := procSetSystemCursor.Call(copied, ocrNormal)
	if ok == 0 {
		return fmt.Errorf("替换系统光标失败: %v", err)
	}
	return nil
}

// cursorPosition 返回鼠标的屏幕坐标（物理像素）。
func cursorPosition() (int, int, error) {
	loadPickProcs()
	var pt winPoint
	if ok, _, err := procCursor.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return 0, 0, fmt.Errorf("读取鼠标位置失败: %v", err)
	}
	return int(pt.X), int(pt.Y), nil
}

// screenColorAt 读取屏幕坐标处的像素。
func screenColorAt(x, y int) (uint8, uint8, uint8, error) {
	loadPickProcs()
	hdc, _, _ := procDC.Call(0)
	if hdc == 0 {
		return 0, 0, 0, fmt.Errorf("无法获取屏幕绘图上下文")
	}
	defer procReleaseDC.Call(0, hdc)

	value, _, _ := procPixel.Call(hdc, uintptr(x), uintptr(y))
	if uint32(value) == clrInvalid {
		return 0, 0, 0, fmt.Errorf("鼠标位置超出屏幕范围")
	}
	// COLORREF 是 0x00BBGGRR。
	c := uint32(value)
	return uint8(c), uint8(c >> 8), uint8(c >> 16), nil
}

// primaryDown 报告鼠标左键是否按下。
func primaryDown() bool { return keyDown(vkLeftButton) }

// escapeDown 报告 Esc 是否按下。
func escapeDown() bool { return keyDown(vkEscape) }

func keyDown(vk uintptr) bool {
	loadPickProcs()
	value, _, _ := procAsyncKey.Call(vk)
	return int16(uint16(value)) < 0 // 最高位为 1 表示按下
}
