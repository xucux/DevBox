package lanchat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
)

func testBitmap(pixels int) *gfx.Bitmap {
	return &gfx.Bitmap{Pix: make([]byte, pixels*4), Width: pixels, Height: 1, Stride: pixels * 4}
}

func TestBitmapLRUEvictsByItems(t *testing.T) {
	cache := newBitmapLRU(3, 0)
	for _, key := range []string{"a", "b", "c", "d"} {
		cache.put(key, bitmapTag{hash: key}, testBitmap(1))
	}
	if cache.len() != 3 {
		t.Fatalf("len = %d, want 3", cache.len())
	}
	if cache.get("a", bitmapTag{hash: "a"}) != nil {
		t.Fatal("a should be evicted")
	}
	// 访问 b 把它提到最近使用，再插一条时应淘汰 c。
	if cache.get("b", bitmapTag{hash: "b"}) == nil {
		t.Fatal("b should stay")
	}
	cache.put("e", bitmapTag{hash: "e"}, testBitmap(1))
	if cache.get("c", bitmapTag{hash: "c"}) != nil {
		t.Fatal("c should be evicted after b was touched")
	}
	if cache.get("b", bitmapTag{hash: "b"}) == nil || cache.get("e", bitmapTag{hash: "e"}) == nil {
		t.Fatal("recent entries should stay")
	}
}

func TestBitmapLRUEvictsByBytes(t *testing.T) {
	// 每条 100 字节，预算 250 字节：最多留 2 条。
	cache := newBitmapLRU(100, 250)
	for _, key := range []string{"a", "b", "c"} {
		cache.put(key, bitmapTag{hash: key}, testBitmap(25))
	}
	if cache.len() != 2 {
		t.Fatalf("len = %d, want 2", cache.len())
	}
	if cache.get("a", bitmapTag{hash: "a"}) != nil {
		t.Fatal("a should be evicted by byte budget")
	}
	if cache.bytes != 200 {
		t.Fatalf("bytes = %d, want 200", cache.bytes)
	}
}

func TestBitmapLRUTagInvalidates(t *testing.T) {
	cache := newBitmapLRU(4, 0)
	mod := time.Now()
	cache.put("a", bitmapTag{path: "x.png", mod: mod, size: 10}, testBitmap(1))
	if cache.get("a", bitmapTag{path: "x.png", mod: mod, size: 10}) == nil {
		t.Fatal("same tag should hit")
	}
	if cache.get("a", bitmapTag{path: "x.png", mod: mod, size: 20}) != nil {
		t.Fatal("changed size should miss")
	}
	if cache.len() != 0 {
		t.Fatalf("stale entry should be dropped, len = %d", cache.len())
	}
}

func TestBitmapLRURemoveAndReplace(t *testing.T) {
	cache := newBitmapLRU(4, 0)
	cache.put("a", bitmapTag{hash: "a"}, testBitmap(1))
	cache.put("a", bitmapTag{hash: "a"}, testBitmap(4)) // 替换为更大的位图
	if cache.len() != 1 || cache.bytes != 16 {
		t.Fatalf("len=%d bytes=%d, want 1/16", cache.len(), cache.bytes)
	}
	cache.remove("a")
	if cache.len() != 0 || cache.bytes != 0 {
		t.Fatalf("after remove: len=%d bytes=%d", cache.len(), cache.bytes)
	}
	cache.remove("missing") // 不存在也不应出错
}
