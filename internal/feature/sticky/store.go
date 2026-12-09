// Package sticky 是便签：一份 JSON 文件承载所有便签（小数据，不进数据库）。
//
// 便签是速记，正文按纯文本处理（P1 计划待确认项 3 的推荐值）；要 Markdown 就转成笔记。
package sticky

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// fileVersion 是 stickies.json 的结构版本。
const fileVersion = 1

// Note 是一条便签。
type Note struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Color     string    `json:"color"`
	Pinned    bool      `json:"pinned"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type file struct {
	Version int     `json:"version"`
	Items   []*Note `json:"items"`
}

// Store 是便签文件的读写入口。
type Store struct {
	path  string
	items []*Note
	// lastTouch 保证修改时间严格递增：Windows 的时钟粒度可能让连续两次操作
	// 拿到同一时刻，那样「最近修改」就排不出先后。
	lastTouch time.Time
}

// Open 读取便签文件；不存在时返回空库，损坏时保留副本并回落空库。
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取便签失败: %w", err)
	}

	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		broken := path + ".broken"
		_ = os.WriteFile(broken, raw, 0o644)
		return s, fmt.Errorf("便签文件损坏（已备份到 %s）: %w", broken, err)
	}
	for _, n := range f.Items {
		if n == nil || n.ID == "" {
			continue
		}
		n.Color = string(kit.NormalizeStickyColor(n.Color))
		s.items = append(s.items, n)
	}
	return s, nil
}

// Items 返回排序后的便签：置顶在前，其余按更新时间倒序。
//
// 返回的是同一批指针：界面直接改字段，靠 Save 落盘。
func (s *Store) Items() []*Note {
	out := make([]*Note, len(s.items))
	copy(out, s.items)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		// Windows 的时钟粒度可能让两次新建拿到同一时刻，用 ID 兜底保证顺序稳定
		// （ID 以纳秒时间戳开头，越大越新）。
		return out[i].ID > out[j].ID
	})
	return out
}

// Add 新建一条便签并放到最前。
func (s *Store) Add() *Note {
	n := &Note{
		ID:        newID(),
		Color:     string(kit.StickyAmber),
		CreatedAt: time.Now(),
	}
	s.Touch(n)
	s.items = append(s.items, n)
	return n
}

// Remove 删除一条便签。
func (s *Store) Remove(id string) {
	for idx, n := range s.items {
		if n.ID == id {
			s.items = append(s.items[:idx], s.items[idx+1:]...)
			return
		}
	}
}

// Touch 更新修改时间（严格递增）；内容/颜色/置顶变化后调用。
func (s *Store) Touch(n *Note) {
	if n == nil {
		return
	}
	now := time.Now()
	if !now.After(s.lastTouch) {
		now = s.lastTouch.Add(time.Nanosecond)
	}
	s.lastTouch = now
	n.UpdatedAt = now
}

// Count 返回便签数量。
func (s *Store) Count() int { return len(s.items) }

// Save 原子落盘，并保留上一版为 .bak（便于误删后手工恢复）。
func (s *Store) Save() error {
	payload, err := json.MarshalIndent(file{Version: fileVersion, Items: s.items}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化便签失败: %w", err)
	}
	if old, err := os.ReadFile(s.path); err == nil && len(old) > 0 {
		_ = os.WriteFile(s.path+".bak", old, 0o644)
	}
	return core.WriteFileAtomic(s.path, append(payload, '\n'), 0o644)
}

// newID 生成便签 ID：时间戳 + 随机后缀，排序友好且不撞。
func newID() string {
	var buf [3]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), hex.EncodeToString(buf[:]))
}

// ErrNotFound 在按 ID 查找失败时返回。
var ErrNotFound = errors.New("便签不存在")
