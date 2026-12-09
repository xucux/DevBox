package lanchat

import (
	"math/rand/v2"
	"sort"
	"strconv"
)

// 牌用 0..53 表示：0..51 是 3~2 的四门花色，52/53 是小王/大王。
func cardRank(id int) int {
	if id >= 52 {
		return 16 + id - 52
	}
	return id/4 + 3
}

func cardSuit(id int) int {
	if id >= 52 {
		return 4
	}
	return id % 4
}

func cardLabel(id int) string {
	rank := cardRank(id)
	names := map[int]string{11: "J", 12: "Q", 13: "K", 14: "A", 15: "2", 16: "小王", 17: "大王"}
	if name, ok := names[rank]; ok {
		return name
	}
	suits := []string{"♠", "♥", "♣", "♦"}
	return suits[cardSuit(id)] + strconv.Itoa(rank)
}

func sortCards(cards []int) {
	sort.SliceStable(cards, func(i, j int) bool {
		ri, rj := cardRank(cards[i]), cardRank(cards[j])
		if ri != rj {
			return ri < rj
		}
		return cardSuit(cards[i]) < cardSuit(cards[j])
	})
}

func newDeck() []int {
	deck := make([]int, 54)
	for i := range deck {
		deck[i] = i
	}
	return deck
}

func shuffleDeck(deck []int) {
	rand.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
}

// dealCards 返回三家手牌与三张底牌。
func dealCards() ([3][]int, []int) {
	deck := newDeck()
	shuffleDeck(deck)
	var hands [3][]int
	hands[0] = append([]int(nil), deck[0:17]...)
	hands[1] = append([]int(nil), deck[17:34]...)
	hands[2] = append([]int(nil), deck[34:51]...)
	bottom := append([]int(nil), deck[51:54]...)
	for i := range hands {
		sortCards(hands[i])
	}
	sortCards(bottom)
	return hands, bottom
}

type comboKind int

const (
	comboNone comboKind = iota
	comboSingle
	comboPair
	comboTriple
	comboTripleSingle
	comboTriplePair
	comboStraight
	comboDoubleStraight
	comboBomb
	comboRocket
)

type combo struct {
	kind   comboKind
	length int
	rank   int
}

func (c combo) valid() bool { return c.kind != comboNone }

// parseCombo 解析牌型；不支持的牌型返回 false。
func parseCombo(cards []int) (combo, bool) {
	if len(cards) == 0 {
		return combo{}, false
	}
	counts := map[int]int{}
	for _, card := range cards {
		counts[cardRank(card)]++
	}
	ranks := make([]int, 0, len(counts))
	for rank := range counts {
		ranks = append(ranks, rank)
	}
	sort.Ints(ranks)

	if len(cards) == 2 && len(ranks) == 2 && ranks[0] == 16 && ranks[1] == 17 {
		return combo{kind: comboRocket, length: 2, rank: 17}, true
	}
	if len(cards) == 4 && len(ranks) == 1 {
		return combo{kind: comboBomb, length: 4, rank: ranks[0]}, true
	}
	switch len(cards) {
	case 1:
		return combo{kind: comboSingle, length: 1, rank: ranks[0]}, true
	case 2:
		if len(ranks) == 1 {
			return combo{kind: comboPair, length: 2, rank: ranks[0]}, true
		}
	case 3:
		if len(ranks) == 1 {
			return combo{kind: comboTriple, length: 3, rank: ranks[0]}, true
		}
	case 4:
		for _, rank := range ranks {
			if counts[rank] == 3 {
				return combo{kind: comboTripleSingle, length: 4, rank: rank}, true
			}
		}
	case 5:
		tripleRank, pairRank := 0, 0
		for _, rank := range ranks {
			switch counts[rank] {
			case 3:
				tripleRank = rank
			case 2:
				pairRank = rank
			}
		}
		if tripleRank != 0 && pairRank != 0 {
			return combo{kind: comboTriplePair, length: 5, rank: tripleRank}, true
		}
	}

	// 顺子：至少 5 张单牌连续，不含 2 和王。
	if len(cards) >= 5 {
		allSingle := true
		for _, rank := range ranks {
			if counts[rank] != 1 || rank > 14 {
				allSingle = false
				break
			}
		}
		if allSingle && consecutive(ranks) {
			return combo{kind: comboStraight, length: len(cards), rank: ranks[len(ranks)-1]}, true
		}
	}
	// 连对：至少 3 对连续，不含 2 和王。
	if len(cards) >= 6 && len(cards)%2 == 0 {
		allPairs := true
		for _, rank := range ranks {
			if counts[rank] != 2 || rank > 14 {
				allPairs = false
				break
			}
		}
		if allPairs && consecutive(ranks) {
			return combo{kind: comboDoubleStraight, length: len(cards), rank: ranks[len(ranks)-1]}, true
		}
	}
	return combo{}, false
}

func consecutive(ranks []int) bool {
	for i := 1; i < len(ranks); i++ {
		if ranks[i] != ranks[i-1]+1 {
			return false
		}
	}
	return true
}

// beats 报告 c 能否压过 prev；prev 为无效牌型表示新一轮首出。
func (c combo) beats(prev combo) bool {
	if !c.valid() {
		return false
	}
	if !prev.valid() {
		return true
	}
	if c.kind == comboRocket {
		return true
	}
	if prev.kind == comboRocket {
		return false
	}
	if c.kind == comboBomb {
		if prev.kind == comboBomb {
			return c.rank > prev.rank
		}
		return true
	}
	if prev.kind == comboBomb {
		return false
	}
	if c.kind != prev.kind || c.length != prev.length {
		return false
	}
	return c.rank > prev.rank
}

// containsAll 报告 hand 是否包含 cards 的全部牌（不重复）。
func containsAll(hand, cards []int) bool {
	counts := map[int]int{}
	for _, card := range hand {
		counts[card]++
	}
	for _, card := range cards {
		counts[card]--
		if counts[card] < 0 {
			return false
		}
	}
	return true
}

// removeCards 从 hand 中移除 cards。
func removeCards(hand, cards []int) []int {
	remove := map[int]bool{}
	for _, card := range cards {
		remove[card] = true
	}
	out := make([]int, 0, len(hand))
	for _, card := range hand {
		if !remove[card] {
			out = append(out, card)
		}
	}
	sortCards(out)
	return out
}
