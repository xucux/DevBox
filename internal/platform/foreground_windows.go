//go:build windows

package platform

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// ForegroundApp 返回当前前台窗口所属进程的可执行文件名（如 chrome.exe）。
//
// 用于剪贴板历史的「来源应用」展示：复制动作发生时抓一次，取不到就返回空串。
// 只读进程路径，不注入、不挂钩子。
func ForegroundApp() string {
	hwnd := windows.GetForegroundWindow()
	if hwnd == 0 {
		return ""
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
		return ""
	}

	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	name := windows.UTF16ToString(buf[:size])
	if name == "" {
		return ""
	}
	return filepath.Base(strings.ReplaceAll(name, `\`, string(filepath.Separator)))
}
