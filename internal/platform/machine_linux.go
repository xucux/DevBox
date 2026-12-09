//go:build linux

package platform

import (
	"os"
	"strings"
)

// machineID 依次读 /etc/machine-id 与 dbus 的副本。
//
// 两者由 systemd 生成，重装系统前保持不变；都读不到时返回空串，
// 由 feature/lanchat 生成随机兜底并持久化。
func machineID() string {
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id
		}
	}
	return ""
}
