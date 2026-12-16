package lanchat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/platform/clip"
)

// handlePaste 接管「剪贴板里是文件或位图」的粘贴；纯文本交回输入框正常粘贴。
//
// 粘贴只把内容放进待发送条，不自动发送：图片/文件常常需要补一句说明再发。
func (f *Feature) handlePaste(value string) bool {
	if f.chat == nil || f.activeConv == "" {
		return false
	}
	// 资源管理器里 Ctrl+C 的文件优先：此时文本形态可能就是路径本身，
	// 让它走正常粘贴会把一串路径塞进输入框。
	if paths, err := clip.ClipboardFiles(); err == nil && len(paths) > 0 {
		f.pasteFiles(paths)
		return true
	}
	if strings.TrimSpace(value) != "" {
		return false
	}
	if !clip.ClipboardHasImage() {
		return false
	}
	f.pasteClipboardImage()
	return true
}

// pasteFiles 在后台准备剪贴板里的文件，完成后挂到待发送条。
func (f *Feature) pasteFiles(paths []string) {
	if len(paths) > maxChatPickFiles {
		paths = paths[:maxChatPickFiles]
	}
	go func() {
		dir := f.tmpDir()
		skipped := 0
		for _, path := range paths {
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				skipped++
				continue
			}
			prepared, err := prepareOutgoingFile(path, dir, true)
			if err != nil {
				f.postPasteError(err)
				continue
			}
			image := prepared.Width > 0 && prepared.Height > 0
			f.post(func() { f.addPending(prepared, image, false) })
		}
		if skipped > 0 {
			f.post(func() {
				f.toastError(f.deps.I18n.T("lanchat.paste.notFile"))
				f.invalidate()
			})
		}
	}()
}

// pasteClipboardImage 在后台把剪贴板位图落成临时 PNG，再挂到待发送条。
func (f *Feature) pasteClipboardImage() {
	go func() {
		pngBytes, err := clip.ClipboardImagePNG()
		if err != nil {
			f.post(func() {
				if errors.Is(err, clip.ErrClipboardImageTooLarge) {
					f.toastError(f.deps.I18n.T("lanchat.paste.tooLarge"))
				} else {
					f.toastError(f.deps.I18n.Tf("lanchat.paste.failed", "err", err.Error()))
				}
				f.invalidate()
			})
			return
		}
		if len(pngBytes) == 0 {
			return
		}

		dir := f.tmpDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			f.postPasteError(err)
			return
		}
		path := filepath.Join(dir, "paste-"+time.Now().Format("20060102-150405.000")+".png")
		if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
			f.postPasteError(err)
			return
		}
		prepared, err := prepareOutgoingFile(path, dir, true)
		if err != nil {
			f.postPasteError(err)
			return
		}
		// 压缩后换成了新文件时，原始粘贴 PNG 可以删掉；否则它就是发送源。
		if prepared.Path != path {
			_ = os.Remove(path)
		}
		f.post(func() { f.addPending(prepared, true, true) })
	}()
}

func (f *Feature) postPasteError(err error) {
	f.post(func() {
		f.toastError(f.deps.I18n.Tf("lanchat.paste.failed", "err", err.Error()))
		f.invalidate()
	})
}
