//go:build linux

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

var (
	alertSoundOnce sync.Once
	alertSoundPath string
)

// playAlertSound 依次尝试常见播放器；都没有时静默返回。
func playAlertSound() {
	alertSoundOnce.Do(func() {
		path := filepath.Join(os.TempDir(), "devbox-alert.wav")
		if err := os.WriteFile(path, alertWav(), 0o600); err == nil {
			alertSoundPath = path
		}
	})
	if alertSoundPath == "" {
		return
	}

	players := []struct {
		name string
		args []string
	}{
		{"paplay", nil},
		{"pw-play", nil},
		{"aplay", []string{"-q"}},
		{"ffplay", []string{"-nodisp", "-autoexit", "-loglevel", "quiet"}},
	}
	for _, player := range players {
		path, err := exec.LookPath(player.name)
		if err != nil {
			continue
		}
		args := append(append([]string(nil), player.args...), alertSoundPath)
		cmd := exec.Command(path, args...)
		HideConsole(cmd)
		if err := cmd.Start(); err != nil {
			continue
		}
		go func() { _ = cmd.Wait() }()
		return
	}
}
