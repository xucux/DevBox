package lanchat

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/png"

	"github.com/vivaui/viva/gfx"
)

// 预设头像：用确定性像素图案生成，个人与群聊共用同一套 ID。
//
// 不存图片字节：群里只同步 ID（Group.Avatar），各节点本地渲染，避免头像
// 二进制跟着群资料反复同步；新增预设时旧节点不认识 ID 会回落到首字占位。
type avatarPreset struct {
	ID      string
	NameKey string
	BG      color.RGBA
	FG      color.RGBA
	Accent  color.RGBA
}

var avatarPresets = []avatarPreset{
	{"sunset", "lanchat.avatar.preset.sunset", color.RGBA{0xFD, 0xE6, 0xD7, 0xFF}, color.RGBA{0xE8, 0x6A, 0x3C, 0xFF}, color.RGBA{0x7A, 0x2E, 0x14, 0xFF}},
	{"ocean", "lanchat.avatar.preset.ocean", color.RGBA{0xD8, 0xEC, 0xFB, 0xFF}, color.RGBA{0x2B, 0x72, 0xC4, 0xFF}, color.RGBA{0x10, 0x33, 0x66, 0xFF}},
	{"forest", "lanchat.avatar.preset.forest", color.RGBA{0xD9, 0xF2, 0xDD, 0xFF}, color.RGBA{0x2F, 0x8F, 0x53, 0xFF}, color.RGBA{0x11, 0x4A, 0x26, 0xFF}},
	{"grape", "lanchat.avatar.preset.grape", color.RGBA{0xEA, 0xDF, 0xFA, 0xFF}, color.RGBA{0x7A, 0x4C, 0xC4, 0xFF}, color.RGBA{0x38, 0x1F, 0x6B, 0xFF}},
	{"rose", "lanchat.avatar.preset.rose", color.RGBA{0xFB, 0xDD, 0xE5, 0xFF}, color.RGBA{0xD0, 0x3A, 0x63, 0xFF}, color.RGBA{0x6B, 0x12, 0x2C, 0xFF}},
	{"mint", "lanchat.avatar.preset.mint", color.RGBA{0xD6, 0xF3, 0xEE, 0xFF}, color.RGBA{0x1F, 0x9E, 0x8F, 0xFF}, color.RGBA{0x0A, 0x45, 0x3F, 0xFF}},
	{"amber", "lanchat.avatar.preset.amber", color.RGBA{0xFB, 0xF0, 0xC8, 0xFF}, color.RGBA{0xD9, 0x9A, 0x12, 0xFF}, color.RGBA{0x6B, 0x49, 0x06, 0xFF}},
	{"slate", "lanchat.avatar.preset.slate", color.RGBA{0xE3, 0xE8, 0xEF, 0xFF}, color.RGBA{0x4A, 0x5A, 0x6E, 0xFF}, color.RGBA{0x1E, 0x27, 0x33, 0xFF}},
}

func presetByID(id string) (avatarPreset, bool) {
	for _, preset := range avatarPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	return avatarPreset{}, false
}

// isPresetAvatar 报告 id 是否是当前版本认识的预设头像。
func isPresetAvatar(id string) bool {
	_, ok := presetByID(id)
	return ok
}

// presetAvatarImage 按 id 画一张 size×size 的预设头像；未知 id 返回 nil。
//
// 图案是左右镜像的 8×8 像素块：同一 id 在任何节点、任何尺寸下都一致。
func presetAvatarImage(id string, size int) image.Image {
	preset, ok := presetByID(id)
	if !ok || size <= 0 {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetRGBA(x, y, preset.BG)
		}
	}
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(id))
	seed := hash.Sum64()
	cell := float64(size) / 8
	for gy := 0; gy < 8; gy++ {
		for gx := 0; gx < 4; gx++ {
			if seed>>uint((gy*4+gx)%64)&1 == 0 {
				continue
			}
			fillCell(img, gx, gy, cell, preset.FG)
			fillCell(img, 7-gx, gy, cell, preset.FG)
		}
	}
	// 右下角一块强调色，让相邻预设更容易区分。
	fillCell(img, 6, 6, cell, preset.Accent)
	fillCell(img, 7, 6, cell, preset.Accent)
	return img
}

func fillCell(img *image.RGBA, gx, gy int, cell float64, c color.RGBA) {
	x0 := int(float64(gx) * cell)
	y0 := int(float64(gy) * cell)
	x1 := int(float64(gx+1) * cell)
	y1 := int(float64(gy+1) * cell)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

// presetAvatarPNG 把预设头像编码成 256×256 PNG，用于个人头像的既有同步链路。
func presetAvatarPNG(id string) ([]byte, error) {
	img := presetAvatarImage(id, avatarSize)
	if img == nil {
		return nil, fmt.Errorf("未知的预设头像: %s", id)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("编码预设头像失败: %w", err)
	}
	return buf.Bytes(), nil
}

// presetAvatarBitmap 返回预设头像位图；群聊头像每帧绘制时用它。
func presetAvatarBitmap(id string, size int) *gfx.Bitmap {
	img := presetAvatarImage(id, size)
	if img == nil {
		return nil
	}
	return bitmapFromImage(img, size)
}
