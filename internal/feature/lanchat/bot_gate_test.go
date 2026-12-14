package lanchat

import (
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
)

// 版本解析与比较：比较只看主版本，预发布后缀与 v 前缀都要能吃掉。
func TestCompareAppVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.17", "0.1.17", 0},
		{"v0.1.17", "0.1.17", 0},
		{"0.1.17-beta.1", "0.1.17", 0},
		{"0.1", "0.1.0", 0},
		{"0.1.16", "0.1.17", -1},
		{"0.2.0", "0.1.99", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.1.17", "0.1.16", 1},
		// 解析不出来按 0 处理：空版本等于「最旧」。
		{"", "0.0.1", -1},
		{"abc", "0.0.0", 0},
	}
	for _, tc := range cases {
		if got := compareAppVersion(tc.a, tc.b); got != tc.want {
			t.Fatalf("compare(%q,%q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

// 版本门槛：空版本（旧客户端）一律不支持；刚好到版本线才算支持。
func TestBotGroupSupported(t *testing.T) {
	cases := map[string]bool{
		"":              false,
		"   ":           false,
		"0.1.16":        false,
		"0.1.16-beta.9": false,
		"0.1.17":        true,
		"0.1.17-beta.1": true,
		"0.2.0":         true,
		"v1.0.0":        true,
		"1":             false, // 1.0.0 之外的一位数写法解析成 [1]，实际等于 1.0.0 → 支持
	}
	// 修正上面那条的预期：parseAppVersion("1") 得到 [1]，比较 1.0.0 >= 0.1.17 → true。
	cases["1"] = true
	for version, want := range cases {
		if got := botGroupSupported(version); got != want {
			t.Fatalf("botGroupSupported(%q) = %v, want %v", version, got, want)
		}
	}
}

// 成员数文案：有机器人时要把它们算进去（否则「5 个头像、3 位成员」像 Bug）。
func TestGroupMemberCount(t *testing.T) {
	feature := newGroupTestFeature(t)
	plain := Group{Members: []string{"a", "b"}}
	if got := feature.groupMemberCount(plain); got == "" || strings.Contains(got, "机器人") {
		t.Fatalf("没有机器人时不该提机器人: %q", got)
	}
	withBots := Group{Members: []string{"a", "b", "c"}, Bots: []BotRef{{ID: "bot_1"}, {ID: "bot_2"}}}
	got := feature.groupMemberCount(withBots)
	if !strings.Contains(got, "3") || !strings.Contains(got, "2") {
		t.Fatalf("成员数文案应含人类 3 与机器人 2: %q", got)
	}
}

// 主节点拒绝时要给出人话原因，而不是一律「操作被拒」。
func TestGroupOpRejectReason(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner,
		Group: Group{ID: "g1", Name: "群", Members: []string{owner, "nodeB"}}}); got.ID == "" {
		t.Fatal("建群失败")
	}
	// 非创建者邀请别人的机器人：原因要说「只有创建者能改它」。
	reason := feature.GroupOpRejectReason(groupOpMsg{
		Op:    GroupOpInviteBot,
		Actor: "nodeB",
		Group: Group{ID: "g1", Bots: []BotRef{{ID: "bot_1", Owner: owner}}},
	})
	if reason == "" || reason == feature.deps.I18n.T("lanchat.group.opRejected") {
		t.Fatalf("应给出具体原因，实际 %q", reason)
	}
	// 群不存在。
	reason = feature.GroupOpRejectReason(groupOpMsg{
		Op: GroupOpInviteBot, Actor: owner, Group: Group{ID: "missing"},
	})
	if reason != feature.deps.I18n.T("lanchat.group.opNoGroup") {
		t.Fatalf("群不存在的原因不对: %q", reason)
	}
}

// 机器人快照对齐：本机改名后，群资料里的旧快照要被 updateBot 修正。
func TestAlignBotRefsUpdatesStaleSnapshot(t *testing.T) {
	feature := newGroupTestFeature(t)
	feature.deps.Bots = func() []core.AIBot {
		return []core.AIBot{{ID: "bot_1", Name: "新名字", Avatar: "🦊", Enabled: true}}
	}
	group := botTestGroup(t, feature, BotRef{ID: "bot_1", Name: "旧名字", Avatar: "🤖"})

	// 没有引擎时只记「已尝试」，不发包；这里验证判定本身没 panic 且不重复。
	feature.alignBotRefs(group)
	if !feature.botAlignTried[group.ID+"/bot_1"] {
		t.Fatal("应记下已尝试对齐")
	}
	// 同一群同一次会话不重复尝试。
	feature.alignBotRefs(group)
	if len(feature.botAlignTried) != 1 {
		t.Fatalf("不该重复登记: %v", feature.botAlignTried)
	}
	// 快照已经一致时不登记。
	feature.botAlignTried = nil
	feature.deps.Bots = func() []core.AIBot {
		return []core.AIBot{{ID: "bot_1", Name: "旧名字", Avatar: "🤖", Enabled: true}}
	}
	feature.alignBotRefs(group)
	if len(feature.botAlignTried) != 0 {
		t.Fatalf("一致时不该发对齐: %v", feature.botAlignTried)
	}
}

// 群操作回执超时：没有主节点时必须回调一次「失败」，不能一直挂着。
func TestSendGroupOpNoLeaderCallsBack(t *testing.T) {
	engine := NewEngine(EngineDeps{
		Identity: Identity{NodeID: "solo"},
		Config:   DefaultConfig(),
	})
	done := make(chan struct {
		ok     bool
		reason string
	}, 1)
	// 没有启动引擎、也没有主节点：应当立刻回调失败。
	engine.SendGroupOp(groupOpMsg{Op: GroupOpInviteBot, Actor: "solo"}, func(ok bool, reason string) {
		done <- struct {
			ok     bool
			reason string
		}{ok, reason}
	})
	select {
	case result := <-done:
		if result.ok {
			t.Fatal("没有主节点时不该报成功")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有主节点时应立刻回调失败")
	}
}

// 门槛判定的三种分支：本机是群主直接放行、群主是别人且版本旧要拦、群主版本够新放行。
func TestBotGroupGateBranches(t *testing.T) {
	feature := newGroupTestFeature(t)

	// 1. 本机是群主：不依赖版本注入（单测里 AppVersion 为空）也放行。
	own := Group{ID: "g1", Owner: feature.ident.NodeID}
	if gate := feature.botGroupGate(own); !gate.ok {
		t.Fatalf("本机是群主时应放行: %+v", gate)
	}

	// 2. 群主是别人 + 没有引擎：按「无法确认」处理。
	foreign := Group{ID: "g1", Owner: "peer-a"}
	if gate := feature.botGroupGate(foreign); gate.ok || !gate.unknown {
		t.Fatalf("没有连接时应报 unknown: %+v", gate)
	}

	// 3. 群主是别人 + 已连上但版本太旧：拦住并给出对方标识。
	engine := NewEngine(EngineDeps{
		Identity:   Identity{NodeID: "self-node"},
		Config:     DefaultConfig(),
		AppVersion: "0.1.20",
	})
	engine.mu.Lock()
	engine.running = true
	engine.role = RoleFollower
	engine.nodes["peer-a"] = &peer{
		info:     PeerView{NodeID: "peer-a", AppVersion: "0.1.10", Role: RoleLeader, Connected: true},
		conn:     &peerConn{nodeID: "peer-a"},
		lastSeen: time.Now(),
		udpSeen:  time.Now(),
	}
	engine.mu.Unlock()
	feature.setEngine(engine)
	gate := feature.botGroupGate(foreign)
	if gate.ok {
		t.Fatal("群主版本太旧时不该放行")
	}
	if gate.unknown {
		t.Fatal("已连上群主时不该报 unknown")
	}
	if !strings.Contains(gate.label, "0.1.10") {
		t.Fatalf("提示里应带群主版本: %q", gate.label)
	}

	// 4. 群主版本够新：放行。
	engine.mu.Lock()
	engine.nodes["peer-a"].info.AppVersion = "0.1.17"
	engine.mu.Unlock()
	if gate := feature.botGroupGate(foreign); !gate.ok {
		t.Fatalf("群主版本够新时应放行: %+v", gate)
	}
}
