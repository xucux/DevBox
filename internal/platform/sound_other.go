//go:build !windows && !linux

package platform

// playAlertSoundFile 在未适配的平台上静默降级。
func playAlertSoundFile(path string, times int) {}
