package platform

import (
	"fmt"
	"net"
	"strings"
)

// parseIPv4 解析点分 IPv4 地址；拒绝 IPv6 与 IPv4-mapped 地址。
func parseIPv4(raw string) (net.IP, bool) {
	s := strings.TrimSpace(raw)
	ip := net.ParseIP(s)
	if ip == nil || ip.To4() == nil || strings.Contains(s, ":") {
		return nil, false
	}
	return ip.To4(), true
}

// validateRouteSpec 校验新增路由的参数。
//
// 界面在提交前也会校验一遍并给出本地化提示；这里再兜一次底，
// 避免其它调用方（脚本/测试）绕过校验把非法值送到系统 API。
func validateRouteSpec(spec RouteSpec) (dest, gateway net.IP, err error) {
	var ok bool
	if dest, ok = parseIPv4(spec.Destination); !ok {
		return nil, nil, fmt.Errorf("目的网络格式不正确: %q", spec.Destination)
	}
	if spec.PrefixLen < 0 || spec.PrefixLen > 32 {
		return nil, nil, fmt.Errorf("前缀长度必须在 0–32 之间: %d", spec.PrefixLen)
	}
	if network := dest.Mask(net.CIDRMask(spec.PrefixLen, 32)); !network.Equal(dest) {
		return nil, nil, fmt.Errorf("目的网络 %s 主机位不为 0（应为 %s）", dest, network)
	}
	if gateway, ok = parseIPv4(spec.Gateway); !ok {
		return nil, nil, fmt.Errorf("网关格式不正确: %q", spec.Gateway)
	}
	if spec.InterfaceIndex <= 0 {
		return nil, nil, fmt.Errorf("出口接口无效: %d", spec.InterfaceIndex)
	}
	if spec.Metric < 0 || spec.Metric > 9999 {
		return nil, nil, fmt.Errorf("跃点超出范围: %d", spec.Metric)
	}
	return dest, gateway, nil
}
