package kit

import "testing"

func TestModeCycle(t *testing.T) {
	order := []Mode{ModeLight, ModeDark, ModeSystem, ModeLight}
	mode := order[0]
	for idx := 1; idx < len(order); idx++ {
		mode = mode.Next()
		if mode != order[idx] {
			t.Fatalf("第 %d 次切换得到 %q，期望 %q", idx, mode, order[idx])
		}
	}
}

func TestNormalizeMode(t *testing.T) {
	cases := map[string]Mode{
		"light":  ModeLight,
		"dark":   ModeDark,
		"system": ModeSystem,
		"":       ModeDark,
		"weird":  ModeDark,
	}
	for raw, want := range cases {
		if got := NormalizeMode(raw); got != want {
			t.Errorf("NormalizeMode(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestResolveDark(t *testing.T) {
	cases := []struct {
		mode       Mode
		systemDark bool
		want       bool
	}{
		{ModeLight, true, false},
		{ModeDark, false, true},
		{ModeSystem, true, true},
		{ModeSystem, false, false},
	}
	for _, c := range cases {
		if got := c.mode.ResolveDark(c.systemDark); got != c.want {
			t.Errorf("%q 系统深色=%v → %v，期望 %v", c.mode, c.systemDark, got, c.want)
		}
	}
}

func TestModeNameKey(t *testing.T) {
	if ModeSystem.NameKey() != "shell.mode.system" {
		t.Fatalf("NameKey = %q", ModeSystem.NameKey())
	}
}
