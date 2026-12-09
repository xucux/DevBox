package recommend

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/xucux/devbox/assets"
)

// cacheMeta 是远程更新的缓存元信息。
type cacheMeta struct {
	URL       string    `json:"url"`
	ETag      string    `json:"etag,omitempty"`
	FetchedAt time.Time `json:"fetchedAt"`
}

// loaded 是一次内容加载结果。
type loaded struct {
	Content string
	// Source 取值 cache / embedded。
	Source string
	Meta   cacheMeta
}

// loadContent 读取本地缓存；没有缓存时回落内嵌文档。
func loadContent(cacheDir string) loaded {
	if cacheDir != "" {
		if raw, err := os.ReadFile(filepath.Join(cacheDir, "recommend.md")); err == nil {
			l := loaded{Content: string(raw), Source: "cache"}
			if metaRaw, err := os.ReadFile(filepath.Join(cacheDir, "recommend.meta.json")); err == nil {
				_ = json.Unmarshal(metaRaw, &l.Meta)
			}
			return l
		}
	}
	raw, _ := assets.Recommend.ReadFile("recommend/software.md")
	return loaded{Content: string(raw), Source: "embedded"}
}

// saveContent 写入缓存正文与元信息；正文 0644，元信息 0600。
func saveContent(cacheDir, content string, meta cacheMeta) error {
	if cacheDir == "" {
		return nil
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "recommend.md"), []byte(content), 0o644); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(cacheDir, "recommend.meta.json"), append(raw, '\n'), 0o600)
}
