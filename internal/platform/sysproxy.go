package platform

import (
	"fmt"
	"strconv"
	"strings"
)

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

// splitHostPort 把 127.0.0.1:8888 拆成平台代理设置需要的 host 与 port 两段。
func splitHostPort(server string) (host, port string, err error) {
	idx := strings.LastIndexByte(server, ':')
	if idx <= 0 || idx == len(server)-1 {
		return "", "", fmt.Errorf("代理地址格式不对: %s", server)
	}
	host = strings.Trim(server[:idx], "[]")
	port = server[idx+1:]
	if _, convErr := strconv.Atoi(port); convErr != nil {
		return "", "", fmt.Errorf("代理端口不是数字: %s", port)
	}
	return host, port, nil
}

// parseNetworkSetupProxy 解析 macOS `networksetup -getwebproxy <服务>` 的输出：
//
//	Enabled: Yes
//	Server: 127.0.0.1
//	Port: 8888
//	Authenticated Proxy Enabled: 0
//
// 返回是否启用与「host:port」形式的地址（未启用或信息不全时地址为空）。
func parseNetworkSetupProxy(output string) (enabled bool, server string) {
	var host, port string
	for _, line := range strings.Split(output, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		switch key {
		case "enabled":
			enabled = strings.EqualFold(val, "yes") || val == "1" || strings.EqualFold(val, "true")
		case "server":
			host = val
		case "port":
			port = val
		}
	}
	if !enabled || host == "" || port == "" {
		return enabled, ""
	}
	return true, host + ":" + port
}

// pickNetworkService 从 `networksetup -listallnetworkservices` 的输出里挑第一个可用服务：
// 首行是说明文字（以 An asterisk 开头），带 * 前缀的服务是已停用的，跳过。
func pickNetworkService(output string) string {
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if i == 0 && strings.HasPrefix(strings.TrimSpace(line), "An asterisk") {
			continue
		}
		name := strings.TrimSpace(line)
		if name == "" || strings.HasPrefix(name, "*") {
			continue
		}
		return name
	}
	return ""
}
