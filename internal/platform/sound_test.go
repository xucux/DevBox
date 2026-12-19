package platform

import (
	"os"
	"strings"
	"testing"
)

func TestAlertSoundFileWritesAndCaches(t *testing.T) {
	name := "test_alert_" + strings.ReplaceAll(t.Name(), "/", "_")
	data := []byte("fake-mp3-bytes")

	path := alertSoundFile(name, data)
	if path == "" {
		t.Fatal("alertSoundFile returned empty path")
	}
	t.Cleanup(func() {
		alertFilesMu.Lock()
		delete(alertFiles, alertSoundName(name))
		alertFilesMu.Unlock()
		_ = os.Remove(path)
	})

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("file content = %q, want %q", got, data)
	}
	if again := alertSoundFile(name, data); again != path {
		t.Fatalf("cache path changed: %q vs %q", path, again)
	}
	if alertSoundFile("empty", nil) != "" {
		t.Fatal("empty sound data must not produce a file")
	}
}

func TestAlertSoundNameSanitizes(t *testing.T) {
	cases := map[string]string{
		"../didi": "didi",
		"KEKE":    "keke",
		"":        "alert",
		"a b":     "ab",
	}
	for raw, want := range cases {
		if got := alertSoundName(raw); got != want {
			t.Fatalf("alertSoundName(%q) = %q, want %q", raw, got, want)
		}
	}
}
