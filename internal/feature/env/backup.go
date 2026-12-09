package env

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// Snapshot 是一次写操作前的旧值快照。
//
// Path / JAVA_HOME 这类环境变量写坏会直接影响所有新开的终端，
// 所以每次写入前都先落一份 JSON：回滚不依赖内存里的状态，重启后仍在。
type Snapshot struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
	// Scope 取值 user / system / npmrc。
	Scope string `json:"scope"`
	// Variable 是变量名；npmrc 快照固定为 "npmrc"。
	Variable string `json:"variable"`
	// FilePath 仅 npmrc 快照使用：要恢复的文件。
	FilePath string `json:"filePath,omitempty"`
	// OldValue 是旧值（npmrc 为文件全文）；OldMissing 表示旧值本来不存在。
	OldValue   string `json:"oldValue"`
	OldMissing bool   `json:"oldMissing,omitempty"`
	Expandable bool   `json:"expandable,omitempty"`
	NewValue   string `json:"newValue"`
	Note       string `json:"note,omitempty"`
}

// BackupStore 是快照目录。只保留最近 keep 份，避免配置目录无限膨胀。
type BackupStore struct {
	dir  string
	keep int
}

// OpenBackups 打开（并创建）快照目录。
func OpenBackups(dir string) *BackupStore {
	return &BackupStore{dir: dir, keep: 50}
}

// Dir 返回快照目录，供界面展示。
func (b *BackupStore) Dir() string {
	if b == nil {
		return ""
	}
	return b.dir
}

// Save 写入一份快照，并淘汰超出保留份数的旧快照。
func (b *BackupStore) Save(s Snapshot) (Snapshot, error) {
	if b == nil || b.dir == "" {
		return s, fmt.Errorf("快照目录未配置")
	}
	if err := os.MkdirAll(b.dir, 0o755); err != nil {
		return s, fmt.Errorf("创建快照目录失败: %w", err)
	}
	if s.Time.IsZero() {
		s.Time = time.Now()
	}
	if s.ID == "" {
		s.ID = s.Time.Format("20060102-150405.000000")
	}
	path := filepath.Join(b.dir, s.ID+".json")
	// 同一微秒内连写（切换 JDK 会一次写两条）时加后缀，别互相覆盖。
	for suffix := 1; ; suffix++ {
		if _, err := os.Stat(path); err != nil {
			break
		}
		s.ID = fmt.Sprintf("%s-%d", s.Time.Format("20060102-150405.000000"), suffix)
		path = filepath.Join(b.dir, s.ID+".json")
	}

	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return s, fmt.Errorf("序列化快照失败: %w", err)
	}
	// 0600：npmrc 快照包含文件全文，可能有 registry token。
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return s, fmt.Errorf("写入快照失败: %w", err)
	}
	b.prune()
	return s, nil
}

// List 返回全部快照，新的在前。
func (b *BackupStore) List() ([]Snapshot, error) {
	if b == nil || b.dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(b.dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取快照目录失败: %w", err)
	}
	out := make([]Snapshot, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(b.dir, entry.Name()))
		if err != nil {
			continue
		}
		var s Snapshot
		if err := json.Unmarshal(raw, &s); err != nil {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// prune 只保留最新的 keep 份。
func (b *BackupStore) prune() {
	if b.keep <= 0 {
		return
	}
	list, err := b.List()
	if err != nil || len(list) <= b.keep {
		return
	}
	for _, s := range list[b.keep:] {
		_ = os.Remove(filepath.Join(b.dir, s.ID+".json"))
	}
}

// ApplySnapshot 把快照里的旧值写回去。
//
// 不负责确认与提示：界面先弹确认框，再把用户点中的快照交给这里。
func ApplySnapshot(s Snapshot, store Store) error {
	switch s.Scope {
	case "npmrc", "hosts":
		if s.FilePath == "" {
			return fmt.Errorf("快照缺少文件路径")
		}
		if s.OldMissing {
			if err := os.Remove(s.FilePath); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("删除 %s 失败: %w", s.FilePath, err)
			}
			return nil
		}
		return writeFileAtomic(s.FilePath, []byte(s.OldValue))
	case "user", "system":
		scope := platform.EnvUser
		if s.Scope == "system" {
			scope = platform.EnvSystem
		}
		if s.OldMissing {
			return store.Delete(scope, s.Variable)
		}
		return store.Write(scope, s.Variable, s.OldValue, s.Expandable)
	default:
		return fmt.Errorf("未知快照类型 %q", s.Scope)
	}
}

// writeFileAtomic 原子恢复文件内容；权限沿用原文件，新文件默认 0600。
func writeFileAtomic(path string, raw []byte) error {
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	tmp := path + ".devbox-tmp"
	_ = os.Remove(tmp)
	if err := os.WriteFile(tmp, raw, mode); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换 %s 失败: %w", path, err)
	}
	return nil
}
