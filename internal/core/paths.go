// Package core 是应用底座：路径、配置、日志、存储。
//
// 它不 import 任何 feature，feature 通过构造参数拿到需要的东西。
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Paths 是运行期的目录布局，启动时解析一次并确保存在。
type Paths struct {
	Root    string // 数据根目录（Win: %APPDATA%\DevBox；Linux: ~/.config/devbox）
	Logs    string // 日志
	Cache   string // 可丢弃缓存
	Notes   string // 笔记正文（*.md）
	Backups string // 配置/环境备份快照
}

// ConfigFile 是主配置文件名。
const ConfigFile = "config.json"

// Resolve 解析并创建目录。os.UserConfigDir 在 Windows 指向 %AppData%，
// 在 Linux 指向 $XDG_CONFIG_HOME 或 ~/.config。
//
// DEVBOX_DATA_DIR 只用于同机多开联调（配合 DEVBOX_ALLOW_MULTI），正常使用不要设置。
func Resolve() (Paths, error) {
	root := strings.TrimSpace(os.Getenv("DEVBOX_DATA_DIR"))
	if root == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return Paths{}, fmt.Errorf("无法确定配置目录: %w", err)
		}
		root = filepath.Join(base, "DevBox")
	}
	p := Paths{
		Root:    root,
		Logs:    filepath.Join(root, "logs"),
		Cache:   filepath.Join(root, "cache"),
		Notes:   filepath.Join(root, "notes"),
		Backups: filepath.Join(root, "backups"),
	}
	for _, dir := range []string{p.Root, p.Logs, p.Cache, p.Notes, p.Backups} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Paths{}, fmt.Errorf("创建目录 %s 失败: %w", dir, err)
		}
	}
	return p, nil
}

// ConfigPath 返回主配置文件路径。
func (p Paths) ConfigPath() string { return filepath.Join(p.Root, ConfigFile) }
