package lanchat

import (
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// 私聊头部副标题要能看到对端版本；旧客户端没有版本号时明确标成「旧版本」。
func TestChatHeaderShowsPeerVersion(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	const self, peerID = "self-node", "peer-node"
	f := &Feature{ident: Identity{NodeID: self}, deps: Deps{I18n: i18n}}
	f.activeConv = DirectConvID(self, peerID)
	engine := NewEngine(EngineDeps{Identity: Identity{NodeID: self}})
	f.setEngine(engine)
	setPeer := func(info PeerView) {
		engine.mu.Lock()
		engine.nodes[peerID] = &peer{info: info}
		engine.mu.Unlock()
	}
	base := PeerView{
		NodeID: peerID, Nick: "小林", IP: "192.168.30.104",
		Role: RoleLeader, Connected: true,
	}

	setPeer(baseWithVersion(base, "0.2.5"))
	_, subtitle := f.chatHeader()
	for _, want := range []string{"已连接", "192.168.30.104", "主服务器", "版本 0.2.5"} {
		if !strings.Contains(subtitle, want) {
			t.Fatalf("私聊副标题应包含 %q，得到 %q", want, subtitle)
		}
	}

	// 已有 v 前缀不重复显示。
	setPeer(baseWithVersion(base, "v0.2.6"))
	if _, subtitle = f.chatHeader(); !strings.Contains(subtitle, "版本 0.2.6") ||
		strings.Contains(subtitle, "vv") {
		t.Fatalf("版本前缀应去掉，得到 %q", subtitle)
	}

	// 旧客户端不上报版本。
	setPeer(baseWithVersion(base, ""))
	if _, subtitle = f.chatHeader(); !strings.Contains(subtitle, "旧版本") {
		t.Fatalf("空版本应显示旧版本，得到 %q", subtitle)
	}

	// 英文环境使用 v{version}。
	en, err := kit.NewI18n(kit.LangEN)
	if err != nil {
		t.Fatal(err)
	}
	f.deps.I18n = en
	setPeer(baseWithVersion(base, "0.2.5"))
	if _, subtitle = f.chatHeader(); !strings.Contains(subtitle, "v0.2.5") {
		t.Fatalf("英文副标题应显示 v0.2.5，得到 %q", subtitle)
	}
}

func baseWithVersion(base PeerView, version string) PeerView {
	base.AppVersion = version
	return base
}
