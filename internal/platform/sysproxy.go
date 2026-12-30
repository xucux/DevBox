package platform

import "strings"

// SystemProxy 是当前用户系统代理设置的一份快照。
//
// 抓包代理接管前先 ReadSystemProxy 存一份，还原时原样写回；Supported 为假表示
// 当前平台没有可自动读写的用户级代理设置（界面据此把手动开关置灰并给手动指引）。
type SystemProxy struct {
	Enable     bool   // 是否启用显式代理
	Server     string // 形如 127.0.0.1:8888
	Override   string // 跳过代理的地址列表（Windows 为分号分隔）
	AutoConfig string // PAC 地址（AutoConfigURL）；接管期间临时清空，快照里有原值
	Supported  bool   // 当前平台能否读写
}

// proxyBypass 是接管系统代理时固定追加的跳过列表。
//
// 包含 <local> 是为了让 localhost/内网直连不走代理，避免本机服务绕一圈代理后失联；
// 还原时整份 Override 写回快照，不保留这些追加项。
var proxyBypass = []string{"localhost", "127.*", "[::1]", "<local>"}

// mergeProxyOverride 把固定跳过项合并进既有 Override（去重、保持原顺序）。
func mergeProxyOverride(existing string) string {
	parts := splitOverride(existing)
	seen := make(map[string]bool, len(parts)+len(proxyBypass))
	for _, p := range parts {
		seen[strings.ToLower(p)] = true
	}
	for _, p := range proxyBypass {
		if seen[strings.ToLower(p)] {
			continue
		}
		seen[strings.ToLower(p)] = true
		parts = append(parts, p)
	}
	return strings.Join(parts, ";")
}

// splitOverride 把分号分隔的跳过列表拆成去空白后的条目。
func splitOverride(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
