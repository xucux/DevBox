//go:build visual

// 群成员弹窗里的机器人段目检：头像/名字/AI 徽章/提供者/本群规则/移除，
// 以及「邀请我的机器人」入口。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderGroupBots -v
package lanchat

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderGroupBots(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n, Bots: func() []core.AIBot {
		return []core.AIBot{
			{ID: "bot_1", Name: "小盒", Avatar: "🤖", Enabled: true},
			// 还没进群的那个：用来目检「邀请 xxx」入口。
			{ID: "bot_3", Name: "查词员", Avatar: "🔍", Enabled: true},
		}
	}})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"

	group := Group{
		ID:      "g1",
		Name:    "项目群",
		Owner:   "self-node",
		Members: []string{"self-node", "peer-node"},
		Bots: []BotRef{
			{ID: "bot_1", Name: "小盒", Avatar: "🤖", Owner: "self-node"},
			{ID: "bot_2", Name: "翻译官", Avatar: "📚", Owner: "peer-node", Triggers: []string{core.BotTriggerAll}},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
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
	feature.groupDialogConv = GroupConvID(group.ID)
	feature.membersOpen = true

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().FillHeight().Pad(16).Background(c.Theme().Background).
				Children(func() {})
			feature.groupMembersDialog(c)
			feature.botRuleDialog(c)
		},
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "group-bots", Width: 900, Height: 640})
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
		t.Fatal("机器人段未渲染")
	}
	shot(t, session, "lanchat-group-bots.png")

	// 本群规则弹窗：只有创建者能开。
	feature.openBotRule(group.Bots[0])
	for i := 0; i < 10; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("本群触发方式") {
		t.Fatal("规则弹窗未渲染")
	}
	shot(t, session, "lanchat-group-bot-rule.png")
}
