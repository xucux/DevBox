package lanchat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

// TestAvatarPresetData 校验像素网格数据完整性：18×18、字符合法、系列存在、ID 唯一。
func TestAvatarPresetData(t *testing.T) {
	known := map[string]bool{}
	for _, cat := range avatarCategories {
		known[cat.ID] = true
	}
	seen := map[string]bool{}
	for _, preset := range avatarPresets {
		if seen[preset.ID] {
			t.Fatalf("duplicate preset id %q", preset.ID)
		}
		seen[preset.ID] = true
		if !known[preset.Category] {
			t.Fatalf("preset %s: unknown category %q", preset.ID, preset.Category)
		}
		if len(preset.Rows) != avatarPixelGrid {
			t.Fatalf("preset %s: %d rows, want %d", preset.ID, len(preset.Rows), avatarPixelGrid)
		}
		for i, row := range preset.Rows {
			if len(row) != avatarPixelGrid {
				t.Fatalf("preset %s row %d: len %d, want %d", preset.ID, i, len(row), avatarPixelGrid)
			}
			for _, ch := range row {
				if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
					t.Fatalf("preset %s row %d: bad slot %q", preset.ID, i, ch)
				}
			}
		}
	}
	// 经典矢量系列：20 个旧图案必须都在，且 classic-<旧ID> 与旧 ID 都能解析。
	for _, preset := range classicAvatarPresets {
		if preset.Category != "classic" || preset.Art == nil {
			t.Fatalf("classic preset %s invalid", preset.ID)
		}
		if seen[preset.ID] {
			t.Fatalf("duplicate classic preset id %q", preset.ID)
		}
		seen[preset.ID] = true
		if !strings.HasPrefix(preset.ID, "classic-") {
			t.Fatalf("classic preset id %q should be prefixed", preset.ID)
		}
		oldID := strings.TrimPrefix(preset.ID, "classic-")
		if !isPresetAvatar(oldID) {
			t.Fatalf("legacy id %q not recognized", oldID)
		}
		if img := presetAvatarImage(preset.ID, 64, false); img == nil {
			t.Fatalf("classic preset %s render failed", preset.ID)
		}
	}
	if len(classicAvatarPresets) != 20 {
		t.Fatalf("classic presets = %d, want 20", len(classicAvatarPresets))
	}
	// 旧版本 20 个 ID 必须全部可解析，否则老群头像会掉成首字占位。
	legacy := []string{
		"sunset", "ocean", "forest", "grape", "rose", "mint", "amber", "slate",
		"cat", "fox", "panda", "owl", "whale", "frog", "rabbit", "bear",
		"rocket", "planet", "cactus", "cloud",
	}
	for _, id := range legacy {
		if !isPresetAvatar(id) {
			t.Fatalf("legacy preset id %q is no longer recognized", id)
		}
	}
	for _, cat := range avatarCategories {
		for _, dark := range []bool{false, true} {
			if img := presetAvatarImage(avatarPresets[0].ID, 32, dark); img == nil {
				t.Fatalf("render failed cat=%s dark=%v", cat.ID, dark)
			}
		}
	}
}

// TestWriteAvatarPresetPreview 在设置 AVATAR_PREVIEW_OUT 时输出静态预览页
// （内联 SVG，展示五个系列的明/暗两套）。平时 skip，不写仓库文件。
func TestWriteAvatarPresetPreview(t *testing.T) {
	out := os.Getenv("AVATAR_PREVIEW_OUT")
	if out == "" {
		t.Skip("AVATAR_PREVIEW_OUT not set")
	}
	if err := os.WriteFile(out, []byte(buildAvatarPreviewHTML()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func buildAvatarPreviewHTML() string {
	names := map[string]string{}
	if raw, err := os.ReadFile("../../../assets/i18n/zh-CN.json"); err == nil {
		_ = json.Unmarshal(raw, &names)
	}
	label := func(key, fallback string) string {
		if v := names[key]; v != "" {
			return v
		}
		return fallback
	}
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<title>DevBox 像素预设头像预览</title>
<style>
:root { color-scheme: light dark; }
* { box-sizing: border-box; }
body { margin: 0; padding: 32px 40px 64px; font-family: "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
  background: #F0F0F3; color: #14171C; }
h1 { margin: 0 0 6px; font-size: 24px; }
.lead { margin: 0 0 28px; color: #5B6470; font-size: 13px; line-height: 1.7; }
.cat { margin: 0 0 34px; }
.cat h2 { margin: 0 0 14px; font-size: 17px; display: flex; align-items: center; gap: 10px; }
.cat h2 small { font-weight: 400; font-size: 12px; color: #5B6470; }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(196px, 1fr)); gap: 12px; }
.card { background: #F8F8FA; border: 1px solid #CFCFD5; border-radius: 12px; padding: 12px; }
.pair { display: flex; gap: 10px; justify-content: center; }
.tile { display: flex; flex-direction: column; align-items: center; gap: 6px; padding: 10px 8px 8px; border-radius: 10px; flex: 1; }
.tile.light { background: #FFFFFF; border: 1px solid #E3E3E8; }
.tile.dark { background: #1F2025; border: 1px solid #34353C; color: #ECEEF2; }
.tile span { font-size: 10px; opacity: .7; }
.avatar { width: 72px; height: 72px; border-radius: 22%; overflow: hidden; line-height: 0; }
.avatar svg, .avatar img { display: block; width: 100%; height: 100%; }
.avatar svg { shape-rendering: crispEdges; }
.sizes { display: flex; gap: 8px; align-items: center; justify-content: center; margin-top: 8px; }
.sizes .avatar { border-radius: 22%; }
.meta { margin-top: 8px; text-align: center; }
.meta b { display: block; font-size: 13px; }
.meta code { font-size: 10px; color: #5B6470; }
.dark-page .meta code { color: #8A93A0; }
.foot { margin-top: 40px; font-size: 12px; color: #5B6470; }
</style>
</head>
<body>
<h1>DevBox 像素预设头像</h1>
<p class="lead">18×18 像素网格，最近邻放大，五套系列调色板各带明/暗两套；另保留 20 个经典矢量插画头像（「经典」系列）。每个预设并排展示「明色」「暗色」两种主题下的效果。</p>
`)
	for _, cat := range avatarCategories {
		title := label(cat.NameKey, cat.ID)
		fmt.Fprintf(&b, "<section class=\"cat\">\n<h2>%s <small>%s · %d 个预设</small></h2>\n<div class=\"grid\">\n", title, cat.ID, countPresetsInCategory(cat.ID))
		for _, preset := range presetsForCategory(cat.ID) {
			name := label(preset.NameKey, preset.ID)
			fmt.Fprintf(&b, "<article class=\"card\">\n<div class=\"pair\">\n")
			if preset.Art != nil {
				tag := avatarPreviewImageTag(preset)
				fmt.Fprintf(&b, "<div class=\"tile light\"><div class=\"avatar\">%s</div><span>明色</span></div>\n", tag)
				fmt.Fprintf(&b, "<div class=\"tile dark\"><div class=\"avatar\">%s</div><span>暗色</span></div>\n", tag)
			} else {
				fmt.Fprintf(&b, "<div class=\"tile light\"><div class=\"avatar\">%s</div><span>明色</span></div>\n", pixelAvatarSVG(preset, false))
				fmt.Fprintf(&b, "<div class=\"tile dark\"><div class=\"avatar\">%s</div><span>暗色</span></div>\n", pixelAvatarSVG(preset, true))
			}
			fmt.Fprintf(&b, "</div>\n<div class=\"meta\"><b>%s</b><code>%s</code></div>\n</article>\n", name, preset.ID)
		}
		b.WriteString("</div>\n</section>\n")
	}
	b.WriteString(`<p class="foot">旧版 20 个预设 ID 全部保留并指向像素系列；其中 <code>slate</code> 作为兼容别名映射到 <code>mountain</code>。原矢量插画以 <code>classic-&lt;旧ID&gt;</code> 保留在「经典」系列。该页面由 <code>AVATAR_PREVIEW_OUT=docs/avatar-presets-preview.html go test ./internal/feature/lanchat -run TestWriteAvatarPresetPreview</code> 生成。</p>
</body>
</html>
`)
	return b.String()
}

func countPresetsInCategory(category string) int {
	return len(presetsForCategory(category))
}

// avatarPreviewImageTag 把经典矢量头像渲染成 72px PNG 内联展示。
func avatarPreviewImageTag(preset avatarPreset) string {
	img := presetAvatarImage(preset.ID, 72, false)
	if img == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return ""
	}
	return `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(buf.Bytes()) + `" alt="">`
}

// pixelAvatarSVG 把像素网格按行合并同色块输出成内联 SVG（crispEdges）。
func pixelAvatarSVG(preset avatarPreset, dark bool) string {
	pal := avatarCategoryPalette(preset.paletteID(), dark)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" xmlns="http://www.w3.org/2000/svg" shape-rendering="crispEdges">`, avatarPixelGrid, avatarPixelGrid)
	for y, row := range preset.Rows {
		for x := 0; x < len(row); {
			ch := row[x]
			end := x + 1
			for end < len(row) && row[end] == ch {
				end++
			}
			c := pal.colorAt(ch)
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="1" fill="#%02X%02X%02X"/>`, x, y, end-x, c.R, c.G, c.B)
			x = end
		}
	}
	b.WriteString(`</svg>`)
	return b.String()
}

// TestWriteAvatarPresetSheet 在设置 AVATAR_SHEET_OUT 时输出一张对照 PNG（目视检查用）。
func TestWriteAvatarPresetSheet(t *testing.T) {
	out := os.Getenv("AVATAR_SHEET_OUT")
	if out == "" {
		t.Skip("AVATAR_SHEET_OUT not set")
	}
	const (
		cols  = 6
		cellW = 148
		cellH = 96
		icon  = 64
	)
	rows := (len(avatarPresets) + cols - 1) / cols
	sheet := image.NewNRGBA(image.Rect(0, 0, cols*cellW, rows*cellH))
	for y := 0; y < sheet.Bounds().Dy(); y++ {
		for x := 0; x < sheet.Bounds().Dx(); x++ {
			sheet.SetNRGBA(x, y, color.NRGBA{0xE8, 0xE8, 0xEC, 0xFF})
		}
	}
	for i, preset := range avatarPresets {
		ox := (i % cols) * cellW
		oy := (i / cols) * cellH
		for _, variant := range []struct {
			dark bool
			dx   int
		}{{false, 8}, {true, 8 + icon + 4}} {
			img := presetAvatarImage(preset.ID, icon, variant.dark)
			if img == nil {
				continue
			}
			// 明/暗各给一块底色，便于判断对比度。
			bg := color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
			if variant.dark {
				bg = color.NRGBA{0x1F, 0x20, 0x25, 0xFF}
			}
			for y := 0; y < icon; y++ {
				for x := 0; x < icon; x++ {
					sheet.SetNRGBA(ox+variant.dx+x, oy+16+y, bg)
				}
			}
			for y := 0; y < icon; y++ {
				for x := 0; x < icon; x++ {
					r, g, b, a := img.At(x, y).RGBA()
					if a == 0 {
						continue
					}
					sheet.SetNRGBA(ox+variant.dx+x, oy+16+y, color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 0xFF})
				}
			}
		}
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, sheet); err != nil {
		t.Fatal(err)
	}
}
