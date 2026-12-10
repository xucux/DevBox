//go:build !windows

package update

import vivaupdate "github.com/vivaui/viva/update"

// installPlatform 在非 Windows 平台沿用 viva 的原地替换（macOS 换 .app、Linux 换可执行文件）。
func installPlatform(release *Release, artifact string, quit func()) error {
	return vivaupdate.Install(vivaupdate.InstallOptions{
		Artifact: artifact,
		Asset:    release.Asset,
		Version:  release.Version,
		App:      AppID,
	}, quit)
}
