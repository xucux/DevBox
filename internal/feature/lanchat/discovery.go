package lanchat

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// 扫描日志上限、应答限频与 253 地址扫描周期。
const (
	scanLogLimit            = 200
	scanAnnounceLogInterval = 10 * time.Second
	subnetSweepInterval     = 60 * time.Second
)

// 扫描事件类型。
const (
	scanEventListen       = "listen"
	scanEventProbeSend    = "probeSend"
	scanEventSeedSend     = "seedSend"
	scanEventReplySend    = "replySend"
	scanEventProbeRecv    = "probeRecv"
	scanEventAnnounceRecv = "announceRecv"
	scanEventByeRecv      = "byeRecv"
	scanEventSweep        = "sweep"
	scanEventError        = "error"
)

// scanTarget 是一个扫描目标：网卡、子网与广播地址。
type scanTarget struct {
	Interface string
	Subnet    string
	Broadcast string
}

// scanEvent 是一条发现扫描记录。
type scanEvent struct {
	Time   time.Time
	Kind   string
	Target string
	Peer   string
}

func (e *Engine) startDiscovery() {
	e.mu.RLock()
	port := e.cfg.UDPPort
	e.mu.RUnlock()

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	if err != nil {
		e.setError(fmt.Sprintf("UDP 端口 %d 不可用: %v", port, err))
		e.recordScan(scanEventError, fmt.Sprintf(":%d", port), err.Error())
		return
	}

	e.mu.Lock()
	e.udp = conn
	e.udpPort = conn.LocalAddr().(*net.UDPAddr).Port
	udpPort := e.udpPort
	e.mu.Unlock()
	e.recordScan(scanEventListen, fmt.Sprintf(":%d", udpPort), "")

	e.wg.Add(2)
	go func() {
		defer e.wg.Done()
		e.udpReadLoop(conn)
	}()
	go func() {
		defer e.wg.Done()
		e.broadcastLoop(conn)
	}()
}

func (e *Engine) setError(message string) {
	e.mu.Lock()
	e.errText = message
	e.mu.Unlock()
	if e.log != nil {
		e.log.Warn("局域网聊天网络异常", "err", message)
	}
	e.Notify()
}

func (e *Engine) udpReadLoop(conn *net.UDPConn) {
	buf := make([]byte, 2048)
	for {
		size, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		var msg discoveryMsg
		if json.Unmarshal(buf[:size], &msg) != nil {
			continue
		}
		if msg.Version != discoveryVersion || msg.NodeID == "" || msg.NodeID == e.ident.NodeID {
			continue
		}
		peerName := scanPeerName(msg, from)
		switch msg.Kind {
		case kindProbe:
			// 单播探测被视为「对方主动找到了我」：隐身也回应，否则手动加 IP 永远连不上。
			e.upsertFromDiscovery(msg, from)
			e.recordScan(scanEventProbeRecv, from.IP.String(), peerName)
			e.replyAnnounce(conn, from)
		case kindAnnounce:
			if msg.Invisible {
				continue
			}
			e.upsertFromDiscovery(msg, from)
			e.recordAnnounce(msg.NodeID, from.IP.String(), peerName)
		case kindBye:
			e.removePeer(msg.NodeID)
			e.recordScan(scanEventByeRecv, from.IP.String(), peerName)
		}
	}
}

func (e *Engine) broadcastLoop(conn *net.UDPConn) {
	// 启动时先探测一次：已经在线的节点会立即回应，不用等 5 秒广播周期。
	// 隐身模式不向广播域暴露自己，只走手动地址的单播探测。
	if e.visibility() != VisibilityInvisible {
		e.broadcast(kindProbe)
	}

	ticker := time.NewTicker(announceInterval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			if e.visibility() == VisibilityInvisible {
				continue
			}
			e.broadcast(kindAnnounce)
		}
	}
}

func (e *Engine) visibility() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.Visibility
}

func (e *Engine) broadcast(kind string) {
	e.mu.RLock()
	conn := e.udp
	msg := e.discoveryMsgLocked(kind)
	e.mu.RUnlock()
	if conn == nil {
		return
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	// 端口偏移后，对端可能仍监听默认端口或 +100，两个都发一遍才能互相发现。
	for _, candidate := range e.probeUDPPorts() {
		for _, addr := range broadcastAddrs(candidate) {
			udpAddr, err := net.ResolveUDPAddr("udp4", addr)
			if err != nil {
				if kind == kindProbe {
					e.recordScan(scanEventError, addr, err.Error())
				}
				continue
			}
			if _, err := conn.WriteToUDP(payload, udpAddr); err != nil {
				if kind == kindProbe {
					e.recordScan(scanEventError, addr, err.Error())
				}
				continue
			}
			if kind == kindProbe {
				e.recordScan(scanEventProbeSend, addr, "")
			}
		}
	}
}

func (e *Engine) probeSeeds() {
	e.mu.RLock()
	conn := e.udp
	seeds := append([]*manualSeed(nil), e.seeds...)
	msg := e.discoveryMsgLocked(kindProbe)
	e.mu.RUnlock()
	if conn == nil || len(seeds) == 0 {
		return
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for _, seed := range seeds {
		for _, port := range e.probeUDPPorts() {
			target := net.JoinHostPort(seed.host, strconv.Itoa(port))
			addr, err := net.ResolveUDPAddr("udp4", target)
			if err != nil {
				e.recordScan(scanEventError, target, err.Error())
				continue
			}
			if _, err := conn.WriteToUDP(payload, addr); err != nil {
				e.recordScan(scanEventError, target, err.Error())
				continue
			}
			e.recordScan(scanEventSeedSend, target, "")
		}
	}
}

func (e *Engine) replyAnnounce(conn *net.UDPConn, to *net.UDPAddr) {
	e.mu.RLock()
	msg := e.discoveryMsgLocked(kindAnnounce)
	e.mu.RUnlock()
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	if _, err := conn.WriteToUDP(payload, to); err != nil {
		e.recordScan(scanEventError, to.String(), err.Error())
		return
	}
	e.recordScan(scanEventReplySend, to.String(), "")
}

// scanPeerName 生成日志里的对端名称：匿名或没有昵称时只显示 IP。
func scanPeerName(msg discoveryMsg, from *net.UDPAddr) string {
	ip := from.IP.String()
	if msg.Anonymous || strings.TrimSpace(msg.Nick) == "" {
		return ip
	}
	return msg.Nick + " (" + ip + ")"
}

func (e *Engine) sendBye() {
	e.mu.RLock()
	conn := e.udp
	msg := e.discoveryMsgLocked(kindBye)
	e.mu.RUnlock()
	if conn == nil {
		return
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for _, candidate := range e.probeUDPPorts() {
		for _, addr := range broadcastAddrs(candidate) {
			udpAddr, err := net.ResolveUDPAddr("udp4", addr)
			if err != nil {
				continue
			}
			_, _ = conn.WriteToUDP(payload, udpAddr)
		}
	}
}

// probeUDPPorts 返回探测要发送的 UDP 端口：
// 默认端口、偏移 +100、以及本机实际监听端口（去重）。
func (e *Engine) probeUDPPorts() []int {
	e.mu.RLock()
	actual := e.udpPort
	e.mu.RUnlock()

	candidates := []int{DefaultUDPPort, DefaultUDPPort + 100}
	if actual > 0 {
		candidates = append(candidates, actual)
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(candidates))
	for _, port := range candidates {
		if port <= 0 || port > 65535 || seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
	}
	return out
}

// discoveryMsgLocked 必须在持有读锁时调用。
func (e *Engine) discoveryMsgLocked(kind string) discoveryMsg {
	nick := e.cfg.Nickname
	signature := e.cfg.Signature
	anonymous := e.cfg.Visibility == VisibilityAnonymous
	invisible := e.cfg.Visibility == VisibilityInvisible
	if anonymous {
		// 匿名模式连签名一起藏起来：签名常常写着真名或公司。
		nick, signature = "", ""
	}
	h5Port := 0
	if e.cfg.H5.Enabled {
		h5Port = e.cfg.H5.Port
	}
	return discoveryMsg{
		Version:    discoveryVersion,
		Kind:       kind,
		NodeID:     e.ident.NodeID,
		Nick:       nick,
		Signature:  signature,
		Role:       e.role,
		Epoch:      e.epoch,
		TCPPort:    e.tcpPort,
		H5Port:     h5Port,
		Anonymous:  anonymous,
		Invisible:  invisible,
		AppVersion: e.appVersion,
		TS:         time.Now().Unix(),
	}
}

func (e *Engine) upsertFromDiscovery(msg discoveryMsg, from *net.UDPAddr) {
	now := time.Now()
	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		return
	}
	p := e.nodes[msg.NodeID]
	created := p == nil
	if created {
		p = &peer{info: PeerView{NodeID: msg.NodeID}}
		e.nodes[msg.NodeID] = p
	}
	p.info.IP = from.IP.String()
	if msg.TCPPort > 0 {
		p.info.TCPPort = msg.TCPPort
	}
	p.info.Nick = msg.Nick
	p.info.AvatarVer = msg.AvatarVer
	p.info.Role = msg.Role
	p.info.Epoch = msg.Epoch
	p.info.Anonymous = msg.Anonymous
	p.info.Invisible = msg.Invisible
	if msg.AppVersion != "" {
		p.info.AppVersion = msg.AppVersion
	}
	p.udpSeen = now
	if !p.manual {
		p.manual = e.marksManualLocked(p.info.IP, p.info.TCPPort)
	}
	if msg.Epoch > e.epoch {
		e.epoch = msg.Epoch
	}
	e.mu.Unlock()
	if created {
		e.Notify()
	}
}

func (e *Engine) removePeer(nodeID string) {
	e.mu.Lock()
	p := e.nodes[nodeID]
	var conn *peerConn
	if p != nil {
		conn = p.conn
		p.conn = nil
		p.info.Connected = false
	}
	delete(e.nodes, nodeID)
	e.recomputeRoleLocked()
	e.mu.Unlock()
	if conn != nil {
		conn.close()
	}
	e.Notify()
}

// broadcastAddrs 返回有限广播地址与各网卡的定向广播地址。
func broadcastAddrs(port int) []string {
	targets := scanTargets(port)
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		out = append(out, target.Broadcast)
	}
	return out
}

// sweepSubnet 是一轮主动扫描覆盖的子网与主机地址。
type sweepSubnet struct {
	Label string
	Hosts []string
}

// sweepSubnets 枚举每个网卡的 IPv4 子网；大于 /24 时只扫本机所在 /24。
func sweepSubnets() []sweepSubnet {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []sweepSubnet
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To4()
			if ip == nil {
				continue
			}
			mask := ipnet.Mask
			ones, bits := mask.Size()
			if bits != 32 {
				continue
			}
			// /16 之类的大网段逐个扫会太多，收敛到本机所在的 /24。
			if ones < 24 {
				mask = net.CIDRMask(24, 32)
				ones = 24
			}
			label := fmt.Sprintf("%s/%d", ip.Mask(mask).String(), ones)
			if seen[label] {
				continue
			}
			seen[label] = true
			if hosts := hostsInSubnet(ip, mask); len(hosts) > 0 {
				out = append(out, sweepSubnet{Label: label, Hosts: hosts})
			}
		}
	}
	return out
}

// hostsInSubnet 列出子网内可用主机地址（排除网络号、广播地址与本机），最多 253 个。
func hostsInSubnet(self net.IP, mask net.IPMask) []string {
	self4 := self.To4()
	if self4 == nil {
		return nil
	}
	if ones, bits := mask.Size(); bits == 32 && ones < 24 {
		// 大网段收敛到本机所在 /24，最多扫 253 个地址。
		mask = net.CIDRMask(24, 32)
	}
	network := self4.Mask(mask).To4()
	if network == nil {
		return nil
	}
	broadcast := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		broadcast[i] = network[i] | ^mask[i]
	}
	start := ip4ToUint(network) + 1
	end := ip4ToUint(broadcast) - 1 // 去掉广播地址
	if end < start {
		return nil
	}
	selfValue := ip4ToUint(self4)
	const maxHosts = 253
	out := make([]string, 0, maxHosts)
	for ip := start; ip <= end && len(out) < maxHosts; ip++ {
		if ip == selfValue {
			continue
		}
		out = append(out, uintToIP(ip).String())
	}
	return out
}

func ip4ToUint(ip net.IP) uint32 {
	v := ip.To4()
	if v == nil {
		return 0
	}
	return uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
}

func uintToIP(v uint32) net.IP {
	return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// probeSubnets 向每个子网的主机逐个发送单播探测，作为广播之外的主动发现。
func (e *Engine) probeSubnets() {
	e.mu.RLock()
	conn := e.udp
	running := e.running
	msg := e.discoveryMsgLocked(kindProbe)
	e.mu.RUnlock()
	if !running || conn == nil {
		return
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	ports := e.probeUDPPorts()
	for _, subnet := range sweepSubnets() {
		sent := 0
		for _, host := range subnet.Hosts {
			for _, port := range ports {
				addr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(host, strconv.Itoa(port)))
				if err != nil {
					continue
				}
				if _, err := conn.WriteToUDP(payload, addr); err == nil {
					sent++
				}
			}
		}
		e.recordScan(scanEventSweep, subnet.Label, strconv.Itoa(sent))
	}
}

// scanTargets 列出本次扫描覆盖的网卡、子网与广播地址。
//
// 首条固定为 255.255.255.255 全局广播；其余按网卡枚举 IPv4 子网，
// 网络号用于弹窗展示「扫了哪些网段」，广播地址用于真实发送。
func scanTargets(port int) []scanTarget {
	global := scanTarget{Broadcast: fmt.Sprintf("255.255.255.255:%d", port)}
	seen := map[string]bool{global.Broadcast: true}
	out := []scanTarget{global}

	interfaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To4()
			mask := ipnet.Mask
			if ip == nil || len(mask) != 4 {
				continue
			}
			ones, _ := mask.Size()
			broadcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				broadcast[i] = ip[i] | ^mask[i]
			}
			text := fmt.Sprintf("%s:%d", broadcast.String(), port)
			if seen[text] {
				continue
			}
			seen[text] = true
			out = append(out, scanTarget{
				Interface: iface.Name,
				Subnet:    fmt.Sprintf("%s/%d", ip.Mask(mask).String(), ones),
				Broadcast: text,
			})
		}
	}
	return out
}
