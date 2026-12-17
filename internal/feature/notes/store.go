// Package notes 是 Markdown 笔记：磁盘上的 .md 文件就是唯一真相（决策 D-01）。
//
// 不建索引库：列表靠扫描目录得到，几百个文件是毫秒级；这样用户用任何编辑器
// 改文件、增删目录，DevBox 都不会和磁盘上的现实脱节。
package notes

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/core"
)

// MaxNoteBytes 是单篇笔记的软上限：超过后界面提示只读预览（避免每帧全量写盘）。
const MaxNoteBytes = 2 << 20 // 2 MiB

// Note 是列表里的一条。
type Note struct {
	Rel     string // 相对 root 的路径，用 / 分隔（跨平台稳定）
	Title   string // 首个非空行（去掉 #），没有则用文件名
	Group   string // 所在目录（"/" 分隔），根目录为空串
	Size    int64
	ModTime time.Time
}

// Store 是笔记目录的读写入口。
type Store struct {
	root string
}

// NewStore 打开（必要时创建）笔记根目录。
func NewStore(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("创建笔记目录失败: %w", err)
	}
	return &Store{root: root}, nil
}

// Root 返回笔记根目录。
func (s *Store) Root() string { return s.root }

// List 扫描全部 .md 文件，按「分组 → 标题」排序。
func (s *Store) List() ([]Note, error) {
	var notes []Note

	err := filepath.WalkDir(s.root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			// 跳过隐藏目录（如 .git）与备份残留。
			if path != s.root && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			return nil
		}

		rel, relErr := filepath.Rel(s.root, path)
		if relErr != nil {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil
		}

		note := Note{
			Rel:     filepath.ToSlash(rel),
			Group:   groupOf(rel),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		}
		if info.Size() <= 64<<10 {
			note.Title = titleOf(path, entry.Name())
		} else {
			note.Title = strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		}
		notes = append(notes, note)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("扫描笔记目录失败: %w", err)
	}

	sort.Slice(notes, func(i, j int) bool {
		if notes[i].Group != notes[j].Group {
			return notes[i].Group < notes[j].Group
		}
		return notes[i].Title < notes[j].Title
	})
	return notes, nil
}

// Read 读取一篇笔记的正文与当前磁盘状态（mtime/size 用于外部修改检测）。
func (s *Store) Read(rel string) (string, os.FileInfo, error) {
	path, err := s.path(rel)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, fmt.Errorf("读取笔记失败: %w", err)
	}
	if info.Size() > MaxNoteBytes {
		return "", info, fmt.Errorf("笔记超过 %d 字节，请用外部编辑器打开", MaxNoteBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", info, fmt.Errorf("读取笔记失败: %w", err)
	}
	return normalizeNewlines(string(raw)), info, nil
}

// Write 原子写入一篇笔记，必要时创建目录。
func (s *Store) Write(rel, content string) error {
	path, err := s.path(rel)
	if err != nil {
		return err
	}
	return core.WriteFileAtomic(path, []byte(content), 0o644)
}

// Create 新建一篇空笔记并返回它。名字带时间戳，避免覆盖已有文件。
func (s *Store) Create(group string) (Note, error) {
	name := "未命名-" + time.Now().Format("20060102-150405") + ".md"
	rel := name
	if group != "" {
		rel = group + "/" + name
	}
	rel = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rel)), "./")

	if err := s.Write(rel, "# \n\n"); err != nil {
		return Note{}, err
	}
	return Note{Rel: rel, Title: strings.TrimSuffix(name, ".md"), Group: group}, nil
}

// CreateWithTitle 按标题新建一篇笔记（内容由调用方给）。
//
// 文件名从标题清洗而来：去掉路径分隔符与控制字符、截断到 60 字；重名自动加 -2、-3。
func (s *Store) CreateWithTitle(title, content string) (Note, error) {
	name := sanitizeName(title)
	if name == "" {
		name = "未命名-" + time.Now().Format("20060102-150405")
	}
	if strings.TrimSpace(content) == "" {
		content = "# " + name + "\n"
	}

	rel := name + ".md"
	for suffix := 2; s.exists(rel); suffix++ {
		rel = fmt.Sprintf("%s-%d.md", name, suffix)
	}
	if err := s.Write(rel, content); err != nil {
		return Note{}, err
	}
	return Note{Rel: rel, Title: name, Group: ""}, nil
}

// exists 报告相对路径是否已存在。
func (s *Store) exists(rel string) bool {
	path, err := s.path(rel)
	if err != nil {
		return false
	}
	_, statErr := os.Stat(path)
	return statErr == nil
}

// sanitizeName 把标题变成安全的文件名（不含扩展名）。
func sanitizeName(title string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|', '\n', '\r', '\t':
			return '-'
		}
		if r < 32 {
			return -1
		}
		return r
	}, strings.TrimSpace(title))
	cleaned = strings.Trim(cleaned, " .-")
	if runes := []rune(cleaned); len(runes) > 60 {
		cleaned = strings.TrimSpace(string(runes[:60]))
	}
	return cleaned
}

// Rename 只改文件名（保持所在目录），返回重命名后的笔记。
//
// newName 可以带 .md；非法字符按标题规则清洗；重名自动加 -2、-3，
// 只有大小写变化时允许直接改名。正文与位置不变，调用方负责重新扫描目录。
func (s *Store) Rename(rel, newName string) (Note, error) {
	if _, err := s.path(rel); err != nil {
		return Note{}, err
	}
	base := strings.TrimSpace(newName)
	if ext := filepath.Ext(base); strings.EqualFold(ext, ".md") {
		base = strings.TrimSuffix(base, ext)
	}
	base = sanitizeName(base)
	if base == "" {
		return Note{}, errors.New("文件名不能为空")
	}

	group := groupOf(rel)
	candidate := base + ".md"
	if group != "" {
		candidate = group + "/" + candidate
	}
	suffix := 2
	// 大小写不同的同名文件在 Windows 上算同一个文件，直接允许改名；
	// 其余重名按 CreateWithTitle 的规则加序号，绝不覆盖已有笔记。
	for !strings.EqualFold(candidate, filepath.ToSlash(rel)) && s.exists(candidate) {
		candidate = fmt.Sprintf("%s-%d.md", base, suffix)
		if group != "" {
			candidate = group + "/" + candidate
		}
		suffix++
	}
	if candidate == filepath.ToSlash(rel) {
		return Note{Rel: candidate, Title: base, Group: group}, nil
	}

	oldPath, err := s.path(rel)
	if err != nil {
		return Note{}, err
	}
	newPath, err := s.path(candidate)
	if err != nil {
		return Note{}, err
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return Note{}, fmt.Errorf("重命名失败: %w", err)
	}
	s.moveSnapshots(rel, candidate)
	return Note{Rel: candidate, Title: base, Group: group}, nil
}

// Delete 删除一篇笔记。
//
// backupRoot 非空：移到 <backupRoot>/notes/<时间戳>/ 下（软删除，可手动找回，不是回收站）。
// backupRoot 为空：直接删文件（彻底删除，不可恢复）。
func (s *Store) Delete(rel, backupRoot string) error {
	path, err := s.path(rel)
	if err != nil {
		return err
	}
	if backupRoot == "" {
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("删除笔记失败: %w", err)
		}
		s.removeSnapshots(rel)
		return nil
	}
	destDir := filepath.Join(backupRoot, "notes", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("创建备份目录失败: %w", err)
	}
	dest := filepath.Join(destDir, filepath.Base(path))
	if err := os.Rename(path, dest); err != nil {
		return fmt.Errorf("移动笔记到备份失败: %w", err)
	}
	s.removeSnapshots(rel)
	return nil
}

// SearchBody 返回用于全文搜索的正文：前 64KB、统一 \n、不裁剪。
// 读不到（已删除/超大读取失败）就返回空串，调用方按「无正文」处理。
func (s *Store) SearchBody(rel string) string {
	path, err := s.path(rel)
	if err != nil {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	buf := make([]byte, 64<<10)
	n, _ := file.Read(buf)
	if n <= 0 {
		return ""
	}
	return normalizeNewlines(string(buf[:n]))
}

// Import 把外部 Markdown 文件拷进笔记根目录（不还原外部目录结构）。
//
// 只接受 .md/.markdown；文件名按标题规则清洗、重名自动加 -2/-3，绝不覆盖。
// 单文件超过 MaxNoteBytes 整体拒绝并点名；返回成功导入的笔记与合并的错误
// （部分成功时 err 也非 nil，调用方照常展示）。
func (s *Store) Import(paths []string) ([]Note, error) {
	var (
		out   []Note
		fails []string
	)
	for _, src := range paths {
		info, err := os.Stat(src)
		if err != nil {
			fails = append(fails, fmt.Sprintf("%s: %v", filepath.Base(src), err))
			continue
		}
		if info.IsDir() {
			continue
		}
		if info.Size() > MaxNoteBytes {
			fails = append(fails, fmt.Sprintf("%s: 超过 %d 字节上限", filepath.Base(src), MaxNoteBytes))
			continue
		}
		ext := strings.ToLower(filepath.Ext(src))
		if ext != ".md" && ext != ".markdown" {
			fails = append(fails, fmt.Sprintf("%s: 不是 Markdown 文件", filepath.Base(src)))
			continue
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			fails = append(fails, fmt.Sprintf("%s: %v", filepath.Base(src), err))
			continue
		}

		base := sanitizeName(strings.TrimSuffix(filepath.Base(src), filepath.Ext(src)))
		if base == "" {
			base = "导入-" + time.Now().Format("20060102-150405")
		}
		rel := base + ".md"
		for suffix := 2; s.exists(rel); suffix++ {
			rel = fmt.Sprintf("%s-%d.md", base, suffix)
		}
		if err := s.Write(rel, normalizeNewlines(string(raw))); err != nil {
			fails = append(fails, fmt.Sprintf("%s: %v", filepath.Base(src), err))
			continue
		}
		out = append(out, Note{Rel: rel, Title: base, Group: groupOf(rel)})
	}

	if len(fails) > 0 {
		return out, fmt.Errorf("%s", strings.Join(fails, "；"))
	}
	return out, nil
}

// ExportZip 把全部笔记打成 zip（条目路径用 / 分隔，保留分组目录）。
func (s *Store) ExportZip(dest string) error {
	notes, err := s.List()
	if err != nil {
		return err
	}
	out, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("创建 zip 失败: %w", err)
	}
	defer out.Close()

	zip := zip.NewWriter(out)
	for _, note := range notes {
		path, err := s.path(note.Rel)
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		entry, err := zip.Create(note.Rel)
		if err != nil {
			zip.Close()
			return fmt.Errorf("写入 %s 失败: %w", note.Rel, err)
		}
		if _, err := entry.Write(raw); err != nil {
			zip.Close()
			return fmt.Errorf("写入 %s 失败: %w", note.Rel, err)
		}
	}
	if err := zip.Close(); err != nil {
		return fmt.Errorf("收尾 zip 失败: %w", err)
	}
	return out.Sync()
}

// Groups 返回全部子目录（"/" 分隔，跳过隐藏目录），含空目录，排序返回。
func (s *Store) Groups() []string {
	var groups []string
	err := filepath.WalkDir(s.root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		if path != s.root && strings.HasPrefix(entry.Name(), ".") {
			return filepath.SkipDir
		}
		if path == s.root {
			return nil
		}
		rel, relErr := filepath.Rel(s.root, path)
		if relErr != nil {
			return nil
		}
		groups = append(groups, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil
	}
	sort.Strings(groups)
	return groups
}

// cleanGroupPath 把目录路径逐段清洗成安全形式（"/" 分隔）；空段丢弃。
// 返回空串表示没有有效段。
func cleanGroupPath(path string) string {
	segments := strings.Split(filepath.ToSlash(strings.TrimSpace(path)), "/")
	out := make([]string, 0, len(segments))
	for _, seg := range segments {
		seg = sanitizeName(seg)
		if seg != "" {
			out = append(out, seg)
		}
	}
	return strings.Join(out, "/")
}

// CreateGroup 新建目录（逐级创建）；已存在不算错误。
func (s *Store) CreateGroup(path string) error {
	clean := cleanGroupPath(path)
	if clean == "" {
		return errors.New("目录名不能为空")
	}
	if err := os.MkdirAll(filepath.Join(s.root, filepath.FromSlash(clean)), 0o755); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	return nil
}

// RenameGroup 重命名目录（可含移动语义： newPath 是完整的新路径）。
//
// 目标已存在时报错，不做合并；返回新路径。整棵子树连同其中的笔记一起改名。
func (s *Store) RenameGroup(oldPath, newPath string) (string, error) {
	oldClean := cleanGroupPath(oldPath)
	newClean := cleanGroupPath(newPath)
	if oldClean == "" || newClean == "" {
		return "", errors.New("目录名不能为空")
	}
	if oldClean == newClean {
		return oldClean, nil
	}
	if s.exists(newClean) {
		return "", fmt.Errorf("目录 %s 已存在", newClean)
	}
	oldAbs := filepath.Join(s.root, filepath.FromSlash(oldClean))
	newAbs := filepath.Join(s.root, filepath.FromSlash(newClean))
	// 目标父目录可能还不存在。
	if err := os.MkdirAll(filepath.Dir(newAbs), 0o755); err != nil {
		return "", fmt.Errorf("创建目标目录失败: %w", err)
	}
	if err := os.Rename(oldAbs, newAbs); err != nil {
		return "", fmt.Errorf("重命名目录失败: %w", err)
	}
	s.moveGroupSnapshots(oldClean, newClean)
	return newClean, nil
}

// DeleteGroup 把整个目录（连同其中笔记）移到备份目录，不做不可恢复删除。
func (s *Store) DeleteGroup(path string) error {
	clean := cleanGroupPath(path)
	if clean == "" {
		return errors.New("目录名不能为空")
	}
	if err := s.moveTreeToBackup(clean); err != nil {
		return err
	}
	s.removeSnapshots(clean)
	return nil
}

// DeleteGroupHard 彻底删除整个目录（连同其中笔记），不进备份目录。
func (s *Store) DeleteGroupHard(path string) error {
	clean := cleanGroupPath(path)
	if clean == "" {
		return errors.New("目录名不能为空")
	}
	src := filepath.Join(s.root, filepath.FromSlash(clean))
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("目录不存在: %w", err)
	}
	if err := os.RemoveAll(src); err != nil {
		return fmt.Errorf("删除目录失败: %w", err)
	}
	s.removeSnapshots(clean)
	return nil
}

// moveTreeToBackup 把 root 下的一段子树移进备份目录。
func (s *Store) moveTreeToBackup(clean string) error {
	src := filepath.Join(s.root, filepath.FromSlash(clean))
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("目录不存在: %w", err)
	}
	destDir := filepath.Join(s.backupRoot(), "notes", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("创建备份目录失败: %w", err)
	}
	dest := filepath.Join(destDir, filepath.Base(src))
	if err := os.Rename(src, dest); err != nil {
		return fmt.Errorf("移动到备份失败: %w", err)
	}
	return nil
}

// backupRoot 返回备份根目录：默认取笔记目录的兄弟目录 backups
// （%APPDATA%\DevBox\notes → %APPDATA%\DevBox\backups），与 core.Paths 一致。
func (s *Store) backupRoot() string {
	return filepath.Join(filepath.Dir(s.root), "backups")
}

// MoveNote 把笔记移动到目标目录（"" = 根目录），重名自动加 -2/-3。
// 返回移动后的笔记。
func (s *Store) MoveNote(rel, targetGroup string) (Note, error) {
	if _, err := s.path(rel); err != nil {
		return Note{}, err
	}
	target := cleanGroupPath(targetGroup)
	base := strings.TrimSuffix(filepath.Base(filepath.FromSlash(rel)), ".md")
	candidate := base + ".md"
	if target != "" {
		candidate = target + "/" + candidate
	}
	suffix := 2
	for s.exists(candidate) && !strings.EqualFold(candidate, filepath.ToSlash(rel)) {
		candidate = fmt.Sprintf("%s-%d.md", base, suffix)
		if target != "" {
			candidate = target + "/" + candidate
		}
		suffix++
	}
	if candidate == filepath.ToSlash(rel) {
		return Note{Rel: candidate, Title: base, Group: target}, nil
	}
	oldPath, err := s.path(rel)
	if err != nil {
		return Note{}, err
	}
	newPath, err := s.path(candidate)
	if err != nil {
		return Note{}, err
	}
	if target != "" {
		if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
			return Note{}, fmt.Errorf("创建目标目录失败: %w", err)
		}
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return Note{}, fmt.Errorf("移动笔记失败: %w", err)
	}
	s.moveSnapshots(rel, candidate)
	return Note{Rel: candidate, Title: base, Group: target}, nil
}

// MoveGroup 把目录移动到另一个父目录（"" = 根目录），返回新路径。
//
// 目标父目录下已有同名目录时报错；调用方需保证 targetParent 不在 path 自身子树内。
func (s *Store) MoveGroup(path, targetParent string) (string, error) {
	clean := cleanGroupPath(path)
	parent := cleanGroupPath(targetParent)
	if clean == "" {
		return "", errors.New("目录名不能为空")
	}
	name := filepath.Base(filepath.FromSlash(clean))
	newPath := name
	if parent != "" {
		newPath = parent + "/" + name
	}
	if newPath == clean {
		return clean, nil
	}
	if s.exists(newPath) {
		return "", fmt.Errorf("目录 %s 已存在", newPath)
	}
	// 防呆：目标父目录在被移动目录自己的子树里也拒绝。
	if parent != "" && strings.HasPrefix(parent+"/", clean+"/") {
		return "", errors.New("不能移动到自身或其子目录")
	}
	return s.RenameGroup(clean, newPath)
}

// path 把相对路径解析成绝对路径，并挡住 ../ 越界。
func (s *Store) path(rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." ||
		strings.HasPrefix(clean, "..") ||
		filepath.IsAbs(clean) ||
		// Windows 上 "/x" 归一化成 "\x"，不是绝对路径但仍是「根下文」，一并挡掉。
		strings.HasPrefix(clean, string(os.PathSeparator)) ||
		filepath.VolumeName(clean) != "" {
		return "", errors.New("非法的笔记路径: " + rel)
	}
	full := filepath.Join(s.root, clean)
	// 再校验一次：Join 之后必须仍在 root 下。
	if rootAbs, err := filepath.Abs(s.root); err == nil {
		if fullAbs, err := filepath.Abs(full); err == nil && !strings.HasPrefix(fullAbs, rootAbs+string(os.PathSeparator)) {
			return "", errors.New("非法的笔记路径: " + rel)
		}
	}
	return full, nil
}

// groupOf 返回相对路径所在的目录（"/" 分隔），根目录为空串。
func groupOf(rel string) string {
	slash := filepath.ToSlash(rel)
	if idx := strings.LastIndex(slash, "/"); idx >= 0 {
		return slash[:idx]
	}
	return ""
}

// titleOf 取首个非空行做标题（去掉前导 # 与列表符号），没有则用文件名。
func titleOf(path, name string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return strings.TrimSuffix(name, filepath.Ext(name))
	}
	for _, line := range strings.Split(normalizeNewlines(string(raw)), "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "#"))
		if line != "" {
			if utf8.RuneCountInString(line) > 60 {
				line = truncate(line, 60)
			}
			return line
		}
	}
	return strings.TrimSuffix(name, filepath.Ext(name))
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// normalizeNewlines 统一成 \n：Windows 外部编辑器常写 CRLF。
func normalizeNewlines(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}
