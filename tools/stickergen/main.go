// Command stickergen 把「表情包」目录里的宫格图切成单张表情并生成清单。
//
// 用法：
//
//	go run tools/stickergen/main.go -src 表情包 -out assets/sticker -max 160 -q 88
//
// 源图每张是 6 列 × 4 行宫格（白底、格间有白缝）。工具自动检测白缝切格，裁掉每格自身的白边，
// 等比缩到长边 -max 后按 JPEG 写出，并生成 manifest.json 供客户端内嵌与检索。
// 只依赖标准库：tools 目录不能 import internal 包。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 切格与裁边的经验阈值。
const (
	whiteLevel     = 245    // R/G/B 都 >= 该值算「近白」
	whiteRatio     = 0.985  // 一整行/列里近白像素占比达到该值才算白缝
	sampleStep     = 4      // 白缝检测的采样步长（像素）
	minRunWidth    = 8      // 白缝最窄宽度，低于它的连续白段视为图内留白
	minContentHits = 2      // 一行/列里至少这么多个非白像素才算有内容（滤 JPEG 噪点）
	trimPad        = 4      // 裁边后四周保留的像素
	minImageDim    = 1000   // 源图短边下限，过小的图直接判失败
	gridCols       = 6      // 每张源图的列数
	gridRows       = 4      // 每张源图的行数
	manifestVer    = 1      // 清单结构版本
)

// run 是一段连续的近白区间（闭区间）。
type run struct {
	Start int
	End   int
}

// stickerEntry 是清单里的一张表情包。
type stickerEntry struct {
	ID     string `json:"id"`
	Pack   string `json:"pack"`
	Index  int    `json:"index"`
	File   string `json:"file"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// packEntry 记录一个包的来源与切法，便于人工复核。
type packEntry struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Detect string `json:"detect"` // grid | uniform
	Count  int    `json:"count"`
}

// manifest 是 assets/sticker/manifest.json 的结构。
type manifest struct {
	Version  int            `json:"version"`
	Packs    []packEntry    `json:"packs"`
	Stickers []stickerEntry `json:"stickers"`
}

func main() {
	src := flag.String("src", "表情包", "宫格源图目录")
	out := flag.String("out", filepath.Join("assets", "sticker"), "输出目录")
	maxDim := flag.Int("max", 160, "输出图片长边上限")
	quality := flag.Int("q", 88, "JPEG 质量")
	flag.Parse()

	if err := generate(*src, *out, *maxDim, *quality); err != nil {
		fmt.Fprintln(os.Stderr, "stickergen:", err)
		os.Exit(1)
	}
}

// generate 读取源目录、逐张切格并写出清单；任何一张失败都整体失败，不留半成品清单。
func generate(srcDir, outDir string, maxDim, quality int) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return fmt.Errorf("读取源目录 %s 失败: %w", srcDir, err)
	}
	var sources []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
			continue
		}
		sources = append(sources, entry.Name())
	}
	sort.Strings(sources)
	if len(sources) == 0 {
		return fmt.Errorf("源目录 %s 里没有图片", srcDir)
	}

	// 输出目录整体重建：避免上一轮残留的旧包混进清单。
	if err := os.RemoveAll(outDir); err != nil {
		return fmt.Errorf("清理输出目录 %s 失败: %w", outDir, err)
	}

	doc := manifest{Version: manifestVer}
	for i, name := range sources {
		packID := fmt.Sprintf("p%02d", i+1)
		img, loadErr := loadRGBA(filepath.Join(srcDir, name))
		if loadErr != nil {
			return fmt.Errorf("读取 %s 失败: %w", name, loadErr)
		}
		bounds := img.Bounds()
		if bounds.Dx() < minImageDim || bounds.Dy() < minImageDim {
			return fmt.Errorf("%s 尺寸过小（%dx%d），疑似不是宫格图", name, bounds.Dx(), bounds.Dy())
		}

		cells, detect := cutCells(img)
		packDir := filepath.Join(outDir, packID)
		if err := os.MkdirAll(packDir, 0o755); err != nil {
			return fmt.Errorf("创建 %s 失败: %w", packDir, err)
		}

		count := 0
		for index, cell := range cells {
			trimmed := trimWhite(img, cell)
			if trimmed.Empty() {
				return fmt.Errorf("%s 第 %d 格裁边后为空", name, index+1)
			}
			scaled := resizeFit(crop(img, trimmed), maxDim)
			data := encodeJPEG(scaled, quality)
			if len(data) == 0 {
				return fmt.Errorf("%s 第 %d 格编码失败", name, index+1)
			}
			id := fmt.Sprintf("%s-%02d", packID, index+1)
			rel := filepath.ToSlash(filepath.Join(packID, id+".jpg"))
			if err := os.WriteFile(filepath.Join(outDir, filepath.FromSlash(rel)), data, 0o644); err != nil {
				return fmt.Errorf("写入 %s 失败: %w", rel, err)
			}
			doc.Stickers = append(doc.Stickers, stickerEntry{
				ID:     id,
				Pack:   packID,
				Index:  index + 1,
				File:   rel,
				Width:  scaled.Bounds().Dx(),
				Height: scaled.Bounds().Dy(),
			})
			count++
		}
		doc.Packs = append(doc.Packs, packEntry{ID: packID, Source: name, Detect: detect, Count: count})
		fmt.Printf("%s → %s：%d 张（%s）\n", name, packID, count, detect)
	}

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化清单失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "manifest.json"), append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("写入清单失败: %w", err)
	}
	fmt.Printf("共 %d 张表情包，清单已写入 %s\n", len(doc.Stickers), filepath.Join(outDir, "manifest.json"))
	return nil
}

// loadRGBA 解码图片并转成 RGBA，后续像素扫描直接走 Pix。
func loadRGBA(path string) (*image.RGBA, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		return nil, err
	}
	bounds := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(dst, dst.Bounds(), img, bounds.Min, draw.Src)
	return dst, nil
}

// cutCells 按白缝切格：每条期望分界线吸附到最近的白缝，吸附不到就按等分切，并在返回值里标明切法。
func cutCells(img *image.RGBA) ([]image.Rectangle, string) {
	colRuns, rowRuns := detectRuns(img)
	cols, colSnap := splitAxis(colRuns, img.Bounds().Dx(), gridCols)
	rows, rowSnap := splitAxis(rowRuns, img.Bounds().Dy(), gridRows)

	detect := "grid"
	switch {
	case colSnap == 0 && rowSnap == 0:
		detect = "uniform"
	case colSnap < gridCols-1 || rowSnap < gridRows-1:
		detect = "mixed"
	}

	out := make([]image.Rectangle, 0, gridCols*gridRows)
	for _, row := range rows {
		for _, col := range cols {
			out = append(out, image.Rect(col.Start, row.Start, col.End+1, row.End+1))
		}
	}
	return out, detect
}

// splitAxis 把一条轴切成 parts 格：第 k 条分界线期望落在 size*k/parts，
// 在容差内挑最宽的白缝作为真实分界（格内偶发的窄白列不会被选中），
// 挑不到就退回等分。返回各格区间与「成功吸附的分界线数」。
func splitAxis(runs []run, size, parts int) ([]run, int) {
	tolerance := size / parts / 3
	used := make([]bool, len(runs))
	cells := make([]run, 0, parts)
	snapped := 0
	start := 0
	for k := 1; k < parts; k++ {
		expected := size * k / parts
		best, bestWidth := -1, 0
		for i, r := range runs {
			if used[i] {
				continue
			}
			width := r.End - r.Start + 1
			if width > size/parts {
				// 比一格还宽的白段只能是「整张图都是白的」，不是格间缝。
				continue
			}
			center := (r.Start + r.End) / 2
			if center < expected-tolerance || center > expected+tolerance {
				continue
			}
			if width > bestWidth {
				best, bestWidth = i, width
			}
		}
		if best < 0 {
			cells = append(cells, run{Start: start, End: expected - 1})
			start = expected
			continue
		}
		used[best] = true
		snapped++
		gutter := runs[best]
		cells = append(cells, run{Start: start, End: gutter.Start - 1})
		start = gutter.End + 1
	}
	cells = append(cells, run{Start: start, End: size - 1})
	return cells, snapped
}

// detectRuns 找出整列/整行几乎全是近白像素的连续区间。
func detectRuns(img *image.RGBA) (cols, rows []run) {
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()

	colWhite := make([]bool, width)
	for x := 0; x < width; x++ {
		white, total := 0, 0
		for y := 0; y < height; y += sampleStep {
			total++
			if isWhite(img, x, y) {
				white++
			}
		}
		colWhite[x] = float64(white)/float64(total) >= whiteRatio
	}
	rows2 := make([]bool, height)
	for y := 0; y < height; y++ {
		white, total := 0, 0
		for x := 0; x < width; x += sampleStep {
			total++
			if isWhite(img, x, y) {
				white++
			}
		}
		rows2[y] = float64(white)/float64(total) >= whiteRatio
	}
	return collectRuns(colWhite, minRunWidth), collectRuns(rows2, minRunWidth)
}

// collectRuns 把「近白」布尔序列压成宽度不小于 minWidth 的区间。
func collectRuns(flags []bool, minWidth int) []run {
	var out []run
	start := -1
	for i, on := range flags {
		if on {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if i-start >= minWidth {
				out = append(out, run{Start: start, End: i - 1})
			}
			start = -1
		}
	}
	if start >= 0 && len(flags)-start >= minWidth {
		out = append(out, run{Start: start, End: len(flags) - 1})
	}
	return out
}

// trimWhite 在一格内找出内容的包围盒，四周留 trimPad 像素。
//
// 行、列都要各自攒够 minContentHits 个非白像素才算有内容，避免 JPEG 在白底上
// 留下的零星噪点把包围盒撑大。
func trimWhite(img *image.RGBA, cell image.Rectangle) image.Rectangle {
	width, height := cell.Dx(), cell.Dy()
	if width <= 0 || height <= 0 {
		return image.Rectangle{}
	}
	rowHits := make([]int, height)
	colHits := make([]int, width)
	for y := 0; y < height; y++ {
		row := img.Pix[(cell.Min.Y+y)*img.Stride+cell.Min.X*4:]
		for x := 0; x < width; x++ {
			i := x * 4
			if row[i] >= whiteLevel && row[i+1] >= whiteLevel && row[i+2] >= whiteLevel {
				continue
			}
			rowHits[y]++
			colHits[x]++
		}
	}

	minX, minY := width, height
	maxX, maxY := -1, -1
	for y, hits := range rowHits {
		if hits < minContentHits {
			continue
		}
		if y < minY {
			minY = y
		}
		if y > maxY {
			maxY = y
		}
	}
	for x, hits := range colHits {
		if hits < minContentHits {
			continue
		}
		if x < minX {
			minX = x
		}
		if x > maxX {
			maxX = x
		}
	}
	if maxX < minX || maxY < minY {
		return image.Rectangle{}
	}
	out := image.Rect(
		cell.Min.X+minX-trimPad,
		cell.Min.Y+minY-trimPad,
		cell.Min.X+maxX+1+trimPad,
		cell.Min.Y+maxY+1+trimPad,
	)
	return out.Intersect(cell)
}

// crop 把一格裁成独立位图。
func crop(img *image.RGBA, rect image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := 0; y < rect.Dy(); y++ {
		copy(out.Pix[y*out.Stride:y*out.Stride+rect.Dx()*4],
			img.Pix[(rect.Min.Y+y)*img.Stride+rect.Min.X*4:])
	}
	return out
}

// resizeFit 等比缩放到长边不超过 maxDim（只缩小，不放大）。
func resizeFit(img *image.RGBA, maxDim int) *image.RGBA {
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()
	if width <= maxDim && height <= maxDim {
		return img
	}
	if width >= height {
		newHeight := max(height*maxDim/width, 1)
		return resizeArea(img, maxDim, newHeight)
	}
	newWidth := max(width*maxDim/height, 1)
	return resizeArea(img, newWidth, maxDim)
}

// resizeArea 用面积平均做下采样：每个目标像素取源图对应矩形的均值，边缘干净不锯齿。
func resizeArea(img *image.RGBA, dstW, dstH int) *image.RGBA {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy0 := y * srcH / dstH
		sy1 := max((y+1)*srcH/dstH, sy0+1)
		for x := 0; x < dstW; x++ {
			sx0 := x * srcW / dstW
			sx1 := max((x+1)*srcW/dstW, sx0+1)
			var r, g, bl, a, n uint32
			for sy := sy0; sy < sy1 && sy < srcH; sy++ {
				row := img.Pix[sy*img.Stride:]
				for sx := sx0; sx < sx1 && sx < srcW; sx++ {
					i := sx * 4
					r += uint32(row[i+0])
					g += uint32(row[i+1])
					bl += uint32(row[i+2])
					a += uint32(row[i+3])
					n++
				}
			}
			if n == 0 {
				continue
			}
			i := (y*dstW + x) * 4
			out.Pix[i+0] = uint8(r / n)
			out.Pix[i+1] = uint8(g / n)
			out.Pix[i+2] = uint8(bl / n)
			out.Pix[i+3] = uint8(a / n)
		}
	}
	return out
}

// encodeJPEG 编码成 JPEG；失败返回 nil。
func encodeJPEG(img image.Image, quality int) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil
	}
	return buf.Bytes()
}

// isWhite 判断一个像素是否近白（白底与白缝）。
func isWhite(img *image.RGBA, x, y int) bool {
	i := y*img.Stride + x*4
	pix := img.Pix[i : i+4]
	return pix[0] >= whiteLevel && pix[1] >= whiteLevel && pix[2] >= whiteLevel
}
