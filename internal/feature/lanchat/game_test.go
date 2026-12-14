package lanchat

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core/handoff"
)

func TestParseComboAndBeats(t *testing.T) {
	valid := []struct {
		cards []int
		kind  comboKind
	}{
		{[]int{0}, comboSingle},
		{[]int{0, 1}, comboPair},
		{[]int{0, 1, 2}, comboTriple},
		{[]int{0, 1, 2, 3}, comboBomb},
		{[]int{52, 53}, comboRocket},
		{[]int{0, 1, 2, 4}, comboTripleSingle},
		{[]int{0, 1, 2, 4, 5}, comboTriplePair},
		{[]int{0, 4, 8, 12, 16}, comboStraight},
		{[]int{0, 1, 4, 5, 8, 9}, comboDoubleStraight},
	}
	for _, item := range valid {
		got, ok := parseCombo(item.cards)
		if !ok || got.kind != item.kind {
			t.Fatalf("parse %v = %+v/%v, want kind %d", item.cards, got, ok, item.kind)
		}
	}
	for _, cards := range [][]int{{0, 4, 8, 12}, {0, 4, 8, 12, 48}, {0, 4}} {
		if _, ok := parseCombo(cards); ok {
			t.Fatalf("%v should be invalid", cards)
		}
	}

	pair3, _ := parseCombo([]int{0, 1})
	pair4, _ := parseCombo([]int{4, 5})
	if !pair4.beats(pair3) || pair3.beats(pair4) {
		t.Fatal("pair comparison failed")
	}
	bomb, _ := parseCombo([]int{0, 1, 2, 3})
	straight, _ := parseCombo([]int{0, 4, 8, 12, 16})
	if !bomb.beats(straight) || straight.beats(bomb) {
		t.Fatal("bomb comparison failed")
	}
	rocket, _ := parseCombo([]int{52, 53})
	if !rocket.beats(bomb) || bomb.beats(rocket) {
		t.Fatal("rocket comparison failed")
	}
	longStraight, _ := parseCombo([]int{0, 4, 8, 12, 16, 20})
	if longStraight.beats(straight) {
		t.Fatal("different straight lengths must not beat")
	}
}

func TestDDZHostFlow(t *testing.T) {
	game := &ddzGame{
		ID: "g", Host: "a",
		Players: [3]string{"a", "b", "c"},
		Nicks:   [3]string{"A", "B", "C"},
		Phase:   ddzPhaseBidding,
		Turn:    0, Landlord: -1, Winner: -1, LastActor: -1,
	}
	game.Hands = [3][]int{{0, 4, 8}, {1, 5, 9}, {2, 6, 10}}
	game.Bottom = []int{12, 13, 14}

	if err := game.apply("a", "bid", true, nil); err != nil {
		t.Fatal(err)
	}
	if game.Landlord != 0 || game.Phase != ddzPhasePlaying || len(game.Hands[0]) != 6 {
		t.Fatalf("after bid: %+v", game)
	}
	if err := game.apply("a", "play", false, []int{0}); err != nil {
		t.Fatal(err)
	}
	if game.Turn != 1 {
		t.Fatalf("turn = %d, want 1", game.Turn)
	}
	if err := game.apply("b", "play", false, []int{1}); err == nil {
		t.Fatal("equal rank single should not beat")
	}
	if err := game.apply("b", "play", false, []int{5}); err != nil {
		t.Fatal(err)
	}
	if err := game.apply("c", "pass", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := game.apply("a", "pass", false, nil); err != nil {
		t.Fatal(err)
	}
	if len(game.LastPlay) != 0 || game.Turn != 1 {
		t.Fatalf("new round state: %+v", game)
	}
	if err := game.apply("b", "play", false, []int{999}); err == nil {
		t.Fatal("unknown card should be rejected")
	}
	view := game.viewFor(1)
	if len(view.Hand) == 0 || view.Host != "a" || len(view.Counts) != 3 {
		t.Fatalf("view = %+v", view)
	}
}

// TestDDZPlayLog 验证座位级出牌记录：出牌记牌、不要记标记，
// 两家不要进入新一轮后 LastPlay 清空但座位记录保留，重新发牌全部清零。
func TestDDZPlayLog(t *testing.T) {
	game := &ddzGame{
		ID: "g", Host: "a",
		Players: [3]string{"a", "b", "c"},
		Nicks:   [3]string{"A", "B", "C"},
		Phase:   ddzPhaseBidding,
		Turn:    0, Landlord: -1, Winner: -1, LastActor: -1,
	}
	game.Hands = [3][]int{{0, 4, 8}, {1, 5, 9}, {2, 6, 10}}
	game.Bottom = []int{12, 13, 14}

	if err := game.apply("a", "bid", true, nil); err != nil {
		t.Fatal(err)
	}
	if err := game.apply("a", "play", false, []int{0}); err != nil {
		t.Fatal(err)
	}
	if len(game.Plays[0]) != 1 || game.Passed[0] {
		t.Fatalf("after play: plays=%v passed=%v", game.Plays, game.Passed)
	}
	if err := game.apply("b", "pass", false, nil); err != nil {
		t.Fatal(err)
	}
	if !game.Passed[1] || len(game.Plays[1]) != 0 {
		t.Fatalf("after pass: plays=%v passed=%v", game.Plays, game.Passed)
	}
	if err := game.apply("c", "pass", false, nil); err != nil {
		t.Fatal(err)
	}
	// 新一轮：LastPlay 清了，但座位级记录还在，牌桌能回看「这一轮谁出了什么」。
	// 回合回到最后一手出牌的人（上家 a，座位 0）。
	if len(game.LastPlay) != 0 || game.Turn != 0 {
		t.Fatalf("new round: last=%v turn=%d", game.LastPlay, game.Turn)
	}
	if len(game.Plays[0]) != 1 || !game.Passed[1] {
		t.Fatalf("seat log kept: plays=%v passed=%v", game.Plays, game.Passed)
	}

	view := game.viewFor(1)
	if len(view.Plays) != 3 || len(view.Plays[0]) != 1 {
		t.Fatalf("view plays: %+v", view.Plays)
	}
	if len(view.Passed) != 3 || !view.Passed[1] {
		t.Fatalf("view passed: %+v", view.Passed)
	}

	game.deal()
	for i := range game.Plays {
		if len(game.Plays[i]) != 0 || game.Passed[i] {
			t.Fatalf("deal should clear seat log: seat %d plays=%v passed=%v", i, game.Plays[i], game.Passed[i])
		}
	}
}

func TestDDZWin(t *testing.T) {
	game := &ddzGame{
		ID: "g", Host: "a",
		Players: [3]string{"a", "b", "c"},
		Nicks:   [3]string{"A", "B", "C"},
		Phase:   ddzPhasePlaying,
		Turn:    0, Landlord: 0, Winner: -1, LastActor: -1,
	}
	game.Hands = [3][]int{{0}, {1, 2}, {3, 4}}
	if err := game.apply("a", "play", false, []int{0}); err != nil {
		t.Fatal(err)
	}
	if game.Phase != ddzPhaseFinished || game.Winner != 0 {
		t.Fatalf("win state: %+v", game)
	}
}

func TestDDZAcrossNodes(t *testing.T) {
	// 注释里自己就写着「满载时 10 秒会不够」——CI 上 go test ./... 多包并行正是满载。
	skipInCI(t, "3 节点真实 TCP 斗地主全流程，重连退避时序敏感")
	features := make([]*Feature, 3)
	ids := make([]string, 3)
	ports := make([]int, 3)
	for i := 0; i < 3; i++ {
		ports[i] = freeTCPPort(t)
	}
	for i := 0; i < 3; i++ {
		peers := make([]string, 0, 2)
		for j := 0; j < 3; j++ {
			if i != j {
				peers = append(peers, "127.0.0.1:"+strconv.Itoa(ports[j]))
			}
		}
		cfg := DefaultConfig()
		cfg.Enabled = true
		cfg.TCPPort = ports[i]
		// 关掉 UDP 发现：本机可能开着真实 DevBox，广播会拉进无关节点干扰联调。
		cfg.UDPPort = -1
		cfg.Nickname = "player-" + strconv.Itoa(i)
		cfg.ManualPeers = peers
		features[i], _, _ = newFileTestFeature(t, "ddz-machine-"+strconv.Itoa(i), cfg)
		ids[i] = features[i].ident.NodeID
	}
	// 三个引擎在本机走真实 TCP 互相连接，间隔里有重连退避（1→2→4→8→16→30s，翻倍到 30s 封顶）。
	// 满载时前几轮 dial 可能全部错过对端的监听窗口，要等一整轮阶梯（约 61s）才会再试；
	// 20s/40s 都实测过会卡在边界上，这里给到一个完整阶梯周期之上的 100s。
	// 失败路径才多花这些时间，正常路径 1.5~15 秒就返回。
	// 只断言「三个已知节点彼此连上」，不数 peer 总数：开发机上可能真的开着 DevBox，
	// 对端会按自己缓存的地址反连进来（discovery 关了也拦不住 inbound），
	// 用 == 2 会把环境噪声当成产品缺陷，还会让失败排查方向完全跑偏。
	if ok := waitFor(t, 100*time.Second, func() bool {
		for i := 0; i < 3; i++ {
			if !peersAllConnected(features[i].currentEngine().Snapshot(), ids, ids[i]) {
				return false
			}
		}
		return true
	}); !ok {
		for i := 0; i < 3; i++ {
			snapshot := features[i].currentEngine().Snapshot()
			t.Logf("engine %d self=%s port=%d peers=%+v", i, ids[i], ports[i], snapshot.Peers)
		}
		t.Fatal("engines did not converge")
	}

	features[0].createRoom("test room", roomTypeDDZ)
	waitView := func(index int) (gameStateView, bool) {
		view, _, active := features[index].gameSnapshot()
		return view, active
	}
	if ok := waitFor(t, 10*time.Second, func() bool {
		room, ok := features[0].currentRoom()
		return ok && room.Host == ids[0]
	}); !ok {
		t.Fatal("host room was not created")
	}
	for _, index := range []int{1, 2} {
		if ok := waitFor(t, 10*time.Second, func() bool {
			rooms := features[index].roomList()
			return len(rooms) == 1
		}); !ok {
			t.Fatalf("player %d did not see the room", index)
		}
		rooms := features[index].roomList()
		features[index].joinRoom(rooms[0])
		if ok := waitFor(t, 10*time.Second, func() bool {
			room, ok := features[index].currentRoom()
			return ok && room.seated(ids[index])
		}); !ok {
			t.Fatalf("player %d did not join the room", index)
		}
	}
	for _, index := range []int{1, 2} {
		features[index].toggleReady()
	}
	if ok := waitFor(t, 10*time.Second, func() bool {
		room, ok := features[0].currentRoom()
		return ok && room.allReady()
	}); !ok {
		t.Fatal("room did not become ready")
	}
	features[0].startRoomGame()
	if ok := waitFor(t, 10*time.Second, func() bool {
		view, active := waitView(1)
		return active && view.DDZ != nil && len(view.DDZ.Hand) == 17
	}); !ok {
		t.Fatal("player did not receive game state")
	}

	features[0].gameAct("bid", true, nil)
	if ok := waitFor(t, 10*time.Second, func() bool {
		view, active := waitView(2)
		return active && view.DDZ != nil && view.DDZ.Phase == ddzPhasePlaying && view.DDZ.Landlord == 0
	}); !ok {
		t.Fatal("bid did not propagate")
	}

	features[0].closeGame()
	if ok := waitFor(t, 5*time.Second, func() bool {
		_, active := waitView(1)
		return !active
	}); !ok {
		t.Fatal("players did not clear the game")
	}
}

type captureNotes struct {
	payload handoff.Payload
}

func (c *captureNotes) Receive(p handoff.Payload) error {
	c.payload = p
	return nil
}

func TestFavoriteMessageToNotes(t *testing.T) {
	receiver := &captureNotes{}
	handoff.Register("notes", receiver)

	cfg := DefaultConfig()
	cfg.Enabled = false
	cfg.TCPPort = freeTCPPort(t)
	cfg.UDPPort = freeUDPPort(t)
	feature, _, _ := newFileTestFeature(t, "favorite-machine", cfg)
	feature.conversations = []Conversation{{ID: "d:x:y", Title: "同事"}}

	msg := Message{
		ID: "m1", ConvID: "d:x:y",
		From: "peer", FromNick: "小明",
		Kind: MsgKindText, Text: "会议改到三点",
		TS: time.Now(), State: MsgStateReceive,
	}
	feature.favoriteMessage(msg)
	if receiver.payload.Title == "" || !strings.Contains(receiver.payload.Text, "会议改到三点") || !strings.Contains(receiver.payload.Text, "小明") {
		t.Fatalf("payload = %+v", receiver.payload)
	}
}

func TestRoomReadyRules(t *testing.T) {
	room := GameRoom{Host: "a", Capacity: 3, Members: []RoomMember{
		{NodeID: "a", Ready: true},
		{NodeID: "b"},
	}}
	if room.allReady() {
		t.Fatal("2/3 members must not be ready")
	}
	room.Members = append(room.Members, RoomMember{NodeID: "c"})
	if room.allReady() {
		t.Fatal("unready member must block start")
	}
	room.Members[1].Ready = true
	room.Members[2].Ready = true
	if !room.allReady() {
		t.Fatal("all members ready should allow start")
	}
	// 房主自身不准备也不影响：房主开房即视为准备。
	room.Members[0].Ready = false
	if !room.allReady() {
		t.Fatal("host readiness must not block start")
	}
	if room.memberIndex("c") != 2 || room.memberIndex("x") != -1 {
		t.Fatalf("memberIndex snapshot = %+v", room.Members)
	}
}

// peersAllConnected 报告快照里 want 里的其它节点是否都已连上（忽略环境里多出来的节点）。
func peersAllConnected(snapshot Snapshot, want []string, self string) bool {
	connected := make(map[string]bool, len(snapshot.Peers))
	for _, peer := range snapshot.Peers {
		if peer.Connected {
			connected[peer.NodeID] = true
		}
	}
	for _, id := range want {
		if id == self {
			continue
		}
		if !connected[id] {
			return false
		}
	}
	return true
}
