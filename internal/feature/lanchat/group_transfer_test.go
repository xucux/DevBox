package lanchat

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// 群主转让：只有群主能转，目标必须是本群成员（机器人不算），自己/已解散都拒绝。
func TestGroupOwnerTransferOp(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	alice, bob := "alice-node", "bob-node"
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner,
		Group: Group{ID: "g-transfer", Name: "交班群", Members: []string{owner, alice}}}); got.ID == "" {
		t.Fatal("create failed")
	}

	// 非群主不能转让。
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpTransfer, Actor: alice,
		Group: Group{ID: "g-transfer", Owner: alice}}); got.ID != "" {
		t.Fatal("non-owner must not transfer ownership")
	}
	// 目标不在群里（含机器人）：拒绝。
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpTransfer, Actor: owner,
		Group: Group{ID: "g-transfer", Owner: bob}}); got.ID != "" {
		t.Fatal("non-member must not receive ownership")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpTransfer, Actor: owner,
		Group: Group{ID: "g-transfer", Owner: "bot_1"}}); got.ID != "" {
		t.Fatal("bot must not receive ownership")
	}
	// 不能转给自己。
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpTransfer, Actor: owner,
		Group: Group{ID: "g-transfer", Owner: owner}}); got.ID != "" {
		t.Fatal("transfer to self must be rejected")
	}

	// 转给 alice：原群主仍是成员，但管理权限转走；新群主可以改名。
	got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpTransfer, Actor: owner,
		Group: Group{ID: "g-transfer", Owner: alice}})
	if got.Owner != alice {
		t.Fatalf("owner after transfer = %q, want %q", got.Owner, alice)
	}
	if !got.HasMember(owner) || !got.HasMember(alice) {
		t.Fatalf("members after transfer = %v", got.Members)
	}
	if renamed := feature.HandleGroupOp(groupOpMsg{Op: GroupOpRename, Actor: owner,
		Group: Group{ID: "g-transfer", Name: "旧群主改名"}}); renamed.ID != "" {
		t.Fatal("former owner must lose management permission")
	}
	if renamed := feature.HandleGroupOp(groupOpMsg{Op: GroupOpRename, Actor: alice,
		Group: Group{ID: "g-transfer", Name: "新名字"}}); renamed.Name != "新名字" {
		t.Fatalf("new owner rename = %q", renamed.Name)
	}
	// 新群主可以再转回原群主（来回转让都合法）。
	if back := feature.HandleGroupOp(groupOpMsg{Op: GroupOpTransfer, Actor: alice,
		Group: Group{ID: "g-transfer", Owner: owner}}); back.Owner != owner {
		t.Fatalf("transfer back owner = %q", back.Owner)
	}

	// 已解散的群不能再转让。
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpDisband, Actor: owner,
		Group: Group{ID: "g-transfer"}}); !got.Disbanded {
		t.Fatal("disband failed")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpTransfer, Actor: owner,
		Group: Group{ID: "g-transfer", Owner: alice}}); got.ID != "" {
		t.Fatal("disbanded group must not be transferred")
	}
}

// 主节点拒绝转让时要给出人话原因，而不是一律「群主拒绝了」。
func TestGroupOwnerTransferRejectReasons(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	alice, bob := "alice-node", "bob-node"
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner,
		Group: Group{ID: "g-reason", Name: "原因群", Members: []string{owner, alice}}}); got.ID == "" {
		t.Fatal("create failed")
	}
	i18n := feature.deps.I18n
	cases := []struct {
		name string
		op   groupOpMsg
		want string
	}{
		{"non-owner", groupOpMsg{Op: GroupOpTransfer, Actor: alice, Group: Group{ID: "g-reason", Owner: alice}},
			i18n.T("lanchat.group.transferNotOwner")},
		{"target-not-member", groupOpMsg{Op: GroupOpTransfer, Actor: owner, Group: Group{ID: "g-reason", Owner: bob}},
			i18n.T("lanchat.group.transferTargetNotMember")},
		{"to-self", groupOpMsg{Op: GroupOpTransfer, Actor: owner, Group: Group{ID: "g-reason", Owner: owner}},
			i18n.T("lanchat.group.transferToSelf")},
	}
	for _, tc := range cases {
		if got := feature.GroupOpRejectReason(tc.op); got != tc.want {
			t.Fatalf("%s reason = %q, want %q", tc.name, got, tc.want)
		}
	}

	// 已解散：说清楚是解散了，而不是已不是成员。
	group, _, _ := feature.chat.Group("g-reason")
	group.Disbanded = true
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	if got := feature.GroupOpRejectReason(groupOpMsg{Op: GroupOpTransfer, Actor: owner,
		Group: Group{ID: "g-reason", Owner: alice}}); got != i18n.T("lanchat.group.transferDisbanded") {
		t.Fatalf("disbanded reason = %q", got)
	}
}

// 版本门槛：只有认识 transfer op 的版本（≥ 0.2.2）才能处理转让。
func TestGroupTransferSupported(t *testing.T) {
	cases := map[string]bool{
		"":              false,
		"   ":           false,
		"0.2.1":         false,
		"0.2.1-beta.9":  false,
		"0.2.2":         true,
		"0.2.2-beta.1":  true,
		"v0.2.2":        true,
		"0.3.0":         true,
		"1.0.0":         true,
		"0.2.10":        true,
		"0.2.2-rc.1+ci": true,
	}
	for version, want := range cases {
		if got := groupTransferSupported(version); got != want {
			t.Fatalf("groupTransferSupported(%q) = %v, want %v", version, got, want)
		}
	}
}

// 转让门槛判定：本机是主节点放行；主节点是别人时看它的版本；读不到按无法确认。
func TestTransferGroupGateBranches(t *testing.T) {
	feature := newGroupTestFeature(t)

	// 1. 单节点夹具里本机是主节点：不看版本号直接放行。
	if gate := feature.transferGroupGate(); !gate.ok || gate.unknown {
		t.Fatalf("本机是主节点时应放行: %+v", gate)
	}

	// 2. 主节点是别人、版本太旧：拦住并给出对方标识与版本。
	engine := NewEngine(EngineDeps{
		Identity:   Identity{NodeID: "self-node"},
		Config:     DefaultConfig(),
		AppVersion: "0.2.2",
	})
	engine.mu.Lock()
	engine.running = true
	engine.role = RoleFollower
	engine.nodes["peer-a"] = &peer{
		info:     PeerView{NodeID: "peer-a", AppVersion: "0.2.1", Role: RoleLeader, Connected: true},
		conn:     &peerConn{nodeID: "peer-a"},
		lastSeen: time.Now(),
		udpSeen:  time.Now(),
	}
	engine.mu.Unlock()
	feature.setEngine(engine)
	gate := feature.transferGroupGate()
	if gate.ok || gate.unknown {
		t.Fatalf("旧主节点时应拦截: %+v", gate)
	}
	if !strings.Contains(gate.label, "0.2.1") {
		t.Fatalf("提示里应带主节点版本: %q", gate.label)
	}
	if msg := feature.transferGateMessage(gate); !strings.Contains(msg, "0.2.2") {
		t.Fatalf("提示里应说明最低版本: %q", msg)
	}

	// 3. 主节点版本够新：放行。
	engine.mu.Lock()
	engine.nodes["peer-a"].info.AppVersion = "0.2.2"
	engine.mu.Unlock()
	if gate := feature.transferGroupGate(); !gate.ok {
		t.Fatalf("主节点版本够新时应放行: %+v", gate)
	}

	// 4. 没有引擎：按无法确认处理，并给出单独文案。
	feature.setEngine(nil)
	if gate := feature.transferGroupGate(); gate.ok || !gate.unknown {
		t.Fatalf("无引擎时应报 unknown: %+v", gate)
	} else if msg := feature.transferGateMessage(gate); msg != feature.deps.I18n.T("lanchat.group.transferBlockedUnknown") {
		t.Fatalf("unknown 文案不对: %q", msg)
	}
}

// newTransferFeature 构造一个 Post 为内联执行的测试 Feature（不启动引擎）：
// 系统消息与回执回调要在测试里同步跑完。
func newTransferFeature(t *testing.T) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	feature := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node", MachineID: "machine"}
	feature.cfg = DefaultConfig()
	feature.cfg.Enabled = false
	feature.cfg.TCPPort = freeTCPPort(t)
	feature.cfg.UDPPort = -1
	feature.chat = NewChatStore(db, "self-node")
	return feature
}

func transferSystemMessages(t *testing.T, feature *Feature, groupID string) []Message {
	t.Helper()
	messages, err := feature.chat.Messages(GroupConvID(groupID), 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []Message
	for _, msg := range messages {
		if msg.Kind == MsgKindSystem && strings.Contains(msg.ID, "sys-transfer-") {
			out = append(out, msg)
		}
	}
	return out
}

// 发起方：转让成功后由回执播报一条系统提示；随后到达的权威群资料不再重复播报。
func TestGroupOwnerTransferAnnouncesOnceOnInitiator(t *testing.T) {
	feature := newTransferFeature(t)
	self, alice := feature.ident.NodeID, "alice-node"
	before := Group{ID: "g1", Name: "群", Owner: self, Members: []string{self, alice}}
	if err := feature.chat.SaveGroup(before); err != nil {
		t.Fatal(err)
	}
	// 乐观改动：本机副本已经换成新群主（submitGroupOp 的 applyGroup 这一步）。
	optimistic := before
	optimistic.Owner = alice
	optimistic.Rev = time.Now().UnixMilli()
	if err := feature.chat.SaveGroup(optimistic); err != nil {
		t.Fatal(err)
	}

	feature.onGroupOpResult("g1", GroupOpTransfer, before, true, true, "")
	msgs := transferSystemMessages(t, feature, "g1")
	if len(msgs) != 1 {
		t.Fatalf("转让成功应播报一条系统消息，实际 %d 条", len(msgs))
	}
	want := feature.deps.I18n.Tf("lanchat.system.transferOwner", "name", feature.memberLabel(alice))
	if msgs[0].Text != want || msgs[0].From != systemSender {
		t.Fatalf("系统消息 = %+v, want text %q", msgs[0], want)
	}

	// 主节点广播回来的权威资料（群主仍是 alice）：本机不重复播报。
	authoritative := optimistic
	authoritative.Rev = time.Now().UnixMilli() + 1
	feature.HandleGroupState(authoritative)
	if msgs := transferSystemMessages(t, feature, "g1"); len(msgs) != 1 {
		t.Fatalf("权威资料不该重复播报，实际 %d 条", len(msgs))
	}
}

// 其他在线成员：收到权威群资料时检测到群主变化，自己补一条系统提示。
func TestGroupOwnerTransferAnnouncesOnOtherMember(t *testing.T) {
	feature := newTransferFeature(t)
	self, alice := feature.ident.NodeID, "alice-node"
	old := Group{ID: "g2", Name: "群", Owner: self, Members: []string{self, alice}, Rev: 1}
	if err := feature.chat.SaveGroup(old); err != nil {
		t.Fatal(err)
	}
	updated := old
	updated.Owner = alice
	updated.Rev = 2
	feature.HandleGroupState(updated)

	got, _, err := feature.chat.Group("g2")
	if err != nil {
		t.Fatal(err)
	}
	if got.Owner != alice {
		t.Fatalf("群主未更新: %q", got.Owner)
	}
	msgs := transferSystemMessages(t, feature, "g2")
	if len(msgs) != 1 {
		t.Fatalf("群主变化应播报一条系统消息，实际 %d 条", len(msgs))
	}
	if want := feature.deps.I18n.Tf("lanchat.system.transferOwner", "name", feature.memberLabel(alice)); msgs[0].Text != want {
		t.Fatalf("系统消息 = %q, want %q", msgs[0].Text, want)
	}

	// 资料没换群主（改名/公告）时不该再播报。
	renamed := updated
	renamed.Name = "改名"
	renamed.Rev = 3
	feature.HandleGroupState(renamed)
	if msgs := transferSystemMessages(t, feature, "g2"); len(msgs) != 1 {
		t.Fatalf("群主未变不该播报，实际 %d 条", len(msgs))
	}
}

// 转让被主节点拒绝：回滚乐观改动、不播报系统提示，并在成员弹窗里显示原因。
func TestGroupOwnerTransferFailureRollsBack(t *testing.T) {
	feature := newTransferFeature(t)
	self, alice := feature.ident.NodeID, "alice-node"
	before := Group{ID: "g3", Name: "群", Owner: self, Members: []string{self, alice}}
	if err := feature.chat.SaveGroup(before); err != nil {
		t.Fatal(err)
	}
	optimistic := before
	optimistic.Owner = alice
	optimistic.Rev = time.Now().UnixMilli()
	if err := feature.chat.SaveGroup(optimistic); err != nil {
		t.Fatal(err)
	}
	feature.groupDialogConv = GroupConvID("g3")

	reason := feature.deps.I18n.T("lanchat.group.transferNotOwner")
	feature.onGroupOpResult("g3", GroupOpTransfer, before, true, false, reason)

	got, _, err := feature.chat.Group("g3")
	if err != nil {
		t.Fatal(err)
	}
	if got.Owner != self {
		t.Fatalf("拒绝后应回滚群主为 %q，实际 %q", self, got.Owner)
	}
	if feature.groupErr != reason {
		t.Fatalf("应把拒绝原因显示出来: %q", feature.groupErr)
	}
	if msgs := transferSystemMessages(t, feature, "g3"); len(msgs) != 0 {
		t.Fatalf("被拒绝不该播报系统消息，实际 %d 条", len(msgs))
	}
}
