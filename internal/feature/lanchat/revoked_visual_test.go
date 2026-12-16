//go:build visual

// 撤回气泡目检：系统提示文字应完整显示，不被截断。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderRevoked -v
package lanchat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

func TestRenderRevoked(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	convID := DirectConvID("self-node", "peer-node")
	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.activeConv = convID
	feature.messages = []Message{
		{ID: "r1", ConvID: convID, From: "self-node", FromNick: "本机",
			Kind: MsgKindText, Text: "你撤回了一条消息", TS: now.Add(-2 * time.Minute), State: MsgStateSent, Revoked: true},
		{ID: "r2", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "小林撤回了一条消息", TS: now.Add(-1 * time.Minute), State: MsgStateReceive, Revoked: true},
		{ID: "r3", ConvID: convID, From: "self-node", FromNick: "本机",
			Kind: MsgKindText, Text: "普通消息对照", TS: now, State: MsgStateSent},
	}

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().FillHeight().Pad(16).Background(c.Theme().Background).
				Children(func() {
					var anchor ui.Box
					ui.List(c, &feature.msgList, len(feature.messages), func(row ui.ListRow) {
						feature.messageRow(row, feature.messages, &anchor)
					}).Grow(1).FillWidth()
				})
		},
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "revoked", Width: 720, Height: 320})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	defer session.Close()
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	shot(t, session, "lanchat-revoked.png")
}
