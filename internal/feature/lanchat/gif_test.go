package lanchat

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/kit"
)

func testGIFPalette() color.Palette {
	return color.Palette{
		color.NRGBA{A: 0},
		color.NRGBA{R: 255, A: 255},
		color.NRGBA{G: 255, A: 255},
		color.NRGBA{B: 255, A: 255},
	}
}

func testGIFFrame(rect image.Rectangle, palette color.Palette, index uint8) *image.Paletted {
	frame := image.NewPaletted(rect, palette)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			frame.SetColorIndex(x, y, index)
		}
	}
	return frame
}

func writeTestGIF(t *testing.T, path string, data gif.GIF) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// assertBitmapColor 检查 gfx.Bitmap 的某个像素（BGRA 预乘）。
func assertBitmapColor(t *testing.T, bmpWidth int, pix []byte, x, y int, want color.NRGBA) {
	t.Helper()
	i := (y*bmpWidth + x) * 4
	got := color.NRGBA{R: pix[i+2], G: pix[i+1], B: pix[i], A: pix[i+3]}
	if got != want {
		t.Fatalf("pixel(%d,%d) = %+v, want %+v", x, y, got, want)
	}
}

func TestDecodeGIFAnimationFramesAndTiming(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "anim.gif")
	palette := testGIFPalette()
	writeTestGIF(t, path, gif.GIF{
		Image: []*image.Paletted{
			testGIFFrame(image.Rect(0, 0, 4, 4), palette, 1),
			testGIFFrame(image.Rect(0, 0, 4, 4), palette, 2),
			testGIFFrame(image.Rect(0, 0, 4, 4), palette, 3),
		},
		Delay: []int{10, 20, 30},
		Config: image.Config{
			ColorModel: palette,
			Width:      4,
			Height:     4,
		},
	})

	anim := decodeGIFAnimation(path, gifPreviewMaxDim)
	if anim == nil {
		t.Fatal("decodeGIFAnimation returned nil")
	}
	if len(anim.frames) != 3 {
		t.Fatalf("frames = %d, want 3", len(anim.frames))
	}
	if anim.total != 600*time.Millisecond {
		t.Fatalf("total = %v, want 600ms", anim.total)
	}
	red := color.NRGBA{R: 255, A: 255}
	green := color.NRGBA{G: 255, A: 255}
	blue := color.NRGBA{B: 255, A: 255}

	cases := []struct {
		elapsed time.Duration
		want    color.NRGBA
		wait    time.Duration
	}{
		{0, red, 100 * time.Millisecond},
		{99 * time.Millisecond, red, time.Millisecond},
		{100 * time.Millisecond, green, 200 * time.Millisecond},
		{300 * time.Millisecond, blue, 300 * time.Millisecond},
		{600 * time.Millisecond, red, 100 * time.Millisecond},
		{-time.Second, red, 100 * time.Millisecond},
	}
	for _, tc := range cases {
		frame, wait := anim.frameAt(tc.elapsed)
		if frame == nil || frame.Width != 4 || frame.Height != 4 {
			t.Fatalf("elapsed %v frame = %+v", tc.elapsed, frame)
		}
		assertBitmapColor(t, frame.Width, frame.Pix, 0, 0, tc.want)
		if wait != tc.wait {
			t.Fatalf("elapsed %v wait = %v, want %v", tc.elapsed, wait, tc.wait)
		}
	}
}

func TestDecodeGIFAnimationDisposal(t *testing.T) {
	dir := t.TempDir()
	palette := testGIFPalette()
	red := color.NRGBA{R: 255, A: 255}
	green := color.NRGBA{G: 255, A: 255}
	transparent := color.NRGBA{}

	t.Run("background clears previous frame", func(t *testing.T) {
		path := filepath.Join(dir, "background.gif")
		writeTestGIF(t, path, gif.GIF{
			Image: []*image.Paletted{
				testGIFFrame(image.Rect(0, 0, 4, 4), palette, 1),
				testGIFFrame(image.Rect(1, 1, 3, 3), palette, 2),
				testGIFFrame(image.Rect(0, 0, 1, 1), palette, 0),
			},
			Delay:    []int{10, 10, 10},
			Disposal: []byte{gif.DisposalNone, gif.DisposalBackground, gif.DisposalNone},
			Config:   image.Config{ColorModel: palette, Width: 4, Height: 4},
		})
		anim := decodeGIFAnimation(path, gifPreviewMaxDim)
		if anim == nil || len(anim.frames) != 3 {
			t.Fatalf("anim = %+v", anim)
		}
		assertBitmapColor(t, 4, anim.frames[0].bitmap.Pix, 0, 0, red)
		assertBitmapColor(t, 4, anim.frames[1].bitmap.Pix, 0, 0, red)
		assertBitmapColor(t, 4, anim.frames[1].bitmap.Pix, 1, 1, green)
		// 第三帧前上一帧按 DisposalBackground 清掉 (1,1)-(3,3)，角落的红色保留。
		assertBitmapColor(t, 4, anim.frames[2].bitmap.Pix, 1, 1, transparent)
		assertBitmapColor(t, 4, anim.frames[2].bitmap.Pix, 0, 0, red)
	})

	t.Run("previous restores canvas", func(t *testing.T) {
		path := filepath.Join(dir, "previous.gif")
		writeTestGIF(t, path, gif.GIF{
			Image: []*image.Paletted{
				testGIFFrame(image.Rect(0, 0, 4, 4), palette, 1),
				testGIFFrame(image.Rect(0, 0, 4, 4), palette, 2),
				testGIFFrame(image.Rect(0, 0, 1, 1), palette, 0),
			},
			Delay:    []int{10, 10, 10},
			Disposal: []byte{gif.DisposalNone, gif.DisposalPrevious, gif.DisposalNone},
			Config:   image.Config{ColorModel: palette, Width: 4, Height: 4},
		})
		anim := decodeGIFAnimation(path, gifPreviewMaxDim)
		if anim == nil || len(anim.frames) != 3 {
			t.Fatalf("anim = %+v", anim)
		}
		assertBitmapColor(t, 4, anim.frames[1].bitmap.Pix, 0, 0, green)
		// DisposalPrevious 恢复到绿色帧之前的红色画布。
		assertBitmapColor(t, 4, anim.frames[2].bitmap.Pix, 0, 0, red)
	})
}

func TestDecodeGIFAnimationBudgetAndDelay(t *testing.T) {
	if got := gifDelay(0); got != 100*time.Millisecond {
		t.Fatalf("gifDelay(0) = %v", got)
	}
	if got := gifDelay(1); got != 100*time.Millisecond {
		t.Fatalf("gifDelay(1) = %v", got)
	}
	if got := gifDelay(2); got != 20*time.Millisecond {
		t.Fatalf("gifDelay(2) = %v", got)
	}
	if got := gifDelay(25); got != 250*time.Millisecond {
		t.Fatalf("gifDelay(25) = %v", got)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "big.gif")
	palette := testGIFPalette()
	frames := make([]*image.Paletted, 0, 40)
	delays := make([]int, 0, 40)
	for i := 0; i < 40; i++ {
		frames = append(frames, testGIFFrame(image.Rect(0, 0, 400, 400), palette, uint8(1+i%3)))
		delays = append(delays, 0)
	}
	writeTestGIF(t, path, gif.GIF{
		Image:  frames,
		Delay:  delays,
		Config: image.Config{ColorModel: palette, Width: 400, Height: 400},
	})
	anim := decodeGIFAnimation(path, gifPreviewMaxDim)
	if anim == nil || len(anim.frames) != 40 {
		t.Fatalf("anim = %+v", anim)
	}
	total := 0
	for _, frame := range anim.frames {
		if frame.bitmap.Width*frame.bitmap.Height*len(anim.frames) > gifMaxTotalPixels {
			t.Fatalf("frame %dx%d over budget", frame.bitmap.Width, frame.bitmap.Height)
		}
		total += frame.bitmap.Width * frame.bitmap.Height
	}
	if total > gifMaxTotalPixels {
		t.Fatalf("total pixels = %d, budget %d", total, gifMaxTotalPixels)
	}
	if anim.frames[0].delay != 100*time.Millisecond {
		t.Fatalf("zero delay = %v, want 100ms", anim.frames[0].delay)
	}
}

func TestPrepareGIFPreservesAnimation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "anim.gif")
	palette := testGIFPalette()
	// 长边 2000 会命中旧的「重编码成 JPEG」分支，GIF 必须原样保留。
	raw := writeTestGIF(t, path, gif.GIF{
		Image: []*image.Paletted{
			testGIFFrame(image.Rect(0, 0, 2000, 100), palette, 1),
			testGIFFrame(image.Rect(0, 0, 2000, 100), palette, 2),
		},
		Delay:  []int{10, 20},
		Config: image.Config{ColorModel: palette, Width: 2000, Height: 100},
	})
	prepared, err := prepareOutgoingFile(path, filepath.Join(dir, "tmp"), true)
	if err != nil {
		t.Fatal(err)
	}
	// 源文件在系统临时目录（t.TempDir）里，会先被原样复制到 DevBox 自有 tmp 再发送，
	// 所以 Path 不要求等于原路径；关键是字节没被重编码（下面的 Size/SHA256 与原始 GIF 一致）。
	if prepared.Path == "" {
		t.Fatalf("GIF has no send path: %+v", prepared)
	}
	if prepared.Name != "anim.gif" || prepared.MIME != "image/gif" {
		t.Fatalf("name/mime = %q / %q", prepared.Name, prepared.MIME)
	}
	if prepared.Width != 2000 || prepared.Height != 100 {
		t.Fatalf("size = %dx%d", prepared.Width, prepared.Height)
	}
	if prepared.Size != int64(len(raw)) || prepared.SHA256 != hashBytes(raw) {
		t.Fatalf("size/sha mismatch: %+v", prepared)
	}
	if len(prepared.Thumb) == 0 {
		t.Fatal("GIF thumbnail should be generated from first frame")
	}
	if decoded := decodeThumbBitmap(prepared.Thumb, 200); decoded == nil {
		t.Fatal("GIF thumbnail should decode")
	}
	// 原文件仍是可播放的多帧 GIF。
	file, err := os.Open(prepared.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoded, err := gif.DecodeAll(file)
	if err != nil || len(decoded.Image) != 2 {
		t.Fatalf("original GIF changed: frames=%d err=%v", len(decoded.Image), err)
	}
}

func TestGIFBubbleAndPreviewFrame(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "anim.gif")
	palette := testGIFPalette()
	writeTestGIF(t, path, gif.GIF{
		Image: []*image.Paletted{
			testGIFFrame(image.Rect(0, 0, 4, 4), palette, 1),
			testGIFFrame(image.Rect(0, 0, 4, 4), palette, 2),
		},
		Delay:  []int{10, 20},
		Config: image.Config{ColorModel: palette, Width: 4, Height: 4},
	})
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.ident = Identity{NodeID: "self"}
	msg := Message{
		ID: "gif-1", ConvID: "d:self:peer", From: "peer", Kind: MsgKindImage,
		TS: time.Now(),
		File: &FileMeta{
			Name: "anim.gif", MIME: "image/gif", LocalPath: path,
			Size: 100, State: FileStateDone,
		},
	}

	first := feature.gifImageFrame(nil, "bubble:"+msg.ID, msg, gifBubbleMaxDim, 0)
	if first == nil {
		t.Fatal("bubble frame is nil")
	}
	assertBitmapColor(t, first.Width, first.Pix, 0, 0, color.NRGBA{R: 255, A: 255})

	second := feature.gifImageFrame(nil, "bubble:"+msg.ID, msg, gifBubbleMaxDim, 150*time.Millisecond)
	if second == nil {
		t.Fatal("second bubble frame is nil")
	}
	assertBitmapColor(t, second.Width, second.Pix, 0, 0, color.NRGBA{G: 255, A: 255})

	feature.openImagePreview(msg)
	if feature.previewBMP == nil || !feature.imagePreview.IsOpen() || feature.previewMsg.ID != msg.ID {
		t.Fatalf("preview state = %+v", feature.previewMsg)
	}
	preview := feature.gifImageFrame(nil, "preview:"+msg.ID, msg, gifPreviewMaxDim, 0)
	if preview == nil {
		t.Fatal("preview frame is nil")
	}
	assertBitmapColor(t, preview.Width, preview.Pix, 0, 0, color.NRGBA{R: 255, A: 255})
}

func TestGIFCacheEvictsOldest(t *testing.T) {
	feature := New(Deps{})
	for i := 0; i < gifMaxCacheItems+2; i++ {
		feature.storeGIFCache("bubble:"+string(rune('a'+i)), gifCacheEntry{})
	}
	if len(feature.gifCache) != gifMaxCacheItems {
		t.Fatalf("cache size = %d, want %d", len(feature.gifCache), gifMaxCacheItems)
	}
	if _, ok := feature.gifCache["bubble:a"]; ok {
		t.Fatal("oldest entry should be evicted")
	}
	if _, ok := feature.gifCache["bubble:b"]; ok {
		t.Fatal("second oldest entry should be evicted")
	}
}

// TestGIFCacheByteBudget 守住「条数没超但字节超了也要淘汰」，且预览项同样参与淘汰。
func TestGIFCacheByteBudget(t *testing.T) {
	feature := New(Deps{})
	// 每条 20MB：两条就到 40MB（没超 48MB），三条就超预算必须淘汰最早的那条。
	each := int64(20 << 20)
	for i := 0; i < 3; i++ {
		key := "bubble:" + string(rune('a'+i))
		if i == 2 {
			key = "preview:a" // 预览项不豁免
		}
		feature.storeGIFCache(key, gifCacheEntry{bytes: each})
	}
	if len(feature.gifCache) != 2 {
		t.Fatalf("cache size = %d, want 2 (48MB 预算 / 20MB 每条)", len(feature.gifCache))
	}
	if _, ok := feature.gifCache["bubble:a"]; ok {
		t.Fatal("oldest entry should be evicted by byte budget")
	}
	if _, ok := feature.gifCache["bubble:b"]; !ok {
		t.Fatal("newer entry should stay")
	}
	if _, ok := feature.gifCache["preview:a"]; !ok {
		t.Fatal("the entry being stored must stay")
	}
	if got := feature.gifCacheBytes(); got != 2*each {
		t.Fatalf("cache bytes = %d, want %d", got, 2*each)
	}
}
