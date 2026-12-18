package lanchat

import (
	"time"

	"github.com/vivaui/viva/gfx"
)

// 图片位图缓存的预算：条数与字节数双闸，任一超出就从最久未用的开始淘汰。
//
// 位图是解码后的预乘 BGRA（4 字节/像素），一张长边 1400 的图约 7.8 MB，
// 不设上限的话滚动浏览过多少张图就常驻多少张。
const (
	localImageCacheItems = 12
	localImageCacheBytes = 48 << 20
	thumbCacheItems      = 128
	thumbCacheBytes      = 24 << 20
)

// bitmapTag 是缓存校验元数据：文件路径/修改时间/大小（或内容哈希）变了就视为未命中。
//
// 只比 bitmap 指针不够：同一条消息的图片文件被替换后，旧位图必须失效。
type bitmapTag struct {
	path string
	mod  time.Time
	size int64
	hash string
}

type bitmapLRUNode struct {
	key        string
	bitmap     *gfx.Bitmap
	tag        bitmapTag
	bytes      int64
	prev, next *bitmapLRUNode
}

// bitmapLRU 是按字节预算与条数上限淘汰的位图 LRU。
//
// 只在窗口线程读写（与其它界面字段一致），不加锁。
type bitmapLRU struct {
	entries    map[string]*bitmapLRUNode
	head, tail *bitmapLRUNode // head 最近使用，tail 最久未用
	bytes      int64
	maxItems   int
	maxBytes   int64
}

func newBitmapLRU(maxItems int, maxBytes int64) *bitmapLRU {
	return &bitmapLRU{
		entries:  map[string]*bitmapLRUNode{},
		maxItems: maxItems,
		maxBytes: maxBytes,
	}
}

// bitmapBytes 估算一个位图在内存里的字节数（像素缓冲本身）。
func bitmapBytes(bitmap *gfx.Bitmap) int64 {
	if bitmap == nil {
		return 0
	}
	return int64(len(bitmap.Pix))
}

// get 取缓存的位图；tag 不一致（文件被改/换）时视为未命中并丢弃旧条目。
func (c *bitmapLRU) get(key string, tag bitmapTag) *gfx.Bitmap {
	if c == nil {
		return nil
	}
	node, ok := c.entries[key]
	if !ok {
		return nil
	}
	if node.tag != tag {
		c.remove(key)
		return nil
	}
	c.moveToHead(node)
	return node.bitmap
}

// put 写入（或替换）一个位图，并按预算淘汰最久未用的条目。
//
// 刚写入的这一条永远保留：它是调用方这一帧要画的，淘汰它只会立刻再解一遍。
func (c *bitmapLRU) put(key string, tag bitmapTag, bitmap *gfx.Bitmap) {
	if c == nil || bitmap == nil {
		return
	}
	bytes := bitmapBytes(bitmap)
	if node, ok := c.entries[key]; ok {
		c.bytes += bytes - node.bytes
		node.bitmap = bitmap
		node.tag = tag
		node.bytes = bytes
		c.moveToHead(node)
	} else {
		node := &bitmapLRUNode{key: key, bitmap: bitmap, tag: tag, bytes: bytes}
		c.entries[key] = node
		c.pushHead(node)
		c.bytes += bytes
	}
	c.evict()
}

// remove 删除一条缓存（阅后即焚销毁时调用）。
func (c *bitmapLRU) remove(key string) {
	if c == nil {
		return
	}
	node, ok := c.entries[key]
	if !ok {
		return
	}
	c.unlink(node)
	delete(c.entries, key)
	c.bytes -= node.bytes
}

// evict 按「条数超限或字节超预算」淘汰尾部，直到两项都满足。
func (c *bitmapLRU) evict() {
	// 只剩一条（tail == head）时停止：刚写入的那条必须留下。
	for c.tail != nil && c.tail != c.head {
		overItems := c.maxItems > 0 && len(c.entries) > c.maxItems
		overBytes := c.maxBytes > 0 && c.bytes > c.maxBytes
		if !overItems && !overBytes {
			return
		}
		victim := c.tail
		c.unlink(victim)
		delete(c.entries, victim.key)
		c.bytes -= victim.bytes
	}
}

// len 返回当前缓存条数。
func (c *bitmapLRU) len() int {
	if c == nil {
		return 0
	}
	return len(c.entries)
}

func (c *bitmapLRU) pushHead(node *bitmapLRUNode) {
	node.prev, node.next = nil, c.head
	if c.head != nil {
		c.head.prev = node
	} else {
		c.tail = node
	}
	c.head = node
}

func (c *bitmapLRU) unlink(node *bitmapLRUNode) {
	if node.prev != nil {
		node.prev.next = node.next
	} else {
		c.head = node.next
	}
	if node.next != nil {
		node.next.prev = node.prev
	} else {
		c.tail = node.prev
	}
	node.prev, node.next = nil, nil
}

func (c *bitmapLRU) moveToHead(node *bitmapLRUNode) {
	if c.head == node {
		return
	}
	c.unlink(node)
	c.pushHead(node)
}
