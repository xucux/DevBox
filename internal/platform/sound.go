package platform

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// PlayAlertSound 播放提示音：data 是音频文件内容（MP3），连续播放 times 遍。
//
// name 用来在临时目录区分并缓存不同提示音文件（同一提示音整个进程只写一次盘）。
// 尽力而为：没有音频设备、播放器不可用时静默返回，不阻塞调用方。
func PlayAlertSound(name string, data []byte, times int) {
	if len(data) == 0 {
		return
	}
	if times <= 0 {
		times = 1
	}
	path := alertSoundFile(name, data)
	if path == "" {
		return
	}
	playAlertSoundFile(path, times)
}

var (
	alertFilesMu sync.Mutex
	alertFiles   = map[string]string{}
)

// alertSoundFile 把提示音字节写到临时目录并缓存路径；写入失败返回空串。
func alertSoundFile(name string, data []byte) string {
	if len(data) == 0 {
		return ""
	}
	safe := alertSoundName(name)
	alertFilesMu.Lock()
	defer alertFilesMu.Unlock()
	if path, ok := alertFiles[safe]; ok {
		return path
	}
	path := filepath.Join(os.TempDir(), "devbox-sound-"+safe+".mp3")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return ""
	}
	alertFiles[safe] = path
	return path
}

// alertSoundName 把提示音名收敛成安全文件名片段，避免路径字符混进临时文件名。
func alertSoundName(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "alert"
	}
	return b.String()
}
