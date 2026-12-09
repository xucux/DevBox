package clipboard

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/platform"
	"github.com/xucux/devbox/internal/platform/clip"
)

// warnImageTooLarge 是「图片超过框架上限、本次未收录」的提示键。
const warnImageTooLarge = "clipboard.imageTooLarge"

// snapshot 是一次剪贴板读取的结果。读在后台线程完成，只带纯数据回窗口线程。
type snapshot struct {
	Kind      string
	Text      string
	Preview   string
	Hash      string
	Size      int
	Truncated bool
	Source    string
	Path      string
	Files     []string
	Width     int
	Height    int
	// Warn 是「读到了但没收」的原因（i18n 键），例如图片过大。
	Warn string
}

// readSnapshot 读一次剪贴板，按 文件 > 图片 > 文本 的优先级取一种。
//
// 必须从 goroutine 调用：Linux 上问剪贴板格式可能等对方应用最多 3 秒。
// 第二个返回值表示是否读到了可收录的内容。
func readSnapshot(cacheDir string, maxTextBytes int) (snapshot, bool) {
	// 来源应用明确标记「不要记录」（KeePass 等）时直接放弃本次读取：
	// 这是系统级约定，不受设置影响，也不给用户关闭的开关（D-17）。
	if platform.ClipboardExcluded() {
		return snapshot{}, false
	}

	source := platform.ForegroundApp()

	// 资源管理器「复制文件」时剪贴板同时可能有文本（路径），文件优先。
	if files, err := clip.ClipboardFiles(); err == nil && len(files) > 0 {
		size := 0
		for _, p := range files {
			size += len(p)
		}
		return snapshot{
			Kind:    KindFile,
			Files:   files,
			Preview: previewFiles(files),
			Hash:    hashStrings(files),
			Size:    size,
			Source:  source,
		}, true
	}

	// 图片优先于文本：浏览器里复制一张图时，剪贴板常同时带 HTML/文本描述。
	if clip.ClipboardHasImage() {
		pngBytes, err := clip.ClipboardImagePNG()
		switch {
		case errors.Is(err, clip.ErrClipboardImageTooLarge):
			return snapshot{Warn: warnImageTooLarge}, false
		case err != nil || len(pngBytes) == 0:
			// 读不出来就当没有，继续看文本。
		default:
			hash := hashBytes(pngBytes)
			path, width, height, saveErr := saveImage(cacheDir, hash, pngBytes)
			if saveErr != nil {
				return snapshot{Warn: "clipboard.imageSaveFailed"}, false
			}
			return snapshot{
				Kind:    KindImage,
				Preview: fmt.Sprintf("PNG %d×%d", width, height),
				Hash:    hash,
				Size:    len(pngBytes),
				Source:  source,
				Path:    path,
				Width:   width,
				Height:  height,
			}, true
		}
	}

	text, err := clip.ClipboardText()
	if err != nil || strings.TrimSpace(text) == "" {
		return snapshot{}, false
	}
	stored, truncated := truncateUTF8(text, maxTextBytes)
	return snapshot{
		Kind:      detectKind(text),
		Text:      stored,
		Preview:   previewText(text),
		Hash:      hashBytes([]byte(text)),
		Size:      len(text),
		Truncated: truncated,
		Source:    source,
	}, true
}

// saveImage 把 PNG 落到缓存目录（同名即同图），并读出像素尺寸。
func saveImage(cacheDir, hash string, pngBytes []byte) (string, int, int, error) {
	dir := filepath.Join(cacheDir, "clipboard")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, 0, fmt.Errorf("创建图片缓存目录失败: %w", err)
	}
	path := filepath.Join(dir, hash+".png")
	if _, err := os.Stat(path); err != nil {
		if err := core.WriteFileAtomic(path, pngBytes, 0o644); err != nil {
			return "", 0, 0, err
		}
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil {
		// 尺寸只用于展示，解不出来不影响收录。
		return path, 0, 0, nil
	}
	return path, cfg.Width, cfg.Height, nil
}
