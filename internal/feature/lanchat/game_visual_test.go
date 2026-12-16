//go:build visual

// 实时对战牌桌与游戏聊天目检截图：暗/亮主题与关键状态。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderGame -v
package lanchat

import (
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

func newGameVisualFeature(t *testing.T, dark bool) (*Feature, *headless.Session) {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node", MachineID: "machine"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.tab = tabGame
	theme := kit.Build(kit.ThemeDeepSeek, dark)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	return feature, session
}

func TestRenderGameStatesDark(t *testing.T) {
	feature, session := newGameVisualFeature(t, true)

	// 斗地主：对局中（含选中手牌）→ 表情面板 → 折叠聊天栏。
	host := seedDDZVisualGame()
	seedGameChat(feature, host.DDZ.ID)
	if len(host.DDZ.Hands[0]) > 3 {
		feature.gameSelected = map[int]bool{host.DDZ.Hands[0][3]: true}
	}
	feature.gameMu.Lock()
	feature.hostGame = host
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-ddz-dark.png")

	// 点表情按钮展开标准 emoji 选择器：弹层在无头模式不绘制，但会进入布局树；
	// 再点一个 emoji 应插入输入框并点亮发送按钮。
	if err := session.ClickLabel("表情"); err != nil {
		t.Fatalf("点击表情按钮: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !feature.gameEmojiOpen {
		t.Error("点击表情按钮应打开选择器")
	}
	for _, want := range []string{"最近", "手势", "爱心", "动物"} {
		if !session.HasText(want) {
			t.Errorf("emoji 面板未进入布局树：缺少 %q", want)
		}
	}
	if err := session.ClickLabel("😀"); err != nil {
		t.Fatalf("点击 emoji: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(feature.gameChatInput, "😀") {
		t.Errorf("点击 emoji 应插入输入框，got %q", feature.gameChatInput)
	}
	feature.gameEmojiOpen = false
	feature.gameChatInput = ""

	feature.gameChatCollapsed = true
	feature.gameChatUnread = 2
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-chat-collapsed.png")
	feature.gameChatCollapsed = false
	feature.gameChatUnread = 0
	feature.gameSelected = nil

	// 五子棋：中盘（黑白子、最后一手标记与悬停预落子）。
	feature.gameMu.Lock()
	feature.hostGame = seedGomokuVisualGame()
	feature.gameChatLog = nil
	feature.gameChatGameID = ""
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-gomoku-dark.png")

	// 麻将：自家回合 → 响应他牌。
	feature.gameMu.Lock()
	feature.hostGame = seedMahjongVisualGame(false)
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-mahjong-dark.png")

	feature.gameMu.Lock()
	feature.hostGame = seedMahjongVisualGame(true)
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-mahjong-claim-dark.png")
}

func TestRenderGameStatesLight(t *testing.T) {
	feature, session := newGameVisualFeature(t, false)
	host := seedDDZVisualGame()
	seedGameChat(feature, host.DDZ.ID)
	feature.gameMu.Lock()
	feature.hostGame = host
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-ddz-light.png")

	feature.gameEmojiOpen = true
	feature.gameEmojiTab = "gesture"
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-chat-emoji-light.png")
	feature.gameEmojiOpen = false

	feature.gameMu.Lock()
	feature.hostGame = seedGomokuVisualGame()
	feature.gameChatLog = nil
	feature.gameChatGameID = ""
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-gomoku-light.png")

	feature.gameMu.Lock()
	feature.hostGame = seedMahjongVisualGame(false)
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-mahjong-light.png")
}

func TestRenderGameStatesNarrow(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node", MachineID: "machine"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.tab = tabGame
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat", Width: 708, Height: 524})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}

	host := seedDDZVisualGame()
	feature.gameMu.Lock()
	feature.hostGame = host
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-ddz-narrow.png")

	feature.gameMu.Lock()
	feature.hostGame = seedGomokuVisualGame()
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-gomoku-narrow.png")

	feature.gameMu.Lock()
	feature.hostGame = seedMahjongVisualGame(false)
	feature.gameMu.Unlock()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-mahjong-narrow.png")
}

func TestRenderGameEmojiPanel(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.gameEmojiTab = "smile"
	feature.gameEmojiRecent = []string{"😂", "🤔", "👍", "🎉"}
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().Pad(8).Children(func() { feature.gameEmojiBody(c) })
		},
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "emoji-panel", Width: 368, Height: 330})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	shot(t, session, "game-emoji-panel-smile.png")
	if err := session.Expect("layout", "clean"); err != nil {
		t.Errorf("emoji 面板布局不干净: %v", err)
	}
	feature.gameEmojiTab = "recent"
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "game-emoji-panel-recent.png")
}
