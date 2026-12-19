package lanchat

import (
	"testing"

	"github.com/xucux/devbox/assets"
)

func TestNormalizeAlertSound(t *testing.T) {
	cases := map[string]string{
		"":        AlertSoundDidi,
		"unknown": AlertSoundDidi,
		" didi ":  AlertSoundDidi,
		"KEKE":    AlertSoundKeke,
		"keke":    AlertSoundKeke,
	}
	for raw, want := range cases {
		if got := normalizeAlertSound(raw); got != want {
			t.Fatalf("normalizeAlertSound(%q) = %q, want %q", raw, got, want)
		}
	}
}

// 提示音遍数：咳咳连续播 2 遍，didi 硬编码 1 遍。
func TestAlertSoundRepeat(t *testing.T) {
	if got := alertSoundRepeat(AlertSoundDidi); got != 1 {
		t.Fatalf("didi repeat = %d, want 1", got)
	}
	if got := alertSoundRepeat(AlertSoundKeke); got != 2 {
		t.Fatalf("keke repeat = %d, want 2", got)
	}
	if got := alertSoundRepeat("other"); got != 1 {
		t.Fatalf("fallback repeat = %d, want 1", got)
	}
}

func TestEmbeddedAlertSoundsPresent(t *testing.T) {
	for _, name := range []string{AlertSoundDidi, AlertSoundKeke} {
		data, err := assets.Music.ReadFile("music/" + name + ".mp3")
		if err != nil {
			t.Fatalf("missing embedded sound %s: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("embedded sound %s is empty", name)
		}
	}
}
