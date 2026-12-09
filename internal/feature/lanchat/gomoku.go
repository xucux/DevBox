package lanchat

import "errors"

// 五子棋：15×15，房主执黑先行，五连即胜，棋盘下满为和棋。
const (
	gomokuSize      = 15
	gomokuCellCount = gomokuSize * gomokuSize
	gomokuDraw      = -2

	gomokuPhasePlaying  = "playing"
	gomokuPhaseFinished = "finished"
)

// gomokuGame 是房主持有的五子棋权威状态。
type gomokuGame struct {
	ID        string
	Host      string
	Players   [2]string
	Nicks     [2]string
	Board     []int // 0 空、1 黑、2 白
	Turn      int
	Winner    int
	Phase     string
	LastCell  int
	LastActor int
	Message   string
}

// gomokuStateView 是发给单个玩家的棋盘快照。
type gomokuStateView struct {
	GameID    string   `json:"gameId"`
	Host      string   `json:"host"`
	Players   []string `json:"players"`
	Nicks     []string `json:"nicks"`
	Board     []int    `json:"board"`
	Turn      int      `json:"turn"`
	Winner    int      `json:"winner"`
	Phase     string   `json:"phase"`
	LastCell  int      `json:"lastCell"`
	LastActor int      `json:"lastActor"`
	Message   string   `json:"message,omitempty"`
	MyIndex   int      `json:"myIndex"`
}

func newGomokuGame(host, hostNick string, players [2]string, nicks [2]string) *gomokuGame {
	game := &gomokuGame{
		ID:        newGameID(host),
		Host:      host,
		Players:   players,
		Nicks:     nicks,
		Board:     make([]int, gomokuCellCount),
		Winner:    -1,
		LastCell:  -1,
		LastActor: -1,
		Phase:     gomokuPhasePlaying,
		Message:   "黑方先行",
	}
	game.Nicks[0] = hostNick
	return game
}

func (g *gomokuGame) playerIndex(nodeID string) int {
	for i, player := range g.Players {
		if player == nodeID {
			return i
		}
	}
	return -1
}

// apply 落子：cell 是 0..224 的棋盘位置。
func (g *gomokuGame) apply(actor string, cell int) error {
	if g.Phase != gomokuPhasePlaying {
		return errors.New("对局已结束")
	}
	index := g.playerIndex(actor)
	if index < 0 {
		return errors.New("不在牌局中")
	}
	if index != g.Turn {
		return errors.New("还没轮到你")
	}
	if cell < 0 || cell >= gomokuCellCount {
		return errors.New("落子位置无效")
	}
	if g.Board[cell] != 0 {
		return errors.New("该位置已有棋子")
	}
	stone := index + 1
	g.Board[cell] = stone
	g.LastCell = cell
	g.LastActor = index
	if gomokuWinAt(g.Board, cell, stone) {
		g.Winner = index
		g.Phase = gomokuPhaseFinished
		g.Message = g.Nicks[index] + " 五连获胜"
		return nil
	}
	if gomokuFull(g.Board) {
		g.Winner = gomokuDraw
		g.Phase = gomokuPhaseFinished
		g.Message = "棋盘已满，和棋"
		return nil
	}
	g.Turn = 1 - index
	g.Message = "轮到 " + g.Nicks[g.Turn]
	return nil
}

func (g *gomokuGame) viewFor(index int) gomokuStateView {
	return gomokuStateView{
		GameID:    g.ID,
		Host:      g.Host,
		Players:   append([]string(nil), g.Players[:]...),
		Nicks:     append([]string(nil), g.Nicks[:]...),
		Board:     append([]int(nil), g.Board...),
		Turn:      g.Turn,
		Winner:    g.Winner,
		Phase:     g.Phase,
		LastCell:  g.LastCell,
		LastActor: g.LastActor,
		Message:   g.Message,
		MyIndex:   index,
	}
}

func gomokuFull(board []int) bool {
	for _, cell := range board {
		if cell == 0 {
			return false
		}
	}
	return true
}

// gomokuWinAt 从最后一手向四个方向数同色棋子，达到 5 连即胜。
func gomokuWinAt(board []int, cell, stone int) bool {
	x, y := cell%gomokuSize, cell/gomokuSize
	dirs := [][2]int{{1, 0}, {0, 1}, {1, 1}, {1, -1}}
	for _, dir := range dirs {
		count := 1
		for _, sign := range []int{-1, 1} {
			nx, ny := x+sign*dir[0], y+sign*dir[1]
			for nx >= 0 && nx < gomokuSize && ny >= 0 && ny < gomokuSize && board[ny*gomokuSize+nx] == stone {
				count++
				nx += sign * dir[0]
				ny += sign * dir[1]
			}
		}
		if count >= 5 {
			return true
		}
	}
	return false
}
