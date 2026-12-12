package lanchat

import (
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

func TestPingAddrMeasuresLocalListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("本机监听不可用: %v", err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	cost, ok := pingAddr(listener.Addr().String(), 500*time.Millisecond)
	if !ok {
		t.Fatal("本地监听端口应连得上")
	}
	// 同机连接常常一个时钟刻度内就完成，耗时为 0 是正常结果（界面显示 `0 ms`）。
	if cost < 0 || cost > 500*time.Millisecond {
		t.Fatalf("耗时不合理: %v", cost)
	}
	// 空地址立即失败，不发起连接。
	if _, ok := pingAddr("", time.Second); ok {
		t.Fatal("空地址应算失败")
	}
}

func TestPingAddrFailsOnClosedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("本机监听不可用: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close() // 端口已关闭：握手必然失败
	if _, ok := pingAddr(addr, 300*time.Millisecond); ok {
		t.Fatalf("已关闭的端口不该连通: %s", addr)
	}
}

func TestPingBadgeStates(t *testing.T) {
	f := testFeature()
	theme := kit.Build(kit.ThemeMono, false)

	// 没测过：不展示。
	if _, _, show := f.pingBadge("n1", theme); show {
		t.Fatal("没测过的节点不该有延迟文案")
	}

	f.pings = map[string]pingResult{"n1": {}}
	if text, _, show := f.pingBadge("n1", theme); !show || text != "…" {
		t.Fatalf("测量中应显示省略号: %q show=%v", text, show)
	}

	f.pings["n1"] = pingResult{at: time.Now(), ok: false}
	if text, _, show := f.pingBadge("n1", theme); !show || text != "—" {
		t.Fatalf("连不上应显示破折号: %q show=%v", text, show)
	}

	f.pings["n1"] = pingResult{at: time.Now(), ok: true, cost: 12 * time.Millisecond}
	text, color, show := f.pingBadge("n1", theme)
	if !show || text != strconv.Itoa(12)+" ms" {
		t.Fatalf("正常延迟文案 = %q show=%v", text, show)
	}
	if color != theme.Success {
		t.Fatalf("快档应给成功色: %+v", color)
	}

	if got := pingColor(theme, 120*time.Millisecond); got != theme.Warning {
		t.Fatalf("中档应给警告色")
	}
	if got := pingColor(theme, 400*time.Millisecond); got != theme.Danger {
		t.Fatalf("慢档应给危险色")
	}
}

func TestStartPingAllResetsResults(t *testing.T) {
	f := testFeature()
	// 没有引擎：目标为空，但也要把上一轮的数值清掉，避免行上挂着旧数字。
	f.engine = nil
	f.pings = map[string]pingResult{"old": {at: time.Now(), ok: true, cost: time.Millisecond}}
	f.startPingAll()
	if len(f.pings) != 0 {
		t.Fatalf("重测应从空表开始: %+v", f.pings)
	}
	if _, _, show := f.pingBadge("old", kit.Build(kit.ThemeMono, false)); show {
		t.Fatal("旧结果不该再展示")
	}
}
