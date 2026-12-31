package proxy

import (
	"sync"
	"time"
)

// defaultBodyBudget 是全部记录正文占用的内存上限（计划 §3.3）：超出时从最旧的记录开始
// 释放正文（保留头与大小），避免长会话把内存吃满。
const defaultBodyBudget int64 = 64 << 20

// Store 是抓包记录的内存环形缓冲：并发安全，按 ID 定位，快照给界面只读消费。
type Store struct {
	mu        sync.Mutex
	flows     []*Flow // 旧 → 新
	nextID    uint64
	max       int
	bodyLimit int
	budget    int64
	used      int64
}

// NewStore 构造记录存储。max 是条数上限，bodyLimitKB 是单方向正文保留上限。
func NewStore(max, bodyLimitKB int) *Store {
	if max <= 0 {
		max = 1
	}
	if bodyLimitKB <= 0 {
		bodyLimitKB = 64
	}
	return &Store{max: max, bodyLimit: bodyLimitKB, budget: defaultBodyBudget}
}

// Limits 返回当前条数与正文上限（列表与引擎共用）。
func (s *Store) Limits() (max, bodyLimitKB int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.max, s.bodyLimit
}

// SetLimits 更新条数上限与正文上限；缩小时立即裁剪（正文上限对之后的新记录生效）。
func (s *Store) SetLimits(max, bodyLimitKB int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if max > 0 {
		s.max = max
	}
	if bodyLimitKB > 0 {
		s.bodyLimit = bodyLimitKB
	}
	for len(s.flows) > s.max {
		s.dropOldestLocked()
	}
	s.trimToBudgetLocked()
}

// Add 追加一条记录并分配 ID；条数或正文预算超限时淘汰/裁剪最旧的记录。
func (s *Store) Add(f Flow) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	f.ID = s.nextID
	if f.Start.IsZero() {
		f.Start = time.Now()
	}
	cp := f
	s.flows = append(s.flows, &cp)
	s.used += flowCost(&cp)
	for len(s.flows) > s.max {
		s.dropOldestLocked()
	}
	s.trimToBudgetLocked()
	return cp.ID
}

// Update 在锁内修改一条记录（流式响应的完成信息、耗时、大小）。
func (s *Store) Update(id uint64, fn func(*Flow)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.flows) - 1; i >= 0; i-- {
		if s.flows[i].ID != id {
			continue
		}
		fl := s.flows[i]
		before := flowCost(fl)
		fn(fl)
		s.used += flowCost(fl) - before
		s.trimToBudgetLocked()
		return true
	}
	return false
}

// Remove 删除一条记录（ID 不存在时忽略）；返回是否删除成功。
func (s *Store) Remove(id uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.flows) - 1; i >= 0; i-- {
		if s.flows[i].ID != id {
			continue
		}
		s.used -= flowCost(s.flows[i])
		if s.used < 0 {
			s.used = 0
		}
		s.flows = append(s.flows[:i], s.flows[i+1:]...)
		return true
	}
	return false
}

// Snapshot 返回按「最新在前」排列的记录副本（正文/头切片只读共享，调用方不得修改）。
func (s *Store) Snapshot() []Flow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Flow, 0, len(s.flows))
	for i := len(s.flows) - 1; i >= 0; i-- {
		out = append(out, *s.flows[i])
	}
	return out
}

// Get 取一条记录的副本；不存在返回 false。
func (s *Store) Get(id uint64) (Flow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.flows) - 1; i >= 0; i-- {
		if s.flows[i].ID == id {
			return *s.flows[i], true
		}
	}
	return Flow{}, false
}

// Count 返回当前记录条数。
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.flows)
}

// Clear 清空全部记录并释放正文内存。
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flows = nil
	s.used = 0
}

// dropOldestLocked 丢弃最旧的一条记录并扣回其正文占用。
func (s *Store) dropOldestLocked() {
	if len(s.flows) == 0 {
		return
	}
	s.used -= flowCost(s.flows[0])
	if s.used < 0 {
		s.used = 0
	}
	s.flows[0] = nil
	s.flows = s.flows[1:]
}

// trimToBudgetLocked 从最旧的记录开始释放正文，直到回到预算内。
func (s *Store) trimToBudgetLocked() {
	for i := 0; s.used > s.budget && i < len(s.flows); i++ {
		fl := s.flows[i]
		before := flowCost(fl)
		if len(fl.Req.Body) > 0 {
			fl.Req.Body = nil
			fl.Req.Trimmed = true
		}
		if len(fl.Resp.Body) > 0 {
			fl.Resp.Body = nil
			fl.Resp.Trimmed = true
		}
		s.used -= before - flowCost(fl)
		if s.used < 0 {
			s.used = 0
		}
	}
}

// flowCost 是记录占用的正文字节数（头与结构体开销不计入预算）。
func flowCost(f *Flow) int64 {
	return int64(len(f.Req.Body) + len(f.Resp.Body))
}
