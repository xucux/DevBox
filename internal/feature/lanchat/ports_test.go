package lanchat

import (
	"fmt"
	"net"
	"testing"
)

func TestHostsInSubnetReturns253(t *testing.T) {
	hosts := hostsInSubnet(net.ParseIP("192.168.1.23"), net.CIDRMask(24, 32))
	if len(hosts) != 253 {
		t.Fatalf("hosts = %d, want 253", len(hosts))
	}
	has := func(ip string) bool {
		for _, host := range hosts {
			if host == ip {
				return true
			}
		}
		return false
	}
	if has("192.168.1.23") {
		t.Fatal("self address should be skipped")
	}
	if has("192.168.1.0") || has("192.168.1.255") {
		t.Fatal("network/broadcast address should be skipped")
	}
	if !has("192.168.1.1") || !has("192.168.1.254") {
		t.Fatal("first/last usable host missing")
	}
}

func TestHostsInSubnetClampsLargeNetworks(t *testing.T) {
	// /16 只扫本机所在 /24，避免 6 万多个地址。
	hosts := hostsInSubnet(net.ParseIP("10.20.30.40"), net.CIDRMask(16, 32))
	if len(hosts) != 253 {
		t.Fatalf("hosts = %d, want 253", len(hosts))
	}
	for _, host := range hosts {
		ip := net.ParseIP(host).To4()
		if ip == nil || ip[0] != 10 || ip[1] != 20 || ip[2] != 30 {
			t.Fatalf("host %q escaped the local /24", host)
		}
	}
}

func TestProbeUDPPortsIncludesDefaultAndShifted(t *testing.T) {
	e := NewEngine(EngineDeps{Identity: Identity{NodeID: "self"}, Config: DefaultConfig()})
	e.udpPort = DefaultUDPPort
	ports := e.probeUDPPorts()
	if len(ports) != 2 {
		t.Fatalf("ports = %v, want deduped default/+100", ports)
	}
	if ports[0] != DefaultUDPPort || ports[1] != DefaultUDPPort+100 {
		t.Fatalf("ports = %v", ports)
	}

	e.udpPort = DefaultUDPPort + 100
	if ports := e.probeUDPPorts(); len(ports) != 2 {
		t.Fatalf("shifted ports = %v", ports)
	}

	e.udpPort = 50000
	if ports := e.probeUDPPorts(); len(ports) != 3 {
		t.Fatalf("custom ports = %v, want 3 candidates", ports)
	}
}

func TestChoosePortGroupShiftsBy100WhenBusy(t *testing.T) {
	base, ok := freePortBase(t)
	if !ok {
		t.Skip("no free port group available")
	}
	cfg := DefaultConfig()
	cfg.UDPPort = base
	cfg.TCPPort = base + 1
	cfg.H5.Port = base + 2
	cfg.H5.Enabled = true

	blocker, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: base})
	if err != nil {
		t.Fatalf("occupy udp %d: %v", base, err)
	}
	defer blocker.Close()

	got, offset, found := choosePortGroup(cfg, true, nil)
	if !found {
		t.Fatal("choosePortGroup found nothing")
	}
	if offset != lanPortOffset {
		t.Fatalf("offset = %d, want %d", offset, lanPortOffset)
	}
	if got.UDPPort != base+100 || got.TCPPort != base+101 || got.H5.Port != base+102 {
		t.Fatalf("shifted ports = %d/%d/%d", got.UDPPort, got.TCPPort, got.H5.Port)
	}
}

func TestChooseH5PortShiftsBy100WhenBusy(t *testing.T) {
	base := 0
	for port := 43000; port < 60000; port += 100 {
		if tcpPortFree("", port) && tcpPortFree("", port+100) {
			base = port
			break
		}
	}
	if base == 0 {
		t.Skip("no free tcp port pair available")
	}
	cfg := DefaultConfig()
	cfg.H5.Port = base

	blocker, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", base))
	if err != nil {
		t.Fatalf("occupy tcp %d: %v", base, err)
	}
	defer blocker.Close()

	port, offset, ok := chooseH5Port(cfg)
	if !ok || offset != lanPortOffset || port != base+100 {
		t.Fatalf("h5 port = %d, offset = %d, ok = %v", port, offset, ok)
	}
}

// freePortBase 找一个基础端口，使 base/base+1/base+2 与偏移后的同组端口都空闲。
func freePortBase(t *testing.T) (int, bool) {
	t.Helper()
	for base := 43000; base < 60000; base += 100 {
		if udpPortFree(base) && tcpPortFree("", base+1) && tcpPortFree("", base+2) &&
			udpPortFree(base+100) && tcpPortFree("", base+101) && tcpPortFree("", base+102) {
			return base, true
		}
	}
	return 0, false
}
