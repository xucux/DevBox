package lanchat

import (
	"strings"
	"testing"
)

func TestTruncateGameChat(t *testing.T) {
	if got := truncateGameChat("  "); got != "" {
		t.Fatalf("空白应清为空，got %q", got)
	}
	if got := truncateGameChat(" 你好 "); got != "你好" {
		t.Fatalf("应去首尾空白，got %q", got)
	}
	long := strings.Repeat("好", gameChatMaxRunes+10)
	if got := truncateGameChat(long); len([]rune(got)) != gameChatMaxRunes {
		t.Fatalf("应按 rune 截断到 %d，got %d", gameChatMaxRunes, len([]rune(got)))
	}
}

func TestAppendGameChatLocked(t *testing.T) {
	f := &Feature{}
	f.gameMu.Lock()
	defer f.gameMu.Unlock()

	for i := 0; i < gameChatLimit+5; i++ {
		f.appendGameChatLocked("g1", gameChatLine{From: "a", Text: "m"})
	}
	if len(f.gameChatLog) != gameChatLimit {
		t.Fatalf("日志应封顶 %d，got %d", gameChatLimit, len(f.gameChatLog))
	}
	if f.gameChatLog[0].Text != "m" || f.gameChatLog[gameChatLimit-1].Text != "m" {
		t.Fatal("超出上限应丢最旧，内容不应损坏")
	}

	// 换局清空。
	f.appendGameChatLocked("g2", gameChatLine{From: "b", Text: "new"})
	if len(f.gameChatLog) != 1 || f.gameChatGameID != "g2" {
		t.Fatalf("换局应清空旧日志，got %d 条 / id %q", len(f.gameChatLog), f.gameChatGameID)
	}
}

func TestGameChatTargetAndActive(t *testing.T) {
	f := &Feature{ident: Identity{NodeID: "self"}}
	f.gameMu.Lock()
	if id, _ := f.gameChatTargetLocked(); id != "" {
		t.Fatal("没有牌局时目标应为空")
	}
	if f.gameChatActiveLocked("g1") {
		t.Fatal("没有牌局时应不活跃")
	}

	f.gameView = &gameStateView{Kind: roomTypeDDZ, DDZ: &ddzStateView{GameID: "g1", Players: []string{"self", "a", "b"}}}
	id, players := f.gameChatTargetLocked()
	if id != "g1" || len(players) != 3 {
		t.Fatalf("游戏视图应给出牌局与玩家，got %q / %v", id, players)
	}
	if !f.gameChatActiveLocked("g1") || f.gameChatActiveLocked("g9") {
		t.Fatal("活跃判定应与牌局 ID 一致")
	}
	f.gameMu.Unlock()
}

func TestHandleGameChatRejectsForeignGame(t *testing.T) {
	f := &Feature{ident: Identity{NodeID: "self"}}
	f.gameView = &gameStateView{Kind: roomTypeDDZ, DDZ: &ddzStateView{GameID: "g1", Players: []string{"self", "a", "b"}}}

	f.HandleGameChat("a", gameChatMsg{GameID: "g9", From: "a", Text: "hi"})
	f.gameMu.Lock()
	n := len(f.gameChatLog)
	f.gameMu.Unlock()
	if n != 0 {
		t.Fatalf("非当前牌局的消息应拒收，got %d 条", n)
	}

	f.HandleGameChat("a", gameChatMsg{GameID: "g1", From: "a", Text: "hi"})
	f.gameMu.Lock()
	n = len(f.gameChatLog)
	f.gameMu.Unlock()
	if n != 1 {
		t.Fatalf("当前牌局的消息应收下，got %d 条", n)
	}
}
