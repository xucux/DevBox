//go:build visual

// 群里机器人消息的气泡目检：昵称后的 AI 徽章、机器人头像、会话预览前缀。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderBotBubble -v
package lanchat

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderBotBubble(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	group := Group{
		ID: "g1", Name: "项目群", Owner: "self-node",
		Members:   []string{"self-node", "peer-node"},
		Bots:      []BotRef{{ID: "bot_1", Name: "小盒", Avatar: "🤖", Owner: "self-node"}},
		CreatedAt: now, UpdatedAt: now,
	}
	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"

	db, err := corestore.Open(filepath.Join(t.TempDir(), "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	feature.chat = NewChatStore(db, "self-node")
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	feature.refreshBotAvatars()
	convID := GroupConvID(group.ID)
	feature.activeConv = convID
	feature.messages = []Message{
		{ID: "m1", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "@小盒 帮我看下这个报错", TS: now.Add(-2 * time.Minute), State: MsgStateReceive,
			Mentions: []string{"bot_1"}},
		// 机器人回复：From 是主人（自己），但 Bot 非空 → 必须按「对方」排版并显示机器人名 + AI 徽章。
		{ID: "m2", ConvID: convID, From: "self-node", FromNick: "小盒",
			Kind: MsgKindText, Text: "是端口被占用了，改成 38471 就行。", TS: now.Add(-time.Minute), State: MsgStateSent,
			Bot: &BotMeta{ID: "bot_1", Name: "小盒", Avatar: "🤖", Owner: "self-node"}},
	}

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { feature.chatView(c) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "bot-bubble", Width: 860, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	defer session.Close()
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("小盒") || !session.HasText("AI") {
		t.Fatal("机器人气泡未渲染名字或 AI 徽章")
	}
	shot(t, session, "lanchat-bot-bubble.png")
}
