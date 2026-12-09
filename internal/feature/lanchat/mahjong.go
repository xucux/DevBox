package lanchat

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
)

// 简化四人麻将：136 张（万/条/筒/字），摸打、碰、杠、胡（自摸/点炮），流局。
// 不吃、不做番型计分；房主持有权威状态，成员只提交动作。
const (
	mahjongKindCount = 34
	mahjongHandTiles = 13

	mahjongPhasePlaying  = "playing"
	mahjongPhaseClaim    = "claim"
	mahjongPhaseFinished = "finished"

	mahjongWinSelf    = "zimo"
	mahjongWinDiscard = "dianpao"
	mahjongWinDraw    = "draw"
)

// mahjongMeld 是一组已亮出的副露。
type mahjongMeld struct {
	Kind int    `json:"kind"`
	Type string `json:"type"` // peng | gang
	From int    `json:"from"` // 点炮者座位；-1 表示自己暗杠
}

// mahjongClaim 是出牌后等待响应的一个候选。
type mahjongClaim struct {
	Player int    `json:"player"`
	Op     string `json:"op"` // hu | gang | peng
}

// mahjongGame 是房主持有的麻将权威状态。
type mahjongGame struct {
	ID      string
	Host    string
	Players [4]string
	Nicks   [4]string

	Wall      [mahjongKindCount]int
	WallCount int
	Hands     [4][mahjongKindCount]int
	Melds     [4][]mahjongMeld
	Discards  [4][]int

	Phase       string
	Turn        int
	ClaimQueue  []mahjongClaim
	ClaimKind   int
	ClaimFrom   int
	LastDiscard int
	LastFrom    int
	Winner      int
	WinKind     string
	WinFrom     int
	Message     string
}

// mahjongMeldView 是副露的只读展示。
type mahjongMeldView struct {
	Kind int    `json:"kind"`
	Type string `json:"type"`
	From int    `json:"from"`
}

// mahjongStateView 是发给单个玩家的牌局快照（只含自己的手牌）。
type mahjongStateView struct {
	GameID      string              `json:"gameId"`
	Host        string              `json:"host"`
	Players     []string            `json:"players"`
	Nicks       []string            `json:"nicks"`
	Phase       string              `json:"phase"`
	Turn        int                 `json:"turn"`
	MyIndex     int                 `json:"myIndex"`
	Hand        []int               `json:"hand,omitempty"`
	Counts      []int               `json:"counts"`
	Melds       [][]mahjongMeldView `json:"melds"`
	Discards    [][]int             `json:"discards"`
	Wall        int                 `json:"wall"`
	LastDiscard int                 `json:"lastDiscard"`
	LastFrom    int                 `json:"lastFrom"`
	Winner      int                 `json:"winner"`
	WinKind     string              `json:"winKind,omitempty"`
	WinFrom     int                 `json:"winFrom"`
	Message     string              `json:"message,omitempty"`
	CanDiscard  bool                `json:"canDiscard"`
	CanHu       bool                `json:"canHu"`
	CanGang     []int               `json:"canGang,omitempty"`
	ClaimOp     string              `json:"claimOp,omitempty"`
	ClaimKind   int                 `json:"claimKind"`
}

func newMahjongGame(host, hostNick string, players [4]string, nicks [4]string) *mahjongGame {
	game := &mahjongGame{
		ID:          newGameID(host),
		Host:        host,
		Players:     players,
		Nicks:       nicks,
		Winner:      -1,
		WinFrom:     -1,
		ClaimKind:   -1,
		LastDiscard: -1,
		LastFrom:    -1,
		Phase:       mahjongPhasePlaying,
		ClaimFrom:   -1,
	}
	game.Nicks[0] = hostNick
	deck := make([]int, mahjongKindCount*4)
	for i := range deck {
		deck[i] = i / 4
	}
	rand.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
	index := 0
	for seat := 0; seat < 4; seat++ {
		for i := 0; i < mahjongHandTiles; i++ {
			game.Hands[seat][deck[index]]++
			index++
		}
	}
	for ; index < len(deck); index++ {
		game.Wall[deck[index]]++
		game.WallCount++
	}
	game.drawLocked(0)
	game.Message = game.Nicks[0] + " 先行"
	return game
}

func (g *mahjongGame) playerIndex(nodeID string) int {
	for i, player := range g.Players {
		if player == nodeID {
			return i
		}
	}
	return -1
}

// drawLocked 让 seat 摸一张牌；牌墙为空返回 false。调用方必须持有权威状态。
func (g *mahjongGame) drawLocked(seat int) bool {
	if g.WallCount == 0 {
		return false
	}
	start := rand.IntN(mahjongKindCount)
	for offset := 0; offset < mahjongKindCount; offset++ {
		kind := (start + offset) % mahjongKindCount
		if g.Wall[kind] == 0 {
			continue
		}
		g.Wall[kind]--
		g.WallCount--
		g.Hands[seat][kind]++
		return true
	}
	return false
}

// apply 处理当前回合玩家的动作（按手牌种类，tile 0..33）。
func (g *mahjongGame) apply(actorIndex int, kind string, tile int) error {
	if g.Phase == mahjongPhaseFinished {
		return errors.New("牌局已结束")
	}
	if g.Phase == mahjongPhaseClaim {
		return g.applyClaim(actorIndex, kind)
	}
	if actorIndex < 0 || actorIndex >= 4 {
		return errors.New("不在牌局中")
	}
	if actorIndex != g.Turn {
		return errors.New("还没轮到你")
	}
	switch kind {
	case "discard":
		if tile < 0 || tile >= mahjongKindCount || g.Hands[actorIndex][tile] == 0 {
			return errors.New("手里没有这张牌")
		}
		g.Hands[actorIndex][tile]--
		g.Discards[actorIndex] = append(g.Discards[actorIndex], tile)
		g.LastDiscard = tile
		g.LastFrom = actorIndex
		g.Message = fmt.Sprintf("%s 打出 %s", g.Nicks[actorIndex], mahjongTileLabel(tile))
		g.beginClaimLocked(actorIndex, tile)
		return nil
	case "hu":
		if !g.canWinSelfLocked(actorIndex) {
			return errors.New("当前不能胡")
		}
		g.finishWinLocked(actorIndex, mahjongWinSelf, -1)
		return nil
	case "gang":
		if tile < 0 || tile >= mahjongKindCount || g.Hands[actorIndex][tile] != 4 {
			return errors.New("没有四张相同的牌")
		}
		g.Hands[actorIndex][tile] -= 4
		g.Melds[actorIndex] = append(g.Melds[actorIndex], mahjongMeld{Kind: tile, Type: "gang", From: -1})
		g.Message = fmt.Sprintf("%s 暗杠 %s", g.Nicks[actorIndex], mahjongTileLabel(tile))
		if !g.drawLocked(actorIndex) {
			g.finishDrawLocked()
		}
		return nil
	default:
		return errors.New("未知动作")
	}
}

// beginClaimLocked 出牌后按「胡 > 杠 > 碰」收集可响应玩家。
func (g *mahjongGame) beginClaimLocked(from, tile int) {
	var hus, gangs, pengs []int
	for offset := 1; offset < 4; offset++ {
		seat := (from + offset) % 4
		if g.canWinWithLocked(seat, tile) {
			hus = append(hus, seat)
			continue
		}
		if g.Hands[seat][tile] >= 3 {
			gangs = append(gangs, seat)
			continue
		}
		if g.Hands[seat][tile] >= 2 {
			pengs = append(pengs, seat)
		}
	}
	queue := make([]mahjongClaim, 0, len(hus)+len(gangs)+len(pengs))
	for _, seat := range hus {
		queue = append(queue, mahjongClaim{Player: seat, Op: "hu"})
	}
	for _, seat := range gangs {
		queue = append(queue, mahjongClaim{Player: seat, Op: "gang"})
	}
	for _, seat := range pengs {
		queue = append(queue, mahjongClaim{Player: seat, Op: "peng"})
	}
	if len(queue) == 0 {
		g.advanceLocked(from)
		return
	}
	g.Phase = mahjongPhaseClaim
	g.ClaimQueue = queue
	g.ClaimKind = tile
	g.ClaimFrom = from
	g.Message = fmt.Sprintf("等待 %s 响应 %s", g.Nicks[queue[0].Player], mahjongTileLabel(tile))
}

// applyClaim 处理响应阶段：只有队首玩家可以执行自己那一项。
func (g *mahjongGame) applyClaim(actorIndex int, kind string) error {
	if len(g.ClaimQueue) == 0 {
		return errors.New("没有待响应的操作")
	}
	claim := g.ClaimQueue[0]
	if claim.Player != actorIndex {
		return errors.New("还没轮到你响应")
	}
	if kind == "pass" {
		g.ClaimQueue = g.ClaimQueue[1:]
		if len(g.ClaimQueue) == 0 {
			from := g.ClaimFrom
			g.clearClaimLocked()
			g.advanceLocked(from)
			return nil
		}
		g.Message = fmt.Sprintf("等待 %s 响应 %s", g.Nicks[g.ClaimQueue[0].Player], mahjongTileLabel(g.ClaimKind))
		return nil
	}
	if kind != claim.Op {
		return errors.New("不能执行该操作")
	}
	tile := g.ClaimKind
	from := g.ClaimFrom
	switch kind {
	case "hu":
		g.finishWinLocked(actorIndex, mahjongWinDiscard, from)
		return nil
	case "peng":
		g.Hands[actorIndex][tile] -= 2
		g.Melds[actorIndex] = append(g.Melds[actorIndex], mahjongMeld{Kind: tile, Type: "peng", From: from})
		g.removeLastDiscardLocked(from)
		g.clearClaimLocked()
		g.Turn = actorIndex
		g.Phase = mahjongPhasePlaying
		g.Message = fmt.Sprintf("%s 碰 %s", g.Nicks[actorIndex], mahjongTileLabel(tile))
		return nil
	case "gang":
		g.Hands[actorIndex][tile] -= 3
		g.Melds[actorIndex] = append(g.Melds[actorIndex], mahjongMeld{Kind: tile, Type: "gang", From: from})
		g.removeLastDiscardLocked(from)
		g.clearClaimLocked()
		g.Turn = actorIndex
		g.Phase = mahjongPhasePlaying
		g.Message = fmt.Sprintf("%s 杠 %s", g.Nicks[actorIndex], mahjongTileLabel(tile))
		if !g.drawLocked(actorIndex) {
			g.finishDrawLocked()
		}
		return nil
	}
	return errors.New("未知响应")
}

func (g *mahjongGame) advanceLocked(from int) {
	next := (from + 1) % 4
	g.Turn = next
	g.Phase = mahjongPhasePlaying
	if !g.drawLocked(next) {
		g.finishDrawLocked()
		return
	}
	g.Message = fmt.Sprintf("轮到 %s", g.Nicks[next])
}

func (g *mahjongGame) clearClaimLocked() {
	g.ClaimQueue = nil
	g.ClaimKind = -1
	g.ClaimFrom = -1
}

func (g *mahjongGame) removeLastDiscardLocked(seat int) {
	if len(g.Discards[seat]) == 0 {
		return
	}
	g.Discards[seat] = g.Discards[seat][:len(g.Discards[seat])-1]
	g.LastDiscard = -1
	g.LastFrom = -1
}

func (g *mahjongGame) finishWinLocked(winner int, winKind string, from int) {
	g.Winner = winner
	g.WinKind = winKind
	g.WinFrom = from
	g.Phase = mahjongPhaseFinished
	g.clearClaimLocked()
	switch winKind {
	case mahjongWinSelf:
		g.Message = g.Nicks[winner] + " 自摸胡牌"
	default:
		g.Message = fmt.Sprintf("%s 胡了 %s 的牌", g.Nicks[winner], g.Nicks[from])
	}
}

func (g *mahjongGame) finishDrawLocked() {
	g.Winner = -1
	g.WinKind = mahjongWinDraw
	g.Phase = mahjongPhaseFinished
	g.clearClaimLocked()
	g.Message = "牌墙摸空，流局"
}

func (g *mahjongGame) canWinSelfLocked(seat int) bool {
	hand := g.Hands[seat]
	return mahjongCanWin(hand, len(g.Melds[seat]))
}

func (g *mahjongGame) canWinWithLocked(seat, tile int) bool {
	hand := g.Hands[seat]
	hand[tile]++
	return mahjongCanWin(hand, len(g.Melds[seat]))
}

func (g *mahjongGame) viewFor(index int) mahjongStateView {
	view := mahjongStateView{
		GameID:      g.ID,
		Host:        g.Host,
		Players:     append([]string(nil), g.Players[:]...),
		Nicks:       append([]string(nil), g.Nicks[:]...),
		Phase:       g.Phase,
		Turn:        g.Turn,
		MyIndex:     index,
		Counts:      make([]int, 4),
		Melds:       make([][]mahjongMeldView, 4),
		Discards:    make([][]int, 4),
		Wall:        g.WallCount,
		LastDiscard: g.LastDiscard,
		LastFrom:    g.LastFrom,
		Winner:      g.Winner,
		WinKind:     g.WinKind,
		WinFrom:     g.WinFrom,
		Message:     g.Message,
		ClaimKind:   g.ClaimKind,
	}
	for seat := 0; seat < 4; seat++ {
		total := 0
		for _, count := range g.Hands[seat] {
			total += count
		}
		view.Counts[seat] = total
		view.Discards[seat] = append([]int(nil), g.Discards[seat]...)
		for _, meld := range g.Melds[seat] {
			view.Melds[seat] = append(view.Melds[seat], mahjongMeldView{Kind: meld.Kind, Type: meld.Type, From: meld.From})
		}
	}
	if index >= 0 && index < 4 {
		view.Hand = mahjongHandList(g.Hands[index])
		view.CanDiscard = g.Phase == mahjongPhasePlaying && g.Turn == index
		view.CanHu = view.CanDiscard && g.canWinSelfLocked(index)
		if view.CanDiscard {
			for kind, count := range g.Hands[index] {
				if count == 4 {
					view.CanGang = append(view.CanGang, kind)
				}
			}
		}
	}
	if g.Phase == mahjongPhaseClaim && len(g.ClaimQueue) > 0 && g.ClaimQueue[0].Player == index {
		view.ClaimOp = g.ClaimQueue[0].Op
	}
	return view
}

// mahjongHandList 把手牌计数展开成牌种列表（升序，重复次数按张数）。
func mahjongHandList(hand [mahjongKindCount]int) []int {
	list := make([]int, 0, mahjongHandTiles+1)
	for kind, count := range hand {
		for i := 0; i < count; i++ {
			list = append(list, kind)
		}
	}
	return list
}

// mahjongCanWin 判断手牌 + 已亮副露能否组成胡牌（4 面子 + 1 对子，或七对）。
func mahjongCanWin(hand [mahjongKindCount]int, melds int) bool {
	if melds < 0 || melds > 4 {
		return false
	}
	if melds == 0 {
		pairs := 0
		ok := true
		for _, count := range hand {
			switch count {
			case 0:
			case 2:
				pairs++
			case 4:
				pairs += 2
			default:
				ok = false
			}
			if !ok {
				break
			}
		}
		if ok && pairs == 7 {
			return true
		}
	}
	for kind := 0; kind < mahjongKindCount; kind++ {
		if hand[kind] < 2 {
			continue
		}
		hand[kind] -= 2
		if mahjongFormMelds(hand, 4-melds) {
			return true
		}
		hand[kind] += 2
	}
	return false
}

func mahjongFormMelds(hand [mahjongKindCount]int, need int) bool {
	if need == 0 {
		for _, count := range hand {
			if count != 0 {
				return false
			}
		}
		return true
	}
	first := -1
	for kind, count := range hand {
		if count > 0 {
			first = kind
			break
		}
	}
	if first < 0 {
		return false
	}
	if hand[first] >= 3 {
		hand[first] -= 3
		if mahjongFormMelds(hand, need-1) {
			return true
		}
		hand[first] += 3
	}
	if first < 27 && first%9 <= 6 && hand[first+1] > 0 && hand[first+2] > 0 {
		hand[first]--
		hand[first+1]--
		hand[first+2]--
		if mahjongFormMelds(hand, need-1) {
			return true
		}
		hand[first]++
		hand[first+1]++
		hand[first+2]++
	}
	return false
}

// mahjongTileLabel 返回牌种的可读名称。
func mahjongTileLabel(kind int) string {
	if kind < 0 || kind >= mahjongKindCount {
		return "?"
	}
	if kind >= 27 {
		return []string{"东", "南", "西", "北", "中", "发", "白"}[kind-27]
	}
	suit := []string{"万", "条", "筒"}[kind/9]
	return strconv.Itoa(kind%9+1) + suit
}
