package lanchat

import (
	"strings"

	"github.com/xucux/devbox/assets"
	"github.com/xucux/devbox/internal/platform"
)

// 内置提示音名称（对应 assets/music/<name>.mp3）。
const (
	AlertSoundDidi = "didi"
	AlertSoundKeke = "keke"
)

// normalizeAlertSound 把外部值收敛到两种内置提示音之一；缺省/非法一律回落 didi。
func normalizeAlertSound(raw string) string {
	if strings.ToLower(strings.TrimSpace(raw)) == AlertSoundKeke {
		return AlertSoundKeke
	}
	return AlertSoundDidi
}

// alertSoundRepeat 返回单次提醒连续播放遍数：咳咳播 2 遍，didi 硬编码 1 遍。
func alertSoundRepeat(name string) int {
	if normalizeAlertSound(name) == AlertSoundDidi {
		return 1
	}
	return 2
}

// playAlertSound 播放内置提示音；资源缺失或播放失败时静默。
func playAlertSound(name string) {
	name = normalizeAlertSound(name)
	data, err := assets.Music.ReadFile("music/" + name + ".mp3")
	if err != nil {
		return
	}
	platform.PlayAlertSound(name, data, alertSoundRepeat(name))
}
