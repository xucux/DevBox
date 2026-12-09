package kit

import (
	"testing"

	"github.com/vivaui/viva/gfx"
)

// 主色上的文字必须读得清：低于 4.5:1 的配色不允许发布（正文级对比度）。
func TestPrimaryContrast(t *testing.T) {
	for _, id := range ThemeIDs() {
		for _, dark := range []bool{true, false} {
			theme := Build(id, dark)
			ratio := ContrastRatio(theme.Primary, theme.PrimaryForeground)
			if ratio < 4.5 {
				t.Errorf("%s(dark=%v) 主色对比度 %.2f < 4.5", id, dark, ratio)
			}
			t.Logf("%s dark=%v 主色对比度 %.2f", id, dark, ratio)
		}
	}
}

// 四套配色必须真的不一样：背景色不能两两相同。
func TestPalettesDifferInSurface(t *testing.T) {
	for _, dark := range []bool{true, false} {
		seen := map[gfx.Color]ThemeID{}
		for _, id := range ThemeIDs() {
			bg := Build(id, dark).Background
			if other, ok := seen[bg]; ok {
				t.Fatalf("dark=%v 下 %s 与 %s 背景色相同", dark, id, other)
			}
			seen[bg] = id
		}
	}
}

// 黑白方案保持纯中性：背景/卡片/边框/选中底的三通道必须相等，不能带品牌色偏。
func TestMonoStaysNeutral(t *testing.T) {
	for _, dark := range []bool{true, false} {
		theme := Build(ThemeMono, dark)
		cases := map[string]gfx.Color{
			"背景":  theme.Background,
			"卡片":  theme.Card,
			"边框":  theme.Border,
			"悬停底": theme.Hover,
			"选中底": theme.Selection,
		}
		for name, c := range cases {
			if c.Red != c.Green || c.Green != c.Blue {
				t.Fatalf("mono(dark=%v) %s 不是中性色: %+v", dark, name, c)
			}
		}
	}
}

// 染色面扩大后，浮层、选中行、文本选中上的前景仍要读得清。
func TestStateContrast(t *testing.T) {
	for _, id := range ThemeIDs() {
		for _, dark := range []bool{true, false} {
			theme := Build(id, dark)
			cases := []struct {
				name    string
				fg, bg  gfx.Color
				minimum float64
			}{
				{"卡片前景/卡片", theme.CardForeground, theme.Card, 7.0},
				{"浮层前景/浮层", theme.PopoverForeground, theme.Popover, 7.0},
				{"选中行前景/选中行", theme.SecondaryForeground, theme.Secondary, 4.5},
				{"强调前景/强调", theme.AccentForeground, theme.Accent, 4.5},
				{"选中文本/选中底", theme.SelectionForeground, theme.Selection, 4.5},
			}
			for _, c := range cases {
				ratio := ContrastRatio(c.fg, c.bg)
				if ratio < c.minimum {
					t.Errorf("%s(dark=%v) %s 对比度 %.2f < %.1f", id, dark, c.name, ratio, c.minimum)
				}
			}
		}
	}
}

// 图表色必须跟着配色走：主色打头，五档互不相同（黑白方案下是一条灰阶）。
func TestChartRampFollowsPrimary(t *testing.T) {
	for _, id := range ThemeIDs() {
		for _, dark := range []bool{true, false} {
			theme := Build(id, dark)
			if theme.Chart[0] != theme.Primary {
				t.Errorf("%s(dark=%v) 图表首色不是主色", id, dark)
			}
			seen := map[gfx.Color]int{}
			for idx, c := range theme.Chart {
				if other, ok := seen[c]; ok {
					t.Errorf("%s(dark=%v) 图表色 %d 与 %d 相同", id, dark, idx, other)
				}
				seen[c] = idx
			}
		}
	}
}

func TestNormalizeThemeID(t *testing.T) {
	cases := map[string]ThemeID{
		"claude":  ThemeClaude,
		"nvidia":  ThemeNvidia,
		"":        ThemeMono,
		"unknown": ThemeMono,
	}
	for raw, want := range cases {
		if got := NormalizeThemeID(raw); got != want {
			t.Errorf("NormalizeThemeID(%q) = %q, want %q", raw, got, want)
		}
	}
}

// 明暗必须换基线：同一个配色在深/浅下背景不同。
func TestBuildSwitchesMode(t *testing.T) {
	if Build(ThemeClaude, true).Background == Build(ThemeClaude, false).Background {
		t.Fatal("深色与浅色背景相同")
	}
}

// 正文与次要文字在「染色后的背景/卡片」上都要读得清：
// 主色混进背景会轻微改变底色，这里逐套配色验证，不靠肉眼。
func TestTextContrast(t *testing.T) {
	for _, id := range ThemeIDs() {
		for _, dark := range []bool{true, false} {
			theme := Build(id, dark)
			cases := []struct {
				name    string
				fg, bg  gfx.Color
				minimum float64
			}{
				{"正文/背景", theme.Foreground, theme.Background, 7.0},
				{"正文/卡片", theme.Foreground, theme.Card, 7.0},
				{"次要文字/背景", theme.MutedForeground, theme.Background, 4.5},
				{"次要文字/卡片", theme.MutedForeground, theme.Card, 4.5},
			}
			for _, c := range cases {
				ratio := ContrastRatio(c.fg, c.bg)
				if ratio < c.minimum {
					t.Errorf("%s(dark=%v) %s 对比度 %.2f < %.1f", id, dark, c.name, ratio, c.minimum)
				}
				t.Logf("%-8s dark=%-5v %-14s %.2f", id, dark, c.name, ratio)
			}
		}
	}
}
