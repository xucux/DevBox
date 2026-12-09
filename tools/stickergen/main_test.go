package main

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// synthGrid 造一张 6×4 宫格：白底、格间 20px 白缝，每格中央一块彩色方块。
func synthGrid(t *testing.T, path string, cellW, cellH, gutter, inset int) {
	t.Helper()
	width := gridCols*cellW + (gridCols+1)*gutter
	height := gridRows*cellH + (gridRows+1)*gutter
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for row := 0; row < gridRows; row++ {
		for col := 0; col < gridCols; col++ {
			x0 := gutter + col*(cellW+gutter) + inset
			y0 := gutter + row*(cellH+gutter) + inset
			block := image.Rect(x0, y0, x0+cellW-2*inset, y0+cellH-2*inset)
			shade := color.RGBA{R: uint8(40 + (row*gridCols+col)*7%200), G: uint8(60 + col*30), B: uint8(90 + row*40), A: 255}
			for y := block.Min.Y; y < block.Max.Y; y++ {
				for x := block.Min.X; x < block.Max.X; x++ {
					img.SetRGBA(x, y, shade)
				}
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := jpeg.Encode(file, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
}

func TestCutCellsDetectsGrid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pack.jpg")
	const cellW, cellH, gutter, inset = 220, 280, 20, 30
	synthGrid(t, path, cellW, cellH, gutter, inset)

	img, err := loadRGBA(path)
	if err != nil {
		t.Fatal(err)
	}
	cells, detect := cutCells(img)
	if detect != "grid" {
		t.Fatalf("detect = %q, want grid", detect)
	}
	if len(cells) != gridCols*gridRows {
		t.Fatalf("cells = %d, want %d", len(cells), gridCols*gridRows)
	}
	for i, cell := range cells {
		if cell.Dx() <= 0 || cell.Dy() <= 0 {
			t.Fatalf("cell %d 为空: %v", i, cell)
		}
	}

	// 第一格裁边后应该贴着彩色方块（外加 trimPad）；JPEG 在白底上会留下几像素噪点，容差 8px。
	first := trimWhite(img, cells[0])
	x0, y0 := gutter+inset, gutter+inset
	want := image.Rect(x0-trimPad, y0-trimPad, x0+cellW-2*inset+trimPad, y0+cellH-2*inset+trimPad).Intersect(cells[0])
	if first.Empty() || !first.In(first) {
		t.Fatalf("trimWhite = %v，不在格内", first)
	}
	if abs(first.Min.X-want.Min.X) > 8 || abs(first.Min.Y-want.Min.Y) > 8 ||
		abs(first.Max.X-want.Max.X) > 8 || abs(first.Max.Y-want.Max.Y) > 8 {
		t.Fatalf("trimWhite = %v, want ≈ %v", first, want)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestCutCellsFallsBackToUniform(t *testing.T) {
	// 全白图没有任何白缝之外的边界，检测结果不可信 → 回退等分。
	img := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	cells, detect := cutCells(img)
	if detect != "uniform" {
		t.Fatalf("detect = %q, want uniform", detect)
	}
	if len(cells) != gridCols*gridRows {
		t.Fatalf("cells = %d, want %d", len(cells), gridCols*gridRows)
	}
}

func TestRunWritesManifest(t *testing.T) {
	src := t.TempDir()
	out := filepath.Join(t.TempDir(), "sticker")
	synthGrid(t, filepath.Join(src, "a.jpg"), 220, 280, 20, 30)
	synthGrid(t, filepath.Join(src, "b.jpg"), 220, 280, 20, 30)

	if err := generate(src, out, 96, 85); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("manifest 为空")
	}
	for _, id := range []string{"p01-01", "p01-24", "p02-01", "p02-24"} {
		if _, err := os.Stat(filepath.Join(out, id[:3], id+".jpg")); err != nil {
			t.Fatalf("缺少 %s: %v", id, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "p03")); err == nil {
		t.Fatal("不应该出现 p03")
	}
}

func TestResizeFitKeepsAspect(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	out := resizeFit(img, 160)
	if out.Bounds().Dx() != 160 || out.Bounds().Dy() != 80 {
		t.Fatalf("resizeFit = %v, want 160x80", out.Bounds())
	}
	same := resizeFit(img, 800)
	if same.Bounds().Dx() != 400 {
		t.Fatalf("不该放大: %v", same.Bounds())
	}
}
