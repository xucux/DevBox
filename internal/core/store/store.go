// Package store 是 data.db（bbolt）的唯一入口：按桶分给各 feature 使用。
//
// 约定：
//   - 打开的 DB 只被 app.Boot 持有，feature 通过构造参数拿到，不自己 Open（单写者）。
//   - 桶只在事务回调里可见：Bucket 不能跨事务保存，用完即弃。
//   - 事务粒度按业务操作给：一次「去重 + 插入 + 淘汰」放一个 Update，避免半完成。
//
// 为什么不是 JSON 文件：剪贴板历史可达数千条、聊天记录还要共用；bbolt 纯 Go、
// 无 CGO、单文件、并发读友好（D-08）。
package store

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
)

// DB 是 data.db 的句柄。
type DB struct {
	db *bolt.DB
}

// Open 打开（不存在则创建）数据库文件。
//
// Timeout 让第二个进程在文件被占用时快速失败，而不是无限等待——单实例已经
// 保证只有一个 DevBox，这里只是兜底。
func Open(path string) (*DB, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("打开 %s 失败: %w", path, err)
	}
	return &DB{db: db}, nil
}

// Close 关闭数据库。调用方负责保证没有事务在跑。
func (d *DB) Close() error {
	if d == nil || d.db == nil {
		return nil
	}
	return d.db.Close()
}

// Path 返回数据库文件路径，仅用于日志与「它到底在哪」的提示。
func (d *DB) Path() string {
	if d == nil || d.db == nil {
		return ""
	}
	return d.db.Path()
}

// Update 在写事务里执行 fn；fn 返回错误时整笔回滚。
func (d *DB) Update(fn func(tx *Tx) error) error {
	if d == nil || d.db == nil {
		return errors.New("数据库未打开")
	}
	return d.db.Update(func(btx *bolt.Tx) error { return fn(&Tx{tx: btx}) })
}

// View 在只读事务里执行 fn。
func (d *DB) View(fn func(tx *Tx) error) error {
	if d == nil || d.db == nil {
		return errors.New("数据库未打开")
	}
	return d.db.View(func(btx *bolt.Tx) error { return fn(&Tx{tx: btx}) })
}

// Tx 是一笔事务。
type Tx struct {
	tx *bolt.Tx
}

// Bucket 取已有桶；不存在时返回空桶（读得到 nil、写不进去），便于只读代码
// 不写「桶不存在」的分支。要建桶用 CreateBucket。
func (t *Tx) Bucket(name string) *Bucket {
	if b := t.tx.Bucket([]byte(name)); b != nil {
		return &Bucket{b: b}
	}
	return &Bucket{}
}

// CreateBucket 取桶，不存在则创建。
func (t *Tx) CreateBucket(name string) (*Bucket, error) {
	b, err := t.tx.CreateBucketIfNotExists([]byte(name))
	if err != nil {
		return nil, fmt.Errorf("创建桶 %s 失败: %w", name, err)
	}
	return &Bucket{b: b}, nil
}

// Bucket 是一个桶的读写入口。零值桶是「不存在的桶」：写操作报错，读操作为空。
type Bucket struct {
	b *bolt.Bucket
}

// ErrNoBucket 表示桶不存在（只读事务里访问未创建的桶）。
var ErrNoBucket = errors.New("桶不存在")

// Get 按键取值；不存在返回 nil。
func (b *Bucket) Get(key string) []byte {
	if b == nil || b.b == nil {
		return nil
	}
	return b.b.Get([]byte(key))
}

// Put 写入一个键。
func (b *Bucket) Put(key string, val []byte) error {
	if b == nil || b.b == nil {
		return ErrNoBucket
	}
	return b.b.Put([]byte(key), val)
}

// Delete 删除一个键；键不存在不算错误。
func (b *Bucket) Delete(key string) error {
	if b == nil || b.b == nil {
		return ErrNoBucket
	}
	return b.b.Delete([]byte(key))
}

// Len 返回键的数量。
func (b *Bucket) Len() int {
	if b == nil || b.b == nil {
		return 0
	}
	return b.b.Stats().KeyN
}

// ErrStop 由回调返回，表示「已经拿到足够的数据，立即停止遍历」。
// 它不是错误：调用方拿到 nil 返回值，遍历在当前位置结束。
var ErrStop = errors.New("停止遍历")

// Each 按键的字节序（也就是写入时的可排序 key）遍历；fn 返回错误时中止。
//
// bbolt 在遍历中允许删除当前键，其它写操作要等事务结束后再做。
func (b *Bucket) Each(fn func(key string, val []byte) error) error {
	if b == nil || b.b == nil {
		return nil
	}
	return b.b.ForEach(func(k, v []byte) error { return fn(string(k), v) })
}

// EachPrefixDesc 按 key 字节序倒序（新 → 旧）遍历以 prefix 开头的键，最多 limit 条。
//
// 用于「取最近 N 条」：正序 Each 必须扫完整个桶再截断，前缀很长时（聊天消息按会话分前缀）
// 会把整段历史全量反序列化一遍。这里用游标从 prefix 上界往回走，够数就停。
// limit <= 0 表示不限条数。fn 返回 ErrStop 时提前结束且不视为错误。
func (b *Bucket) EachPrefixDesc(prefix string, limit int, fn func(key string, val []byte) error) error {
	if b == nil || b.b == nil {
		return nil
	}
	cursor := b.b.Cursor()
	start := []byte(prefix)
	var k, v []byte
	if upper := prefixUpperBound(start); upper != nil {
		k, v = cursor.Seek(upper)
		if k != nil {
			k, v = cursor.Prev()
		} else {
			k, v = cursor.Last()
		}
	} else {
		k, v = cursor.Last()
	}
	count := 0
	for k != nil && bytes.HasPrefix(k, start) {
		if err := fn(string(k), v); err != nil {
			if errors.Is(err, ErrStop) {
				return nil
			}
			return err
		}
		count++
		if limit > 0 && count >= limit {
			return nil
		}
		k, v = cursor.Prev()
	}
	return nil
}

// prefixUpperBound 返回「所有以 prefix 开头的键」的最小上界（严格大于它们）。
// prefix 全是 0xff 时没有上界，返回 nil（调用方改用 Last 起点）。
func prefixUpperBound(prefix []byte) []byte {
	upper := make([]byte, len(prefix))
	copy(upper, prefix)
	for i := len(upper) - 1; i >= 0; i-- {
		if upper[i] < 0xff {
			upper[i]++
			return upper[:i+1]
		}
	}
	return nil
}
