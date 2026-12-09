package power

import (
	"testing"
	"time"
)

func TestSelectedMinutes(t *testing.T) {
	f := &Feature{preset: 30}
	if minutes, err := f.selectedMinutes(); err != nil || minutes != 30 {
		t.Fatalf("preset = %d, %v", minutes, err)
	}
	f.custom = "45"
	if minutes, err := f.selectedMinutes(); err != nil || minutes != 45 {
		t.Fatalf("custom = %d, %v", minutes, err)
	}
	for _, bad := range []string{"0", "-1", "1441", "abc"} {
		f.custom = bad
		if _, err := f.selectedMinutes(); err == nil {
			t.Fatalf("%q should be rejected", bad)
		}
	}
}

func TestFormatRemaining(t *testing.T) {
	cases := map[time.Duration]string{
		0:                  "00:00",
		61 * time.Second:   "01:01",
		3661 * time.Second: "1:01:01",
		-5 * time.Second:   "00:00",
	}
	for d, want := range cases {
		if got := formatRemaining(d); got != want {
			t.Fatalf("formatRemaining(%v) = %q, want %q", d, got, want)
		}
	}
}
