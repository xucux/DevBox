// Package backup 是通用的文件快照：写/删之前把文件复制到备份目录，
// 之后可以整份恢复。
//
// 与 feature/env 的「环境变量值快照」不同：这里保存的是**文件内容**，
// 适合 .gitconfig、~/.ssh/config 与密钥文件；环境变量那一套依赖旧值/类型，
// 留在 env 内部更清楚。
package backup

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// File 是快照里的一个文件。
type File struct {
	// Source 是原文件绝对路径，恢复时写回这里。
	Source string `json:"source"`
	// Name 是备份目录里的文件名（同名的多个文件会加序号）。
	Name string `json:"name"`
	// Mode 是原文件权限，恢复时沿用。
	Mode uint32 `json:"mode"`
}

// Entry 是一次备份。
type Entry struct {
	ID    string    `json:"id"`
	Time  time.Time `json:"time"`
	Kind  string    `json:"kind"`
	Note  string    `json:"note,omitempty"`
	Files []File    `json:"files"`
}

// Store 是备份根目录。按 kind 分子目录，每个条目一个目录。
type Store struct {
	Root string
	// Keep 是每个 kind 保留的最近份数；<=0 表示不裁剪。
	Keep int
}

// Open 打开（但不创建）备份根目录。
func Open(root string) *Store { return &Store{Root: root, Keep: 50} }

// Dir 返回备份根目录，供界面展示。
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	return s.Root
}

// Save 把 sources 复制进一份新快照。
//
// 只接受存在的普通文件；目录或缺失文件直接报错，避免「以为备份了其实没有」。
func (s *Store) Save(kind, note string, sources ...string) (Entry, error) {
	if s == nil || s.Root == "" {
		return Entry{}, fmt.Errorf("备份目录未配置")
	}
	kind = sanitizeKind(kind)
	if kind == "" {
		return Entry{}, fmt.Errorf("备份类别为空")
	}
	if len(sources) == 0 {
		return Entry{}, fmt.Errorf("没有要备份的文件")
	}

	entry := Entry{
		Time: time.Now(),
		Kind: kind,
		Note: note,
	}
	entry.ID = entry.Time.Format("20060102-150405.000000")
	dir := filepath.Join(s.Root, kind, entry.ID)
	for suffix := 1; ; suffix++ {
		if _, err := os.Stat(dir); err != nil {
			break
		}
		entry.ID = fmt.Sprintf("%s-%d", entry.Time.Format("20060102-150405.000000"), suffix)
		dir = filepath.Join(s.Root, kind, entry.ID)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Entry{}, fmt.Errorf("创建备份目录失败: %w", err)
	}

	used := make(map[string]bool, len(sources))
	for _, source := range sources {
		abs, err := filepath.Abs(source)
		if err != nil {
			abs = source
		}
		info, err := os.Stat(abs)
		if err != nil {
			return Entry{}, fmt.Errorf("备份 %s 失败: %w", abs, err)
		}
		if !info.Mode().IsRegular() {
			return Entry{}, fmt.Errorf("备份 %s 失败: 不是普通文件", abs)
		}
		name := filepath.Base(abs)
		for idx := 1; used[name]; idx++ {
			name = fmt.Sprintf("%d-%s", idx, filepath.Base(abs))
		}
		used[name] = true
		if err := copyFile(abs, filepath.Join(dir, name), 0o600); err != nil {
			return Entry{}, fmt.Errorf("备份 %s 失败: %w", abs, err)
		}
		entry.Files = append(entry.Files, File{Source: abs, Name: name, Mode: uint32(info.Mode().Perm())})
	}

	raw, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return Entry{}, fmt.Errorf("序列化备份信息失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), append(raw, '\n'), 0o600); err != nil {
		return Entry{}, fmt.Errorf("写入备份信息失败: %w", err)
	}
	s.prune(kind)
	return entry, nil
}

// List 返回快照，新的在前；kind 为空时返回所有类别。
func (s *Store) List(kind string) ([]Entry, error) {
	if s == nil || s.Root == "" {
		return nil, nil
	}
	kinds := []string{sanitizeKind(kind)}
	if strings.TrimSpace(kind) == "" {
		kinds = nil
		dirs, err := os.ReadDir(s.Root)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("读取备份目录失败: %w", err)
		}
		for _, dir := range dirs {
			if dir.IsDir() {
				kinds = append(kinds, dir.Name())
			}
		}
	}

	out := make([]Entry, 0, 16)
	for _, k := range kinds {
		if k == "" {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(s.Root, k))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("读取备份类别 %s 失败: %w", k, err)
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(s.Root, k, e.Name(), "meta.json"))
			if err != nil {
				continue
			}
			var entry Entry
			if json.Unmarshal(raw, &entry) != nil || entry.ID == "" {
				continue
			}
			out = append(out, entry)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// Restore 把条目里的文件写回原路径；目标已存在则覆盖。
func (s *Store) Restore(entry Entry) error {
	if s == nil || s.Root == "" {
		return fmt.Errorf("备份目录未配置")
	}
	dir := filepath.Join(s.Root, sanitizeKind(entry.Kind), entry.ID)
	for _, file := range entry.Files {
		mode := os.FileMode(file.Mode)
		if mode == 0 {
			mode = 0o600
		}
		if err := copyFile(filepath.Join(dir, file.Name), file.Source, mode); err != nil {
			return fmt.Errorf("恢复 %s 失败: %w", file.Source, err)
		}
	}
	return nil
}

// prune 只保留每个 kind 最新的 Keep 份。
func (s *Store) prune(kind string) {
	if s.Keep <= 0 {
		return
	}
	list, err := s.List(kind)
	if err != nil || len(list) <= s.Keep {
		return
	}
	for _, entry := range list[s.Keep:] {
		_ = os.RemoveAll(filepath.Join(s.Root, kind, entry.ID))
	}
}

// sanitizeKind 只允许字母、数字、下划线与短横线，避免路径穿越。
func sanitizeKind(kind string) string {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return ""
	}
	for _, r := range kind {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			continue
		}
		return ""
	}
	return kind
}

// copyFile 复制文件并按 mode 设置权限；目标目录不存在时创建。
func copyFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// OpenFile 的 mode 只在新建时生效，已有文件要显式 chmod。
	return os.Chmod(dst, mode)
}
