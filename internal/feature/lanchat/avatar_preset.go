package lanchat

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"sync"

	"github.com/vivaui/viva/gfx"
)

// 预设头像：像素图案 + 固定 ID。
//
// 不存图片字节：群里只同步 ID（Group.Avatar），各节点本地渲染，避免头像
// 二进制跟着群资料反复同步；新增预设时旧节点不认识 ID 会回落到首字占位。
// 图案数据在 avatar_pixel.go（18×18 像素网格 + 五套系列调色板的明暗两套）。
// 旧版本保留的 ID 全部可解析（见 avatarPixelAliases），老群头像不会掉成占位。

func presetByID(id string) (avatarPreset, bool) {
	if target, ok := avatarPixelAliases[id]; ok {
		id = target
	}
	for _, preset := range avatarPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	for _, preset := range classicAvatarPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	return avatarPreset{}, false
}

// presetsForCategory 返回某个系列在预设选择弹窗里要展示的全部预设。
// 经典矢量系列单独一张表，其余系列过滤像素预设。
func presetsForCategory(category string) []avatarPreset {
	if category == "classic" {
		return classicAvatarPresets
	}
	out := make([]avatarPreset, 0, 8)
	for _, preset := range avatarPresets {
		if preset.Category == category {
			out = append(out, preset)
		}
	}
	return out
}

// isPresetAvatar 报告 id 是否是当前版本认识的预设头像（含旧 ID 别名）。
func isPresetAvatar(id string) bool {
	_, ok := presetByID(id)
	return ok
}

// render 把 18×18 网格按最近邻放大到 size×size，硬边像素不糊；
// 经典矢量预设走 avatarArt.render（自带渐变底，不分明暗）。
func (p avatarPreset) render(size int, dark bool) image.Image {
	if size <= 0 {
		return nil
	}
	if p.Art != nil {
		return p.Art.render(size)
	}
	if len(p.Rows) != avatarPixelGrid {
		return nil
	}
	pal := avatarCategoryPalette(p.paletteID(), dark)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		row := p.Rows[min(y*avatarPixelGrid/size, avatarPixelGrid-1)]
		if len(row) != avatarPixelGrid {
			return nil
		}
		for x := 0; x < size; x++ {
			col := min(x*avatarPixelGrid/size, len(row)-1)
			img.SetNRGBA(x, y, pal.colorAt(row[col]))
		}
	}
	return img
}

// presetAvatarImage 按 id 画一张 size×size 的预设头像；未知 id 返回 nil。
//
// 圆角裁切在渲染里完成（半径取边长的 22%）：头像在列表与气泡里都是方形贴图，
// 直角会显得像一张色块；圆角后和「首字占位」的圆形头像风格一致。
func presetAvatarImage(id string, size int, dark bool) image.Image {
	preset, ok := presetByID(id)
	if !ok || size <= 0 {
		return nil
	}
	img := preset.render(size, dark)
	if img == nil {
		return nil
	}
	roundCorners(img, float64(size)*0.22)
	return img
}

// roundCorners 把四角挖成圆角（直接改 alpha）。
func roundCorners(img image.Image, radius float64) {
	nrgba, ok := img.(*image.NRGBA)
	if !ok || radius <= 0 {
		return
	}
	b := nrgba.Bounds()
	size := b.Dx()
	r := radius
	// 四个角的圆心与「是否在圆内」判断；圆外像素透明。
	corners := [][2]float64{{r, r}, {float64(size) - r, r}, {r, float64(size) - r}, {float64(size) - r, float64(size) - r}}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			// 只有落在角部方框里的像素才需要判断。
			inCorner := (fx < r || fx > float64(size)-r) && (fy < r || fy > float64(size)-r)
			if !inCorner {
				continue
			}
			inside := false
			for _, c := range corners {
				dx, dy := fx-c[0], fy-c[1]
				if dx*dx+dy*dy <= r*r {
					inside = true
					break
				}
			}
			if !inside {
				nrgba.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
}

// presetAvatarPNG 把预设头像编码成 256×256 PNG，用于个人头像的既有同步链路。
func presetAvatarPNG(id string, dark bool) ([]byte, error) {
	img := presetAvatarImage(id, avatarSize, dark)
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
//
// 结果按 id+尺寸+明暗缓存：气泡与列表每帧都会请求同一张头像，光栅化的开销
// 不能压在每帧上。
func presetAvatarBitmap(id string, size int, dark bool) *gfx.Bitmap {
	if size <= 0 {
		return nil
	}
	key := fmt.Sprintf("%s@%d@%t", id, size, dark)
	if cached, ok := avatarBitmapCache.Load(key); ok {
		return cached.(*gfx.Bitmap)
	}
	img := presetAvatarImage(id, size, dark)
	if img == nil {
		return nil
	}
	bitmap := bitmapFromImage(img, size)
	if bitmap != nil {
		avatarBitmapCache.Store(key, bitmap)
	}
	return bitmap
}

// avatarBitmapCache 缓存「按尺寸渲染好的位图」：聊天气泡每帧都会请求头像，
// 不缓存等于每帧重新光栅化。
var avatarBitmapCache sync.Map // "id/size/dark" -> *gfx.Bitmap
