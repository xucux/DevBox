package translate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 历史上限：超出后只保留最近的 N 条。
func TestHistoryCapsEntries(t *testing.T) {
	h, err := OpenHistory(filepath.Join(t.TempDir(), "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := h.Add(Entry{At: time.Now(), Text: string(rune('a' + i)), Out: "x", Engine: "aliyun"}, 3); err != nil {
			t.Fatal(err)
		}
	}
	got := h.Entries()
	if len(got) != 3 {
		t.Fatalf("应保留 3 条，实际 %d", len(got))
	}
	if got[len(got)-1].Text != "e" {
		t.Fatalf("最新一条应在末尾: %+v", got)
	}
}

// 连续相同的翻译只更新时间，不刷屏。
func TestHistoryMergesRepeated(t *testing.T) {
	h, _ := OpenHistory(filepath.Join(t.TempDir(), "history.json"))
	first := time.Date(2026, 12, 13, 20, 0, 0, 0, time.Local)
	_ = h.Add(Entry{At: first, Text: "hello", Out: "你好", Engine: "aliyun", Source: "en", Target: "zh", MS: 10}, 200)
	_ = h.Add(Entry{At: first.Add(time.Minute), Text: "hello", Out: "你好", Engine: "aliyun", Source: "en", Target: "zh", MS: 20}, 200)

	got := h.Entries()
	if len(got) != 1 {
		t.Fatalf("相同内容应合并，实际 %d 条", len(got))
	}
	if !got[0].At.Equal(first.Add(time.Minute)) || got[0].MS != 20 {
		t.Fatalf("合并后应更新到最新一次: %+v", got[0])
	}
}

// 空原文或空译文不写历史（失败与空翻不该占位置）。
func TestHistorySkipsEmpty(t *testing.T) {
	h, _ := OpenHistory(filepath.Join(t.TempDir(), "history.json"))
	_ = h.Add(Entry{Text: "  ", Out: "x"}, 200)
	_ = h.Add(Entry{Text: "x", Out: " "}, 200)
	if len(h.Entries()) != 0 {
		t.Fatal("空内容不该进历史")
	}
}

// 落盘后重新打开能读回来。
func TestHistoryPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "translate", "history.json")
	h, err := OpenHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 13, 20, 41, 0, 0, time.Local)
	if err := h.Add(Entry{At: at, Engine: "deepl", Source: "zh", Target: "en", Text: "幂等性", Out: "idempotency", MS: 71}, 200); err != nil {
		t.Fatal(err)
	}
	again, err := OpenHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Entries()
	if len(got) != 1 || got[0].Out != "idempotency" || got[0].MS != 71 {
		t.Fatalf("回读不一致: %+v", got)
	}
}

// 文件损坏时返回空历史与错误，并且**不删文件**。
func TestHistoryCorruptKeepsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHistory(path)
	if err == nil {
		t.Fatal("损坏文件应报错，交给调用方记日志")
	}
	if len(h.Entries()) != 0 {
		t.Fatal("损坏文件应回落空历史")
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("不应删除用户的历史文件")
	}
}

// 没有数据目录时不落盘，但内存里可用。
func TestHistoryWithoutPath(t *testing.T) {
	h, err := OpenHistory("")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Add(Entry{Text: "a", Out: "b"}, 200); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries()) != 1 {
		t.Fatal("无路径时仍应保留在内存")
	}
}
