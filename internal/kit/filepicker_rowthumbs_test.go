package kit

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPickerRowThumbsDecodeAndToggle 覆盖行内小图的默认开启、后台解码与关闭后的缓存保留。
func TestPickerRowThumbsDecodeAndToggle(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.png", "b.png"} {
		path := filepath.Join(dir, name)
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 64, 32))
		for y := 0; y < 32; y++ {
			for x := 0; x < 64; x++ {
				img.Set(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 8), B: 0x40, A: 0xff})
			}
		}
		if err := png.Encode(file, img); err != nil {
			file.Close()
			t.Fatal(err)
		}
		file.Close()
	}

	OpenImagePicker(ImagePickerOptions{InitialDir: dir, Multiple: true})
	defer func() {
		imagePicker.mu.Lock()
		imagePicker.open = false
		imagePicker.onPickMany = nil
		imagePicker.rowThumbs = true
		imagePicker.thumbSeq++
		imagePicker.mu.Unlock()
		imagePicker.resetThumbs()
	}()

	waitImageEntries(t, 2)
	// 网格视图默认开启、同样需要缩略图；本用例只验证轨道 / 行内两个开关的联动，
	// 先切到列表视图，避免网格让 wantThumbnails 恒为真。
	imagePicker.setGrid(false)
	defer imagePicker.setGrid(true)
	if !imagePicker.rowThumbsOn() {
		t.Fatal("行内小图应默认打开")
	}
	if !imagePicker.wantThumbnails() {
		t.Fatal("轨道关、行内开时仍应生成缩略图")
	}

	// 后台解码：等第一张出现，缩略图长边不应超过解码上限。
	deadline := time.Now().Add(2 * time.Second)
	var bitmap = imagePicker.thumbFor(filepath.Join(dir, "a.png"))
	for bitmap == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		bitmap = imagePicker.thumbFor(filepath.Join(dir, "a.png"))
	}
	if bitmap == nil {
		t.Fatal("行内小图未生成")
	}
	if bitmap.Width > thumbDecodePixels || bitmap.Height > thumbDecodePixels {
		t.Fatalf("缩略图尺寸 = %dx%d，超过 %d", bitmap.Width, bitmap.Height, thumbDecodePixels)
	}

	// 关掉行内小图：不再需要缩略图，但共享缓存要留给「轨道」再次打开时复用。
	imagePicker.toggleRowThumbs(nil)
	if imagePicker.rowThumbsOn() {
		t.Fatal("切换后应为关闭")
	}
	if imagePicker.wantThumbnails() {
		t.Fatal("两处都关时不应再需要缩略图")
	}
	if !imagePicker.hasThumbs() {
		t.Fatal("关闭行内小图不应清掉共享缓存")
	}
}
