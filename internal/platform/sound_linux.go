//go:build linux

package platform

import "os/exec"

// playAlertSoundFile 依次尝试常见命令行播放器，连续播放 times 遍；都没有时静默返回。
//
// 每遍等上一遍播完再起下一次进程，保证「不间断重复播放」而不是叠在一起。
func playAlertSoundFile(path string, times int) {
	players := []struct {
		name string
		args []string
	}{
		{"ffplay", []string{"-nodisp", "-autoexit", "-loglevel", "quiet"}},
		{"mpg123", []string{"-q"}},
		{"mpv", []string{"--no-video", "--really-quiet"}},
		{"cvlc", []string{"--play-and-exit", "--quiet"}},
	}
	bin := ""
	var args []string
	for _, player := range players {
		found, err := exec.LookPath(player.name)
		if err != nil {
			continue
		}
		bin, args = found, player.args
		break
	}
	if bin == "" {
		return
	}
	go func() {
		for i := 0; i < times; i++ {
			cmd := exec.Command(bin, append(append([]string(nil), args...), path)...)
			HideConsole(cmd)
			if err := cmd.Run(); err != nil {
				return
			}
		}
	}()
}
