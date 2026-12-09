package lanchat

import (
	"testing"
	"time"
)

func newGroupTestFeature(t *testing.T) *Feature {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Enabled = false
	cfg.TCPPort = freeTCPPort(t)
	cfg.UDPPort = -1
	feature, _, _ := newFileTestFeature(t, "group-machine", cfg)
	return feature
}

func TestGroupOwnerManagementPermissions(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	alice := "alice-node"
	bob := "bob-node"

	group := Group{ID: "g1", Name: "项目群", Members: []string{owner, alice}}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner, Group: group}); got.Owner != owner {
		t.Fatalf("create owner = %q, want %q", got.Owner, owner)
	}

	// 普通成员不能改名/改公告/踢人/解散。
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpRename, Actor: alice, Group: Group{ID: "g1", Name: "改名"}}); got.ID != "" {
		t.Fatal("member must not rename the group")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpKick, Actor: alice, Group: Group{ID: "g1", Members: []string{bob}}}); got.ID != "" {
		t.Fatal("member must not kick others")
	}

	// 群主：邀请、改名、公告、踢人。
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpInvite, Actor: owner, Group: Group{ID: "g1", Members: []string{bob}}}); !got.HasMember(bob) {
		t.Fatal("invite by owner did not add bob")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpRename, Actor: owner, Group: Group{ID: "g1", Name: " 新项目群 "}}); got.Name != "新项目群" {
		t.Fatalf("rename = %q", got.Name)
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpAnnounce, Actor: owner, Group: Group{ID: "g1", Announcement: "周五复盘"}}); got.Announcement != "周五复盘" {
		t.Fatalf("announcement = %q", got.Announcement)
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpKick, Actor: owner, Group: Group{ID: "g1", Members: []string{bob}}}); got.HasMember(bob) {
		t.Fatal("kick did not remove bob")
	}
}

func TestGroupOwnerLeaveTransfersAndDisbandHidesConversation(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	alice := "alice-node"

	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner,
		Group: Group{ID: "g2", Name: "临时群", Members: []string{owner, alice}}}); got.ID == "" {
		t.Fatal("create failed")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpLeave, Actor: owner, Group: Group{ID: "g2"}}); got.Owner != alice {
		t.Fatalf("owner leave should transfer to alice, got %q", got.Owner)
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpDisband, Actor: alice, Group: Group{ID: "g2"}}); !got.Disbanded || len(got.Members) != 0 {
		t.Fatalf("disband = %+v", got)
	}
	conversations, err := feature.chat.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	for _, conv := range conversations {
		if conv.ID == GroupConvID("g2") {
			t.Fatal("disbanded group must disappear from conversation list")
		}
	}
}

func TestGroupLocalActionsRespectOwnership(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	now := time.Now()
	g1 := Group{ID: "g-own", Name: "自己的群", Owner: owner, Members: []string{owner, "alice"}, CreatedAt: now, UpdatedAt: now, Rev: now.UnixMilli()}
	g2 := Group{ID: "g-other", Name: "别人的群", Owner: "alice", Members: []string{"alice", owner}, CreatedAt: now, UpdatedAt: now, Rev: now.UnixMilli()}
	for _, g := range []Group{g1, g2} {
		if err := feature.chat.SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}

	feature.groupDialogConv = GroupConvID("g-own")
	feature.renameGroup("  新名字  ")
	feature.setGroupAnnouncement("  本周五复盘  ")
	updated, _, _ := feature.chat.Group("g-own")
	if updated.Name != "新名字" || updated.Announcement != "本周五复盘" {
		t.Fatalf("owner update = %+v", updated)
	}

	// 不是群主：本地动作必须直接放弃，不能改别人的群。
	feature.groupDialogConv = GroupConvID("g-other")
	feature.renameGroup("越权改名")
	feature.kickGroupMember(owner)
	other, _, _ := feature.chat.Group("g-other")
	if other.Name != "别人的群" || !other.HasMember(owner) {
		t.Fatalf("non-owner changed the group: %+v", other)
	}
}
