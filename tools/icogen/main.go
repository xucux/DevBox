//go:build ignore

// icogen 把品牌 PNG 转成 NSIS 安装包用的 .ico。
//
// 用法：go run tools/icogen/main.go assets/app-icon.png build/release/app.ico
//
// 为什么复用 viva 的 tools/winpkg：exe 的图标是 `viva build` 用同一份代码生成的
// （PNG → 多尺寸 ICO），安装包的 MUI_ICON 也走它，才能保证「安装程序窗口、
// 快捷方式、exe 属性」里是同一张图。自己写 ICO 编码只会多一份会腐烂的实现。
package main

import (
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"

	"github.com/vivaui/viva/tools/winpkg"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "用法: go run tools/icogen/main.go <源 PNG> <输出 ICO>")
		os.Exit(2)
	}
	src, dst := os.Args[1], os.Args[2]

	file, err := os.Open(src)
	if err != nil {
		fail("打开 %s: %v", src, err)
	}
	defer file.Close()

	img, format, err := image.Decode(file)
	if err != nil {
		fail("解码 %s: %v", src, err)
	}
	if format != "png" {
		fail("%s 是 %s，需要 PNG（viva 的 ICO 编码器按 PNG 生成各尺寸）", src, format)
	}

	data, largest, err := winpkg.EncodeICO(img)
	if err != nil {
		fail("生成 ICO: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		fail("创建目录 %s: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		fail("写入 %s: %v", dst, err)
	}
	fmt.Printf("→ %s  (%d 字节，最大 %dpx)\n", dst, len(data), largest)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "icogen: "+format+"\n", args...)
	os.Exit(1)
}
