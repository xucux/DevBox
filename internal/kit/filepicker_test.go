package kit

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
)

func TestPickerAllows(t *testing.T) {
	if !pickerAllows("photo.PNG", []string{"*.png;*.jpg"}) {
		t.Fatal("uppercase extension should match")
	}
	if pickerAllows("notes.txt", []string{"*.png;*.jpg"}) {
		t.Fatal("txt should be filtered out")
	}
	if !pickerAllows("anything.bin", nil) || !pickerAllows("anything.bin", []string{"*.*"}) {
		t.Fatal("all-files filter should allow everything")
	}
}

func TestReadPickerEntriesSortsDirsFirstAndFilters(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "b.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	entries, err := readPickerEntries(dir, []string{"*.png"})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
	if !entries[0].Dir || entries[0].Name != "sub" {
		t.Fatalf("folders must come first: %+v", entries)
	}
	if entries[1].Name != "b.png" {
		t.Fatalf("filtered file = %+v", entries[1])
	}
}

func TestPickerConfirmReturnsPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "pick.png")
	if err := os.WriteFile(target, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	var picked string
	OpenFilePicker(FilePickerOptions{
		InitialDir: dir,
		Patterns:   []string{"*.png"},
		OnPick:     func(path string) { picked = path },
	})
	defer func() {
		filePicker.mu.Lock()
		filePicker.open = false
		filePicker.onPick = nil
		filePicker.mu.Unlock()
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		filePicker.mu.Lock()
		ready := len(filePicker.entries) == 1
		filePicker.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	filePicker.mu.Lock()
	if len(filePicker.entries) != 1 || filePicker.entries[0].Name != "pick.png" {
		filePicker.mu.Unlock()
		t.Fatalf("entries = %+v", filePicker.entries)
	}
	filePicker.selected = 0
	filePicker.mu.Unlock()
	filePicker.confirm()
	if picked != target {
		t.Fatalf("picked = %q, want %q", picked, target)
	}
}

func waitImageEntries(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		imagePicker.mu.Lock()
		ready := len(imagePicker.entries) == want
		imagePicker.mu.Unlock()
		if ready {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	imagePicker.mu.Lock()
	defer imagePicker.mu.Unlock()
	t.Fatalf("image entries = %+v", imagePicker.entries)
}

func waitPickerEntries(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		filePicker.mu.Lock()
		ready := len(filePicker.entries) == want
		filePicker.mu.Unlock()
		if ready {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	filePicker.mu.Lock()
	defer filePicker.mu.Unlock()
	t.Fatalf("entries = %+v", filePicker.entries)
}

func TestPickerMultipleSelectionAndLimit(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.png", "b.png", "c.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var picked []string
	OpenFilePicker(FilePickerOptions{
		InitialDir: dir,
		Multiple:   true,
		MaxCount:   2,
		OnPickMany: func(paths []string) { picked = paths },
	})
	defer func() {
		filePicker.mu.Lock()
		filePicker.open = false
		filePicker.onPickMany = nil
		filePicker.mu.Unlock()
	}()
	waitPickerEntries(t, 3)

	filePicker.toggleEntry(0)
	filePicker.toggleEntry(1)
	filePicker.toggleEntry(2)
	filePicker.mu.Lock()
	count := len(filePicker.picked)
	limitNotice := filePicker.notice
	filePicker.mu.Unlock()
	if count != 2 || limitNotice == "" {
		t.Fatalf("picked = %d, notice = %q", count, limitNotice)
	}

	filePicker.confirm()
	if len(picked) != 2 {
		t.Fatalf("picked paths = %+v", picked)
	}
}

func TestPickerPreviewTextAndImage(t *testing.T) {
	dir := t.TempDir()
	code := filepath.Join(dir, "main.go")
	if err := os.WriteFile(code, []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, truncated, err := readPickerText(code)
	if err != nil || truncated || len(lines) != 5 || lines[0] != "package main" {
		t.Fatalf("text preview = %+v, truncated=%v, err=%v", lines, truncated, err)
	}

	binary := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(binary, []byte{'a', 0, 'b'}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readPickerText(binary); err == nil {
		t.Fatal("binary preview should be unsupported")
	}

	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(imagePath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	bitmap := decodePickerBitmap(imagePath)
	if bitmap == nil || bitmap.Width != 4 || bitmap.Height != 3 {
		t.Fatalf("bitmap = %+v", bitmap)
	}
}

func TestImageOnlyPickerFiltersAndRejects(t *testing.T) {
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "a.PNG")
	textPath := filepath.Join(dir, "b.txt")
	for _, path := range []string{imagePath, textPath} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := readPickerEntries(dir, ImagePatterns)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "a.PNG" {
		t.Fatalf("image-only entries = %+v", entries)
	}
	if !IsImagePath("photo.JPEG") || !IsImagePath("x.gif") {
		t.Fatal("supported image extensions must be accepted")
	}
	if IsImagePath("clip.bmp") || IsImagePath("notes.txt") {
		t.Fatal("unsupported extensions must be rejected")
	}

	var picked string
	OpenImagePicker(ImagePickerOptions{
		InitialDir: dir,
		OnPick:     func(path string) { picked = path },
	})
	defer func() {
		imagePicker.mu.Lock()
		imagePicker.open = false
		imagePicker.onPick = nil
		imagePicker.mu.Unlock()
	}()
	// 图片选择器与文件选择器互不影响：文件选择器此时不应被打开。
	filePicker.mu.Lock()
	fileOpen := filePicker.open
	filePicker.mu.Unlock()
	if fileOpen {
		t.Fatal("opening the image picker must not touch the file picker")
	}
	waitImageEntries(t, 1)
	imagePicker.mu.Lock()
	// 模拟历史遗留/外部写入的非图片选中项：确认时仍必须拒绝。
	imagePicker.entries = append(imagePicker.entries, pickerEntry{Name: "b.txt", Path: textPath})
	imagePicker.selected = 1
	imagePicker.mu.Unlock()
	imagePicker.confirm()
	imagePicker.mu.Lock()
	notice := imagePicker.notice
	open := imagePicker.open
	imagePicker.mu.Unlock()
	if picked != "" || notice != imagePicker.labels.NotImage || !open {
		t.Fatalf("picked = %q, notice = %q, open = %v", picked, notice, open)
	}
}

// 缩略图：长边必须收到 128 以内，损坏/伪装成图片的文件直接返回 nil。
func TestDecodePickerThumb(t *testing.T) {
	dir := t.TempDir()
	bigPath := filepath.Join(dir, "big.png")
	img := image.NewNRGBA(image.Rect(0, 0, 640, 320))
	for y := 0; y < 320; y++ {
		for x := 0; x < 640; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x % 255), uint8(y % 255), 200, 255})
		}
	}
	file, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()

	thumb := decodePickerThumb(bigPath, thumbDecodePixels)
	if thumb == nil {
		t.Fatal("应当能解码出缩略图")
	}
	if thumb.Width > thumbDecodePixels || thumb.Height > thumbDecodePixels {
		t.Fatalf("缩略图尺寸 %dx%d 超过上限 %d", thumb.Width, thumb.Height, thumbDecodePixels)
	}
	if thumb.Width*3 != thumb.Height*6 {
		t.Fatalf("缩略图应保持 2:1 宽高比，得到 %dx%d", thumb.Width, thumb.Height)
	}

	badPath := filepath.Join(dir, "fake.png")
	if err := os.WriteFile(badPath, []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if bitmap := decodePickerThumb(badPath, thumbDecodePixels); bitmap != nil {
		t.Fatal("损坏文件不应生成缩略图")
	}
}

// 开关缩略图会清缓存；关闭后不再生成。
func TestToggleThumbsResetsCache(t *testing.T) {
	p := &filePickerState{selected: -1, picked: map[string]bool{}}
	entries := []pickerEntry{{Name: "a.png", Path: "a.png"}}
	p.toggleThumbs(entries)
	if !p.thumbsOn() {
		t.Fatal("第一次切换应当打开缩略图")
	}
	p.thumbMu.Lock()
	p.thumbSet = map[string]*gfx.Bitmap{"a.png": {Width: 1, Height: 1}}
	p.thumbMu.Unlock()

	p.toggleThumbs(entries)
	if p.thumbsOn() {
		t.Fatal("第二次切换应当关闭缩略图")
	}
	if p.thumbFor("a.png") != nil {
		t.Fatal("切换时应当清掉缩略图缓存")
	}
}
