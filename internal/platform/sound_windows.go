//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

var (
	alertSoundOnce sync.Once
	alertSoundPath string

	playSoundProc = syscall.NewLazyDLL("winmm.dll").NewProc("PlaySoundW")
)

// playAlertSound 把合成好的 WAV 写到临时文件，再交给 PlaySound 异步播放。
//
// 用文件而不是内存指针：SND_ASYNC 返回后系统仍在读缓冲，Go 的内存可能被回收。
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
	ptr, err := syscall.UTF16PtrFromString(alertSoundPath)
	if err != nil {
		return
	}
	const (
		sndAsync     = 0x0001
		sndNoDefault = 0x0002
		sndFilename  = 0x00020000
	)
	_, _, _ = playSoundProc.Call(uintptr(unsafe.Pointer(ptr)), 0, sndAsync|sndNoDefault|sndFilename)
}
