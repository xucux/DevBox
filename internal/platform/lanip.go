package platform

import "net"

// LanIPv4s 返回本机可用的局域网 IPv4 地址：只含已启用的非回环网卡，私有网段排在前面。
//
// 用于「连接设备」弹窗展示手机要填的代理地址与二维码；取不到时返回空切片。
func LanIPv4s() []string { return lanIPv4s() }

func lanIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var private, other []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if ip.IsPrivate() {
				private = append(private, ip.String())
			} else {
				other = append(other, ip.String())
			}
		}
	}
	return append(private, other...)
}
