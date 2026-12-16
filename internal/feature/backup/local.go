package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/core"
)

// LocalFile 是本地备份目录里的一个备份包。
type LocalFile struct {
	Name    string
	Path    string
	Size    int64
	ModTime time.Time
}

// localBackupDir 解析本地备份目录；配置为空时用 <数据根目录>/local-backups。
func localBackupDir(paths core.Paths, configured string) string {
	raw := strings.TrimSpace(configured)
	if raw == "" {
		return filepath.Join(paths.Root, "local-backups")
	}
	if !filepath.IsAbs(raw) {
		return filepath.Join(paths.Root, raw)
	}
	return filepath.Clean(raw)
}

// localExcludeDir 返回收集清单时要排除的目录。
//
// 只有本地备份目录位于数据根目录内部且不是根本身时才需要排除：
// 否则用户把备份目录配到 backups/local 时，旧备份包会被再次打进新包。
func localExcludeDir(paths core.Paths, dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	rootAbs, err := filepath.Abs(paths.Root)
	if err != nil {
		return ""
	}
	dirAbs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	if filepath.Clean(rootAbs) == filepath.Clean(dirAbs) {
		return ""
	}
	if sameOrUnder(rootAbs, dirAbs) {
		return dirAbs
	}
	return ""
}

// createLocalBackup 按固定清单在本地备份目录生成 zip，返回文件路径。
func createLocalBackup(paths core.Paths, dir string, includeClipboard bool) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("创建本地备份目录失败: %w", err)
	}
	files, err := collectFilesWithExclude(paths, includeClipboard, localExcludeDir(paths, dir))
	if err != nil {
		return "", err
	}
	dest := uniqueLocalPath(filepath.Join(dir, "devbox-"+time.Now().Format("20060102-150405")+".zip"))
	manifest := Manifest{Version: 1, CreatedAt: time.Now(), Files: files}
	if err := CreateArchive(dest, manifest, paths.Root); err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	return dest, nil
}

// uniqueLocalPath 在目标已存在时追加 -1、-2… 后缀，避免同秒备份互相覆盖。
func uniqueLocalPath(dest string) string {
	if _, err := os.Stat(dest); os.IsNotExist(err) {
		return dest
	}
	ext := filepath.Ext(dest)
	base := strings.TrimSuffix(dest, ext)
	for i := 1; ; i++ {
		candidate := fmt.Sprintf("%s-%d%s", base, i, ext)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}

// listLocalBackups 列出本地备份目录里的 zip，按修改时间倒序。
func listLocalBackups(dir string) ([]LocalFile, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取本地备份目录失败: %w", err)
	}
	out := make([]LocalFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(entry.Name()), ".zip") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, LocalFile{
			Name:    entry.Name(),
			Path:    filepath.Join(dir, entry.Name()),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return localBackupNameNewer(out[i].Name, out[j].Name)
	})
	return out, nil
}

// localBackupNameNewer 在修改时间完全相同时决定先后：同一秒创建多个备份时，
// devbox-时间-1.zip 比 devbox-时间.zip 新、-2 比 -1 新；不同时间戳按文件名倒序兜底。
//
// 不能直接拿整个文件名倒序比较：'-'(45) < '.'(46)，无后缀的旧包反而排在新包前面。
func localBackupNameNewer(a, b string) bool {
	baseA, seqA := splitLocalBackupName(a)
	baseB, seqB := splitLocalBackupName(b)
	if baseA != baseB {
		return baseA > baseB
	}
	return seqA > seqB
}

// splitLocalBackupName 拆出时间戳主名与同秒后缀序号（无后缀为 0）。
func splitLocalBackupName(name string) (base string, seq int) {
	trimmed := strings.TrimSuffix(name, filepath.Ext(name))
	const baseLen = len("devbox-20060102-150405")
	if len(trimmed) > baseLen+1 && trimmed[baseLen] == '-' {
		if n, err := strconv.Atoi(trimmed[baseLen+1:]); err == nil && n >= 0 {
			return trimmed[:baseLen], n
		}
	}
	return trimmed, 0
}
