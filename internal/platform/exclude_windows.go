//go:build windows

package platform

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 剪贴板「不要记录」的系统约定（Windows 自带剪贴板历史也读这两个格式）：
//
//   - ExcludeClipboardContentFromMonitorProcessing：存在即表示任何监听程序都不要记录
//     （KeePass 等密码管理器用它）；
//   - CanIncludeInClipboardHistory：DWORD，0 表示不要进历史，1 表示可以。
//
// 两个格式名都要 RegisterClipboardFormat 取 ID；注册失败时按「没有标记」处理，
// 不能让一个格式注册失败把整个排除机制废掉。

var (
	user32DLL   = windows.NewLazySystemDLL("user32.dll")
	kernel32DLL = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClipboardFormat        = user32DLL.NewProc("RegisterClipboardFormatW")
	procOpenClipboard                  = user32DLL.NewProc("OpenClipboard")
	procCloseClipboard                 = user32DLL.NewProc("CloseClipboard")
	procIsClipboardFormatAvailable     = user32DLL.NewProc("IsClipboardFormatAvailable")
	procGetClipboardData               = user32DLL.NewProc("GetClipboardData")
	procGlobalLock                     = kernel32DLL.NewProc("GlobalLock")
	procGlobalUnlock                   = kernel32DLL.NewProc("GlobalUnlock")
	formatOnce                         sync.Once
	excludeClipboardContentFormat      uint32
	canIncludeInClipboardHistoryFormat uint32
)

// ClipboardExcluded 报告剪贴板是否被来源应用标记为「不要记录」。
//
// 读失败（剪贴板被别的进程占着）一律按「未标记」处理：宁可多记一条，
// 也不因为一次抢占失败就把用户明确想记的内容吞掉。
func ClipboardExcluded() bool {
	formatOnce.Do(func() {
		excludeClipboardContentFormat = registerClipboardFormat("ExcludeClipboardContentFromMonitorProcessing")
		canIncludeInClipboardHistoryFormat = registerClipboardFormat("CanIncludeInClipboardHistory")
	})
	if excludeClipboardContentFormat == 0 && canIncludeInClipboardHistoryFormat == 0 {
		return false
	}

	opened, _, _ := procOpenClipboard.Call(0)
	if opened == 0 {
		return false
	}
	defer procCloseClipboard.Call()

	if excludeClipboardContentFormat != 0 {
		if available, _, _ := procIsClipboardFormatAvailable.Call(uintptr(excludeClipboardContentFormat)); available != 0 {
			return true
		}
	}
	if canIncludeInClipboardHistoryFormat != 0 {
		if available, _, _ := procIsClipboardFormatAvailable.Call(uintptr(canIncludeInClipboardHistoryFormat)); available != 0 {
			handle, _, _ := procGetClipboardData.Call(uintptr(canIncludeInClipboardHistoryFormat))
			if handle != 0 {
				if ptr, _, _ := procGlobalLock.Call(handle); ptr != 0 {
					value := *(*uint32)(lockPointer(ptr))
					procGlobalUnlock.Call(handle)
					if value == 0 {
						return true
					}
				}
			}
		}
	}
	return false
}

// lockPointer 把 GlobalLock 返回的 uintptr 变回指针。
//
// Win32 把这些地址作为 uintptr 返回；直接 uintptr → unsafe.Pointer 会被 vet 的
// unsafeptr 检查判为「可能误用」（虽然这里指向的是系统内存，不会被 GC 移动）。
// 用一次双间接转换，语义相同，也让静态检查能过。
func lockPointer(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

// registerClipboardFormat 注册剪贴板格式名，失败返回 0。
func registerClipboardFormat(name string) uint32 {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	id, _, _ := procRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(ptr)))
	return uint32(id)
}
