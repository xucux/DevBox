package lanchat

import (
	"strconv"

	"net"
)

// 端口偏移策略：默认端口组被占用时，整组 +100 再试，最多偏移 300。
const (
	lanPortOffset    = 100
	lanPortMaxOffset = 300
)

// choosePortGroup 挑选一组可用的 UDP/TCP/H5 端口。
//
// needH5 为真时三端口必须同时可用；ignore 里的端口视为可用（例如本机 H5 已在监听）。
// 返回选中的配置、偏移量与是否找到可用端口。
func choosePortGroup(cfg Config, needH5 bool, ignore map[int]bool) (Config, int, bool) {
	baseUDP, baseTCP, baseH5 := cfg.UDPPort, cfg.TCPPort, cfg.H5.Port
	for offset := 0; offset <= lanPortMaxOffset; offset += lanPortOffset {
		udpPort, tcpPort, h5Port := baseUDP+offset, baseTCP+offset, baseH5+offset
		if udpPort > 65535 || tcpPort > 65535 || h5Port > 65535 {
			break
		}
		if !ignore[udpPort] && !udpPortFree(udpPort) {
			continue
		}
		if !ignore[tcpPort] && !tcpPortFree("", tcpPort) {
			continue
		}
		if needH5 && !ignore[h5Port] && !tcpPortFree(cfg.H5.IP, h5Port) {
			continue
		}
		next := cfg
		next.UDPPort, next.TCPPort = udpPort, tcpPort
		if needH5 {
			next.H5.Port = h5Port
		}
		return next, offset, true
	}
	return cfg, 0, false
}

// chooseH5Port 只给 H5 挑端口；引擎已启动时不能再改 UDP/TCP，所以单独处理。
func chooseH5Port(cfg Config) (int, int, bool) {
	base := cfg.H5.Port
	for offset := 0; offset <= lanPortMaxOffset; offset += lanPortOffset {
		port := base + offset
		if port > 65535 {
			break
		}
		if tcpPortFree(cfg.H5.IP, port) {
			return port, offset, true
		}
	}
	return base, 0, false
}

// pickLanPortGroup 在引擎启动前选好端口组；被占用时提示偏移结果。
func (f *Feature) pickLanPortGroup() {
	ignore := map[int]bool{}
	if h5 := f.currentH5(); h5 != nil {
		// 本机 H5 已经在跑，不要再把它当成冲突。
		ignore[h5.port] = true
	}
	cfg, offset, ok := choosePortGroup(f.cfg, f.cfg.H5.Enabled, ignore)
	if !ok {
		f.toastError(f.deps.I18n.T("lanchat.portsUnavailable"))
		f.invalidate()
		return
	}
	f.cfg = cfg
	f.h5PortText = strconv.Itoa(cfg.H5.Port)
	if offset > 0 {
		f.noticePortsShifted()
	}
}

// pickH5Port 在 H5 启动前单独挑端口。
func (f *Feature) pickH5Port() {
	port, offset, ok := chooseH5Port(f.cfg)
	if !ok {
		f.toastError(f.deps.I18n.T("lanchat.portsUnavailable"))
		f.invalidate()
		return
	}
	f.cfg.H5.Port = port
	f.h5PortText = strconv.Itoa(port)
	if offset > 0 {
		f.noticePortsShifted()
	}
}

// noticePortsShifted 在设置页提示端口已偏移。
func (f *Feature) noticePortsShifted() {
	f.noticeText = f.deps.I18n.Tf("lanchat.portsShifted",
		"udp", strconv.Itoa(f.cfg.UDPPort),
		"tcp", strconv.Itoa(f.cfg.TCPPort),
		"h5", strconv.Itoa(f.cfg.H5.Port),
	)
}

// udpPortFree 尝试绑定 UDP 端口后立即释放。
func udpPortFree(port int) bool {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// tcpPortFree 尝试绑定 TCP 端口后立即释放；host 为空表示所有网卡。
func tcpPortFree(host string, port int) bool {
	listener, err := net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}
