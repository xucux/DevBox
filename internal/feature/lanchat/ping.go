package lanchat

import (
	"net"
	"strconv"
	"time"

	"github.com/vivaui/viva/gfx"
)

// 好友延迟（Ping）：对等节点的 TCP 端口做一次握手，量出「连过去要多久」。
//
// 不新增协议帧：TCP 握手在局域网里就是最直观的往返耗时，而且对旧版本完全无害
// （只是多了一次立刻关闭的连接）。真正的应用层 ping 要等对端回包，旧版本不回，
// 反而只能显示「—」。
const (
	pingTimeout     = 1200 * time.Millisecond
	pingConcurrency = 4
	// 分档阈值：同机/同网段通常 <20ms，Wi-Fi 到 AP 20-80ms，跨网段或拥塞更大。
	pingFast = 80 * time.Millisecond
	pingSlow = 200 * time.Millisecond
)

// pingResult 是一次测量的结果。ok=false 表示超时或连不上。
type pingResult struct {
	cost time.Duration
	ok   bool
	at   time.Time
}

// pingAddr 对 host:port 做一次 TCP 握手，返回耗时。
//
// 纯测量函数：不碰 model、不写日志，方便单测（对着本地监听端口量）。
func pingAddr(addr string, timeout time.Duration) (time.Duration, bool) {
	if addr == "" {
		return 0, false
	}
	start := time.Now()
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return 0, false
	}
	_ = conn.Close()
	return time.Since(start), true
}

// startPingAll 重测一遍当前可见好友的延迟。
//
// 每次进入好友列表调用一次：先把结果清成「测量中」，再最多 4 个并发去连，
// 谁先回来谁先写回并重绘（post 回窗口线程）。
func (f *Feature) startPingAll() {
	snapshot := f.snapshot()
	targets := make([]PeerView, 0, len(snapshot.Peers))
	for _, peer := range snapshot.Peers {
		if peer.Invisible || peer.IP == "" || peer.TCPPort <= 0 {
			continue
		}
		targets = append(targets, peer)
	}
	// 结果整体重置：上一轮的数值不该继续挂在行上装作是这一轮的。
	f.pings = make(map[string]pingResult, len(targets))
	for _, peer := range targets {
		f.pings[peer.NodeID] = pingResult{}
	}
	if len(targets) == 0 {
		f.invalidate()
		return
	}
	f.invalidate()

	go func() {
		sem := make(chan struct{}, pingConcurrency)
		for _, peer := range targets {
			peer := peer
			sem <- struct{}{}
			go func() {
				defer func() { <-sem }()
				cost, ok := pingAddr(net.JoinHostPort(peer.IP, strconv.Itoa(peer.TCPPort)), pingTimeout)
				f.post(func() {
					if f.pings == nil {
						return
					}
					// 这一轮被新的触发重置过就别写了：NodeID 不在表里说明它已经不是目标。
					if _, tracked := f.pings[peer.NodeID]; !tracked {
						return
					}
					f.pings[peer.NodeID] = pingResult{cost: cost, ok: ok, at: time.Now()}
					f.invalidate()
				})
			}()
		}
	}()
}

// pingBadge 返回好友行要展示的延迟文案与颜色：show=false 表示这一轮没测它。
func (f *Feature) pingBadge(nodeID string, theme gfx.Theme) (text string, color gfx.Color, show bool) {
	result, tracked := f.pings[nodeID]
	if !tracked {
		return "", gfx.Color{}, false
	}
	switch {
	case result.at.IsZero():
		return "…", theme.MutedForeground, true
	case !result.ok:
		return "—", theme.MutedForeground, true
	}
	return strconv.Itoa(int(result.cost.Milliseconds())) + " ms", pingColor(theme, result.cost), true
}

// pingColor 按耗时给颜色：80ms 内正常、200ms 内偏慢、再慢/超时算差。
func pingColor(theme gfx.Theme, cost time.Duration) gfx.Color {
	switch {
	case cost <= pingFast:
		return theme.Success
	case cost <= pingSlow:
		return theme.Warning
	}
	return theme.Danger
}
