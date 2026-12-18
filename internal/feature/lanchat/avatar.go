package lanchat

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// avatarSize 是头像存储尺寸；显示时再缩到 24~64。
const avatarSize = 256

type avatarBitmapEntry struct {
	version int
	bitmap  *gfx.Bitmap
}

// makeAvatarPNG 解码任意图片、居中裁成正方形并压缩成 256×256 PNG。
//
// 旧的「选中即居中裁剪」入口，保留给测试与不需要交互的调用方；
// 界面上的选图走裁剪弹窗（avatar_editor.go）。
func makeAvatarPNG(path string) ([]byte, error) {
	src, err := loadAvatarSource(path)
	if err != nil {
		return nil, err
	}
	bounds := src.Bounds()
	img := renderAvatarCrop(src, 1, float64(bounds.Dx())/2, float64(bounds.Dy())/2, avatarSize, false)
	if img == nil {
		return nil, fmt.Errorf("头像尺寸无效")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("编码头像失败: %w", err)
	}
	return buf.Bytes(), nil
}

// avatarBitmap 把 PNG 头像缩成指定尺寸的位图，供 ui.Image 使用。
func avatarBitmap(data []byte, size int) *gfx.Bitmap {
	if len(data) == 0 || size <= 0 {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		img, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil
	}
	return bitmapFromImage(img, size)
}

func resizeBilinear(src image.Image, width, height int) *image.RGBA {
	bounds := src.Bounds()
	flat := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(flat, flat.Bounds(), src, bounds.Min, draw.Src)
	sw, sh := flat.Bounds().Dx(), flat.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, width, height))

	for y := 0; y < height; y++ {
		fy := (float64(y)+0.5)*float64(sh)/float64(height) - 0.5
		y0 := int(math.Floor(fy))
		dy := fy - float64(y0)
		if y0 < 0 {
			y0, dy = 0, 0
		}
		if y0 >= sh {
			y0, dy = sh-1, 0
		}
		y1 := min(y0+1, sh-1)
		for x := 0; x < width; x++ {
			fx := (float64(x)+0.5)*float64(sw)/float64(width) - 0.5
			x0 := int(math.Floor(fx))
			dx := fx - float64(x0)
			if x0 < 0 {
				x0, dx = 0, 0
			}
			if x0 >= sw {
				x0, dx = sw-1, 0
			}
			x1 := min(x0+1, sw-1)

			p00 := y0*flat.Stride + x0*4
			p10 := y0*flat.Stride + x1*4
			p01 := y1*flat.Stride + x0*4
			p11 := y1*flat.Stride + x1*4
			di := y*dst.Stride + x*4
			for ch := 0; ch < 4; ch++ {
				top := float64(flat.Pix[p00+ch])*(1-dx) + float64(flat.Pix[p10+ch])*dx
				bottom := float64(flat.Pix[p01+ch])*(1-dx) + float64(flat.Pix[p11+ch])*dx
				dst.Pix[di+ch] = uint8(top*(1-dy) + bottom*dy + 0.5)
			}
		}
	}
	return dst
}

// pickAvatar 打开自绘图片选择器，选完进入裁剪弹窗。
func (f *Feature) pickAvatar() {
	kit.OpenImagePicker(kit.ImagePickerOptions{
		Title: f.deps.I18n.T("lanchat.avatarPick"),
		OnPick: func(path string) {
			f.openAvatarEditorFromPath(path, avatarEditorTargetPersonal, "")
		},
	})
}

// applyAvatarPNG 把头像 PNG 落盘、写资料并广播新版本；只在窗口线程调用。
func (f *Feature) applyAvatarPNG(data []byte) {
	target := filepath.Join(Dir(f.deps.Paths.Root), "avatar", f.ident.NodeID+".png")
	if err := core.WriteFileAtomic(target, data, 0o644); err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	f.localAvatar = data
	f.profile.AvatarVer++
	f.cfg.AvatarFile = target
	_ = saveProfile(f.deps.Paths.Root, f.profile)
	_ = SaveConfig(f.deps.Paths.Root, f.cfg)
	if engine := f.currentEngine(); engine != nil {
		engine.SetAvatar(f.profile.AvatarVer, data)
	}
	f.avatarCache = nil
	f.noticeText = f.deps.I18n.T("lanchat.saved")
	f.invalidate()
}

// choosePresetAvatar 选中一个预设头像：编码 PNG 后走与本地选图相同的保存链路。
// dark 是弹窗里预览的明/暗套，保存的 PNG 与预览一致。
func (f *Feature) choosePresetAvatar(id string, dark bool) {
	data, err := presetAvatarPNG(id, dark)
	if err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	f.applyAvatarPNG(data)
	f.avatarPickerOpen = false
	f.invalidate()
}

// 群头像自定义图片：Group.Avatar 用 "img:<base64 PNG>" 表示，其余按预设 ID 解析。
// 只接受 ≤512KB、边长 ≤512 的 PNG；旧客户端不认识该前缀时回落首字占位。
const (
	groupAvatarImagePrefix = "img:"
	groupAvatarMaxBytes    = 512 << 10
	groupAvatarMaxDim      = 512
)

// groupAvatarImageValue 把 PNG 字节编码成群头像存储值。
func groupAvatarImageValue(data []byte) string {
	return groupAvatarImagePrefix + base64.StdEncoding.EncodeToString(data)
}

// decodeGroupAvatarImage 解析并校验 "img:<base64 PNG>"，返回 PNG 字节。
func decodeGroupAvatarImage(value string) ([]byte, bool) {
	if !strings.HasPrefix(value, groupAvatarImagePrefix) {
		return nil, false
	}
	encoded := strings.TrimPrefix(value, groupAvatarImagePrefix)
	if encoded == "" || base64.StdEncoding.DecodedLen(len(encoded)) > groupAvatarMaxBytes+3 {
		return nil, false
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > groupAvatarMaxBytes {
		return nil, false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > groupAvatarMaxDim || cfg.Height > groupAvatarMaxDim {
		return nil, false
	}
	return data, true
}

// normalizeGroupAvatar 校验群头像值：空串（回落首字）、预设 ID（含别名）或合法自定义图片。
func normalizeGroupAvatar(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" || isPresetAvatar(value) {
		return value, true
	}
	if _, ok := decodeGroupAvatarImage(value); ok {
		return value, true
	}
	return "", false
}

// groupAvatarBitmap 返回群头像位图（预设或自定义图片）；没有头像时返回 nil（调用方回落首字占位）。
func (f *Feature) groupAvatarBitmap(group Group, size int, dark bool) *gfx.Bitmap {
	if group.Avatar == "" || size <= 0 {
		return nil
	}
	if isPresetAvatar(group.Avatar) {
		key := fmt.Sprintf("preset:%s@%d@%t", group.Avatar, size, dark)
		if bitmap, ok := f.groupAvatarCache[key]; ok {
			return bitmap
		}
		bitmap := presetAvatarBitmap(group.Avatar, size, dark)
		if bitmap == nil {
			return nil
		}
		if f.groupAvatarCache == nil {
			f.groupAvatarCache = map[string]*gfx.Bitmap{}
		}
		f.groupAvatarCache[key] = bitmap
		return bitmap
	}
	data, ok := decodeGroupAvatarImage(group.Avatar)
	if !ok {
		return nil
	}
	h := fnv.New64a()
	_, _ = h.Write(data)
	key := "img:" + strconv.FormatUint(h.Sum64(), 16) + "@" + strconv.Itoa(size)
	if bitmap, ok := f.groupAvatarCache[key]; ok {
		return bitmap
	}
	bitmap := avatarBitmap(data, size)
	if bitmap == nil {
		return nil
	}
	if f.groupAvatarCache == nil {
		f.groupAvatarCache = map[string]*gfx.Bitmap{}
	}
	f.groupAvatarCache[key] = bitmap
	return bitmap
}

// avatarBitmap 返回某个节点的头像位图；匿名节点不展示头像。
func (f *Feature) avatarBitmap(nodeID string) *gfx.Bitmap {
	if nodeID != f.ident.NodeID {
		if peer, ok := f.peerByID(nodeID); ok && peer.Anonymous {
			return nil
		}
	}
	engine := f.currentEngine()
	if engine == nil {
		return nil
	}
	version := engine.AvatarVersion(nodeID)
	if version <= 0 {
		return nil
	}
	if entry, ok := f.avatarCache[nodeID]; ok && entry.version == version {
		return entry.bitmap
	}
	_, data := engine.Avatar(nodeID)
	if len(data) == 0 {
		return nil
	}
	bitmap := avatarBitmap(data, 64)
	if bitmap == nil {
		return nil
	}
	if f.avatarCache == nil {
		f.avatarCache = map[string]avatarBitmapEntry{}
	}
	f.avatarCache[nodeID] = avatarBitmapEntry{version: version, bitmap: bitmap}
	return bitmap
}
