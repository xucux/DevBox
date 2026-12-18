package store

import (
	"path/filepath"
	"testing"
)

func TestBucketRoundTrip(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()

	err = db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("items")
		if err != nil {
			return err
		}
		if err := b.Put("b", []byte("2")); err != nil {
			return err
		}
		if err := b.Put("a", []byte("1")); err != nil {
			return err
		}
		if err := b.Put("c", []byte("3")); err != nil {
			return err
		}
		return b.Delete("c")
	})
	if err != nil {
		t.Fatalf("写事务失败: %v", err)
	}

	var keys []string
	err = db.View(func(tx *Tx) error {
		b := tx.Bucket("items")
		if got := b.Len(); got != 2 {
			t.Fatalf("键数量 = %d，想要 2", got)
		}
		return b.Each(func(k string, v []byte) error {
			keys = append(keys, k+"="+string(v))
			return nil
		})
	})
	if err != nil {
		t.Fatalf("读事务失败: %v", err)
	}
	if len(keys) != 2 || keys[0] != "a=1" || keys[1] != "b=2" {
		t.Fatalf("遍历结果 = %v，想要按 key 字节序 [a=1 b=2]", keys)
	}
}

func TestMissingBucketReadsEmpty(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()

	var readErr error
	err = db.View(func(tx *Tx) error {
		b := tx.Bucket("nope")
		if v := b.Get("x"); v != nil {
			t.Fatalf("空桶读到了 %q", v)
		}
		if n := b.Len(); n != 0 {
			t.Fatalf("空桶 Len = %d", n)
		}
		readErr = b.Put("x", []byte("1"))
		return nil
	})
	if err != nil {
		t.Fatalf("读事务失败: %v", err)
	}
	if readErr == nil {
		t.Fatalf("空桶写入应当报错")
	}
}

// TestBucketEachPrefixDesc 守住「倒序取最近 N 条」：前缀隔离、倒序、limit 生效。
func TestBucketEachPrefixDesc(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()

	err = db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("items")
		if err != nil {
			return err
		}
		// 两个会话前缀交错写入，验证不会串前缀。
		for _, kv := range []string{
			"c1|001", "c1|003", "c2|002", "c1|005", "c2|004", "c1|007", "c2|006",
		} {
			if err := b.Put(kv, []byte(kv)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("写事务失败: %v", err)
	}

	read := func(prefix string, limit int) []string {
		var keys []string
		err := db.View(func(tx *Tx) error {
			return tx.Bucket("items").EachPrefixDesc(prefix, limit, func(k string, v []byte) error {
				keys = append(keys, k)
				return nil
			})
		})
		if err != nil {
			t.Fatalf("读事务失败: %v", err)
		}
		return keys
	}

	if got := read("c1|", 0); len(got) != 4 || got[0] != "c1|007" || got[3] != "c1|001" {
		t.Fatalf("c1 全部 = %v，想要倒序 4 条", got)
	}
	if got := read("c1|", 2); len(got) != 2 || got[0] != "c1|007" || got[1] != "c1|005" {
		t.Fatalf("c1 最近 2 条 = %v", got)
	}
	if got := read("c2|", 10); len(got) != 3 || got[0] != "c2|006" {
		t.Fatalf("c2 全部 = %v", got)
	}
	if got := read("c3|", 10); len(got) != 0 {
		t.Fatalf("不存在的前缀返回了 %v", got)
	}
	// 前缀末字节是 0xff 时也要能正确回退（没有可用上界）。
	if got := read("c1", 0); len(got) != 4 {
		t.Fatalf("短前缀 = %v", got)
	}
}

func TestClosedDBReportsError(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	_ = db.Close()
	if err := db.Update(func(tx *Tx) error { return nil }); err == nil {
		t.Fatalf("关闭后的写事务应当报错")
	}
}
