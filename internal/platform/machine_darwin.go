//go:build darwin

package platform

import (
	"os/exec"
	"strings"
)

// machineID 读 IOPlatformUUID（硬件级，重装系统前不变）。
//
// macOS 没有 /etc/machine-id；IOPlatformUUID 是苹果给每台机器分配的 UUID，
// 由 IOKit 导出，ioreg 一行就能取到。取不到时返回空串，由 feature/lanchat
// 生成随机兜底并持久化（与 Linux 实现的约定一致）。
func machineID() string {
	cmd := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
	HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return parseIOPlatformUUID(string(out))
}

// parseIOPlatformUUID 从 ioreg 输出里取 `"IOPlatformUUID" = "<uuid>"`。
func parseIOPlatformUUID(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		idx := strings.Index(line, `"IOPlatformUUID"`)
		if idx < 0 {
			continue
		}
		rest := line[idx:]
		// 取第一个引号对之后的值（形如 "IOPlatformUUID" = "0A1B-..."）。
		start := strings.IndexByte(rest, '=') + 1
		if start <= 0 {
			continue
		}
		quoted := strings.TrimSpace(rest[start:])
		if len(quoted) >= 2 && quoted[0] == '"' {
			if end := strings.IndexByte(quoted[1:], '"'); end >= 0 {
				return quoted[1 : end+1]
			}
		}
	}
	return ""
}
