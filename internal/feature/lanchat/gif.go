package lanchat

import (
	"image"
	"image/draw"
	"image/gif"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
)

// GIF 动图播放的预算与尺寸。
//
// 帧数据全部解好放内存：限制帧数与总像素（约 32MB），超了按比例缩小帧尺寸，
// 避免几 MB 的大动图把几百帧原尺寸位图全压在内存里。
const (
	gifMaxFrames      = 180
	gifMaxTotalPixels = 8 << 20
	gifBubbleMaxDim   = 360
	gifPreviewMaxDim  = 1200
	gifMinDelay       = 20 * time.Millisecond
	gifDefaultDelay   = 100 * time.Millisecond
	gifMaxCacheItems  = 8
	// gifMaxCacheBytes 是全部缓存动图的总字节预算。
	// 条数上限（8）乘以单条上限（32MB）理论上能到 224MB，必须再用字节预算压住。
	gifMaxCacheBytes = 48 << 20
)

type gifFrame struct {
	bitmap *gfx.Bitmap
	delay  time.Duration
}

// gifAnimation 是一份解码好的 GIF：每帧都是整幅画布合成后的位图。
type gifAnimation struct {
	frames []gifFrame
	total  time.Duration
}

// bytes 返回这份动画全部帧位图占用的像素缓冲字节数。
func (a *gifAnimation) bytes() int64 {
	if a == nil {
		return 0
	}
	var total int64
	for _, frame := range a.frames {
		total += bitmapBytes(frame.bitmap)
	}
	return total
}

// gifCacheEntry 缓存一条消息解码好的动图；path/mod/size/maxDim 任一变化即失效。
type gifCacheEntry struct {
	path   string
	mod    time.Time
	size   int64
	maxDim int
	anim   *gifAnimation
	start  time.Duration // 动画起点（画布时钟）
	seq    int           // 写入序号，缓存满时淘汰最早的
	bytes  int64         // 该条目位图字节数，用于总预算淘汰
}

func (a *gifAnimation) animated() bool {
	return a != nil && len(a.frames) > 1 && a.total > 0
}

// frameAt 按已播时长取当前帧，并返回距离下一帧的等待时间。
func (a *gifAnimation) frameAt(elapsed time.Duration) (*gfx.Bitmap, time.Duration) {
	if a == nil || len(a.frames) == 0 {
		return nil, 0
	}
	if !a.animated() {
		return a.frames[0].bitmap, 0
	}
	if elapsed < 0 {
		elapsed = 0
	}
	t := elapsed % a.total
	var acc time.Duration
	for _, frame := range a.frames {
		next := acc + frame.delay
		if t < next {
			return frame.bitmap, next - t
		}
		acc = next
	}
	last := a.frames[len(a.frames)-1]
	return last.bitmap, last.delay
}

// gifDelay 把 GIF 的厘秒延迟换算成时长；0/1 按浏览器口径兜底为 100ms。
func gifDelay(centiseconds int) time.Duration {
	if centiseconds <= 1 {
		return gifDefaultDelay
	}
	return time.Duration(centiseconds) * 10 * time.Millisecond
}

// isGIFFile 通过文件魔数判断是不是 GIF（不信任扩展名）。
func isGIFFile(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var header [6]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return false
	}
	sig := string(header[:])
	return sig == "GIF87a" || sig == "GIF89a"
}

// decodeGIFAnimation 解码整段 GIF 并按 Disposal 合成每帧，输出最长边不超过 maxDim
// 的位图帧；不是 GIF、损坏或没有帧时返回 nil。
func decodeGIFAnimation(path string, maxDim int) *gifAnimation {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := gif.DecodeAll(file)
	if err != nil || len(data.Image) == 0 {
		return nil
	}
	width, height := data.Config.Width, data.Config.Height
	if width <= 0 || height <= 0 {
		return nil
	}
	count := len(data.Image)
	if count > gifMaxFrames {
		count = gifMaxFrames
	}
	if maxDim <= 0 {
		maxDim = gifPreviewMaxDim
	}

	scale := 1.0
	if longest := max(width, height); longest > maxDim {
		scale = float64(maxDim) / float64(longest)
	}
	for count > 1 && scaledGIFPixels(width, height, scale)*float64(count) > gifMaxTotalPixels {
		scale *= 0.85
		if scale < 0.02 {
			break
		}
	}
	outW := max(int(math.Round(float64(width)*scale)), 1)
	outH := max(int(math.Round(float64(height)*scale)), 1)

	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	var previous *image.RGBA
	var prevDisposal byte
	var prevRect image.Rectangle

	anim := &gifAnimation{frames: make([]gifFrame, 0, count)}
	for i := 0; i < count; i++ {
		src := data.Image[i]
		if i > 0 {
			switch prevDisposal {
			case gif.DisposalBackground:
				draw.Draw(canvas, prevRect.Intersect(canvas.Bounds()), image.Transparent, image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				if previous != nil {
					copy(canvas.Pix, previous.Pix)
				}
			}
		}
		disposal := byte(gif.DisposalNone)
		if i < len(data.Disposal) {
			disposal = data.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			if previous == nil {
				previous = image.NewRGBA(canvas.Bounds())
			}
			copy(previous.Pix, canvas.Pix)
		}
		draw.Draw(canvas, src.Bounds(), src, src.Bounds().Min, draw.Over)
		bitmap := gifBitmapScaled(canvas, outW, outH)
		if bitmap == nil {
			return nil
		}
		delay := gifDefaultDelay
		if i < len(data.Delay) {
			delay = gifDelay(data.Delay[i])
		}
		if delay < gifMinDelay {
			delay = gifMinDelay
		}
		anim.frames = append(anim.frames, gifFrame{bitmap: bitmap, delay: delay})
		anim.total += delay
		prevDisposal = disposal
		prevRect = src.Bounds()
	}
	return anim
}

func scaledGIFPixels(width, height int, scale float64) float64 {
	return float64(width) * scale * float64(height) * scale
}

// gifBitmapScaled 把合成好的整幅画布按目标尺寸输出为预乘 BGRA 位图。
func gifBitmapScaled(src *image.RGBA, width, height int) *gfx.Bitmap {
	if width == src.Bounds().Dx() && height == src.Bounds().Dy() {
		return bitmapFromRGBA(src)
	}
	return bitmapFromRGBA(resizeBilinear(src, width, height))
}

// bitmapFromRGBA 直接拷贝预乘 RGBA 像素为 gfx.Bitmap 的 BGRA 顺序。
func bitmapFromRGBA(src *image.RGBA) *gfx.Bitmap {
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil
	}
	pix := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		row := src.Pix[(bounds.Min.Y-src.Rect.Min.Y+y)*src.Stride+(bounds.Min.X-src.Rect.Min.X)*4:]
		dst := pix[y*width*4:]
		for x := 0; x < width; x++ {
			s := row[x*4:]
			i := x * 4
			dst[i+0] = s[2]
			dst[i+1] = s[1]
			dst[i+2] = s[0]
			dst[i+3] = s[3]
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: width, Height: height, Stride: width * 4}
}

// messageIsGIF 判断消息图片是否按动图链路处理。
func messageIsGIF(msg Message) bool {
	if msg.File == nil {
		return false
	}
	if strings.EqualFold(msg.File.MIME, "image/gif") {
		return true
	}
	return strings.EqualFold(fileExt(msg.File.Name), ".gif") ||
		strings.EqualFold(fileExt(msg.File.LocalPath), ".gif")
}

func fileExt(path string) string {
	idx := strings.LastIndexByte(path, '.')
	if idx < 0 {
		return ""
	}
	return path[idx:]
}

// localGIFState 取（必要时解码并缓存）某条消息对应 GIF 的动画与起始时钟。
//
// 返回 nil 动画表示不是 GIF 或解码失败，调用方退回首帧静态显示。
func (f *Feature) localGIFState(key, path string, maxDim int, now time.Duration) (*gifAnimation, time.Duration) {
	if strings.TrimSpace(path) == "" {
		return nil, 0
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, 0
	}
	if entry, ok := f.gifCache[key]; ok &&
		entry.path == path && entry.size == info.Size() && entry.mod.Equal(info.ModTime()) && entry.maxDim == maxDim {
		return entry.anim, entry.start
	}
	var anim *gifAnimation
	if isGIFFile(path) {
		anim = decodeGIFAnimation(path, maxDim)
	}
	entry := gifCacheEntry{
		path: path, mod: info.ModTime(), size: info.Size(), maxDim: maxDim,
		anim: anim, start: now, bytes: anim.bytes(),
	}
	f.storeGIFCache(key, entry)
	return entry.anim, entry.start
}

// storeGIFCache 写入缓存，按「条数上限 + 总字节预算」淘汰最早写入的条目。
//
// 正在写入的这一条永远保留（它是调用方这一帧要播的）；淘汰不跳过预览项——
// 预览动图往往最大，跳过它等于把预算放空。
func (f *Feature) storeGIFCache(key string, entry gifCacheEntry) {
	if f.gifCache == nil {
		f.gifCache = map[string]gifCacheEntry{}
	}
	f.gifSeq++
	entry.seq = f.gifSeq
	f.gifCache[key] = entry
	f.evictGIFCache(key)
}

// evictGIFCache 淘汰除 keep 以外最久写入的条目，直到条数与总字节都满足上限。
func (f *Feature) evictGIFCache(keep string) {
	for {
		overItems := len(f.gifCache) > gifMaxCacheItems
		overBytes := f.gifCacheBytes() > gifMaxCacheBytes
		if !overItems && !overBytes {
			return
		}
		victimKey, victimSeq := "", 0
		for candidate, cached := range f.gifCache {
			if candidate == keep {
				continue
			}
			if victimKey == "" || cached.seq < victimSeq {
				victimKey, victimSeq = candidate, cached.seq
			}
		}
		if victimKey == "" {
			return
		}
		delete(f.gifCache, victimKey)
	}
}

// gifCacheBytes 返回全部缓存动图的位图总字节数。
func (f *Feature) gifCacheBytes() int64 {
	var total int64
	for _, cached := range f.gifCache {
		total += cached.bytes
	}
	return total
}

// dropGIFCache 删除一条缓存（关闭预览、阅后即焚销毁时调用）。
func (f *Feature) dropGIFCache(key string) {
	delete(f.gifCache, key)
}

// gifImageFrame 返回一条图片消息此刻应显示的帧；多帧动图按画布时钟预约下一帧。
func (f *Feature) gifImageFrame(canvas *gfx.Canvas, key string, msg Message, maxDim int, now time.Duration) *gfx.Bitmap {
	if msg.File == nil || msg.File.LocalPath == "" || !messageIsGIF(msg) {
		return nil
	}
	anim, start := f.localGIFState(key, msg.File.LocalPath, maxDim, now)
	if anim == nil || len(anim.frames) == 0 {
		return nil
	}
	bitmap, wait := anim.frameAt(now - start)
	if bitmap == nil {
		return nil
	}
	if anim.animated() && canvas != nil && canvas.HasClock() {
		if wait <= 0 {
			wait = gifMinDelay
		}
		canvas.RequestFrameIn(wait)
	}
	return bitmap
}
