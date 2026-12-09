//go:build windows

package platform

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// machineID 读 HKLM\SOFTWARE\Microsoft\Cryptography\MachineGuid。
//
// 该键普通用户可读、安装系统时生成，换 IP / 改主机名都不变。
// WOW64_64KEY：32 位进程也读 64 位视图，避免拿到 WOW6432Node 下的另一份值。
func machineID() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, err := key.GetStringValue("MachineGuid")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}
