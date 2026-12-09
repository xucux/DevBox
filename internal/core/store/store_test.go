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
