package lanchat

import (
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 祝福动画：收发带「祝福」类 emoji 的消息时，在消息区中心播一次「放大 + 上浮 + 淡出」，
// 一条消息里有几个就播几次（错峰排队），不阻塞输入、不影响滚动位置。
const (
	blessDuration  = 900 * time.Millisecond
	blessStagger   = 110 * time.Millisecond // 相邻两个动画的错峰
	blessMaxLive   = 5                      // 同时最多几个在播
	blessMaxQueue  = 12                     // 待播队列上限：刷屏时不留一屏的动画慢慢播
	blessEmojiSize = 96                     // 位图取样尺寸（像素）
	blessBaseSize  = 34                     // 屏幕上的基准边长
	blessSpread    = 44                     // 多个动画之间的横向间距
	blessCategory  = "blessing"
)

// blessBurst 是一个正在播（或已排期）的祝福动画。
//
// Start 是 c.Canvas().Now() 的时刻：时钟只来自画布，不用 ticker 或 goroutine，
// 窗口不重绘时动画自然停住，与框架「动画自己请求帧」的约定一致。
type blessBurst struct {
	Name  string
	Start time.Duration
}

// blessingEmojis 返回文本里祝福类 emoji 的名字，按出现次数重复。
//
// 只认 emoji（`assets/emoji/manifest.json` 的 blessing 分类）；表情包尺寸太大，
// 播起来太吵，不参与。
func blessingEmojis(text string) []string {
	if text == "" {
		return nil
	}
	var out []string
	for _, seg := range parseSegments(text) {
		if seg.Kind != segEmoji {
			continue
		}
		if info, ok := lookupEmoji(seg.Name); ok && info.Category == blessCategory {
			out = append(out, seg.Name)
		}
	}
	return out
}

// pushBlessings 把一段文本里的祝福 emoji 排进动画队列。
func (f *Feature) pushBlessings(text string) {
	names := blessingEmojis(text)
	if len(names) == 0 {
		return
	}
	f.blessPending = append(f.blessPending, names...)
	if len(f.blessPending) > blessMaxQueue {
		f.blessPending = f.blessPending[len(f.blessPending)-blessMaxQueue:]
	}
	f.invalidate()
}

// blessPhase 把「已播时长」换算成缩放与不透明度，供绘制与测试共用。
//
// 前 30% 快速放大并保持不透明，之后缓慢放大到 1.7 倍并淡出：
// 先「蹦出来」再飘走，比线性缩放更像一次庆祝。
func blessPhase(elapsed time.Duration) (scale, fade float32) {
	if elapsed < 0 || elapsed >= blessDuration {
		return 0, 0
	}
	t := float32(elapsed) / float32(blessDuration)
	const hold = 0.3
	if t <= hold {
		k := t / hold
		return 0.7 + 0.5*easeOutCubic(k), 1
	}
	k := (t - hold) / (1 - hold)
	return 1.2 + 0.5*easeOutCubic(k), 1 - k
}

// easeOutCubic 是标准的缓出曲线：起步快、收尾慢。
func easeOutCubic(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := 1 - t
	return 1 - u*u*u
}

// blessAnimation 推进祝福动画的排队与退场，返回本轮是否还有动画要画；
// 有动画在跑时逐帧请求重绘。
//
// 这里只管时间线：画由消息列表的 DrawOver 完成（见 chatPane），因为动画要按
// 列表矩形取中心，而列表的矩形只有布局完成后才量得到。列表的 ui.Box 不能存进
// model 留到下一帧再量——Box 只属于声明它的那次绘制（viva vet: kept-context），
// DrawOver 的 d.Rect 才是这一次布局的真实矩形。
func (f *Feature) blessAnimation(c ui.C) bool {
	canvas := c.Canvas()
	if canvas == nil {
		return false
	}
	now := canvas.Now()

	// 起播：队列里的名字按「上一个的起播时刻 + 错峰」排期，同时最多 blessMaxLive 个。
	for len(f.blessPending) > 0 && f.liveBursts(now) < blessMaxLive {
		name := f.blessPending[0]
		f.blessPending = f.blessPending[1:]
		start := now
		if n := len(f.blessBursts); n > 0 {
			if next := f.blessBursts[n-1].Start + blessStagger; next > start {
				start = next
			}
		}
		f.blessBursts = append(f.blessBursts, blessBurst{Name: name, Start: start})
	}

	// 退场：播完的丢掉，剩下的（含还没到点的）都要继续请求帧。
	alive := f.blessBursts[:0]
	for _, burst := range f.blessBursts {
		if now-burst.Start < blessDuration {
			alive = append(alive, burst)
		}
	}
	f.blessBursts = alive
	if len(f.blessBursts) == 0 && len(f.blessPending) == 0 {
		return false
	}
	canvas.RequestFrame()
	return true
}

// liveBursts 数还占着名额的动画（含已排期但未到点的）。
func (f *Feature) liveBursts(now time.Duration) int {
	count := 0
	for _, burst := range f.blessBursts {
		if now-burst.Start < blessDuration {
			count++
		}
	}
	return count
}

// drawBlessings 在一次绘制里画出全部祝福动画。
//
// d 是消息列表的绘制上下文，d.Rect 是列表这一帧的真实矩形：动画以它为舞台居中，
// 并被列表自己的裁剪限制在消息区内，不会压到会话列表、标题页签或输入区。
func (f *Feature) drawBlessings(d *ui.DrawContext, now time.Duration) {
	if len(f.blessBursts) == 0 || d.Rect.Width <= 0 || d.Rect.Height <= 0 {
		return
	}
	centerX := d.Rect.X + d.Rect.Width/2
	centerY := d.Rect.Y + d.Rect.Height*0.42 // 略偏上：不压在输入框与最后一条消息上
	count := len(f.blessBursts)
	for i, burst := range f.blessBursts {
		scale, fade := blessPhase(now - burst.Start)
		if fade <= 0 {
			continue
		}
		bitmap := f.emojiBitmap(burst.Name, blessEmojiSize)
		if bitmap == nil {
			continue
		}
		size := blessBaseSize * scale
		// 横向摊开、纵向随进度上浮，多个动画不会全叠在一个点上。
		offset := (float32(i) - float32(count-1)/2) * blessSpread
		rise := (1 - fade) * 46
		rect := gfx.Rect{
			X:      centerX + offset - size/2,
			Y:      centerY - size/2 - rise,
			Width:  size,
			Height: size,
		}
		halo := d.Theme.Primary
		halo.Alpha *= 0.28 * fade
		haloSize := size * 1.35
		haloRect := gfx.Rect{X: rect.X - (haloSize-size)/2, Y: rect.Y - (haloSize-size)/2, Width: haloSize, Height: haloSize}
		d.Canvas.RoundedOutline(haloRect, haloSize/2, 2, halo)
		// DrawBitmapShaded 的最后一个参数是「淡掉多少」（1 = 全透明），不是不透明度。
		d.Canvas.DrawBitmapShaded(*bitmap, gfx.Rect{Width: float32(bitmap.Width), Height: float32(bitmap.Height)},
			rect, 0, 1-fade)
	}
}
