package lanchat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 只提供内存节点，不启动网络。测试节点未配置端口，进入好友页不会发起连接。
func openContactsPage(t *testing.T, peers ...PeerView) (*Feature, *headless.Session) {
	t.Helper()
	f, _ := newTestChatFeature(t, mustI18n(t))
	f.tab = tabContacts
	engine := NewEngine(EngineDeps{Identity: f.ident, Config: f.cfg})
	for _, p := range peers {
		engine.nodes[p.NodeID] = &peer{info: p}
	}
	f.setEngine(engine)
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{View: f.contactsView, Theme: &theme})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 690, Height: 416}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return f, s
}

func TestContactCreateGroupSelection(t *testing.T) {
	f, s := openContactsPage(t, PeerView{NodeID: "keep", Nick: "小夏"}, PeerView{NodeID: "remove", Nick: "小林"}, PeerView{NodeID: "hide", Nick: "不可见", Invisible: true})
	click := func(label string) {
		t.Helper()
		if err := s.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	click("群聊")
	click("新建群聊")
	if s.HasText("不可见") {
		t.Fatal("隐身节点不应出现在选择列表")
	}
	click("群名称")
	if err := s.Type("项目讨论"); err != nil {
		t.Fatal(err)
	}
	click("隐藏群")
	click("小夏")
	click("小林")
	if !f.groupPicks["remove"] {
		t.Fatal("第一次点击未选中成员")
	}
	click("小林")
	click("创建")
	group, ok := f.groupForConv(f.activeConv)
	if !ok || group.Name != "项目讨论" || !group.Hidden || !group.HasMember(f.ident.NodeID) ||
		!group.HasMember("keep") || group.HasMember("remove") || len(group.Members) != 2 {
		t.Fatalf("建群结果与勾选不一致 %+v", group)
	}
}

func TestContactListActions(t *testing.T) {
	peers := make([]PeerView, 48)
	for i := range peers {
		name := fmt.Sprintf("peer-%02d", i)
		peers[i] = PeerView{NodeID: name, Nick: name, Signature: strings.Repeat("🌱正在调试", 20)}
	}
	peers[0].Nick += strings.Repeat("很长的昵称", 30)
	f, s := openContactsPage(t, peers...)
	before := f.activeConv
	if err := s.ClickLabel("备注"); err != nil {
		t.Fatal(err)
	}
	if !f.aliasOpen || f.aliasPeer == "" || f.tab != tabContacts || f.activeConv != before {
		t.Fatalf("aliasOpen=%v, aliasPeer=%q, f.tab=%d, active=%s", f.aliasOpen, f.aliasPeer, f.tab, f.activeConv)
	}
	f.aliasOpen = false
	if err := s.Scroll(gfx.ScrollEvent{X: 150, Y: 310, DeltaY: 8000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Hit("扫描好友"); !ok {
		t.Fatal("滚动后扫描按钮不可用")
	}
	if err := s.ClickLabel("peer-47"); err != nil {
		t.Fatal(err)
	}
	if f.tab != tabChat || f.activeConv != DirectConvID(f.ident.NodeID, "peer-47") {
		t.Fatalf("会话打开失败 %q", f.activeConv)
	}
}
