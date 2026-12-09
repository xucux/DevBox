//go:build ignore

// brandgen 生成应用图标（assets/app-icon.png）：像素风格的「开发盒子」。
//
// 用法：
//
//	go run tools/brandgen/main.go                 # 生成默认变体到 assets/app-icon.png
//	go run tools/brandgen/main.go -variant cube   # 指定变体
//	go run tools/brandgen/main.go -preview        # 只出预览图到 build/icon-preview
//
// 为什么用代码画而不是存一张 AI 图：图标要在 16/32px 还认得出，形状必须精确、
// 可复现；改配色或改一格像素重跑即可，也不引入设计工具依赖。
//
// 像素风的关键：图形先定义在 32×32 的网格上（1 格 = 1 个「像素」），
// 再整数倍放大到 1024。放大只做整块填充，不做任何插值，
// 所以边缘是硬的、每格边界都对齐——这正是像素画和普通矢量图的区别。
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

const (
	grid   = 32 // 像素网格边长
	canvas = 1024
	cell   = canvas / grid // 每个像素格的实际边长
)

// palette 是像素调色板：一个字符 = 一种颜色。
//
//	' ' 透明
//	'.' 深描边（轮廓）
//	',' 底色暗（蓝紫）
//	':' 底色亮（品牌蓝）
//	';' 底色中
//	'+' 高光
//	'w' 前景亮面（白）
//	'W' 前景暗面（淡蓝白）
//	'd' 屏幕/终端深底
//	'c' 强调青（符号、高亮）
//	'o' 强调橙
var palette = map[byte]color.NRGBA{
	' ': {0x00, 0x00, 0x00, 0x00},
	'.': {0x0A, 0x10, 0x22, 0xFF},
	',': {0x2A, 0x3B, 0xC4, 0xFF},
	':': {0x5B, 0x7C, 0xFF, 0xFF},
	';': {0x40, 0x5A, 0xE4, 0xFF},
	'+': {0x8F, 0xA6, 0xFF, 0xFF},
	'w': {0xFF, 0xFF, 0xFF, 0xFF},
	'W': {0xC6, 0xD3, 0xFF, 0xFF},
	'd': {0x11, 0x1A, 0x38, 0xFF},
	'c': {0x54, 0xE3, 0xC4, 0xFF},
	'o': {0xFF, 0xA8, 0x3D, 0xFF},
}

// tileGrid 是像素网格：每个格子一个调色板字符。
type tileGrid [][]byte

func newGrid() tileGrid {
	g := make(tileGrid, grid)
	for y := range g {
		g[y] = make([]byte, grid)
		for x := range g[y] {
			g[y][x] = ' '
		}
	}
	return g
}

func (g tileGrid) set(x, y int, ch byte) {
	if x < 0 || y < 0 || x >= grid || y >= grid {
		return
	}
	g[y][x] = ch
}

func (g tileGrid) at(x, y int) byte {
	if x < 0 || y < 0 || x >= grid || y >= grid {
		return ' '
	}
	return g[y][x]
}

// fillRect 填一个矩形（含边界）。
func (g tileGrid) fillRect(x0, y0, x1, y1 int, ch byte) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			g.set(x, y, ch)
		}
	}
}

// strokeRect 描一个矩形边框。
func (g tileGrid) strokeRect(x0, y0, x1, y1 int, ch byte) {
	for x := x0; x <= x1; x++ {
		g.set(x, y0, ch)
		g.set(x, y1, ch)
	}
	for y := y0; y <= y1; y++ {
		g.set(x0, y, ch)
		g.set(x1, y, ch)
	}
}

// stamp 把一小段 ASCII 画盖到网格上；只有 '#' 字符算实心。
func (g tileGrid) stamp(art []string, x, y int, ch byte) {
	for dy, row := range art {
		for dx, c := range row {
			if c == '#' {
				g.set(x+dx, y+dy, ch)
			}
		}
	}
}

// stampScaled 是放大版的 stamp：每格放大 scale 倍，像素画里常用这种「放大一档」的手法。
func (g tileGrid) stampScaled(art []string, x, y int, ch byte, scale int) {
	for dy, row := range art {
		for dx, c := range row {
			if c != '#' {
				continue
			}
			for sy := 0; sy < scale; sy++ {
				for sx := 0; sx < scale; sx++ {
					g.set(x+dx*scale+sx, y+dy*scale+sy, ch)
				}
			}
		}
	}
}

// outline 给实心区域加一圈描边：实心格的四邻若是背景，就把它本身换成描边色。
//
// 像素画的描边就是这么来的——先画填充，再沿轮廓描 1 格，边界因此永远是硬的。
func (g tileGrid) outline(fill map[byte]bool, ch byte) {
	var edges [][2]int
	for y := 0; y < grid; y++ {
		for x := 0; x < grid; x++ {
			if !fill[g.at(x, y)] {
				continue
			}
			for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				nx, ny := x+d[0], y+d[1]
				if nx < 0 || ny < 0 || nx >= grid || ny >= grid {
					edges = append(edges, [2]int{x, y})
					continue
				}
				if !fill[g.at(nx, ny)] {
					edges = append(edges, [2]int{x, y})
					break
				}
			}
		}
	}
	for _, e := range edges {
		g.set(e[0], e[1], ch)
	}
}

// inTile 判断坐标是否落在底板（圆角方块）内部；圆角用 3 格阶梯表现，像素味更足。
func inTile(x, y int) bool {
	if x < 1 || y < 1 || x > 30 || y > 30 {
		return false
	}
	dx := min(x-1, 30-x)
	dy := min(y-1, 30-y)
	if dx < 3 && dy < 3 && dx+dy < 3 {
		return false
	}
	return true
}

// nearTile 判断是否紧贴底板（用来画 1 格深色外描边）。
func nearTile(x, y int) bool {
	for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
		if inTile(x+d[0], y+d[1]) {
			return true
		}
	}
	return false
}

// baseGrid 画底板：深色描边 + 三段蓝色（像素风的「色带渐变」），左上角加高光格。
func baseGrid() tileGrid {
	g := newGrid()
	for y := 0; y < grid; y++ {
		for x := 0; x < grid; x++ {
			switch {
			case inTile(x, y):
				switch {
				case y <= 9:
					g.set(x, y, ':')
				case y <= 19:
					g.set(x, y, ';')
				default:
					g.set(x, y, ',')
				}
			case nearTile(x, y):
				g.set(x, y, '.')
			}
		}
	}
	// 左上角高光：两小段亮色块，像像素游戏里的反光。
	for _, seg := range [][2]int{{4, 4}, {5, 4}, {6, 4}, {4, 5}, {5, 5}, {6, 5}, {7, 4}} {
		g.set(seg[0], seg[1], '+')
	}
	return g
}

// ---------- 变体 ----------

// variantBox：正面视角的「工具箱」，箱盖斜靠在左上，箱身正面是一块终端屏幕。
//
// 保留 DevBox 的「盒子」隐喻，又给出开发工具的味道：白箱体 + 深色屏幕 + 青色 >_。
func variantBox() tileGrid {
	g := baseGrid()

	// 箱盖：上窄下宽的斜四边形（每行左右各错开 1 格）。
	for y := 6; y <= 10; y++ {
		left := 12 - (y - 6)
		right := 19 + (y - 6)
		for x := left; x <= right; x++ {
			switch y {
			case 6, 10:
				g.set(x, y, '.')
			case 7, 8:
				g.set(x, y, 'w')
			default:
				g.set(x, y, 'W')
			}
		}
	}
	// 盖子右侧的厚度：翻起来的一角比盖面低一格。
	for x := 20; x <= 25; x++ {
		g.set(x, 9, 'W')
		g.set(x, 10, '.')
	}

	// 箱身。
	g.fillRect(6, 11, 25, 23, 'w')
	g.strokeRect(6, 11, 25, 23, '.')
	// 盖沿高光。
	for x := 7; x <= 24; x++ {
		g.set(x, 12, '+')
	}
	// 箱身正面的终端屏幕。
	g.fillRect(9, 14, 22, 21, 'd')
	g.strokeRect(9, 14, 22, 21, '.')

	// 屏幕里的 >_（青色）。
	g.stamp([]string{
		"#...#",
		"#.#..",
		"..#..",
		"#.#..",
		"#...#",
	}, 12, 15, 'c')
	for x := 17; x <= 19; x++ {
		g.set(x, 19, 'c')
	}
	return g
}

// variantCube：等距立方体，三个面用三档明度区分，顶面带高光格。
//
// 立方体是像素画的经典母题：顶面是菱形，左右两面是「上沿斜、下沿也斜」的平行四边形。
// 画法要点是**先画两个侧面、再画顶面**，顶面压住侧面的上沿，轮廓才是干净的六边形。
func variantCube() tileGrid {
	g := baseGrid()

	const (
		cx    = 16  // 中线
		halfW = 13  // 顶面半宽
		topY  = 9   // 顶面最宽的那一行
		bottom = 27 // 立方体底部
	)

	// 左面：上沿从 (3,9) 斜到 (16,15)，下沿从 (3,21) 斜到 (16,27)。
	for y := topY; y <= bottom; y++ {
		var left int
		switch {
		case y <= 15:
			left = cx - halfW + 2*(y-topY)
		case y <= 21:
			left = cx - halfW
		default:
			left = cx - halfW + 2*(y-21)
		}
		for x := left; x <= cx; x++ {
			g.set(x, y, ';')
		}
	}
	// 右面。
	for y := topY; y <= bottom; y++ {
		var right int
		switch {
		case y <= 15:
			right = cx + halfW - 2*(y-topY)
		case y <= 21:
			right = cx + halfW
		default:
			right = cx + halfW - 2*(y-21)
		}
		for x := cx; x <= right; x++ {
			g.set(x, y, ',')
		}
	}
	// 顶面菱形：盖住两侧的上沿。
	for y := topY - 6; y <= topY+6; y++ {
		w := halfW - 2*abs(y-topY)
		if w < 0 {
			w = 0
		}
		for x := cx - w; x <= cx+w; x++ {
			g.set(x, y, ':')
		}
	}
	// 顶面高光：靠左上的一小片。
	for _, cell := range [][2]int{{6, 6}, {7, 6}, {8, 6}, {6, 7}, {7, 7}, {9, 5}} {
		g.set(cell[0], cell[1], '+')
	}

	g.outline(map[byte]bool{':': true, ';': true, ',': true, '+': true}, '.')
	return g
}

// variantTerm：终端窗口：标题栏 + 三个圆点 + 屏幕里的 >_。
//
// 最像「开发工具」的一版，也是三版里小尺寸最容易认的。
func variantTerm() tileGrid {
	g := baseGrid()

	// 窗口外框。
	g.fillRect(5, 7, 26, 24, 'W')
	g.fillRect(5, 7, 26, 10, '+')
	g.fillRect(6, 11, 25, 23, 'd')
	// 标题栏三个小圆点。
	g.set(7, 8, 'o')
	g.set(9, 8, 'w')
	g.set(11, 8, 'c')
	g.set(7, 9, 'o')
	g.set(9, 9, 'w')
	g.set(11, 9, 'c')
	g.strokeRect(5, 7, 26, 24, '.')
	// 标题栏与屏幕之间的分隔线。
	for x := 6; x <= 25; x++ {
		g.set(x, 11, '.')
	}

	// 屏幕里的 >_（青色，终端感）。
	g.stamp([]string{
		"#...#",
		"#.#..",
		"..#..",
		"#.#..",
		"#...#",
	}, 10, 14, 'c')
	for x := 15; x <= 18; x++ {
		g.set(x, 18, 'c')
	}
	return g
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// render 把像素网格放大成 PNG：每格填满一块纯色，不做任何插值。
func render(g tileGrid) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, canvas, canvas))
	for y := 0; y < grid; y++ {
		for x := 0; x < grid; x++ {
			ch := g.at(x, y)
			c, ok := palette[ch]
			if !ok || c.A == 0 {
				continue
			}
			for dy := 0; dy < cell; dy++ {
				for dx := 0; dx < cell; dx++ {
					img.Set(x*cell+dx, y*cell+dy, c)
				}
			}
		}
	}
	return img
}

// downscale 用最近邻抽样缩小：像素画缩小只能丢整格，不能混色。
func downscale(g tileGrid, size int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	step := grid / size
	if step < 1 {
		step = 1
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			sx := min(x*step, grid-1)
			sy := min(y*step, grid-1)
			c, ok := palette[g.at(sx, sy)]
			if !ok {
				continue
			}
			dst.Set(x, y, c)
		}
	}
	return dst
}

func writePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return png.Encode(file, img)
}

func main() {
	variant := flag.String("variant", "box", "图标变体：box | cube | term")
	preview := flag.Bool("preview", false, "只生成预览图，不写 assets/app-icon.png")
	out := flag.String("out", filepath.Join("assets", "app-icon.png"), "输出 PNG 路径")
	flag.Parse()

	variants := map[string]func() tileGrid{
		"box":  variantBox,
		"cube": variantCube,
		"term": variantTerm,
	}
	build, ok := variants[*variant]
	if !ok {
		fmt.Fprintln(os.Stderr, "未知变体:", *variant, "可选：box | cube | term")
		os.Exit(2)
	}

	img := render(build())

	previewDir := filepath.Join("build", "icon-preview")
	if err := writePNG(filepath.Join(previewDir, "variant-"+*variant+".png"), img); err != nil {
		fail(err)
	}
	for _, size := range []int{64, 32, 16} {
		if err := writePNG(filepath.Join(previewDir, fmt.Sprintf("variant-%s-%d.png", *variant, size)), downscale(build(), size)); err != nil {
			fail(err)
		}
	}
	fmt.Println("预览已写入", previewDir)

	if !*preview {
		if err := writePNG(*out, img); err != nil {
			fail(err)
		}
		fmt.Println("图标已写入", *out)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "生成图标失败:", err)
	os.Exit(1)
}
