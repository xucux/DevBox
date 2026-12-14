//go:build visual

// 「思考中」占位气泡目检：头像 + 名字 + AI 徽章 + 转圈图标 + 已等待秒数。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderBotPending -v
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

func TestRenderBotPending(t *testing.T) {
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
			Kind: MsgKindText, Text: "@小盒 帮我看下这个报错", TS: now.Add(-time.Minute), State: MsgStateReceive,
			Mentions: []string{"bot_1"}},
	}
	// 一条挂在生成中的占位：登记时间回拨 3 秒，验证「思考中… 3s」的耗时显示。
	feature.botPending = map[string]botPendingReply{
		botRateKey(group.ID, "bot_1"): {
			ConvID: convID, BotID: "bot_1", Name: "小盒", Avatar: "🤖",
			Since: now.Add(-3 * time.Second),
		},
	}

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { feature.chatView(c) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "bot-pending", Width: 860, Height: 620})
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
	if !session.HasText("思考中") {
		t.Fatal("思考占位未渲染")
	}
	if !session.HasText("小盒") || !session.HasText("AI") {
		t.Fatal("占位未渲染机器人名字或 AI 徽章")
	}
	shot(t, session, "lanchat-bot-pending.png")
}

// 失败气泡目检：错误图标 + 「生成失败：原因」 + 右侧可关掉的叉。
func TestRenderBotPendingFailed(t *testing.T) {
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
			Kind: MsgKindText, Text: "@小盒 帮我看下这个报错", TS: now.Add(-time.Minute), State: MsgStateReceive,
			Mentions: []string{"bot_1"}},
	}
	feature.botPending = map[string]botPendingReply{
		botRateKey(group.ID, "bot_1"): {
			Key: botRateKey(group.ID, "bot_1"), ConvID: convID, BotID: "bot_1",
			Name: "小盒", Avatar: "🤖", Since: now.Add(-30 * time.Second),
			Failed: true,
			Err:    "供应商没有配置密钥（AI 助手 › 供应商 里补上 DeepSeek 的 API Key）",
		},
	}

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { feature.chatView(c) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "bot-pending-failed", Width: 860, Height: 620})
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
	if !session.HasText("生成失败") {
		t.Fatal("失败气泡未渲染标题")
	}
	if !session.HasText("供应商没有配置密钥") {
		t.Fatal("失败气泡未渲染原因")
	}
	shot(t, session, "lanchat-bot-pending-failed.png")
}
