package lanchat

import "testing"

func TestDicePipsLayout(t *testing.T) {
	wantCount := map[int]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6}
	for value, want := range wantCount {
		pips := dicePips(value)
		if len(pips) != want {
			t.Fatalf("%d 点应有 %d 个点，得到 %d", value, want, len(pips))
		}
		seen := map[[2]float32]bool{}
		for _, pip := range pips {
			if pip[0] < 0 || pip[0] > 1 || pip[1] < 0 || pip[1] > 1 {
				t.Fatalf("%d 点的点位 %v 越界", value, pip)
			}
			if seen[pip] {
				t.Fatalf("%d 点有重复点位 %v", value, pip)
			}
			seen[pip] = true
		}
	}
}

// 点数只有 1–6：抽查足够多次，既不能越界，也不能总是同一个数。
func TestRollDiceRange(t *testing.T) {
	seen := map[int]bool{}
	for i := 0; i < 600; i++ {
		value := rollDice()
		if value < diceMin || value > diceMax {
			t.Fatalf("掷出 %d，超出 %d–%d", value, diceMin, diceMax)
		}
		seen[value] = true
	}
	if len(seen) < diceMax-diceMin+1 {
		t.Fatalf("600 次只掷出 %d 种点数：%v", len(seen), seen)
	}
}

// 脏数据（空串、越界、非数字）一律回落到 1，界面不会画出空骰子。
func TestDiceValueFallback(t *testing.T) {
	cases := map[string]int{"3": 3, "6": 6, "": 1, "0": 1, "7": 1, "abc": 1, "-2": 1}
	for text, want := range cases {
		if got := diceValue(text); got != want {
			t.Fatalf("diceValue(%q) = %d, want %d", text, got, want)
		}
	}
}
