package lanchat

import (
	"strconv"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// testCardID 生成一张牌的 ID：3~15 按点数×4+花色，16/17 为小王/大王。
func testCardID(rank, suit int) int {
	if rank >= 16 {
		return 52 + rank - 16
	}
	return (rank-3)*4 + suit
}

func TestGameComboSummary(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		cards []int
		want  string
	}{
		{"对子", []int{testCardID(14, 0), testCardID(14, 1)}, "对子 A"},
		{"炸弹", []int{testCardID(7, 0), testCardID(7, 1), testCardID(7, 2), testCardID(7, 3)}, "炸弹 7"},
		{"王炸", []int{52, 53}, "王炸"},
		{"顺子", []int{testCardID(3, 0), testCardID(4, 0), testCardID(5, 0), testCardID(6, 0), testCardID(7, 0)}, "顺子"},
		{"非法", []int{testCardID(3, 0), testCardID(8, 0)}, ""},
		{"空", nil, ""},
	}
	for _, tc := range cases {
		if got := gameComboSummary(i18n, tc.cards); got != tc.want {
			t.Errorf("%s: gameComboSummary = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := gameComboSummary(nil, []int{testCardID(14, 0), testCardID(14, 1)}); got != "" {
		t.Errorf("i18n 为 nil 时应返回空串，got %q", got)
	}
}

func TestDDZSelectedCardsKeepsHandOrder(t *testing.T) {
	hand := []int{testCardID(3, 0), testCardID(5, 0), testCardID(14, 0), testCardID(14, 1)}
	selected := map[int]bool{testCardID(14, 1): true, testCardID(14, 0): true, 999: true}
	got := ddzSelectedCards(hand, selected)
	if len(got) != 2 || got[0] != testCardID(14, 0) || got[1] != testCardID(14, 1) {
		t.Fatalf("应按手牌顺序取出选中牌并过滤旧选择，got %v", got)
	}
	if got := ddzSelectedCards(hand, nil); len(got) != 0 {
		t.Fatalf("无选中应返回空，got %v", got)
	}
}

func TestGomokuCoord(t *testing.T) {
	cases := []struct {
		cell int
		want string
	}{
		{0, "A15"},
		{7*gomokuSize + 7, "H8"},
		{gomokuCellCount - 1, "O1"},
		{-1, ""},
		{gomokuCellCount, ""},
	}
	for _, tc := range cases {
		if got := gomokuCoord(tc.cell); got != tc.want {
			t.Errorf("gomokuCoord(%d) = %q, want %q", tc.cell, got, tc.want)
		}
	}
}

func TestInsertGameEmojiRecent(t *testing.T) {
	f := &Feature{}
	f.insertGameEmoji("😀")
	f.insertGameEmoji("👍")
	if f.gameChatInput != "😀👍" {
		t.Fatalf("输入框应追加 emoji，got %q", f.gameChatInput)
	}
	if len(f.gameEmojiRecent) != 2 || f.gameEmojiRecent[0] != "👍" || f.gameEmojiRecent[1] != "😀" {
		t.Fatalf("最近列表应后点置顶，got %v", f.gameEmojiRecent)
	}
	// 重复点选：置顶且不增加数量。
	f.insertGameEmoji("😀")
	if len(f.gameEmojiRecent) != 2 || f.gameEmojiRecent[0] != "😀" {
		t.Fatalf("重复 emoji 应去重置顶，got %v", f.gameEmojiRecent)
	}
	// 空值忽略。
	before := f.gameChatInput
	f.insertGameEmoji("")
	if f.gameChatInput != before {
		t.Fatalf("空 emoji 不应改动输入，got %q", f.gameChatInput)
	}
	// 上限 21 个。
	for i := 0; i < 30; i++ {
		f.insertGameEmoji("e" + strconv.Itoa(i))
	}
	if len(f.gameEmojiRecent) != gameChatEmojiMaxRecent {
		t.Fatalf("最近列表应封顶 %d，got %d", gameChatEmojiMaxRecent, len(f.gameEmojiRecent))
	}
	if f.gameEmojiRecent[0] != "e29" {
		t.Fatalf("最新点选应在最前，got %q", f.gameEmojiRecent[0])
	}
}

func TestGameChatUnreadWhileCollapsedOrScrolled(t *testing.T) {
	f := &Feature{ident: Identity{NodeID: "self"}}
	f.gameView = &gameStateView{Kind: roomTypeDDZ, DDZ: &ddzStateView{GameID: "g1", Players: []string{"self", "a", "b"}}}

	// 折叠时收到消息计入未读。
	f.gameChatCollapsed = true
	f.HandleGameChat("a", gameChatMsg{GameID: "g1", From: "a", Text: "hi"})
	if f.gameChatUnread != 1 {
		t.Fatalf("折叠时新消息应计入未读，got %d", f.gameChatUnread)
	}
	// 自己发消息：清未读、关表情面板、清输入。
	f.gameEmojiOpen = true
	f.gameChatInput = "hello"
	f.sendGameChat(f.gameChatInput)
	if f.gameChatUnread != 0 {
		t.Fatalf("发送后未读应清零，got %d", f.gameChatUnread)
	}
	if f.gameEmojiOpen {
		t.Fatal("发送后应关闭 emoji 面板")
	}
	if f.gameChatInput != "" {
		t.Fatalf("发送后输入框应清空，got %q", f.gameChatInput)
	}
}

func TestGameEmojiTabLabelAndValid(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	if got := gameEmojiTabLabel(i18n, "recent"); got != "最近" {
		t.Errorf("最近 Tab 文案 = %q", got)
	}
	if got := gameEmojiTabLabel(i18n, "smile"); got != "表情" {
		t.Errorf("表情 Tab 应复用签名分组文案，got %q", got)
	}
	for _, key := range gameEmojiGroupCats {
		if !gameEmojiTabValid(key) {
			t.Errorf("%s 应为合法分组", key)
		}
	}
	if !gameEmojiTabValid("recent") || gameEmojiTabValid("nope") || gameEmojiTabValid("") {
		t.Error("Tab 合法性判定不正确")
	}
	// 分组数据必须覆盖 8 组，且每组非空（与签名选择器共用数据源）。
	if len(signatureEmojiGroups) < len(gameEmojiGroupCats) {
		t.Fatalf("标准 emoji 分组不足：%d", len(signatureEmojiGroups))
	}
	for _, key := range gameEmojiGroupCats {
		found := false
		for _, group := range signatureEmojiGroups {
			if group.Key == key && len(group.Glyph) > 0 {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("签名分组缺少 %s", key)
		}
	}
}

func TestMahjongTileFace(t *testing.T) {
	pal := kit.GamePalette(kit.Build(kit.ThemeDeepSeek, true))
	cases := []struct {
		kind      int
		num, suit string
	}{
		{0, "一", "万"},
		{8, "九", "万"},
		{9, "一", "条"},
		{18 + 4, "五", "筒"},
		{27, "东", ""},
		{31, "中", ""},
		{33, "白", ""},
		{-1, "?", ""},
	}
	for _, tc := range cases {
		num, suit, _ := mahjongTileFace(tc.kind, pal)
		if num != tc.num || suit != tc.suit {
			t.Errorf("mahjongTileFace(%d) = %q/%q, want %q/%q", tc.kind, num, suit, tc.num, tc.suit)
		}
	}
}

func TestGameChatUnreadPillLabel(t *testing.T) {
	if got := gameChatUnreadLabel(3); got != "3" {
		t.Errorf("未读数 = %q", got)
	}
	if got := gameChatUnreadLabel(120); got != "99+" {
		t.Errorf("未读数应封顶 99+，got %q", got)
	}
	if !strings.Contains(gameComboSummary(mustZhI18n(t), []int{52, 53}), "王炸") {
		t.Error("王炸摘要缺少王炸")
	}
}

func mustZhI18n(t *testing.T) *kit.I18n {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return i18n
}
