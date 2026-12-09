package lanchat

import (
	"bytes"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"sync"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/assets"
)

// 表情与表情包的显示尺寸（像素）。
const (
	emojiDisplaySize    = 22  // 气泡里行内 emoji
	emojiPanelSize      = 32  // 表情面板里的 emoji
	stickerDisplaySize  = 120 // 气泡里的表情包
	stickerPanelSize    = 76  // 表情面板里的表情包
	stickerCacheLimit   = 64  // 表情包位图缓存上限（超出后不再缓存新的）
	emojiManifestPath   = "emoji/manifest.json"
	stickerManifestPath = "sticker/manifest.json"
)

// emojiInfo 是 assets/emoji/manifest.json 里的一项。
type emojiInfo struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	File     string `json:"file"`
}

// stickerInfo 是 assets/sticker/manifest.json 里的一项。
type stickerInfo struct {
	ID     string `json:"id"`
	Pack   string `json:"pack"`
	Index  int    `json:"index"`
	File   string `json:"file"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type emojiManifest struct {
	Version int         `json:"version"`
	Emojis  []emojiInfo `json:"emojis"`
}

type stickerManifest struct {
	Version  int           `json:"version"`
	Stickers []stickerInfo `json:"stickers"`
}

var (
	catalogOnce  sync.Once
	emojiList    []emojiInfo
	emojiByName  map[string]emojiInfo
	stickerList  []stickerInfo
	stickerByID  map[string]stickerInfo
	emojiCatList []string
	stickerPacks []string
)

// loadCatalog 只读一次内嵌清单；解析失败时保持空表，功能自动降级为纯文本。
func loadCatalog() {
	catalogOnce.Do(func() {
		emojiByName = map[string]emojiInfo{}
		stickerByID = map[string]stickerInfo{}

		if raw, err := assets.Emoji.ReadFile(emojiManifestPath); err == nil {
			var doc emojiManifest
			if json.Unmarshal(raw, &doc) == nil {
				seenCat := map[string]bool{}
				for _, item := range doc.Emojis {
					if item.Name == "" || item.File == "" {
						continue
					}
					emojiList = append(emojiList, item)
					emojiByName[item.Name] = item
					if !seenCat[item.Category] {
						seenCat[item.Category] = true
						emojiCatList = append(emojiCatList, item.Category)
					}
				}
			}
		}

		if raw, err := assets.Sticker.ReadFile(stickerManifestPath); err == nil {
			var doc stickerManifest
			if json.Unmarshal(raw, &doc) == nil {
				seenPack := map[string]bool{}
				for _, item := range doc.Stickers {
					if item.ID == "" || item.File == "" {
						continue
					}
					stickerList = append(stickerList, item)
					stickerByID[item.ID] = item
					if !seenPack[item.Pack] {
						seenPack[item.Pack] = true
						stickerPacks = append(stickerPacks, item.Pack)
					}
				}
			}
		}
	})
}

// emojiCatalog 返回全部 emoji（清单顺序）。
func emojiCatalog() []emojiInfo {
	loadCatalog()
	return emojiList
}

// stickerCatalog 返回全部表情包（清单顺序）。
func stickerCatalog() []stickerInfo {
	loadCatalog()
	return stickerList
}

// emojiCategories 返回 emoji 分类（清单里出现的顺序）。
func emojiCategories() []string {
	loadCatalog()
	return emojiCatList
}

// stickerPackIDs 返回表情包分包 ID（p01..p09）。
func stickerPackIDs() []string {
	loadCatalog()
	return stickerPacks
}

// stickersOfPack 返回某个分包里的表情包。
func stickersOfPack(pack string) []stickerInfo {
	loadCatalog()
	out := make([]stickerInfo, 0, 24)
	for _, item := range stickerList {
		if item.Pack == pack {
			out = append(out, item)
		}
	}
	return out
}

func hasEmoji(name string) bool {
	loadCatalog()
	_, ok := emojiByName[name]
	return ok
}

func hasSticker(id string) bool {
	loadCatalog()
	_, ok := stickerByID[id]
	return ok
}

// lookupEmoji / lookupSticker 按名称或 ID 取清单项。
func lookupEmoji(name string) (emojiInfo, bool) {
	loadCatalog()
	info, ok := emojiByName[name]
	return info, ok
}

func lookupSticker(id string) (stickerInfo, bool) {
	loadCatalog()
	info, ok := stickerByID[id]
	return info, ok
}

// emojiCacheKey / stickerCacheKey 是位图缓存键：同一张图按显示尺寸分别缓存。
func emojiCacheKey(name string, size int) string {
	return "e:" + name + "@" + strconv.Itoa(size)
}

func stickerCacheKey(id string, size int) string {
	return "s:" + id + "@" + strconv.Itoa(size)
}

// decodeAssetBitmap 把内嵌资源解码成保留宽高比的位图（长边不超过 size）。
func decodeAssetBitmap(data []byte, size int) *gfx.Bitmap {
	if len(data) == 0 || size <= 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return bitmapFromImage(img, size)
}

// emojiBitmap 返回某个 emoji 的位图；资源缺失时返回 nil（调用方降级成文本标记）。
func (f *Feature) emojiBitmap(name string, size int) *gfx.Bitmap {
	loadCatalog()
	info, ok := emojiByName[name]
	if !ok {
		return nil
	}
	key := emojiCacheKey(name, size)
	if bitmap, ok := f.emojiCache[key]; ok {
		return bitmap
	}
	data, err := assets.Emoji.ReadFile("emoji/" + info.File)
	if err != nil {
		return nil
	}
	bitmap := decodeAssetBitmap(data, size)
	if bitmap == nil {
		return nil
	}
	if f.emojiCache == nil {
		f.emojiCache = map[string]*gfx.Bitmap{}
	}
	f.emojiCache[key] = bitmap
	return bitmap
}

// stickerBitmap 返回某个表情包的位图；资源缺失时返回 nil。
func (f *Feature) stickerBitmap(id string, size int) *gfx.Bitmap {
	loadCatalog()
	info, ok := stickerByID[id]
	if !ok {
		return nil
	}
	key := stickerCacheKey(id, size)
	if bitmap, ok := f.emojiCache[key]; ok {
		return bitmap
	}
	data, err := assets.Sticker.ReadFile("sticker/" + info.File)
	if err != nil {
		return nil
	}
	bitmap := decodeAssetBitmap(data, size)
	if bitmap == nil {
		return nil
	}
	if f.emojiCache == nil {
		f.emojiCache = map[string]*gfx.Bitmap{}
	}
	if len(f.emojiCache) < stickerCacheLimit*4 {
		f.emojiCache[key] = bitmap
	}
	return bitmap
}

// warmEmoji 在后台把全部 emoji 解码成气泡尺寸，回窗口线程一次性写缓存。
//
// 解码离开窗口线程（109 张小图合计几十毫秒），写缓存仍在窗口线程：
// 缓存 map 与其它界面字段一样只在窗口线程读写。
func (f *Feature) warmEmoji() {
	catalog := emojiCatalog()
	if len(catalog) == 0 {
		return
	}
	go func() {
		type warmed struct {
			key    string
			bitmap *gfx.Bitmap
		}
		items := make([]warmed, 0, len(catalog))
		for _, info := range catalog {
			data, err := assets.Emoji.ReadFile("emoji/" + info.File)
			if err != nil {
				continue
			}
			bitmap := decodeAssetBitmap(data, emojiDisplaySize)
			if bitmap == nil {
				continue
			}
			items = append(items, warmed{key: emojiCacheKey(info.Name, emojiDisplaySize), bitmap: bitmap})
		}
		f.post(func() {
			if f.emojiCache == nil {
				f.emojiCache = map[string]*gfx.Bitmap{}
			}
			for _, item := range items {
				if _, exists := f.emojiCache[item.key]; !exists {
					f.emojiCache[item.key] = item.bitmap
				}
			}
			f.invalidate()
		})
	}()
}
