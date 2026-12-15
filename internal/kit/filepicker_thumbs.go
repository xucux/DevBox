package kit

import (
	"image"
	"os"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 图片选择器的左侧缩略图轨道。
//
// 大图预览解决「这张是什么」，缩略图轨道解决「这一堆都是什么」：目录里二十张
// 截图时，逐个点预览太慢。轨道只列当前目录的图片，解码到 128px 长边，
// 后台逐张生成、每几张唤醒一次重绘，最多处理 160 张（再多就退回列表模式）。
const (
	thumbRailWidth    = 88
	thumbRailSize     = 64
	thumbDecodePixels = 128
	thumbRailMax      = 160
	// rowThumbSize 是列表行内小图的边长：够认出是哪张截图，又不把行高撑开。
	rowThumbSize = 26
)

// thumbsOn 报告缩略图轨道是否打开。
func (p *filePickerState) thumbsOn() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.thumbs
}

// rowThumbsOn 报告行内小图是否打开。
func (p *filePickerState) rowThumbsOn() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rowThumbs
}

// wantThumbnails 报告当前是否有任何一处需要缩略图（轨道、行内或网格）。
func (p *filePickerState) wantThumbnails() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.thumbs || (p.imageOnly && (p.rowThumbs || p.grid))
}

// hasThumbs 报告缓存里是否已经有解码结果，避免开关来回按就重解码整目录。
func (p *filePickerState) hasThumbs() bool {
	p.thumbMu.Lock()
	defer p.thumbMu.Unlock()
	return len(p.thumbSet) > 0
}

// toggleThumbs 切换缩略图轨道；关掉时若行内小图还在用，缓存与代次都不动。
func (p *filePickerState) toggleThumbs(entries []pickerEntry) {
	p.mu.Lock()
	p.thumbs = !p.thumbs
	need := p.thumbs || (p.imageOnly && (p.rowThumbs || p.grid))
	if !need {
		p.thumbSeq++
	}
	seq := p.thumbSeq
	p.mu.Unlock()

	if !need {
		p.resetThumbs()
	}
	p.invalidatePicker()
	if need && !p.hasThumbs() {
		go p.loadThumbs(entries, seq)
	}
}

// toggleRowThumbs 切换行内小图。缓存与轨道共享，所以只可能在「轨道关着」时第一次触发解码。
func (p *filePickerState) toggleRowThumbs(entries []pickerEntry) {
	p.mu.Lock()
	p.rowThumbs = !p.rowThumbs
	need := p.rowThumbs
	seq := p.thumbSeq
	p.mu.Unlock()

	p.invalidatePicker()
	if need && !p.hasThumbs() {
		go p.loadThumbs(entries, seq)
	}
}

// resetThumbs 丢弃当前目录的缩略图缓存（切目录/换开关时调用）。
func (p *filePickerState) resetThumbs() {
	p.thumbMu.Lock()
	p.thumbSet = nil
	p.thumbMu.Unlock()
}

// thumbFor 取某张图片的缩略图；未生成好时返回 nil（先画占位）。
func (p *filePickerState) thumbFor(path string) *gfx.Bitmap {
	p.thumbMu.Lock()
	defer p.thumbMu.Unlock()
	return p.thumbSet[path]
}

// loadThumbs 顺序解码目录里的图片。只在后台 goroutine 跑；
// seq 与当前代次不一致说明用户已经切了目录，直接放弃。
func (p *filePickerState) loadThumbs(entries []pickerEntry, seq int) {
	p.thumbMu.Lock()
	p.thumbBusy = true
	p.thumbMu.Unlock()
	defer func() {
		p.thumbMu.Lock()
		p.thumbBusy = false
		p.thumbMu.Unlock()
		p.invalidatePicker()
	}()

	count := 0
	for _, entry := range entries {
		if entry.Dir || !IsImagePath(entry.Name) {
			continue
		}
		if count >= thumbRailMax {
			break
		}
		count++
		p.mu.Lock()
		stale := p.thumbSeq != seq || !(p.thumbs || (p.imageOnly && (p.rowThumbs || p.grid)))
		p.mu.Unlock()
		if stale {
			return
		}
		bitmap := decodePickerThumb(entry.Path, thumbDecodePixels)
		if bitmap == nil {
			// 解码失败（伪装成图片的扩展名、损坏文件）：跳过，不占轨道一格。
			continue
		}
		p.thumbMu.Lock()
		if p.thumbSet == nil {
			p.thumbSet = make(map[string]*gfx.Bitmap)
		}
		p.thumbSet[entry.Path] = bitmap
		p.thumbMu.Unlock()
		// 每四张唤醒一次：逐张重绘会把窗口线程刷爆，攒一批再画。
		if count%4 == 0 {
			p.invalidatePicker()
		}
	}
}

// thumbRail 声明左侧轨道：一列 64px 缩略图，点一下选中并打开大图预览。
func (p *filePickerState) thumbRail(c ui.C, entries []pickerEntry, selected int, picked map[string]bool, labels FilePickerLabels) {
	theme := c.Theme()
	ui.Column(c).Width(thumbRailWidth).FillHeight().Gap(6).Pad(4).Background(theme.Muted).Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for idx, entry := range entries {
					if entry.Dir || !IsImagePath(entry.Name) {
						continue
					}
					key := c.Key("picker.thumb." + entry.Path)
					active := idx == selected || picked[entry.Path]
					box := ui.Column(key).Size(thumbRailSize, thumbRailSize).Radius(6).
						Items(ui.Center).Justify(ui.Center).
						Border(1, theme.Border).Background(theme.Card).
						Hit(ui.ID(key), labels.Thumbnails+" "+entry.Name).Tooltip(entry.Name)
					if active {
						box = box.Border(2, theme.Primary)
					}
					if box.Clicked() {
						if p.multiple {
							p.toggleEntry(idx)
						} else {
							p.selectEntry(idx)
						}
						p.openPreview(entry)
					}
					box.Children(func() {
						if bitmap := p.thumbFor(entry.Path); bitmap != nil {
							ui.Image(key, *bitmap).Size(thumbRailSize-6, thumbRailSize-6)
							return
						}
						ui.Icon(key, IconActionImage).Size(20, 20).Color(theme.MutedForeground)
					})
				}
			})
		})
	})
}

// decodePickerThumb 把图片解码成长边约 max 的缩略图（预乘 BGRA）。
//
// 先按整数步长抽样再逐点写入：大图（12MP 手机照片）直接全量重采样会卡住
// 后台线程几百毫秒，抽样既能显著提速，缩略图尺寸下也看不出差别。
func decodePickerThumb(path string, maxDim int) *gfx.Bitmap {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		return nil
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil
	}
	step := 1
	for width/step > maxDim || height/step > maxDim {
		step++
	}
	outW, outH := max(width/step, 1), max(height/step, 1)
	pix := make([]byte, outW*outH*4)
	for y := 0; y < outH; y++ {
		for x := 0; x < outW; x++ {
			r, g, b, a := img.At(bounds.Min.X+x*step, bounds.Min.Y+y*step).RGBA()
			i := (y*outW + x) * 4
			pix[i+0] = byte(b >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(r >> 8)
			pix[i+3] = byte(a >> 8)
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: outW, Height: outH, Stride: outW * 4}
}

// pickerCheckbox 画多选行首的勾选框。
//
// 它不挂 Hit：整行已经有唯一的点击目标，点框会命中行本身，
// 既保持「点哪里都能切换选择」，也不给列表引入额外的焦点节点。
func pickerCheckbox(c ui.C, on bool, theme *gfx.Theme) {
	box := ui.Column(c).Size(16, 16).Radius(4).Items(ui.Center).Justify(ui.Center)
	if on {
		box = box.Background(theme.Primary)
	} else {
		box = box.Border(1, theme.Border)
	}
	box.Children(func() {
		if !on {
			return
		}
		ui.Icon(c, IconActionCheck).Size(12, 12).Color(theme.PrimaryForeground)
	})
}

// pickerRowThumb 画文件名左侧的小图；未解码完成时用图片图标占位（不让行高跳动）。
func pickerRowThumb(c ui.C, bitmap *gfx.Bitmap, theme *gfx.Theme) {
	box := ui.Column(c).Size(rowThumbSize, rowThumbSize).Radius(5).
		Items(ui.Center).Justify(ui.Center).Border(1, theme.Border).Background(theme.Card)
	box.Children(func() {
		if bitmap == nil {
			ui.Icon(c, IconActionImage).Size(14, 14).Color(theme.MutedForeground)
			return
		}
		width, height := fitPickerThumb(bitmap.Width, bitmap.Height, rowThumbSize-4)
		ui.Image(c, *bitmap).Size(width, height)
	})
}

// fitPickerThumb 按比例把缩略图收进 maxDim 的方框，小图不放大。
func fitPickerThumb(width, height int, maxDim float32) (float32, float32) {
	if width <= 0 || height <= 0 {
		return maxDim, maxDim
	}
	w, h := float32(width), float32(height)
	scale := maxDim / max(w, h)
	if scale > 1 {
		scale = 1
	}
	return w * scale, h * scale
}
