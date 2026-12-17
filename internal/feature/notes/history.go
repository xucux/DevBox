package notes

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/core"
)

// MaxSnapshots 是每篇笔记保留的历史快照上限（超出丢弃最旧的）。
const MaxSnapshots = 10

// snapshotTimeLayout 是快照文件名的时间格式；文件名按字典序倒排即时间倒序。
const snapshotTimeLayout = "20060102-150405.000"

// deleteWarnRatio 是显式保存时的删除告警阈值：相对最近快照删除超过 40% 内容就要确认。
const deleteWarnRatio = 0.4

// Snapshot 是一份历史快照（保存在笔记根目录的隐藏目录 .history 下）。
type Snapshot struct {
	Name    string
	Time    time.Time
	Content string
	Runes   int
}

// historyDir 返回一篇笔记（或目录前缀）对应的快照目录：<root>/.history/<rel>/。
func (s *Store) historyDir(rel string) (string, error) {
	return s.path(".history/" + filepath.ToSlash(rel))
}

// Snapshots 返回某篇笔记的快照列表，按时间从新到旧排序。
func (s *Store) Snapshots(rel string) []Snapshot {
	dir, err := s.historyDir(rel)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		names = append(names, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))

	out := make([]Snapshot, 0, len(names))
	for _, name := range names {
		raw, readErr := os.ReadFile(filepath.Join(dir, name))
		if readErr != nil {
			continue
		}
		content := normalizeNewlines(string(raw))
		stamp, parseErr := time.ParseInLocation(snapshotTimeLayout, strings.TrimSuffix(name, ".md"), time.Local)
		if parseErr != nil {
			if info, statErr := os.Stat(filepath.Join(dir, name)); statErr == nil {
				stamp = info.ModTime()
			}
		}
		out = append(out, Snapshot{
			Name:    name,
			Time:    stamp,
			Content: content,
			Runes:   utf8.RuneCountInString(content),
		})
	}
	return out
}

// LatestSnapshot 返回某篇笔记最近的一份快照。
func (s *Store) LatestSnapshot(rel string) (Snapshot, bool) {
	list := s.Snapshots(rel)
	if len(list) == 0 {
		return Snapshot{}, false
	}
	return list[0], true
}

// AddSnapshot 记录一份历史快照；与最新快照内容相同则跳过，超过 MaxSnapshots 丢弃最旧的。
func (s *Store) AddSnapshot(rel, content string) error {
	content = normalizeNewlines(content)
	if latest, ok := s.LatestSnapshot(rel); ok && latest.Content == content {
		return nil
	}
	dir, err := s.historyDir(rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建历史快照目录失败: %w", err)
	}
	// 同一毫秒连续保存时顺延 1ms，保证文件名唯一且仍按时间排序。
	now := time.Now()
	name := now.Format(snapshotTimeLayout) + ".md"
	for {
		if _, statErr := os.Stat(filepath.Join(dir, name)); os.IsNotExist(statErr) {
			break
		}
		now = now.Add(time.Millisecond)
		name = now.Format(snapshotTimeLayout) + ".md"
	}
	if err := core.WriteFileAtomic(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入历史快照失败: %w", err)
	}
	s.pruneSnapshots(dir)
	return nil
}

// pruneSnapshots 只保留目录里最新的 MaxSnapshots 个快照。
func (s *Store) pruneSnapshots(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		names = append(names, name)
	}
	if len(names) <= MaxSnapshots {
		return
	}
	sort.Strings(names)
	for _, name := range names[:len(names)-MaxSnapshots] {
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// moveSnapshots 把笔记改名/移动前的快照目录迁到新路径。
func (s *Store) moveSnapshots(oldRel, newRel string) {
	if oldRel == newRel {
		return
	}
	oldDir, err := s.historyDir(oldRel)
	if err != nil {
		return
	}
	if _, statErr := os.Stat(oldDir); statErr != nil {
		return
	}
	newDir, err := s.historyDir(newRel)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(newDir), 0o755); err != nil {
		return
	}
	_ = os.RemoveAll(newDir)
	_ = os.Rename(oldDir, newDir)
}

// moveGroupSnapshots 把目录改名/移动时的整棵快照子树迁到新路径。
func (s *Store) moveGroupSnapshots(oldPath, newPath string) {
	if oldPath == "" || oldPath == newPath {
		return
	}
	s.moveSnapshots(oldPath, newPath)
}

// removeSnapshots 删除一篇笔记（或一棵目录）的全部快照。
func (s *Store) removeSnapshots(rel string) {
	if rel == "" {
		return
	}
	if dir, err := s.historyDir(rel); err == nil {
		_ = os.RemoveAll(dir)
	}
}

// deletionRatio 估算 draft 相对 old 删掉了多少内容：去掉公共前缀/后缀后，
// old 中间那段视为删除（按 rune 计），返回占 old 的比例（0~1）。
//
// 纯追加得到 0；整段清空得到 1；在中间替换会按被替换掉的旧内容计删除。
func deletionRatio(old, draft string) float64 {
	oldRunes := []rune(old)
	if len(oldRunes) == 0 {
		return 0
	}
	newRunes := []rune(draft)
	limit := len(oldRunes)
	if len(newRunes) < limit {
		limit = len(newRunes)
	}
	prefix := 0
	for prefix < limit && oldRunes[prefix] == newRunes[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < limit-prefix && oldRunes[len(oldRunes)-1-suffix] == newRunes[len(newRunes)-1-suffix] {
		suffix++
	}
	deleted := len(oldRunes) - prefix - suffix
	if deleted <= 0 {
		return 0
	}
	return float64(deleted) / float64(len(oldRunes))
}
