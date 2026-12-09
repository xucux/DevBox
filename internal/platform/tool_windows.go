//go:build windows

package platform

import (
	"os"
	"path/filepath"
)

// extraToolDirs 是 Windows 上常见的、未进 PATH 的工具目录。
func extraToolDirs() []string {
	dirs := []string{`C:\Windows\System32\OpenSSH`}
	if root := os.Getenv("SystemRoot"); root != "" {
		dirs = append(dirs, filepath.Join(root, "System32", "OpenSSH"))
	}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		if base := os.Getenv(env); base != "" {
			dirs = append(dirs,
				filepath.Join(base, "Git", "cmd"),
				filepath.Join(base, "Git", "bin"),
			)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		dirs = append(dirs, filepath.Join(local, "Programs", "Git", "cmd"))
	}
	return dirs
}
