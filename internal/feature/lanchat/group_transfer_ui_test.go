package lanchat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// openTransferMembersDialog 起一个只画群成员弹窗的无头窗口（群主视角）。
func openTransferMembersDialog(t *testing.T) (*Feature, *headless.Session) {
	t.Helper()
	feature := newTransferFeature(t)
	// 门槛需要「主节点在跑」：构造一个本机即主节点的引擎状态（不绑定端口）。
	engine := NewEngine(EngineDeps{Identity: feature.ident, Config: feature.cfg, Handler: feature})
	engine.mu.Lock()
	engine.running = true
	engine.role = RoleLeader
	engine.mu.Unlock()
	feature.setEngine(engine)

	group := Group{ID: "g-ui", Name: "交班群", Owner: feature.ident.NodeID, Members: []string{feature.ident.NodeID, "peer-node"}}
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	feature.groupDialogConv = GroupConvID(group.ID)
	feature.membersOpen = true

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().FillHeight().Pad(16).Background(c.Theme().Background).Children(func() {})
			feature.groupMembersDialog(c)
		},
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "group-transfer", Width: 900, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头渲染不可用，跳过交互验证: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	return feature, session
}

// 群成员弹窗：点「转让群主」进入两步确认，点「确认转让」真正生效并播系统提示。
func TestGroupMemberDialogTransfersOwnerByClick(t *testing.T) {
	feature, session := openTransferMembersDialog(t)
	if !session.HasText("交班群") {
		t.Skip("无头渲染没有产出文字，点击无从验证")
	}
	if err := session.ClickLabel("转让群主"); err != nil {
		t.Fatalf("点击转让按钮失败: %v", err)
	}
	if feature.transferConfirm != "peer-node" {
		t.Fatalf("应以进入转让确认态，实际 %q", feature.transferConfirm)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("确认转让"); err != nil {
		t.Fatalf("点击确认转让失败: %v", err)
	}
	group, _, err := feature.chat.Group("g-ui")
	if err != nil {
		t.Fatal(err)
	}
	if group.Owner != "peer-node" {
		t.Fatalf("确认后群主应变为 peer-node，实际 %q", group.Owner)
	}
	if msgs := transferSystemMessages(t, feature, "g-ui"); len(msgs) != 1 {
		t.Fatalf("转让成功应播一条系统提示，实际 %d 条", len(msgs))
	}
}
