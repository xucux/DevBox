package proxy

import (
	"strings"
	"testing"
	"time"
)

func TestStoreSnapshotNewestFirstAndLimits(t *testing.T) {
	s := NewStore(2, 4)
	now := time.Now()
	s.Add(Flow{Method: "GET", URL: "http://a/1", Start: now})
	s.Add(Flow{Method: "GET", URL: "http://a/2", Start: now})
	s.Add(Flow{Method: "GET", URL: "http://a/3", Start: now})
	if s.Count() != 2 {
		t.Fatalf("条数上限 2 未生效: %d", s.Count())
	}
	snap := s.Snapshot()
	if len(snap) != 2 || snap[0].URL != "http://a/3" || snap[1].URL != "http://a/2" {
		t.Fatalf("快照应按最新在前且淘汰最旧: %+v", snap)
	}
	if snap[0].ID <= snap[1].ID {
		t.Fatalf("ID 应单调递增: %d %d", snap[0].ID, snap[1].ID)
	}
	if _, ok := s.Get(1); ok {
		t.Fatal("被淘汰的记录不应还能取到")
	}
	if fl, ok := s.Get(snap[1].ID); !ok || fl.URL != "http://a/2" {
		t.Fatal("Get 按 ID 取记录失败")
	}
}

func TestStoreUpdateTracksBodyAndBudget(t *testing.T) {
	s := NewStore(10, 1)
	s.budget = 100 // 测试里把预算调小：正文总占用超 100 字节就裁剪最旧的正文
	id := s.Add(Flow{Method: "GET", URL: "http://a/first"})
	s.Update(id, func(fl *Flow) {
		fl.Resp.Body = []byte(strings.Repeat("a", 60))
		fl.Resp.BodySize = 60
		fl.Status = 200
	})
	if fl, _ := s.Get(id); fl.Status != 200 || len(fl.Resp.Body) != 60 {
		t.Fatalf("Update 未生效: %+v", fl)
	}
	id2 := s.Add(Flow{Method: "GET", URL: "http://a/second", Resp: Message{Body: []byte(strings.Repeat("b", 60))}})
	// 两条共 120 字节 > 预算 100：最旧的正文被释放，但头与状态保留。
	first, _ := s.Get(id)
	if !first.Resp.Trimmed || len(first.Resp.Body) != 0 {
		t.Fatalf("超出预算后最旧记录正文应被释放: %+v", first.Resp)
	}
	if first.Resp.BodySize != 60 || first.Status != 200 {
		t.Fatalf("裁剪不应清掉元信息: %+v", first)
	}
	second, _ := s.Get(id2)
	if second.Resp.Trimmed || len(second.Resp.Body) != 60 {
		t.Fatalf("最新记录正文应保留: %+v", second.Resp)
	}
	s.Clear()
	if s.Count() != 0 || len(s.Snapshot()) != 0 {
		t.Fatal("Clear 后应没有记录")
	}
}

func TestStoreSetLimitsTrimsImmediately(t *testing.T) {
	s := NewStore(10, 64)
	for i := 0; i < 5; i++ {
		s.Add(Flow{Method: "GET", URL: "http://a/x"})
	}
	s.SetLimits(3, 32)
	if s.Count() != 3 {
		t.Fatalf("缩小条数上限后应立即裁剪，得到 %d", s.Count())
	}
	max, limit := s.Limits()
	if max != 3 || limit != 32 {
		t.Fatalf("Limits() = (%d, %d)", max, limit)
	}
}

func TestStoreRemove(t *testing.T) {
	s := NewStore(10, 64)
	id1 := s.Add(Flow{Method: "GET", URL: "http://a/1"})
	id2 := s.Add(Flow{Method: "GET", URL: "http://a/2"})
	if !s.Remove(id1) {
		t.Fatal("Remove 已存在的记录应返回 true")
	}
	if s.Remove(9999) || s.Remove(id1) {
		t.Fatal("Remove 不存在的记录应返回 false")
	}
	if s.Count() != 1 {
		t.Fatalf("删除后条数 = %d", s.Count())
	}
	if _, ok := s.Get(id1); ok {
		t.Fatal("被删记录不应还能取到")
	}
	if fl, ok := s.Get(id2); !ok || fl.URL != "http://a/2" {
		t.Fatal("其它记录应保留")
	}
}
