//go:build darwin

package platform

// extraToolDirs macOS：从 Finder / Dock 启动的 GUI 进程只继承 launchd 的最简 PATH
// （/usr/bin:/bin:/usr/sbin:/sbin），Homebrew 装的东西不在里面。
// 这里补上两处默认前缀：Apple Silicon 的 /opt/homebrew 与 Intel 的 /usr/local。
func extraToolDirs() []string {
	return []string{"/opt/homebrew/bin", "/usr/local/bin"}
}
