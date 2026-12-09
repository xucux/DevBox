package lanchat

import "testing"

// BenchmarkParseCombo 覆盖出牌校验的热路径：顺子与炸弹。
func BenchmarkParseCombo(b *testing.B) {
	cases := [][]int{
		{0, 4, 8, 12, 16},
		{0, 1, 2, 4, 5},
		{0, 1, 2, 3},
		{52, 53},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := parseCombo(cases[i%len(cases)]); !ok {
			b.Fatal("valid combo rejected")
		}
	}
}
