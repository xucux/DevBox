package lanchat

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	ddzPhaseBidding  = "bidding"
	ddzPhasePlaying  = "playing"
	ddzPhaseFinished = "finished"
)

// 实时对战房间。
const (
	roomTypeDDZ     = "ddz"
	roomTypeGomoku  = "gomoku"
	roomTypeMahjong = "mahjong"

	roomPhaseWaiting = "waiting"
	roomPhasePlaying = "playing"
	roomPhaseClosed  = "closed"
)

// roomCapacity 返回游戏类型的座位数。
func roomCapacity(gameType string) int {
	switch gameType {
	case roomTypeGomoku:
		return 2
	case roomTypeMahjong:
		return 4
	default:
		return 3
	}
}

// isSupportedRoomType 报告房间类型是否被当前版本认识。
func isSupportedRoomType(gameType string) bool {
	return gameType == roomTypeDDZ || gameType == roomTypeGomoku || gameType == roomTypeMahjong
}

// roomTypeLabelKey 返回房间类型名称的 i18n key。
func roomTypeLabelKey(gameType string) string {
	switch gameType {
	case roomTypeGomoku:
		return "lanchat.game.typeGomoku"
	case roomTypeMahjong:
		return "lanchat.game.typeMahjong"
	default:
		return "lanchat.game.typeDDZ"
	}
}

// gameStateView 是发给单个玩家的通用牌局快照。
//
// 每种游戏只填自己那份；旧版本节点无法识别新 Kind，会在 UI 上显示为空牌桌，
// 不做协议版本兼容（局域网内版本通常一致）。
type gameStateView struct {
	Kind    string            `json:"kind"`
	DDZ     *ddzStateView     `json:"ddz,omitempty"`
	Gomoku  *gomokuStateView  `json:"gomoku,omitempty"`
	Mahjong *mahjongStateView `json:"mahjong,omitempty"`
}

// gameID 返回快照所属牌局 ID。
func (v gameStateView) gameID() string {
	switch {
	case v.DDZ != nil:
		return v.DDZ.GameID
	case v.Gomoku != nil:
		return v.Gomoku.GameID
	case v.Mahjong != nil:
		return v.Mahjong.GameID
	}
	return ""
}

// hostNode 返回快照的房主节点。
func (v gameStateView) hostNode() string {
	switch {
	case v.DDZ != nil:
		return v.DDZ.Host
	case v.Gomoku != nil:
		return v.Gomoku.Host
	case v.Mahjong != nil:
		return v.Mahjong.Host
	}
	return ""
}

// playersList 返回快照里的玩家节点列表。
func (v gameStateView) playersList() []string {
	switch {
	case v.DDZ != nil:
		return append([]string(nil), v.DDZ.Players...)
	case v.Gomoku != nil:
		return append([]string(nil), v.Gomoku.Players...)
	case v.Mahjong != nil:
		return append([]string(nil), v.Mahjong.Players...)
	}
	return nil
}

// 房间操作，成员 → 房主。
const (
	roomOpJoin    = "join"
	roomOpLeave   = "leave"
	roomOpReady   = "ready"
	roomOpUnready = "unready"
)

// GameRoom 是房主权威维护的房间状态；只存在内存里，不进数据库。
type GameRoom struct {
	ID        string       `json:"id"`
	Host      string       `json:"host"`
	HostNick  string       `json:"hostNick"`
	Name      string       `json:"name"`
	Type      string       `json:"type"`
	Capacity  int          `json:"capacity"`
	Members   []RoomMember `json:"members"`
	Phase     string       `json:"phase"`
	UpdatedAt int64        `json:"updatedAt"`
}

// RoomMember 是房间里的一个座位。
type RoomMember struct {
	NodeID string `json:"nodeId"`
	Nick   string `json:"nick"`
	Ready  bool   `json:"ready"`
}

// memberIndex 返回 nodeID 在房间里的座位号；不在房间返回 -1。
func (r GameRoom) memberIndex(nodeID string) int {
	for i, member := range r.Members {
		if member.NodeID == nodeID {
			return i
		}
	}
	return -1
}

// seated 报告 nodeID 是否在房间里。
func (r GameRoom) seated(nodeID string) bool { return r.memberIndex(nodeID) >= 0 }

// allReady 报告除房主外的队员是否全部准备；人数未满也返回 false。
func (r GameRoom) allReady() bool {
	if len(r.Members) != r.Capacity {
		return false
	}
	for _, member := range r.Members {
		if member.NodeID == r.Host {
			continue
		}
		if !member.Ready {
			return false
		}
	}
	return true
}

// ddzGame 是主节点持有的斗地主权威状态。
type ddzGame struct {
	ID        string
	Host      string
	Players   [3]string
	Nicks     [3]string
	Hands     [3][]int
	Bottom    []int
	Phase     string
	Turn      int
	Landlord  int
	LastPlay  []int
	LastCombo combo
	LastActor int
	Passes    int
	Winner    int
	Message   string
	// Plays / Passed 是各家「最近一次动作」的座位级记录：出牌记牌、不要记标记。
	// LastPlay 在两家不要后会被清掉，座位级记录仍保留，牌桌才能回看这一轮谁出了什么。
	Plays  [3][]int
	Passed [3]bool
}

// ddzStateView 是发给单个玩家的牌局快照（只含自己的手牌）。
type ddzStateView struct {
	GameID    string   `json:"gameId"`
	Host      string   `json:"host"`
	Players   []string `json:"players"`
	Nicks     []string `json:"nicks"`
	Phase     string   `json:"phase"`
	Turn      int      `json:"turn"`
	Landlord  int      `json:"landlord"`
	Winner    int      `json:"winner"`
	Bottom    []int    `json:"bottom,omitempty"`
	Hand      []int    `json:"hand,omitempty"`
	Counts    []int    `json:"counts"`
	LastPlay  []int    `json:"lastPlay,omitempty"`
	LastActor int      `json:"lastActor"`
	Message   string   `json:"message,omitempty"`
	// Plays / Passed 与 ddzGame 同名快照；旧版本主节点不下发，客户端按 nil 兜底。
	Plays  [][]int `json:"plays,omitempty"`
	Passed []bool  `json:"passed,omitempty"`
}

// hostGame 是房主侧任意一种游戏的权威状态包装。
type hostGame struct {
	Kind    string
	DDZ     *ddzGame
	Gomoku  *gomokuGame
	Mahjong *mahjongGame
}

func (g *hostGame) ID() string {
	switch {
	case g.DDZ != nil:
		return g.DDZ.ID
	case g.Gomoku != nil:
		return g.Gomoku.ID
	case g.Mahjong != nil:
		return g.Mahjong.ID
	}
	return ""
}

func (g *hostGame) PlayerIndex(nodeID string) int {
	switch {
	case g.DDZ != nil:
		return g.DDZ.playerIndex(nodeID)
	case g.Gomoku != nil:
		return g.Gomoku.playerIndex(nodeID)
	case g.Mahjong != nil:
		return g.Mahjong.playerIndex(nodeID)
	}
	return -1
}

func (g *hostGame) Players() []string {
	switch {
	case g.DDZ != nil:
		return append([]string(nil), g.DDZ.Players[:]...)
	case g.Gomoku != nil:
		return append([]string(nil), g.Gomoku.Players[:]...)
	case g.Mahjong != nil:
		return append([]string(nil), g.Mahjong.Players[:]...)
	}
	return nil
}

func (g *hostGame) ViewFor(index int) gameStateView {
	switch {
	case g.DDZ != nil:
		view := g.DDZ.viewFor(index)
		return gameStateView{Kind: roomTypeDDZ, DDZ: &view}
	case g.Gomoku != nil:
		view := g.Gomoku.viewFor(index)
		return gameStateView{Kind: roomTypeGomoku, Gomoku: &view}
	case g.Mahjong != nil:
		view := g.Mahjong.viewFor(index)
		return gameStateView{Kind: roomTypeMahjong, Mahjong: &view}
	}
	return gameStateView{}
}

// Apply 校验并应用一个动作；actor 是连接层给出的真实节点。
func (g *hostGame) Apply(actor string, msg gameActionMsg) error {
	switch {
	case g.DDZ != nil:
		return g.DDZ.apply(actor, msg.Kind, msg.Value, msg.Cards)
	case g.Gomoku != nil:
		return g.Gomoku.apply(actor, msg.Cell)
	case g.Mahjong != nil:
		index := g.Mahjong.playerIndex(actor)
		if index < 0 {
			return errors.New("不在牌局中")
		}
		return g.Mahjong.apply(index, msg.Kind, msg.Tile)
	}
	return errors.New("没有进行中的牌局")
}

func newDDZGame(host, hostNick string, players [3]string, nicks [3]string) *ddzGame {
	game := &ddzGame{
		ID:        newGameID(host),
		Host:      host,
		Players:   players,
		Nicks:     nicks,
		Landlord:  -1,
		Winner:    -1,
		LastActor: -1,
	}
	game.Nicks[0] = hostNick
	game.deal()
	return game
}

func (g *ddzGame) deal() {
	hands, bottom := dealCards()
	g.Hands = hands
	g.Bottom = bottom
	g.Phase = ddzPhaseBidding
	g.Turn = 0
	g.Landlord = -1
	g.Winner = -1
	g.LastPlay = nil
	g.LastCombo = combo{}
	g.LastActor = -1
	g.Passes = 0
	g.Plays = [3][]int{}
	g.Passed = [3]bool{}
	g.Message = "叫地主"
}

func (g *ddzGame) playerIndex(nodeID string) int {
	for i, player := range g.Players {
		if player == nodeID {
			return i
		}
	}
	return -1
}

func (g *ddzGame) apply(actor, kind string, value bool, cards []int) error {
	index := g.playerIndex(actor)
	if index < 0 {
		return errors.New("不在牌局中")
	}
	switch g.Phase {
	case ddzPhaseBidding:
		if index != g.Turn {
			return errors.New("还没轮到你叫地主")
		}
		if kind != "bid" {
			return errors.New("当前只能叫地主")
		}
		if value {
			g.Landlord = index
			g.Phase = ddzPhasePlaying
			g.Hands[index] = append(g.Hands[index], g.Bottom...)
			sortCards(g.Hands[index])
			g.Turn = index
			g.Message = fmt.Sprintf("地主：%s", g.Nicks[index])
			return nil
		}
		g.Turn++
		if g.Turn >= 3 {
			g.deal()
			g.Message = "无人叫地主，重新发牌"
		}
		return nil

	case ddzPhasePlaying:
		if index != g.Turn {
			return errors.New("还没轮到你")
		}
		if kind == "pass" {
			if !g.LastCombo.valid() {
				return errors.New("首出不能不要")
			}
			g.Passes++
			g.Passed[index] = true
			g.Plays[index] = nil
			if g.Passes >= 2 {
				g.LastPlay = nil
				g.LastCombo = combo{}
				g.Passes = 0
				if g.LastActor >= 0 {
					g.Turn = g.LastActor
				}
			} else {
				g.Turn = (g.Turn + 1) % 3
			}
			g.Message = fmt.Sprintf("%s 不要", g.Nicks[index])
			return nil
		}
		if kind != "play" || len(cards) == 0 {
			return errors.New("请选择要出的牌")
		}
		if !containsAll(g.Hands[index], cards) {
			return errors.New("手牌中没有这些牌")
		}
		played, ok := parseCombo(cards)
		if !ok {
			return errors.New("牌型不合法")
		}
		if !played.beats(g.LastCombo) {
			return errors.New("压不过上一手牌")
		}
		sorted := append([]int(nil), cards...)
		sortCards(sorted)
		g.Hands[index] = removeCards(g.Hands[index], sorted)
		g.LastPlay = sorted
		g.LastCombo = played
		g.LastActor = index
		g.Passes = 0
		g.Plays[index] = sorted
		g.Passed[index] = false
		if len(g.Hands[index]) == 0 {
			g.Phase = ddzPhaseFinished
			g.Winner = index
			if index == g.Landlord {
				g.Message = fmt.Sprintf("地主 %s 获胜", g.Nicks[index])
			} else {
				g.Message = "农民获胜"
			}
			return nil
		}
		g.Turn = (g.Turn + 1) % 3
		g.Message = fmt.Sprintf("%s 出牌", g.Nicks[index])
		return nil
	default:
		return errors.New("牌局已结束")
	}
}

func (g *ddzGame) viewFor(index int) ddzStateView {
	view := ddzStateView{
		GameID:    g.ID,
		Host:      g.Host,
		Players:   append([]string(nil), g.Players[:]...),
		Nicks:     append([]string(nil), g.Nicks[:]...),
		Phase:     g.Phase,
		Turn:      g.Turn,
		Landlord:  g.Landlord,
		Winner:    g.Winner,
		Counts:    make([]int, 3),
		LastActor: g.LastActor,
		Message:   g.Message,
	}
	if index >= 0 && index < 3 {
		view.Hand = append([]int(nil), g.Hands[index]...)
	}
	for i := range g.Hands {
		view.Counts[i] = len(g.Hands[i])
	}
	if g.Landlord >= 0 {
		view.Bottom = append([]int(nil), g.Bottom...)
	}
	if len(g.LastPlay) > 0 {
		view.LastPlay = append([]int(nil), g.LastPlay...)
	}
	view.Plays = make([][]int, 3)
	for i := range g.Plays {
		if len(g.Plays[i]) > 0 {
			view.Plays[i] = append([]int(nil), g.Plays[i]...)
		}
	}
	view.Passed = []bool{g.Passed[0], g.Passed[1], g.Passed[2]}
	return view
}

func newGameID(host string) string {
	suffix, _ := randomHex()
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return host + "-" + suffix
}

// ---------- 网络事件 ----------

// HandleGameRoom 接收房主广播的房间状态。
//
// 所有节点都缓存看到的房间（大厅列表要用），但只有自己被列入 Members 时
// 才算“进入了房间”；被移出/房间关闭时清掉本地副本并给一句提示。
func (f *Feature) HandleGameRoom(fromNode string, msg gameRoomMsg) {
	room := msg.Room
	if room.ID == "" || room.Host != fromNode || !isSupportedRoomType(room.Type) {
		return
	}
	f.gameMu.Lock()
	if f.hostRoom != nil {
		// 自己也是房主：忽略别的房间广播，避免两个房间串台。
		f.gameMu.Unlock()
		return
	}
	if f.rooms == nil {
		f.rooms = map[string]GameRoom{}
	}
	wasSeated := false
	if old, ok := f.rooms[room.ID]; ok && old.seated(f.ident.NodeID) {
		wasSeated = true
	}
	if room.Phase == roomPhaseClosed {
		delete(f.rooms, room.ID)
		if wasSeated {
			f.gameView = nil
			f.gameSelected = map[int]bool{}
			f.gameNotice = f.deps.I18n.T("lanchat.game.hostLeft")
		}
		if f.pendingRoom == room.ID {
			f.pendingRoom = ""
			if f.gameNotice == "" {
				f.gameNotice = f.deps.I18n.T("lanchat.game.joinDenied")
			}
		}
		f.gameMu.Unlock()
		f.post(f.invalidate)
		return
	}
	f.rooms[room.ID] = room
	seated := room.seated(f.ident.NodeID)
	if f.pendingRoom == room.ID {
		f.pendingRoom = ""
		if !seated {
			f.gameNotice = f.deps.I18n.T("lanchat.game.joinDenied")
		}
	}
	if seated {
		f.gameNotice = ""
	} else if wasSeated {
		f.gameView = nil
		f.gameSelected = map[int]bool{}
		f.gameNotice = f.deps.I18n.T("lanchat.game.removed")
	}
	f.gameMu.Unlock()
	f.post(f.invalidate)
}

// HandleGameRoomOp 由房主处理加入/退出/准备请求。
func (f *Feature) HandleGameRoomOp(fromNode string, msg gameRoomOpMsg) {
	if msg.Actor == "" || msg.Actor != fromNode || msg.RoomID == "" {
		return
	}
	f.gameMu.Lock()
	room := f.hostRoom
	if room == nil || room.ID != msg.RoomID || room.Phase == roomPhaseClosed {
		f.gameMu.Unlock()
		return
	}
	changed := false
	switch msg.Op {
	case roomOpJoin:
		if room.Phase == roomPhaseWaiting && room.memberIndex(fromNode) < 0 && len(room.Members) < room.Capacity {
			nick := strings.TrimSpace(msg.ActorNick)
			if nick == "" {
				nick = shortNode(fromNode)
			}
			room.Members = append(room.Members, RoomMember{NodeID: fromNode, Nick: nick})
			changed = true
		}
	case roomOpLeave:
		if room.memberIndex(fromNode) >= 0 && fromNode != room.Host {
			room.Members = removeRoomMember(room.Members, fromNode)
			changed = true
		}
	case roomOpReady, roomOpUnready:
		if room.Phase == roomPhaseWaiting {
			if index := room.memberIndex(fromNode); index >= 0 && fromNode != room.Host {
				ready := msg.Op == roomOpReady
				if room.Members[index].Ready != ready {
					room.Members[index].Ready = ready
					changed = true
				}
			}
		}
	}
	if changed {
		room.UpdatedAt = time.Now().UnixMilli()
	}
	snapshot := *room
	f.gameMu.Unlock()

	engine := f.currentEngine()
	if changed {
		f.broadcastRoom(snapshot)
		return
	}
	// 没有变化时也给请求者回一份状态：加入被拒的客户端据此结束“等待加入”。
	if engine != nil {
		engine.SendGameRoom(fromNode, snapshot)
	}
}

func (f *Feature) HandleGameState(fromNode string, msg gameStateMsg) {
	view := msg.State
	if view.gameID() == "" || view.hostNode() != fromNode {
		return
	}
	f.gameMu.Lock()
	if f.hostGame != nil {
		f.gameMu.Unlock()
		return
	}
	f.gameView = &view
	if view.DDZ != nil {
		for card := range f.gameSelected {
			if !containsInt(view.DDZ.Hand, card) {
				delete(f.gameSelected, card)
			}
		}
	}
	f.gameMu.Unlock()
	f.post(f.invalidate)
}

func (f *Feature) HandleGameAction(fromNode string, msg gameActionMsg) {
	f.gameMu.Lock()
	game := f.hostGame
	if game == nil || game.ID() != msg.GameID || msg.Actor != fromNode {
		f.gameMu.Unlock()
		return
	}
	if err := game.Apply(fromNode, msg); err != nil {
		f.gameMu.Unlock()
		return
	}
	f.sendGameStatesLocked(game)
	f.gameMu.Unlock()
	f.post(f.invalidate)
}

func (f *Feature) HandleGameJoin(fromNode string, msg gameJoinMsg) {
	f.gameMu.Lock()
	game := f.hostGame
	if game == nil || game.ID() != msg.GameID {
		f.gameMu.Unlock()
		return
	}
	index := game.PlayerIndex(fromNode)
	view := game.ViewFor(index)
	f.gameMu.Unlock()
	if index >= 0 {
		if engine := f.currentEngine(); engine != nil {
			engine.SendGameState(fromNode, view)
		}
	}
}

func (f *Feature) HandleGameLeave(fromNode string, msg gameLeaveMsg) {
	f.gameMu.Lock()
	if f.gameView != nil && f.gameView.gameID() == msg.GameID && f.gameView.hostNode() == fromNode {
		f.gameView = nil
		f.gameSelected = map[int]bool{}
		switch msg.Reason {
		case "again":
			f.gameNotice = f.deps.I18n.T("lanchat.game.roundEnded")
		case "bye":
			f.gameNotice = ""
		default:
			f.gameNotice = f.deps.I18n.T("lanchat.game.hostOffline")
		}
	}
	f.gameMu.Unlock()
	f.post(f.invalidate)
}

func (f *Feature) HandlePeerConnected(nodeID string) {
	f.gameMu.Lock()
	var view *gameStateView
	var room *GameRoom
	isHost := f.hostGame != nil
	if f.hostGame != nil {
		if index := f.hostGame.PlayerIndex(nodeID); index >= 0 {
			state := f.hostGame.ViewFor(index)
			view = &state
		}
	} else if f.gameView != nil && f.gameView.hostNode() == nodeID {
		state := *f.gameView
		view = &state
	}
	if f.hostRoom != nil {
		state := *f.hostRoom
		room = &state
	}
	f.gameMu.Unlock()
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	if room != nil {
		engine.SendGameRoom(nodeID, *room)
	}
	if view == nil {
		return
	}
	if isHost {
		engine.SendGameState(nodeID, *view)
		return
	}
	engine.SendGameJoin(view.hostNode(), gameJoinMsg{GameID: view.gameID()})
}

// ---------- 本机操作 ----------

// ---------- 房间 ----------

// broadcastRoom 把房间状态推给所有在线节点（房主调用）。
func (f *Feature) broadcastRoom(room GameRoom) {
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	for _, peer := range engine.Snapshot().Peers {
		if peer.Connected && peer.NodeID != f.ident.NodeID {
			engine.SendGameRoom(peer.NodeID, room)
		}
	}
}

// currentRoom 返回本机所在的房间（自建优先，其次是被加入的远端房间）。
func (f *Feature) currentRoom() (GameRoom, bool) {
	f.gameMu.Lock()
	defer f.gameMu.Unlock()
	if f.hostRoom != nil {
		return *f.hostRoom, true
	}
	for _, room := range f.rooms {
		if room.seated(f.ident.NodeID) {
			return room, true
		}
	}
	return GameRoom{}, false
}

// roomList 返回大厅要展示的房间：自己的房间在前，其余按名称排序。
func (f *Feature) roomList() []GameRoom {
	f.gameMu.Lock()
	rooms := make([]GameRoom, 0, len(f.rooms)+1)
	if f.hostRoom != nil {
		rooms = append(rooms, *f.hostRoom)
	}
	for _, room := range f.rooms {
		if f.hostRoom != nil && room.ID == f.hostRoom.ID {
			continue
		}
		rooms = append(rooms, room)
	}
	f.gameMu.Unlock()
	sort.SliceStable(rooms, func(i, j int) bool {
		if (rooms[i].Host == f.ident.NodeID) != (rooms[j].Host == f.ident.NodeID) {
			return rooms[i].Host == f.ident.NodeID
		}
		return strings.ToLower(rooms[i].Name) < strings.ToLower(rooms[j].Name)
	})
	return rooms
}

// createRoom 创建并进入自己的房间；gameType 决定座位数与玩哪种游戏。
func (f *Feature) createRoom(name, gameType string) {
	engine := f.currentEngine()
	if engine == nil {
		f.setGameNotice(f.deps.I18n.T("lanchat.chat.disabled"))
		return
	}
	if room, ok := f.currentRoom(); ok {
		f.setGameNotice(f.deps.I18n.Tf("lanchat.game.alreadyInRoom", "name", room.Name))
		return
	}
	if !isSupportedRoomType(gameType) {
		gameType = roomTypeDDZ
	}
	nick := strings.TrimSpace(f.displayNick())
	if nick == "" {
		nick = f.deps.I18n.T("lanchat.group.me")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = f.deps.I18n.Tf("lanchat.game.roomDefaultName", "name", nick,
			"type", f.deps.I18n.T(roomTypeLabelKey(gameType)))
	}
	now := time.Now().UnixMilli()
	room := &GameRoom{
		ID:        newGameID(f.ident.NodeID),
		Host:      f.ident.NodeID,
		HostNick:  nick,
		Name:      name,
		Type:      gameType,
		Capacity:  roomCapacity(gameType),
		Phase:     roomPhaseWaiting,
		UpdatedAt: now,
		Members:   []RoomMember{{NodeID: f.ident.NodeID, Nick: nick, Ready: true}},
	}
	f.gameMu.Lock()
	f.hostRoom = room
	f.gameNotice = ""
	f.gameSelected = map[int]bool{}
	snapshot := *room
	f.gameMu.Unlock()
	f.broadcastRoom(snapshot)
	f.invalidate()
}

// joinRoom 向房主提交加入请求；真正入座以房主广播的房间状态为准。
func (f *Feature) joinRoom(room GameRoom) {
	engine := f.currentEngine()
	if engine == nil {
		f.setGameNotice(f.deps.I18n.T("lanchat.chat.disabled"))
		return
	}
	if room.Phase != roomPhaseWaiting {
		f.setGameNotice(f.deps.I18n.T("lanchat.game.roomPlaying"))
		return
	}
	if len(room.Members) >= room.Capacity {
		f.setGameNotice(f.deps.I18n.T("lanchat.game.roomFull"))
		return
	}
	f.gameMu.Lock()
	f.pendingRoom = room.ID
	f.gameNotice = ""
	f.gameMu.Unlock()
	engine.SendGameRoomOp(room.Host, gameRoomOpMsg{
		RoomID: room.ID, Op: roomOpJoin, Actor: f.ident.NodeID, ActorNick: f.displayNick(),
	})
	f.invalidate()
}

// toggleReady 切换自己在房间里的准备状态（房主自动准备，不参与切换）。
func (f *Feature) toggleReady() {
	room, ok := f.currentRoom()
	if !ok || room.Host == f.ident.NodeID || room.Phase != roomPhaseWaiting {
		return
	}
	index := room.memberIndex(f.ident.NodeID)
	if index < 0 {
		return
	}
	ready := !room.Members[index].Ready
	op := roomOpUnready
	if ready {
		op = roomOpReady
	}
	f.gameMu.Lock()
	if local, exists := f.rooms[room.ID]; exists {
		if i := local.memberIndex(f.ident.NodeID); i >= 0 {
			local.Members[i].Ready = ready
			f.rooms[room.ID] = local
		}
	}
	f.gameMu.Unlock()
	if engine := f.currentEngine(); engine != nil {
		engine.SendGameRoomOp(room.Host, gameRoomOpMsg{RoomID: room.ID, Op: op, Actor: f.ident.NodeID})
	}
	f.invalidate()
}

// leaveRoom 退出等待中的房间；牌局进行中不允许中途离开。
func (f *Feature) leaveRoom() {
	room, ok := f.currentRoom()
	if !ok || room.Host == f.ident.NodeID {
		return
	}
	if room.Phase == roomPhasePlaying {
		f.setGameNotice(f.deps.I18n.T("lanchat.game.leaveBlocked"))
		return
	}
	if engine := f.currentEngine(); engine != nil {
		engine.SendGameRoomOp(room.Host, gameRoomOpMsg{RoomID: room.ID, Op: roomOpLeave, Actor: f.ident.NodeID})
	}
	f.gameMu.Lock()
	delete(f.rooms, room.ID)
	f.pendingRoom = ""
	f.gameNotice = ""
	f.gameMu.Unlock()
	f.invalidate()
}

// startRoomGame 由房主在全员准备后开战；成员顺序即座位顺序。
func (f *Feature) startRoomGame() {
	// 先在锁外确认队员仍在线：准备状态可能停留在断线前。
	room, ok := f.currentRoom()
	if !ok || room.Host != f.ident.NodeID {
		return
	}
	for _, member := range room.Members {
		if member.NodeID == f.ident.NodeID {
			continue
		}
		if peer, exists := f.peerByID(member.NodeID); !exists || !peer.Connected {
			f.setGameNotice(f.deps.I18n.T("lanchat.game.peerOffline"))
			return
		}
	}

	f.gameMu.Lock()
	if f.hostRoom == nil {
		f.gameMu.Unlock()
		return
	}
	room = *f.hostRoom
	if room.Phase != roomPhaseWaiting {
		f.gameMu.Unlock()
		return
	}
	if len(room.Members) != room.Capacity {
		notice := f.deps.I18n.T("lanchat.game.startNeedPlayers")
		f.gameMu.Unlock()
		f.setGameNotice(notice)
		return
	}
	if !room.allReady() {
		notice := f.deps.I18n.T("lanchat.game.startNeedReady")
		f.gameMu.Unlock()
		f.setGameNotice(notice)
		return
	}
	players := make([]string, 0, room.Capacity)
	nicks := make([]string, 0, room.Capacity)
	for _, member := range room.Members {
		players = append(players, member.NodeID)
		nicks = append(nicks, member.Nick)
	}
	game := newHostGame(room.Type, f.ident.NodeID, nicks[0], players, nicks)
	if game == nil {
		f.gameMu.Unlock()
		f.setGameNotice(f.deps.I18n.T("lanchat.game.unsupported"))
		return
	}
	room.Phase = roomPhasePlaying
	room.UpdatedAt = time.Now().UnixMilli()
	snapshot := room
	f.hostRoom = &room
	f.hostGame = game
	f.gameView = nil
	f.gameSelected = map[int]bool{}
	f.gameNotice = ""
	f.gameMu.Unlock()

	f.broadcastRoom(snapshot)
	f.sendGameStatesLocked(game)
	f.invalidate()
}

// newHostGame 按房间类型构造对应的权威牌局；座位顺序与房间成员顺序一致。
func newHostGame(gameType, host, hostNick string, players, nicks []string) *hostGame {
	switch gameType {
	case roomTypeGomoku:
		if len(players) < 2 || len(nicks) < 2 {
			return nil
		}
		var p [2]string
		var n [2]string
		copy(p[:], players)
		copy(n[:], nicks)
		return &hostGame{Kind: gameType, Gomoku: newGomokuGame(host, hostNick, p, n)}
	case roomTypeMahjong:
		if len(players) < 4 || len(nicks) < 4 {
			return nil
		}
		var p [4]string
		var n [4]string
		copy(p[:], players)
		copy(n[:], nicks)
		return &hostGame{Kind: gameType, Mahjong: newMahjongGame(host, hostNick, p, n)}
	default:
		if len(players) < 3 || len(nicks) < 3 {
			return nil
		}
		var p [3]string
		var n [3]string
		copy(p[:], players)
		copy(n[:], nicks)
		return &hostGame{Kind: roomTypeDDZ, DDZ: newDDZGame(host, hostNick, p, n)}
	}
}

// resetHostRoom 一局结束后由房主重置房间：保留成员，清空准备状态回到等待。
func (f *Feature) resetHostRoom() {
	f.gameMu.Lock()
	room := f.hostRoom
	game := f.hostGame
	if room == nil || game == nil {
		f.gameMu.Unlock()
		return
	}
	for i := range room.Members {
		room.Members[i].Ready = room.Members[i].NodeID == room.Host
	}
	room.Phase = roomPhaseWaiting
	room.UpdatedAt = time.Now().UnixMilli()
	snapshot := *room
	players := game.Players()
	gameID := game.ID()
	f.hostGame = nil
	f.gameSelected = map[int]bool{}
	f.gameNotice = ""
	f.gameChatGameID = ""
	f.gameChatLog = nil
	f.gameChatInput = ""
	f.gameMu.Unlock()

	engine := f.currentEngine()
	if engine != nil {
		for _, player := range players {
			if player != "" && player != f.ident.NodeID {
				engine.SendGameLeave(player, gameLeaveMsg{GameID: gameID, Reason: "again"})
			}
		}
	}
	f.broadcastRoom(snapshot)
	f.invalidate()
}

// closeRoom 解散自己的房间（等待中退出或牌局中强行结束都由房主触发）。
func (f *Feature) closeRoom() {
	f.gameMu.Lock()
	room := f.hostRoom
	game := f.hostGame
	if room == nil {
		f.gameMu.Unlock()
		return
	}
	room.Phase = roomPhaseClosed
	room.UpdatedAt = time.Now().UnixMilli()
	snapshot := *room
	var players []string
	gameID := ""
	if game != nil {
		players = game.Players()
		gameID = game.ID()
	}
	f.hostRoom = nil
	f.hostGame = nil
	f.gameSelected = map[int]bool{}
	f.gameNotice = ""
	f.gameChatGameID = ""
	f.gameChatLog = nil
	f.gameChatInput = ""
	f.gameMu.Unlock()

	f.broadcastRoom(snapshot)
	if engine := f.currentEngine(); engine != nil && game != nil {
		for _, player := range players {
			if player != "" && player != f.ident.NodeID {
				engine.SendGameLeave(player, gameLeaveMsg{GameID: gameID, Reason: "close"})
			}
		}
	}
	f.invalidate()
}

// pruneRooms 在页面绘制时清理房主已离线的房间。
func (f *Feature) pruneRooms() {
	online := map[string]bool{f.ident.NodeID: true}
	for _, peer := range f.snapshot().Peers {
		if peer.Online {
			online[peer.NodeID] = true
		}
	}
	f.gameMu.Lock()
	for id, room := range f.rooms {
		if online[room.Host] {
			continue
		}
		seated := room.seated(f.ident.NodeID)
		delete(f.rooms, id)
		if seated {
			f.gameView = nil
			f.gameSelected = map[int]bool{}
			f.gameNotice = f.deps.I18n.T("lanchat.game.hostLeft")
		}
	}
	f.gameMu.Unlock()
}

// setGameNotice 写一条房间/牌局提示并重绘。
func (f *Feature) setGameNotice(text string) {
	f.gameMu.Lock()
	f.gameNotice = text
	f.gameMu.Unlock()
	f.invalidate()
}

func removeRoomMember(members []RoomMember, nodeID string) []RoomMember {
	out := members[:0]
	for _, member := range members {
		if member.NodeID != nodeID {
			out = append(out, member)
		}
	}
	return out
}

// sendGameStatesLocked 生成各家视图并发送；调用方必须持有 gameMu。
func (f *Feature) sendGameStatesLocked(game *hostGame) {
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	for i, player := range game.Players() {
		if player == f.ident.NodeID {
			continue
		}
		engine.SendGameState(player, game.ViewFor(i))
	}
}

func (f *Feature) gameAct(kind string, value bool, cards []int) {
	f.submitGameAction(gameActionMsg{Kind: kind, Value: value, Cards: cards})
}

// gamePlace 提交五子棋落子。
func (f *Feature) gamePlace(cell int) {
	f.submitGameAction(gameActionMsg{Kind: "place", Cell: cell})
}

// mahjongAct 提交麻将动作（discard/hu/gang/peng/pass）。
func (f *Feature) mahjongAct(kind string, tile int) {
	f.submitGameAction(gameActionMsg{Kind: kind, Tile: tile})
}

// submitGameAction 本机是房主就直接应用，否则把动作发给房主。
func (f *Feature) submitGameAction(msg gameActionMsg) {
	msg.Actor = f.ident.NodeID
	f.gameMu.Lock()
	if f.hostGame != nil {
		msg.GameID = f.hostGame.ID()
		if err := f.hostGame.Apply(f.ident.NodeID, msg); err != nil {
			f.gameNotice = err.Error()
			f.gameMu.Unlock()
			f.invalidate()
			return
		}
		f.gameSelected = map[int]bool{}
		f.sendGameStatesLocked(f.hostGame)
		f.gameMu.Unlock()
		f.invalidate()
		return
	}
	view := f.gameView
	f.gameSelected = map[int]bool{}
	f.gameMu.Unlock()
	if view == nil {
		return
	}
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	msg.GameID = view.gameID()
	engine.SendGameAction(view.hostNode(), msg)
	f.invalidate()
}

// closeGame 结束当前牌局：房主关闭房间；成员只清掉本地牌桌回到房间。
func (f *Feature) closeGame() {
	f.gameMu.Lock()
	host := f.hostRoom != nil
	view := f.gameView
	f.gameMu.Unlock()
	if host {
		f.closeRoom()
		return
	}
	if view != nil {
		if engine := f.currentEngine(); engine != nil {
			engine.SendGameLeave(view.hostNode(), gameLeaveMsg{GameID: view.gameID(), Reason: "bye"})
		}
	}
	f.gameMu.Lock()
	f.gameView = nil
	f.gameSelected = map[int]bool{}
	f.gameNotice = ""
	f.gameMu.Unlock()
	f.invalidate()
}

// gameSnapshot 返回当前牌局视图；isHost 表示本机是否有权威状态。
func (f *Feature) gameSnapshot() (gameStateView, bool, bool) {
	f.gameMu.Lock()
	defer f.gameMu.Unlock()
	if f.hostGame != nil {
		index := f.hostGame.PlayerIndex(f.ident.NodeID)
		return f.hostGame.ViewFor(index), true, true
	}
	if f.gameView != nil {
		return *f.gameView, false, true
	}
	return gameStateView{}, false, false
}

func (f *Feature) peerLabelByID(nodeID string) string {
	peer, ok := f.peerByID(nodeID)
	if !ok {
		return ""
	}
	return f.peerLabel(peer)
}

func containsInt(list []int, value int) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// gameCardsText 把牌面拼成一行文字（用于日志/提示）。
func gameCardsText(cards []int) string {
	labels := make([]string, 0, len(cards))
	for _, card := range cards {
		labels = append(labels, cardLabel(card))
	}
	return strings.Join(labels, " ")
}
