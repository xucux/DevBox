package lanchat

import (
	"strconv"
	"testing"
	"time"
)

// 滚动中不揭晓、点数在 1–6、压缩在透视区间内；到点才定格到真实点数。
func TestDiceRollFrame(t *testing.T) {
	const final = 4
	for _, elapsed := range []time.Duration{
		0, diceRollFaceStep, 700 * time.Millisecond, 1500 * time.Millisecond,
	} {
		face, squash, settled := diceRollFrame("m-1", elapsed, final)
		if settled {
			t.Fatalf("%v 时就已揭晓", elapsed)
		}
		if face < diceMin || face > diceMax {
			t.Fatalf("%v 时显示 %d 点，越界", elapsed, face)
		}
		if squash < 0.22 || squash > 1 {
			t.Fatalf("%v 时压缩 = %f，超出透视区间", elapsed, squash)
		}
	}

	// 最后半个翻转周期先收束到真实点数：停下来那一下看到的就是结果。
	if face, _, settled := diceRollFrame("m-1", diceRollDuration-diceRollFlip/2, final); settled || face != final {
		t.Fatalf("收束段 face=%d settled=%t", face, settled)
	}

	// 到点：揭晓、正面、不再压缩。
	if face, squash, settled := diceRollFrame("m-1", diceRollDuration, final); !settled || face != final || squash != 1 {
		t.Fatalf("到点 face=%d squash=%f settled=%t", face, squash, settled)
	}

	// 画布时钟回绕/负数不该 panic，按 0 处理。
	if _, _, settled := diceRollFrame("m-1", -time.Second, final); settled {
		t.Fatal("负数时长不该被视为已揭晓")
	}
}

// 不同消息在同一帧序号的点数要分散，否则一屏里的骰子会跳成同一个数。
func TestDiceFaceSpread(t *testing.T) {
	seen := map[int]bool{}
	for i := 0; i < 40; i++ {
		seen[diceFaceAt("msg-"+strconv.Itoa(i), 3)] = true
	}
	if len(seen) < 4 {
		t.Fatalf("40 条消息在第 3 帧只出现 %d 种点数", len(seen))
	}
}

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
