//go:build windows

package platform

import (
	"fmt"
	"syscall"
	"unsafe"
)

var shellExecuteWProc = syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")

// openPath 调 ShellExecuteW("open") 用文件关联的默认程序打开。
func openPath(path string) error {
	if err := shellExecuteWProc.Find(); err != nil {
		return err
	}
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	const swShowNormal = 1
	result, _, callErr := shellExecuteWProc.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0,
		0,
		swShowNormal,
	)
	// ShellExecute 的返回值大于 32 才是成功，其余是错误码。
	if result <= 32 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return callErr
		}
		return fmt.Errorf("ShellExecute 返回错误码 %d", result)
	}
	return nil
}
