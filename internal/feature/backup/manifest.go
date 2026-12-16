// Package backup 是 WebDAV 备份页：固定清单打包、上传、远程列表与冲突恢复。
package backup

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/core"
)

// ManifestFile 是备份包里的一个文件。
type ManifestFile struct {
	Path  string    `json:"path"` // 相对数据根目录，使用 / 分隔
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
}

// Manifest 是备份包内的清单。
type Manifest struct {
	Version   int            `json:"version"`
	CreatedAt time.Time      `json:"createdAt"`
	Files     []ManifestFile `json:"files"`
}

// collectFiles 按固定白名单收集要备份的文件。
//
// 白名单（而不是黑名单）能避免把日志、缓存、密钥文件误打包：
//   - config.json
//   - notes/**
//   - manual/*.json（用户覆盖）
//   - backups/**（环境/Git/SSH 快照）
//   - cache/recommend.md 与缓存元信息
//   - data.db（仅在显式勾选「包含剪贴板历史」时）
func collectFiles(paths core.Paths, includeClipboard bool) ([]ManifestFile, error) {
	return collectFilesWithExclude(paths, includeClipboard, "")
}

// collectFilesWithExclude 与 collectFiles 相同，但跳过 excludeDir 下的文件。
//
// 本地备份目录若被用户配到白名单目录内（如 backups/local），
// 不排除会把旧备份 zip 再打进新包，越备越大。
func collectFilesWithExclude(paths core.Paths, includeClipboard bool, excludeDir string) ([]ManifestFile, error) {
	var out []ManifestFile
	excludeAbs := ""
	if strings.TrimSpace(excludeDir) != "" {
		if abs, err := filepath.Abs(excludeDir); err == nil {
			excludeAbs = abs
		}
	}

	add := func(rel, abs string) error {
		if excludeAbs != "" {
			if fileAbs, err := filepath.Abs(abs); err == nil && sameOrUnder(excludeAbs, fileAbs) {
				return nil
			}
		}
		info, err := os.Stat(abs)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", abs, err)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if strings.Contains(rel, ".devbox-tmp") || strings.HasSuffix(rel, ".tmp") {
			return nil
		}
		out = append(out, ManifestFile{Path: rel, Size: info.Size(), MTime: info.ModTime()})
		return nil
	}

	addTree := func(relRoot, absRoot string) error {
		if _, err := os.Stat(absRoot); os.IsNotExist(err) {
			return nil
		}
		return filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, err := filepath.Rel(paths.Root, path)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			// .npmrc 快照可能含 registry token：不把凭据写进备份包。
			if strings.HasPrefix(relSlash, "backups/env/") {
				if raw, readErr := os.ReadFile(path); readErr == nil &&
					bytes.Contains(raw, []byte(`"scope": "npmrc"`)) {
					return nil
				}
			}
			return add(rel, path)
		})
	}

	if err := add("config.json", paths.ConfigPath()); err != nil {
		return nil, err
	}
	if err := addTree("notes", paths.Notes); err != nil {
		return nil, err
	}
	if err := addTree("manual", filepath.Join(paths.Root, "manual")); err != nil {
		return nil, err
	}
	if err := addTree("backups", paths.Backups); err != nil {
		return nil, err
	}
	if err := add("cache/recommend.md", filepath.Join(paths.Cache, "recommend.md")); err != nil {
		return nil, err
	}
	if err := add("cache/recommend.meta.json", filepath.Join(paths.Cache, "recommend.meta.json")); err != nil {
		return nil, err
	}
	if includeClipboard {
		if err := add("data.db", filepath.Join(paths.Root, "data.db")); err != nil {
			return nil, err
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// safeJoin 把相对路径接到根目录下，拒绝路径穿越与绝对路径。
func safeJoin(root, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("非法路径: %s", rel)
	}
	return filepath.Join(root, clean), nil
}

// sameOrUnder 报告 path 是否等于 dir 或位于 dir 之下。
func sameOrUnder(dir, path string) bool {
	d := filepath.Clean(dir)
	p := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		d = strings.ToLower(d)
		p = strings.ToLower(p)
	}
	rel, err := filepath.Rel(d, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
