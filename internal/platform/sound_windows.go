//go:build windows

package platform

import (
	"sync"
	"syscall"
	"unsafe"
)

const alertMciAlias = "devbox_alert"

var (
	alertPlayMu       sync.Mutex
	mciSendStringProc = syscall.NewLazyDLL("winmm.dll").NewProc("mciSendStringW")
)

// playAlertSoundFile 用 MCI 播放 MP3 文件，连续播放 times 遍。
//
// 放到独立 goroutine 里并串行化：play ... wait 会阻塞到当前这一遍播完，
// 不能卡住调用方（消息接收线程 / 窗口线程）；「两次不间断」靠播完立即 seek 回开头再播。
func playAlertSoundFile(path string, times int) {
	go func() {
		alertPlayMu.Lock()
		defer alertPlayMu.Unlock()

		_ = mciSendString("close " + alertMciAlias)
		if err := mciSendString(`open "` + path + `" type mpegvideo alias ` + alertMciAlias); err != nil {
			return
		}
		defer func() { _ = mciSendString("close " + alertMciAlias) }()

		for i := 0; i < times; i++ {
			if i > 0 {
				if err := mciSendString("seek " + alertMciAlias + " to start"); err != nil {
					return
				}
			}
			if err := mciSendString("play " + alertMciAlias + " wait"); err != nil {
				return
			}
		}
	}()
}

// mciSendString 发送一条 MCI 字符串命令；返回非 0 表示 MCI 错误码。
func mciSendString(command string) error {
	if err := mciSendStringProc.Find(); err != nil {
		return err
	}
	ptr, err := syscall.UTF16PtrFromString(command)
	if err != nil {
		return err
	}
	var buf [128]uint16
	r1, _, _ := mciSendStringProc.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0,
	)
	if r1 != 0 {
		return syscall.Errno(r1)
	}
	return nil
}
