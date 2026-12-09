package clipboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	corestore "github.com/xucux/devbox/internal/core/store"
)

// bucketItems 是 data.db 里剪贴板历史的桶。key 是 Item.ID（时间戳前缀），
// 所以遍历顺序天然是时间序，加载时一次读出全部就够（上限 2000，内存占用可控）。
const bucketItems = "clipboard"

// ErrNotFound 表示按 ID 找不到条目。
var ErrNotFound = errors.New("剪贴板条目不存在")

// Store 是剪贴板历史的读写入口，内存里持全量副本供搜索与展示。
//
// 所有写操作先落盘、再改内存：落盘失败时界面与磁盘不会不一致。
// db 为 nil 时是「仅内存」模式（数据库打不开的降级），此时 persist 是空操作。
type Store struct {
	db    *corestore.DB
	max   int
	items []*Item // 按 CreatedAt 升序
	index map[string]string
	last  time.Time
}

// Open 打开历史并加载已有条目。数据库不可用时传 nil 仍能工作（只是不落盘）。
func Open(db *corestore.DB, maxEntries int) (*Store, error) {
	s := &Store{db: db, max: maxEntries, index: make(map[string]string)}
	if s.max <= 0 {
		s.max = 2000
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// MemoryOnly 报告历史是否能落盘。
func (s *Store) MemoryOnly() bool { return s == nil || s.db == nil }

// load 把桶里的条目读进内存；坏条目跳过（不因为一条脏数据让整页打不开）。
func (s *Store) load() error {
	if s.db == nil {
		return nil
	}
	err := s.db.View(func(tx *corestore.Tx) error {
		return tx.Bucket(bucketItems).Each(func(_ string, raw []byte) error {
			var it Item
			if err := json.Unmarshal(raw, &it); err != nil || it.ID == "" || it.Hash == "" {
				return nil
			}
			s.items = append(s.items, &it)
			s.index[it.ID] = it.searchText()
			if it.CreatedAt.After(s.last) {
				s.last = it.CreatedAt
			}
			return nil
		})
	})
	if err != nil {
		return fmt.Errorf("读取剪贴板历史失败: %w", err)
	}
	return nil
}

// Items 返回展示顺序：置顶在前，其余按时间倒序。
func (s *Store) Items() []*Item {
	out := make([]*Item, len(s.items))
	copy(out, s.items)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// Search 按子串过滤（忽略大小写）；query 为空返回全部。
func (s *Store) Search(query string) []*Item {
	all := s.Items()
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all
	}
	out := all[:0]
	for _, it := range all {
		hay, ok := s.index[it.ID]
		if !ok {
			hay = it.searchText()
			s.index[it.ID] = hay
		}
		if strings.Contains(hay, q) {
			out = append(out, it)
		}
	}
	return out
}

// Count 返回条目总数。
func (s *Store) Count() int { return len(s.items) }

// Has 报告是否已有同内容条目（启动时收录当前剪贴板用）。
func (s *Store) Has(hash string) bool { return s.findByHash(hash) != nil }

// Get 按 ID 取条目。
func (s *Store) Get(id string) *Item {
	for _, it := range s.items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

// Upsert 收录一条记录：同 hash 已存在时把它提到最前（保留置顶状态），不新增条目。
//
// 返回落库后的条目（含生成的 ID/时间）与 added（是否新条目）。
// 无论是新增还是提到最前，列表都应当重绘。
func (s *Store) Upsert(it Item) (stored Item, added bool, err error) {
	if it.Hash == "" {
		return Item{}, false, errors.New("条目缺少内容哈希")
	}

	now := time.Now()
	if !now.After(s.last) {
		// Windows 时钟粒度可能让连续两次复制拿到同一时刻；保证时间严格递增，
		// 否则「最近复制」排不出先后，key 也会撞。
		now = s.last.Add(time.Nanosecond)
	}
	it.CreatedAt = now
	it.ID = itemKey(now, it.Hash)

	old := s.findByHash(it.Hash)
	if old != nil {
		it.Pinned = old.Pinned
	}
	added = old == nil
	// 去重是「移到最前」而不是新占名额：不加这一层判断，到上限时每次重复复制
	// 都会白白挤掉一条最旧记录。
	var victims []*Item
	if added {
		victims = s.victimsFor(&it)
	}

	raw, err := json.Marshal(it)
	if err != nil {
		return Item{}, false, fmt.Errorf("序列化剪贴板条目失败: %w", err)
	}
	err = s.persist(func(b *corestore.Bucket) error {
		if old != nil {
			if err := b.Delete(old.ID); err != nil {
				return err
			}
		}
		if err := b.Put(it.ID, raw); err != nil {
			return err
		}
		for _, v := range victims {
			if err := b.Delete(v.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Item{}, false, err
	}

	if old != nil {
		s.removeMemory(old.ID)
	}
	for _, v := range victims {
		s.removeMemory(v.ID)
		removeFile(v.Path)
	}
	stored = it
	s.items = append(s.items, &it)
	s.index[it.ID] = it.searchText()
	s.last = now
	return stored, added, nil
}

// SetPinned 置顶/取消置顶。
func (s *Store) SetPinned(id string, pinned bool) error {
	it := s.Get(id)
	if it == nil {
		return ErrNotFound
	}
	if it.Pinned == pinned {
		return nil
	}
	cp := *it
	cp.Pinned = pinned
	raw, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("序列化剪贴板条目失败: %w", err)
	}
	if err := s.persist(func(b *corestore.Bucket) error { return b.Put(cp.ID, raw) }); err != nil {
		return err
	}
	it.Pinned = pinned
	return nil
}

// Delete 删除一条。
func (s *Store) Delete(id string) error {
	it := s.Get(id)
	if it == nil {
		return ErrNotFound
	}
	if err := s.persist(func(b *corestore.Bucket) error { return b.Delete(id) }); err != nil {
		return err
	}
	s.removeMemory(id)
	removeFile(it.Path)
	return nil
}

// Clear 清空未置顶的条目，返回删除条数（置顶条目保留，符合「置顶不淘汰」）。
func (s *Store) Clear() (int, error) {
	victims := make([]*Item, 0, len(s.items))
	for _, it := range s.items {
		if !it.Pinned {
			victims = append(victims, it)
		}
	}
	if len(victims) == 0 {
		return 0, nil
	}
	if err := s.persist(func(b *corestore.Bucket) error {
		for _, v := range victims {
			if err := b.Delete(v.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}
	for _, v := range victims {
		s.removeMemory(v.ID)
		removeFile(v.Path)
	}
	// 清空后计数归零，避免再复制时按旧时间戳起 key。
	if len(s.items) == 0 {
		s.last = time.Time{}
	}
	return len(victims), nil
}

// persist 在写事务里取桶执行 fn；仅内存模式下直接跳过。
func (s *Store) persist(fn func(b *corestore.Bucket) error) error {
	if s.db == nil {
		return nil
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		b, err := tx.CreateBucket(bucketItems)
		if err != nil {
			return err
		}
		return fn(b)
	})
}

// findByHash 按内容哈希找人（全局去重，D-12）。
func (s *Store) findByHash(hash string) *Item {
	for _, it := range s.items {
		if it.Hash == hash {
			return it
		}
	}
	return nil
}

// victimsFor 算出「再加一条后超出上限」时该淘汰的条目（从最旧的非置顶开始）。
func (s *Store) victimsFor(extra *Item) []*Item {
	if s.max <= 0 {
		return nil
	}
	count := 0
	for _, it := range s.items {
		if !it.Pinned {
			count++
		}
	}
	if extra != nil && !extra.Pinned {
		count++
	}
	over := count - s.max
	if over <= 0 {
		return nil
	}
	out := make([]*Item, 0, over)
	for _, it := range s.items {
		if it.Pinned {
			continue
		}
		out = append(out, it)
		if len(out) == over {
			break
		}
	}
	return out
}

// removeMemory 从内存里移除一条。
func (s *Store) removeMemory(id string) {
	for idx, it := range s.items {
		if it.ID == id {
			s.items = append(s.items[:idx], s.items[idx+1:]...)
			delete(s.index, id)
			return
		}
	}
}

// removeFile 删除图片缓存；文本/文件条目的 Path 为空，是空操作。
func removeFile(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}

// SetMax 调整保留上限，并立即淘汰超出部分（置顶条目不占名额、也不会被淘汰）。
//
// 设置里把 2000 调到 200 时，用户要马上看到条数下降，而不是等下一次复制才生效。
func (s *Store) SetMax(n int) error {
	if n <= 0 || n == s.max {
		return nil
	}
	s.max = n
	victims := s.victimsFor(nil)
	if len(victims) == 0 {
		return nil
	}
	if err := s.persist(func(b *corestore.Bucket) error {
		for _, v := range victims {
			if err := b.Delete(v.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, v := range victims {
		s.removeMemory(v.ID)
		removeFile(v.Path)
	}
	return nil
}

// PruneImages 删除 dir 中不再被任何条目引用的 PNG，返回删除数量。
//
// 启动时跑一次：正常路径（删条目/淘汰）都会顺手删文件，但如果用户手工删过
// data.db、或程序在写文件与写库之间崩溃，缓存里就会留下无主 PNG。
func (s *Store) PruneImages(dir string) (int, error) {
	keep := make(map[string]bool, len(s.items))
	for _, it := range s.items {
		if it.Path != "" {
			keep[filepath.Base(it.Path)] = true
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("读取图片缓存目录失败: %w", err)
	}

	removed := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".png") {
			continue
		}
		if keep[entry.Name()] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			continue // 正被预览/别处占用：下次启动再清
		}
		removed++
	}
	return removed, nil
}
