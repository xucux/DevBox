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

// 实时对战三张牌桌与游戏聊天栏的无头交互回归：点牌选牌、叫地主、落子、
// 打牌、碰牌、表情选择插入、折叠/展开与快捷短语发送。

func newGameTestSession(t *testing.T, feature *Feature, width, height int) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat", Width: width, Height: height})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	return session
}

func newGameTestFeature(t *testing.T) *Feature {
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
	return feature
}

func frameTwice(t *testing.T, session *headless.Session) {
	t.Helper()
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
}

func clickAndFrame(t *testing.T, session *headless.Session, label string) {
	t.Helper()
	if err := session.ClickLabel(label); err != nil {
		t.Fatalf("点击 %q 失败: %v", label, err)
	}
	if err := session.Wait(60 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	frameTwice(t, session)
}

func TestGameDDZCardClickAndBid(t *testing.T) {
	feature := newGameTestFeature(t)
	session := newGameTestSession(t, feature, 1120, 720)

	// 叫地主：新局轮到自己，点「叫地主」后本机成为地主。
	game := newDDZGame("self-node", "本机",
		[3]string{"self-node", "peer-node", "peer-2"},
		[3]string{"本机", "小林", "小张"})
	feature.gameMu.Lock()
	feature.hostGame = &hostGame{Kind: roomTypeDDZ, DDZ: game}
	feature.gameMu.Unlock()
	frameTwice(t, session)
	clickAndFrame(t, session, "叫地主")
	feature.gameMu.Lock()
	landlord := game.Landlord
	phase := game.Phase
	feature.gameMu.Unlock()
	if landlord != 0 || phase != ddzPhasePlaying {
		t.Fatalf("点叫地主后应成为地主并进入出牌阶段，landlord=%d phase=%q", landlord, phase)
	}

	// 出牌阶段：点一张手牌选中（再点取消），验证 Stack 里绝对定位手牌的点击命中。
	feature.gameMu.Lock()
	feature.hostGame = seedDDZVisualGame()
	feature.gameMu.Unlock()
	frameTwice(t, session)
	feature.gameMu.Lock()
	host := feature.hostGame.DDZ
	excluded := map[int]bool{}
	for _, c := range host.Bottom {
		excluded[c] = true
	}
	for _, c := range host.Plays[2] {
		excluded[c] = true
	}
	candidate := -1
	for _, c := range host.Hands[0] {
		if !excluded[c] {
			candidate = c
			break
		}
	}
	feature.gameMu.Unlock()
	if candidate < 0 {
		t.Fatal("找不到可用于点击的手牌")
	}
	label := cardLabel(candidate)
	clickAndFrame(t, session, label)
	feature.gameMu.Lock()
	selected := feature.gameSelected[candidate]
	feature.gameMu.Unlock()
	if !selected {
		t.Fatalf("点击手牌 %q 后应进入选中态", label)
	}
	clickAndFrame(t, session, label)
	feature.gameMu.Lock()
	selected = feature.gameSelected[candidate]
	feature.gameMu.Unlock()
	if selected {
		t.Fatalf("再次点击手牌 %q 应取消选中", label)
	}
}

func TestGameGomokuPlaceByClick(t *testing.T) {
	feature := newGameTestFeature(t)
	session := newGameTestSession(t, feature, 1120, 720)
	host := seedGomokuVisualGame()
	feature.gameMu.Lock()
	feature.hostGame = host
	feature.gameMu.Unlock()
	frameTwice(t, session)

	game := host.Gomoku
	if game.Turn != 0 {
		t.Fatalf("12 手后应轮到黑方（本机），got turn=%d", game.Turn)
	}
	clickAndFrame(t, session, "A15")
	feature.gameMu.Lock()
	stone := game.Board[0]
	last := game.LastCell
	feature.gameMu.Unlock()
	if stone != 1 || last != 0 {
		t.Fatalf("点 A15 应落下黑子并成为最后一手，board[0]=%d last=%d", stone, last)
	}
}

func TestGameMahjongDiscardAndPengByClick(t *testing.T) {
	feature := newGameTestFeature(t)
	session := newGameTestSession(t, feature, 1120, 720)

	// 自家回合：点「3万」（牌种 2）打出。
	host := seedMahjongVisualGame(false)
	feature.gameMu.Lock()
	feature.hostGame = host
	feature.gameMu.Unlock()
	frameTwice(t, session)
	clickAndFrame(t, session, mahjongTileLabel(2))
	game := host.Mahjong
	feature.gameMu.Lock()
	remaining := game.Hands[0][2]
	lastDiscard := game.Discards[0][len(game.Discards[0])-1]
	feature.gameMu.Unlock()
	if remaining != 0 || lastDiscard != 2 {
		t.Fatalf("点手牌应打出 3万，hands[0][2]=%d lastDiscard=%d", remaining, lastDiscard)
	}

	// 响应态：点「碰 5万」完成碰牌。
	host = seedMahjongVisualGame(true)
	feature.gameMu.Lock()
	feature.hostGame = host
	feature.gameMu.Unlock()
	frameTwice(t, session)
	clickAndFrame(t, session, "碰 5万")
	game = host.Mahjong
	feature.gameMu.Lock()
	melds := len(game.Melds[0])
	feature.gameMu.Unlock()
	if melds != 1 {
		t.Fatalf("点「碰 5万」后应增加一组副露，got %d", melds)
	}
}

func TestGameChatEmojiCollapseAndQuickPhrase(t *testing.T) {
	feature := newGameTestFeature(t)
	session := newGameTestSession(t, feature, 1120, 720)
	host := seedDDZVisualGame()
	seedGameChat(feature, host.DDZ.ID)
	feature.gameMu.Lock()
	feature.hostGame = host
	feature.gameMu.Unlock()
	frameTwice(t, session)

	// 空输入时发送按钮禁用：先输入一个 emoji 再验证能插入。
	if err := session.ClickLabel("表情"); err != nil {
		t.Fatalf("点击表情按钮: %v", err)
	}
	if err := session.Wait(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	frameTwice(t, session)
	if !feature.gameEmojiOpen {
		t.Fatal("点表情按钮应打开标准 emoji 选择器")
	}
	for _, want := range []string{"最近", "手势", "食物"} {
		if !session.HasText(want) {
			t.Errorf("emoji 面板未进入布局树：缺少 %q", want)
		}
	}
	if err := session.ClickLabel("😀"); err != nil {
		t.Fatalf("点击 emoji: %v", err)
	}
	frameTwice(t, session)
	if !strings.Contains(feature.gameChatInput, "😀") {
		t.Fatalf("点 emoji 应插入输入框，got %q", feature.gameChatInput)
	}
	if len(feature.gameEmojiRecent) == 0 || feature.gameEmojiRecent[0] != "😀" {
		t.Fatalf("刚点选的 emoji 应进入最近列表，got %v", feature.gameEmojiRecent)
	}

	// 点面板外（牌桌空白处）关闭浮层：Popover 自己处理外部点击。
	if err := session.Click(700, 220); err != nil {
		t.Fatalf("点击面板外: %v", err)
	}
	frameTwice(t, session)
	if feature.gameEmojiOpen {
		t.Fatal("点击面板外应关闭 emoji 面板")
	}

	// 折叠：收起后表情面板跟着关闭，展开恢复聊天栏。
	clickAndFrame(t, session, "收起聊天")
	if !feature.gameChatCollapsed {
		t.Fatal("点收起聊天应进入折叠态")
	}
	if feature.gameEmojiOpen {
		t.Fatal("折叠时应关闭 emoji 面板")
	}
	if !session.HasText("展开聊天") {
		// 折叠竖条的展开按钮只有图标，标签不一定以文本出现；只要状态正确即可。
		t.Log("折叠竖条未以文本暴露展开按钮标签（无障碍名仍可用）")
	}
	clickAndFrame(t, session, "展开聊天")
	if feature.gameChatCollapsed {
		t.Fatal("点展开聊天应恢复展开态")
	}

	// 快捷短语：点击即发送一条本机消息（发送后输入框清空）。
	clickAndFrame(t, session, "快点出牌")
	feature.gameMu.Lock()
	n := len(feature.gameChatLog)
	var last gameChatLine
	if n > 0 {
		last = feature.gameChatLog[n-1]
	}
	feature.gameMu.Unlock()
	if n != 4 || last.Text != "快点出牌" || !last.Self {
		t.Fatalf("点快捷短语应发送本机消息，got n=%d last=%+v", n, last)
	}
	if feature.gameChatInput != "" {
		t.Fatalf("发送后输入框应清空，got %q", feature.gameChatInput)
	}
}
