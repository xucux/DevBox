package lanchat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"testing"
	"time"
)

// skipInCI 在 CI 环境跳过「起真实引擎/HTTP 服务 + waitFor 轮询」的用例。
//
// 这类用例在 CI 慢 runner 上有竞态假失败史：2026-12-10 的 beta.2，文件传输测试
// 两平台同时挂（本地稳定绿），根因是引擎 goroutine 与测试 goroutine 的时序竞态
// （fixdoc/2026-12-10-CI文件传输测试假失败.md）。它们依赖的真实 TCP/HTTP 行为
// 无法用更快的确定性断言替代，先在 CI 关闭、本地保留执行（GitHub Actions 会注入
// CI=true 环境变量）。修复竞态并观察稳定后可逐条恢复。
func skipInCI(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Skip("CI 跳过（真实网络/时序敏感，本地仍执行）：" + why)
	}
}

func TestElect(t *testing.T) {
	leader, standby := elect([]string{"C", "A", "B"})
	if leader != "A" || standby != "B" {
		t.Fatalf("elect = %q/%q", leader, standby)
	}
	leader, standby = elect([]string{"B"})
	if leader != "B" || standby != "" {
		t.Fatalf("single elect = %q/%q", leader, standby)
	}
	leader, standby = elect(nil)
	if leader != "" || standby != "" {
		t.Fatalf("empty elect = %q/%q", leader, standby)
	}
}

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	want := helloMsg{NodeID: "ABCDEFGHIJKLMNOP", Nick: "dev", Role: RoleLeader, Epoch: 3, TCPPort: 38472, Nonce: "n1"}
	if err := writeFrame(&buf, frameHello, want); err != nil {
		t.Fatal(err)
	}

	typ, payload, err := readFrame(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if typ != frameHello {
		t.Fatalf("frame type = %d", typ)
	}
	var got helloMsg
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("frame payload = %+v, want %+v", got, want)
	}
}

func TestParseManualSeed(t *testing.T) {
	seed, err := parseManualSeed("192.168.1.20", DefaultUDPPort)
	if err != nil {
		t.Fatal(err)
	}
	if seed.tcpPort != DefaultTCPPort || seed.tcpAddr != fmt.Sprintf("192.168.1.20:%d", DefaultTCPPort) {
		t.Fatalf("seed = %+v", seed)
	}

	seed, err = parseManualSeed("10.0.0.5:5000", DefaultUDPPort)
	if err != nil {
		t.Fatal(err)
	}
	if seed.tcpPort != 5000 || seed.tcpAddr != "10.0.0.5:5000" {
		t.Fatalf("seed = %+v", seed)
	}

	for _, raw := range []string{"", "10.0.0.5:0", "10.0.0.5:70000", "::1"} {
		if _, err := parseManualSeed(raw, DefaultUDPPort); err == nil {
			t.Fatalf("%q should be rejected", raw)
		}
	}
}

// TestEngineClusterElection 用三个环回节点验证发现、选主与主节点退出后的接管。
func TestEngineClusterElection(t *testing.T) {
	skipInCI(t, "3 节点选主与 failover 依赖真实 TCP 收敛时序")
	const nodes = 3
	tcpPorts := make([]int, nodes)
	for i := 0; i < nodes; i++ {
		tcpPorts[i] = freeTCPPort(t)
	}

	engines := make([]*Engine, nodes)
	ids := make([]string, nodes)
	for i := 0; i < nodes; i++ {
		identity, err := ensureIdentity(t.TempDir(), fmt.Sprintf("machine-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = identity.NodeID

		peers := make([]string, 0, nodes-1)
		for j := 0; j < nodes; j++ {
			if i == j {
				continue
			}
			peers = append(peers, fmt.Sprintf("127.0.0.1:%d", tcpPorts[j]))
		}
		cfg := DefaultConfig()
		cfg.Enabled = true
		cfg.Nickname = fmt.Sprintf("node-%d", i)
		cfg.TCPPort = tcpPorts[i]
		// 关掉 UDP 发现：本机可能开着真实 DevBox，广播会拉进无关节点。
		cfg.UDPPort = -1
		cfg.ManualPeers = peers
		engines[i] = NewEngine(EngineDeps{Identity: identity, Config: cfg})
	}
	defer func() {
		for _, engine := range engines {
			engine.Stop()
		}
	}()

	for i, engine := range engines {
		if err := engine.Start(); err != nil {
			t.Fatalf("engine %d start: %v", i, err)
		}
	}

	// 10 秒内应形成全连接，并选出 1 主 1 从 1 普通节点。
	ok := waitFor(t, 10*time.Second, func() bool {
		for _, engine := range engines {
			if connectedPeers(engine.Snapshot()) != nodes-1 {
				return false
			}
		}
		leaders, standbys, followers := roleCounts(engines)
		return leaders == 1 && standbys == 1 && followers == 1
	})
	if !ok {
		t.Fatalf("cluster did not converge: %s", describe(engines))
	}

	// 找到主节点并停掉它，剩余节点应在 8 秒内接管。
	leaderIndex := -1
	for i, engine := range engines {
		if engine.Snapshot().Role == RoleLeader {
			leaderIndex = i
			break
		}
	}
	if leaderIndex < 0 {
		t.Fatalf("no leader: %s", describe(engines))
	}

	survivors := make([]*Engine, 0, nodes-1)
	expectedLeader := ""
	for i, engine := range engines {
		if i == leaderIndex {
			continue
		}
		survivors = append(survivors, engine)
		if expectedLeader == "" || ids[i] < expectedLeader {
			expectedLeader = ids[i]
		}
	}
	engines[leaderIndex].Stop()

	ok = waitFor(t, 8*time.Second, func() bool {
		leaders, _, _ := roleCounts(survivors)
		if leaders != 1 {
			return false
		}
		for _, engine := range survivors {
			if engine.Snapshot().Role == RoleLeader {
				return engine.ident.NodeID == expectedLeader
			}
		}
		return false
	})
	if !ok {
		t.Fatalf("standby did not take over: %s", describe(survivors))
	}
}

func connectedPeers(snapshot Snapshot) int {
	count := 0
	for _, peer := range snapshot.Peers {
		if peer.Connected {
			count++
		}
	}
	return count
}

func roleCounts(engines []*Engine) (leaders, standbys, followers int) {
	for _, engine := range engines {
		switch engine.Snapshot().Role {
		case RoleLeader:
			leaders++
		case RoleStandby:
			standbys++
		case RoleFollower:
			followers++
		}
	}
	return leaders, standbys, followers
}

func describe(engines []*Engine) string {
	var buf bytes.Buffer
	for i, engine := range engines {
		snapshot := engine.Snapshot()
		fmt.Fprintf(&buf, "[%d] running=%v role=%s epoch=%d peers=%d err=%q; ", i, snapshot.Running, snapshot.Role, snapshot.Epoch, connectedPeers(snapshot), snapshot.Err)
	}
	return buf.String()
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	return port
}

// 未启动时刷新探测应是空操作：不广播、不 panic（联系人页「刷新」按钮可能先被点到）。
func TestProbeNowBeforeStartIsNoop(t *testing.T) {
	e := NewEngine(EngineDeps{Identity: Identity{NodeID: "SELFNODE00000000"}, Config: DefaultConfig()})
	e.ProbeNow()
	e.ProbeNow()
}
