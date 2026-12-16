package lanchat

import "time"

// seedDDZVisualGame 构造一局斗地主：本机地主 20 张手牌、上家出对 K、下家不要、轮到我。
func seedDDZVisualGame() *hostGame {
	game := newDDZGame("self-node", "本机",
		[3]string{"self-node", "peer-node", "peer-2"},
		[3]string{"本机", "小林", "小张"})
	_ = game.apply("self-node", "bid", true, nil)
	game.Phase = ddzPhasePlaying
	game.Turn = 0
	game.Landlord = 0
	// 上家（座位 2）出对 K，下家（座位 1）不要。
	pairK := []int{testCardID(13, 0), testCardID(13, 1)}
	game.Hands[2] = removeCards(game.Hands[2], pairK)
	game.Plays = [3][]int{}
	game.Plays[2] = pairK
	game.Passed = [3]bool{}
	game.Passed[1] = true
	game.LastPlay = pairK
	game.LastActor = 2
	game.LastCombo, _ = parseCombo(pairK)
	game.Message = "轮到你出牌"
	return &hostGame{Kind: roomTypeDDZ, DDZ: game}
}

func seedGomokuVisualGame() *hostGame {
	game := newGomokuGame("self-node", "本机",
		[2]string{"self-node", "peer-node"}, [2]string{"本机", "小林"})
	moves := []struct {
		actor string
		cell  int
	}{
		{"self-node", 7*gomokuSize + 7}, // H8 黑
		{"peer-node", 5*gomokuSize + 7}, // H6 白
		{"self-node", 7*gomokuSize + 8}, // I8 黑
		{"peer-node", 8*gomokuSize + 8}, // I9 白
		{"self-node", 7*gomokuSize + 6}, // G8 黑
		{"peer-node", 7*gomokuSize + 4}, // E8 白
		{"self-node", 8*gomokuSize + 7}, // H9 黑
		{"peer-node", 9*gomokuSize + 8}, // I10 白
		{"self-node", 9*gomokuSize + 7}, // H10 黑
		{"peer-node", 5*gomokuSize + 6}, // G6 白
		{"self-node", 8*gomokuSize + 9}, // J9 黑
		{"peer-node", 6*gomokuSize + 5}, // F7 白
	}
	for _, mv := range moves {
		if err := game.apply(mv.actor, mv.cell); err != nil {
			panic(err)
		}
	}
	return &hostGame{Kind: roomTypeGomoku, Gomoku: game}
}

func seedMahjongVisualGame(claim bool) *hostGame {
	game := newMahjongGame("self-node", "本机",
		[4]string{"self-node", "peer-node", "peer-2", "peer-3"},
		[4]string{"本机", "小林", "小张", "小王"})
	// 固定本机手牌：二三四五五七八九万、六八条、三四五筒。
	game.Hands[0] = [mahjongKindCount]int{}
	for _, kind := range []int{1, 2, 3, 4, 4, 6, 7, 8, 14, 16, 20, 21, 22, 23} {
		game.Hands[0][kind]++
	}
	// 牌河。
	game.Discards = [4][]int{
		{20, 13, 31, 27},
		{8, 26, 1, 30},
		{9, 15, 27, 3},
		{0, 17, 29, 24},
	}
	// 上家（座位 3）碰了九筒；下家（座位 1）有一组杠。
	game.Melds = [4][]mahjongMeld{
		{},
		{{Kind: 10, Type: "gang", From: -1}},
		{},
		{{Kind: 26, Type: "peng", From: 0}},
	}
	game.WallCount = 42
	game.LastFrom = 3
	game.LastDiscard = 4
	game.Turn = 0
	game.Phase = mahjongPhasePlaying
	if claim {
		game.Discards[3] = append(game.Discards[3], 4)
		game.Hands[0][23]-- // 响应时手里是 13 张（刚摸的牌已打出）
		game.Phase = mahjongPhaseClaim
		game.ClaimQueue = []mahjongClaim{{Player: 0, Op: "peng"}}
		game.ClaimKind = 4
		game.ClaimFrom = 3
		game.Message = "等待 本机 响应 五万"
	}
	return &hostGame{Kind: roomTypeMahjong, Mahjong: game}
}

func seedGameChat(feature *Feature, gameID string) {
	now := time.Now()
	feature.gameMu.Lock()
	feature.appendGameChatLocked(gameID, gameChatLine{
		From: "peer-2", Nick: "小张", Text: "一对 K，你要不要？😏", TS: now.Add(-time.Minute).Unix(),
	})
	feature.appendGameChatLocked(gameID, gameChatLine{
		From: "self-node", Nick: "本机", Text: "等我算一下牌 🤔", Self: true, TS: now.Add(-40 * time.Second).Unix(),
	})
	feature.appendGameChatLocked(gameID, gameChatLine{
		From: "peer-node", Nick: "小林", Text: "不要，这把牌太散了 😂", TS: now.Add(-20 * time.Second).Unix(),
	})
	feature.gameMu.Unlock()
}
