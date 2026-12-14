//go:build visual

// 机器人「被 @ → 回复」的端到端目检：真实走一遍触发与落库，再看界面。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderBotConversation -v
package lanchat

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// scriptedRunner 按预设脚本回复，不联网。
type scriptedRunner struct{ text string }

func (s *scriptedRunner) Take(string, int, int) bool { return true }
func (s *scriptedRunner) Done(string)                {}
func (s *scriptedRunner) Generate(context.Context, aiagent.BotGenerateRequest) (aiagent.BotGenerateResult, error) {
	return aiagent.BotGenerateResult{Text: s.text, Rounds: 1}, nil
}
func (s *scriptedRunner) RecordError(string, string) {}

func TestRenderBotConversation(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	bot := core.AIBot{
		ID: "bot_1", Name: "小盒", Avatar: "🤖", Enabled: true,
		Triggers: []string{core.BotTriggerMention}, ContextTurns: 12,
		CooldownS: 5, PerMinute: 6, ReplyMaxRunes: 400,
	}
	feature := New(Deps{
		I18n:      i18n,
		Bots:      func() []core.AIBot { return []core.AIBot{bot} },
		BotRunner: &scriptedRunner{text: "是端口被占用了，改成 38471 就行。"},
	})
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
	group := normalizeGroup(Group{
		ID: "g1", Name: "项目群", Owner: "self-node",
		Members: []string{"self-node", "peer-node"},
	})
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	feature.HandleGroupOp(groupOpMsg{Op: GroupOpInviteBot, Actor: "self-node",
		Group: Group{ID: "g1", Bots: []BotRef{{ID: bot.ID, Name: bot.Name, Avatar: bot.Avatar, Owner: "self-node"}}}})
	feature.activeConv = GroupConvID("g1")
	feature.groupDialogConv = GroupConvID("g1")

	// 对方的 @ 消息（先落库），再触发机器人回复。
	ask := Message{
		ID: "m-ask", ConvID: GroupConvID("g1"), From: "peer-node", FromNick: "小林",
		Kind: MsgKindText, Text: "@小盒 这个报错怎么处理", TS: time.Now(), State: MsgStateReceive,
		Mentions: []string{bot.ID},
	}
	if _, err := feature.chat.SaveMessage(ask, false); err != nil {
		t.Fatal(err)
	}
	feature.maybeReplyAsBots(ask)

	// 等回复落库（Post 在无窗口时内联执行，但生成在 goroutine 里）。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		messages, _ := feature.chat.Messages(GroupConvID("g1"), 20)
		found := false
		for _, m := range messages {
			if m.Bot != nil {
				found = true
			}
		}
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	feature.reloadChat()
	feature.refreshBotAvatars()

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { feature.chatView(c) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "bot-conversation", Width: 900, Height: 640})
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
	if !session.HasText("小盒") || !session.HasText("38471") {
		t.Fatal("机器人回复未渲染到气泡里")
	}
	shot(t, session, "lanchat-bot-conversation.png")
}
