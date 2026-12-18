package lanchat

import "testing"

func TestGomokuWinAt(t *testing.T) {
	board := make([]int, gomokuCellCount)
	for x := 3; x <= 7; x++ {
		board[7*gomokuSize+x] = 1
	}
	if !gomokuWinAt(board, 7*gomokuSize+5, 1) {
		t.Fatal("horizontal five should win")
	}
	board[7*gomokuSize+7] = 0
	if gomokuWinAt(board, 7*gomokuSize+5, 1) {
		t.Fatal("four in a row must not win")
	}
	// 斜向五连。
	board = make([]int, gomokuCellCount)
	for i := 0; i < 5; i++ {
		board[(2+i)*gomokuSize+(3+i)] = 2
	}
	if !gomokuWinAt(board, 4*gomokuSize+5, 2) {
		t.Fatal("diagonal five should win")
	}
}

func TestGomokuGameFlow(t *testing.T) {
	game := newGomokuGame("a", "A", [2]string{"a", "b"}, [2]string{"A", "B"})
	if err := game.apply("b", 0); err == nil {
		t.Fatal("white must not move first")
	}
	if err := game.apply("a", 0); err != nil {
		t.Fatal(err)
	}
	if err := game.apply("b", 0); err == nil {
		t.Fatal("occupied cell must be rejected")
	}
	moves := []struct {
		actor string
		cell  int
	}{
		{"b", gomokuSize},
		{"a", 1},
		{"b", gomokuSize + 1},
		{"a", 2},
		{"b", gomokuSize + 2},
		{"a", 3},
		{"b", gomokuSize + 3},
		{"a", 4},
	}
	for _, move := range moves {
		if err := game.apply(move.actor, move.cell); err != nil {
			t.Fatalf("%s -> %d: %v", move.actor, move.cell, err)
		}
	}
	if game.Phase != gomokuPhaseFinished || game.Winner != 0 {
		t.Fatalf("black should win: phase=%s winner=%d", game.Phase, game.Winner)
	}
}

func TestMahjongCanWin(t *testing.T) {
	var hand [mahjongKindCount]int
	for _, kind := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11} {
		hand[kind]++
	}
	hand[27] = 2 // 东东作将
	if !mahjongCanWin(hand, 0) {
		t.Fatal("standard 4 melds + pair should win")
	}

	var pairs [mahjongKindCount]int
	for kind := 0; kind < 7; kind++ {
		pairs[kind] = 2
	}
	if !mahjongCanWin(pairs, 0) {
		t.Fatal("seven pairs should win")
	}

	var bad [mahjongKindCount]int
	bad[0], bad[1], bad[2], bad[4], bad[5], bad[6], bad[8], bad[9], bad[10], bad[12], bad[13], bad[14], bad[16] = 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1
	if mahjongCanWin(bad, 0) {
		t.Fatal("broken hand must not win")
	}
}

func TestMahjongPengFlow(t *testing.T) {
	game := &mahjongGame{
		Host:        "a",
		Players:     [4]string{"a", "b", "c", "d"},
		Nicks:       [4]string{"A", "B", "C", "D"},
		Phase:       mahjongPhasePlaying,
		Turn:        0,
		Winner:      -1,
		ClaimKind:   -1,
		LastDiscard: -1,
		LastFrom:    -1,
		ClaimFrom:   -1,
		WinFrom:     -1,
	}
	game.Hands[0][5] = 1
	game.Hands[1][5] = 2
	game.Wall[10] = 1
	game.WallCount = 1

	if err := game.apply(0, "discard", 5); err != nil {
		t.Fatal(err)
	}
	if game.Phase != mahjongPhaseClaim || len(game.ClaimQueue) != 1 || game.ClaimQueue[0].Player != 1 || game.ClaimQueue[0].Op != "peng" {
		t.Fatalf("claim queue = %+v (phase %s)", game.ClaimQueue, game.Phase)
	}
	if err := game.apply(1, "peng", 0); err != nil {
		t.Fatal(err)
	}
	if game.Phase != mahjongPhasePlaying || game.Turn != 1 {
		t.Fatalf("after peng: phase=%s turn=%d", game.Phase, game.Turn)
	}
	if len(game.Melds[1]) != 1 || game.Melds[1][0].Kind != 5 {
		t.Fatalf("meld = %+v", game.Melds[1])
	}
	if len(game.Discards[0]) != 0 {
		t.Fatalf("discard should be taken, got %v", game.Discards[0])
	}
}

func TestMahjongClaimPassAdvancesTurn(t *testing.T) {
	game := &mahjongGame{
		Host:        "a",
		Players:     [4]string{"a", "b", "c", "d"},
		Nicks:       [4]string{"A", "B", "C", "D"},
		Phase:       mahjongPhasePlaying,
		Turn:        0,
		Winner:      -1,
		ClaimKind:   -1,
		LastDiscard: -1,
		LastFrom:    -1,
		ClaimFrom:   -1,
		WinFrom:     -1,
	}
	game.Hands[0][5] = 1
	game.Hands[2][5] = 2
	game.Wall[20] = 1
	game.WallCount = 1

	if err := game.apply(0, "discard", 5); err != nil {
		t.Fatal(err)
	}
	if game.Phase != mahjongPhaseClaim || game.ClaimQueue[0].Player != 2 {
		t.Fatalf("claim = %+v", game.ClaimQueue)
	}
	if err := game.apply(2, "pass", 0); err != nil {
		t.Fatal(err)
	}
	if game.Phase != mahjongPhasePlaying || game.Turn != 1 {
		t.Fatalf("after pass: phase=%s turn=%d", game.Phase, game.Turn)
	}
	if game.WallCount != 0 {
		t.Fatalf("next player should draw, wall=%d", game.WallCount)
	}
}

func TestPresetAvatarPNG(t *testing.T) {
	for _, preset := range avatarPresets {
		for _, dark := range []bool{false, true} {
			data, err := presetAvatarPNG(preset.ID, dark)
			if err != nil || len(data) == 0 {
				t.Fatalf("preset %s dark=%v: err=%v len=%d", preset.ID, dark, err, len(data))
			}
		}
	}
	for _, preset := range classicAvatarPresets {
		data, err := presetAvatarPNG(preset.ID, false)
		if err != nil || len(data) == 0 {
			t.Fatalf("classic preset %s: err=%v len=%d", preset.ID, err, len(data))
		}
	}
	if _, err := presetAvatarPNG("missing", false); err == nil {
		t.Fatal("unknown preset should fail")
	}
	if !isPresetAvatar("slate") {
		t.Fatal("legacy alias slate should stay valid")
	}
}

func TestGroupPublicJoinAndHiddenReject(t *testing.T) {
	feature := newGroupTestFeature(t)
	owner := feature.ident.NodeID
	alice := "alice-node"

	public := Group{ID: "g-public", Name: "公开群", Members: []string{owner}}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner, Group: public}); got.ID == "" {
		t.Fatal("create public group failed")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpJoin, Actor: alice, Group: Group{ID: "g-public"}}); !got.HasMember(alice) {
		t.Fatal("public group should allow self join")
	}

	hidden := Group{ID: "g-hidden", Name: "隐藏群", Hidden: true, Members: []string{owner}}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: owner, Group: hidden}); got.ID == "" {
		t.Fatal("create hidden group failed")
	}
	got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpJoin, Actor: alice, Group: Group{ID: "g-hidden"}})
	if got.ID == "" {
		t.Fatal("hidden join should still return authoritative group for rejection")
	}
	if got.HasMember(alice) {
		t.Fatal("hidden group must reject self join")
	}

	// 群主才能改可见性与群头像。
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpVisibility, Actor: alice, Group: Group{ID: "g-public", Hidden: true}}); got.ID != "" {
		t.Fatal("member must not change visibility")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpVisibility, Actor: owner, Group: Group{ID: "g-public", Hidden: true}}); !got.Hidden {
		t.Fatal("owner should be able to hide the group")
	}
	if got := feature.HandleGroupOp(groupOpMsg{Op: GroupOpAvatar, Actor: owner, Group: Group{ID: "g-public", Avatar: "ocean"}}); got.Avatar != "ocean" {
		t.Fatalf("group avatar = %q", got.Avatar)
	}
}
