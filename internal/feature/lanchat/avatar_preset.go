package lanchat

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"

	"github.com/vivaui/viva/gfx"
)

// 预设头像：矢量图案 + 固定 ID。
//
// 不存图片字节：群里只同步 ID（Group.Avatar），各节点本地渲染，避免头像
// 二进制跟着群资料反复同步；新增预设时旧节点不认识 ID 会回落到首字占位。
//
// 绘制在 avatar_art.go（矢量图元 → 3× 超采样光栅化）。旧版本用的是「哈希生成的
// 8×8 像素块」，20 个 ID 之间几乎只能靠颜色区分；现在每个 ID 都是一张可辨认的
// 小插画，且旧 ID 全部保留——老群资料里存的就是这些 ID，换掉会让群头像变占位。
type avatarPreset struct {
	ID      string
	NameKey string
	Art     avatarArt
}

// hex 把 0xRRGGBB 写成 color.NRGBA，让图案定义保持一行一色。
func tint(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xFF}
}

var avatarPresets = []avatarPreset{
	// ---------- 旧版 8 个 ID：保留标识，图案重画 ----------
	{
		ID: "sunset", NameKey: "lanchat.avatar.preset.sunset",
		Art: avatarArt{
			top: tint(0xFFD9A0), bottom: tint(0xF08A5D),
			polys: []vecPoly{
				vdisc(50, 58, 26, tint(0xFFE9B8)),
				vblob(tint(0xE8A05C), 30, 30, 42, 26, 52, 33, 44, 38),
				vblob(tint(0xD97B3F), 66, 20, 76, 17, 86, 23, 76, 28),
				vpoly(tint(0xC25B3E), 0, 100, 0, 76, 26, 56, 48, 80, 68, 62, 100, 86, 100, 100),
				vpoly(tint(0xA8472F), 46, 100, 66, 70, 100, 100),
			},
		},
	},
	{
		ID: "ocean", NameKey: "lanchat.avatar.preset.ocean",
		Art: avatarArt{
			top: tint(0xBFE9F7), bottom: tint(0x1F6FA8),
			polys: []vecPoly{
				vdisc(74, 26, 11, tint(0xFFF3C4)),
				vblob(tint(0x8FD3EC), 0, 74, 16, 66, 32, 74, 48, 66, 64, 74, 80, 66, 100, 72, 100, 100, 0, 100),
				vblob(tint(0x5FB8DD), 0, 86, 20, 78, 40, 86, 60, 78, 80, 86, 100, 78, 100, 100, 0, 100),
				// 小帆船：船体 + 三角帆。早先只有桅杆 + 顶部三角，远看像向上的箭头。
				vline(40, 16, 40, 34, 2, tint(0xFFFFFF)),
				vpoly(tint(0xFFFFFF), 40, 16, 40, 34, 26, 34),
				vpoly(tint(0x2F5F8C), 24, 34, 50, 34, 46, 42, 28, 42),
			},
		},
	},
	{
		ID: "forest", NameKey: "lanchat.avatar.preset.forest",
		Art: avatarArt{
			top: tint(0xDFF3D6), bottom: tint(0x3E8E5A),
			polys: []vecPoly{
				vdisc(76, 22, 10, tint(0xFFE9A8)),
				vrect(22, 62, 8, 26, 2, tint(0x7A5230)),
				vpoly(tint(0x2F7A4B), 26, 18, 4, 54, 48, 54),
				vpoly(tint(0x3F9C5F), 26, 34, 10, 64, 42, 64),
				vrect(58, 66, 7, 22, 2, tint(0x7A5230)),
				vpoly(tint(0x276A42), 61, 30, 44, 60, 78, 60),
				vpoly(tint(0x3F9C5F), 61, 44, 50, 68, 72, 68),
				vrect(0, 84, 100, 16, 0, tint(0x27663F)),
			},
		},
	},
	{
		ID: "grape", NameKey: "lanchat.avatar.preset.grape",
		Art: avatarArt{
			top: tint(0xEFE6FB), bottom: tint(0x7A4CC4),
			polys: []vecPoly{
				vline(52, 44, 58, 20, 4, tint(0x6B4A2A)),
				vblob(tint(0x3F9C5F), 56, 22, 70, 16, 78, 24, 70, 30),
				vdisc(50, 52, 13, tint(0x8E5FCB)),
				vdisc(38, 62, 12, tint(0x7A4CC4)),
				vdisc(62, 62, 12, tint(0x6B3FB0)),
				vdisc(50, 72, 12, tint(0x5F35A0)),
				vdisc(33, 78, 10, tint(0x54308F)),
				vdisc(67, 78, 10, tint(0x6B3FB0)),
				vdisc(50, 88, 9, tint(0x4A2A80)),
				vdisc(44, 48, 4, color.NRGBA{0xDD, 0xCB, 0xFF, 0xE0}),
			},
		},
	},
	{
		ID: "rose", NameKey: "lanchat.avatar.preset.rose",
		Art: avatarArt{
			top: tint(0xFBDDE5), bottom: tint(0xD03A63),
			polys: []vecPoly{
				vblob(tint(0x3F7A4B), 20, 78, 26, 62, 38, 56, 44, 70, 34, 82),
				vline(52, 62, 52, 96, 4, tint(0x2F6A3E)),
				vdisc(38, 34, 13, tint(0xE85A80)),
				vdisc(62, 34, 13, tint(0xE85A80)),
				vdisc(50, 22, 13, tint(0xF0708F)),
				vdisc(32, 48, 12, tint(0xE85A80)),
				vdisc(68, 48, 12, tint(0xE85A80)),
				vdisc(50, 42, 14, tint(0xF0708F)),
				vdisc(50, 40, 7, tint(0xC02C50)),
				vdisc(50, 40, 3, tint(0xFFD9E2)),
			},
		},
	},
	{
		ID: "mint", NameKey: "lanchat.avatar.preset.mint",
		Art: avatarArt{
			top: tint(0xE4F8F2), bottom: tint(0x1F9E8F),
			polys: []vecPoly{
				vrect(47, 46, 6, 52, 3, tint(0x137064)),
				vblob(tint(0x3CB99F), 48, 50, 24, 30, 12, 40, 20, 58),
				vblob(tint(0x5FD3B6), 52, 50, 76, 30, 90, 42, 80, 60),
				vline(32, 46, 58, 34, 2, tint(0x9BE8D4)),
				vline(66, 46, 42, 34, 2, tint(0x9BE8D4)),
				vdisc(24, 24, 4, color.NRGBA{0xFF, 0xFF, 0xFF, 0xB0}),
			},
		},
	},
	{
		ID: "amber", NameKey: "lanchat.avatar.preset.amber",
		Art: avatarArt{
			top: tint(0xFBF0C8), bottom: tint(0xD99A12),
			polys: []vecPoly{
				vpoly(tint(0xB77A0A), 50, 12, 86, 38, 74, 86, 26, 86, 14, 38),
				vpoly(tint(0xF5C545), 50, 20, 78, 40, 68, 80, 32, 80, 22, 40),
				vpoly(tint(0xFFE49B), 50, 20, 50, 80, 32, 80, 22, 40),
				vpoly(tint(0xFFF3CE), 50, 20, 78, 40, 50, 52),
				vline(30, 34, 48, 26, 3, color.NRGBA{0xFF, 0xFF, 0xFF, 0xAA}),
			},
		},
	},
	{
		ID: "slate", NameKey: "lanchat.avatar.preset.slate",
		Art: avatarArt{
			top: tint(0xE9EDF3), bottom: tint(0x536174),
			polys: []vecPoly{
				vellipse(50, 82, 34, 12, tint(0x3A4657)),
				vellipse(38, 65, 22, 14, tint(0x5A6B80)),
				vellipse(64, 52, 18, 12, tint(0x44536A)),
				vellipse(44, 38, 14, 10, tint(0x6C7F94)),
				vline(30, 60, 46, 66, 2, tint(0x808FA3)),
				vline(56, 48, 72, 54, 2, tint(0x6C7F94)),
			},
		},
	},

	// ---------- 新增 12 个 ----------
	{
		ID: "cat", NameKey: "lanchat.avatar.preset.cat",
		Art: avatarArt{
			top: tint(0xFFE3C2), bottom: tint(0xF2915A),
			polys: []vecPoly{
				vpoly(tint(0xFFF3DC), 24, 40, 20, 12, 44, 28),
				vpoly(tint(0xFFF3DC), 76, 40, 80, 12, 56, 28),
				vpoly(blush, 28, 34, 25, 20, 37, 28),
				vpoly(blush, 72, 34, 75, 20, 63, 28),
				vdisc(50, 56, 32, tint(0xFFF3DC)),
				vellipse(38, 54, 4, 5, ink),
				vellipse(62, 54, 4, 5, ink),
				vdisc(38, 53, 1.6, snow),
				vdisc(62, 53, 1.6, snow),
				vpoly(blush, 46, 64, 54, 64, 50, 69),
				vline(34, 70, 16, 66, 2, ink),
				vline(34, 74, 16, 76, 2, ink),
				vline(66, 70, 84, 66, 2, ink),
				vline(66, 74, 84, 76, 2, ink),
				vellipse(28, 64, 6, 4, color.NRGBA{0xF6, 0x8C, 0x9B, 0x99}),
				vellipse(72, 64, 6, 4, color.NRGBA{0xF6, 0x8C, 0x9B, 0x99}),
			},
		},
	},
	{
		ID: "fox", NameKey: "lanchat.avatar.preset.fox",
		Art: avatarArt{
			top: tint(0xFFE9C9), bottom: tint(0xE2753A),
			polys: []vecPoly{
				vpoly(tint(0xE8703A), 22, 44, 20, 10, 44, 26),
				vpoly(tint(0xE8703A), 78, 44, 80, 10, 56, 26),
				vpoly(coal, 24, 28, 23, 16, 33, 24),
				vpoly(coal, 76, 28, 77, 16, 67, 24),
				vblob(tint(0xE8703A), 50, 26, 74, 36, 84, 62, 64, 82, 50, 88, 36, 82, 16, 62, 26, 36),
				vblob(tint(0xFFF3DC), 50, 100, 32, 78, 50, 70, 68, 78),
				vpoly(coal, 50, 74, 56, 80, 50, 86, 44, 80),
				vellipse(36, 54, 4, 5, ink),
				vellipse(64, 54, 4, 5, ink),
				vdisc(36, 53, 1.6, snow),
				vdisc(64, 53, 1.6, snow),
			},
		},
	},
	{
		ID: "panda", NameKey: "lanchat.avatar.preset.panda",
		Art: avatarArt{
			top: tint(0xE3F5E9), bottom: tint(0x5CAA7E),
			polys: []vecPoly{
				vdisc(24, 30, 16, coal),
				vdisc(76, 30, 16, coal),
				vdisc(50, 56, 32, tint(0xFAFAF6)),
				vellipse(38, 54, 10, 12, coal),
				vellipse(62, 54, 10, 12, coal),
				vdisc(39, 53, 4, snow),
				vdisc(61, 53, 4, snow),
				vdisc(39, 53, 2, ink),
				vdisc(61, 53, 2, ink),
				vpoly(coal, 46, 68, 54, 68, 50, 74),
				vline(50, 74, 50, 78, 2, ink),
				vblob(ink, 50, 78, 44, 82, 56, 82),
			},
		},
	},
	{
		ID: "owl", NameKey: "lanchat.avatar.preset.owl",
		Art: avatarArt{
			top: tint(0xDCE6F7), bottom: tint(0x4C6FA8),
			polys: []vecPoly{
				vpoly(tint(0x7A5A3C), 26, 34, 22, 14, 40, 26),
				vpoly(tint(0x7A5A3C), 74, 34, 78, 14, 60, 26),
				vblob(tint(0x8A6A4C), 50, 30, 82, 44, 80, 74, 50, 90, 20, 74, 18, 44),
				vellipse(50, 74, 22, 16, tint(0xC8A67E)),
				vdisc(36, 50, 14, tint(0xFAFAF2)),
				vdisc(64, 50, 14, tint(0xFAFAF2)),
				vdisc(36, 50, 7, gold),
				vdisc(64, 50, 7, gold),
				vdisc(36, 50, 3, ink),
				vdisc(64, 50, 3, ink),
				vpoly(gold, 44, 60, 56, 60, 50, 70),
				vline(50, 30, 50, 18, 3, tint(0x7A5A3C)),
			},
		},
	},
	{
		ID: "whale", NameKey: "lanchat.avatar.preset.whale",
		Art: avatarArt{
			top: tint(0xD5F1FF), bottom: tint(0x2F8FC4),
			polys: []vecPoly{
				vblob(tint(0x3A6FB0), 14, 60, 30, 42, 58, 40, 78, 52, 82, 70, 62, 80, 34, 78, 16, 70),
				vpoly(tint(0x3A6FB0), 80, 62, 96, 46, 92, 74),
				vblob(tint(0x9FC8E8), 28, 74, 44, 68, 60, 70, 66, 80, 46, 84),
				vdisc(38, 58, 3.5, ink),
				vdisc(38, 57, 1.4, snow),
				vline(34, 64, 46, 67, 2, ink),
				vdisc(20, 34, 5, color.NRGBA{0xFF, 0xFF, 0xFF, 0xCC}),
				vdisc(30, 26, 7, color.NRGBA{0xFF, 0xFF, 0xFF, 0xCC}),
				vdisc(40, 20, 4, color.NRGBA{0xFF, 0xFF, 0xFF, 0xCC}),
			},
		},
	},
	{
		ID: "frog", NameKey: "lanchat.avatar.preset.frog",
		Art: avatarArt{
			top: tint(0xE1F7D2), bottom: tint(0x4CA64C),
			polys: []vecPoly{
				vdisc(31, 36, 13, tint(0x3F9440)),
				vdisc(69, 36, 13, tint(0x3F9440)),
				vdisc(31, 36, 9, snow),
				vdisc(69, 36, 9, snow),
				vdisc(31, 37, 4.5, ink),
				vdisc(69, 37, 4.5, ink),
				vblob(tint(0x66C266), 50, 44, 78, 54, 78, 74, 50, 84, 22, 74, 22, 54),
				// 笑弧：两段细线拼成上扬的嘴，比一整块深色「面罩」自然。
				vline(34, 66, 50, 76, 3, ink),
				vline(50, 76, 66, 66, 3, ink),
				vellipse(24, 62, 6, 4, color.NRGBA{0xF6, 0x8C, 0x9B, 0x88}),
				vellipse(76, 62, 6, 4, color.NRGBA{0xF6, 0x8C, 0x9B, 0x88}),
			},
		},
	},
	{
		ID: "rabbit", NameKey: "lanchat.avatar.preset.rabbit",
		Art: avatarArt{
			top: tint(0xFDE7EF), bottom: tint(0xD26A8E),
			polys: []vecPoly{
				vellipse(38, 26, 8, 20, tint(0xFFF7FA)),
				vellipse(62, 26, 8, 20, tint(0xFFF7FA)),
				vellipse(38, 26, 4, 14, bloom),
				vellipse(62, 26, 4, 14, bloom),
				vdisc(50, 62, 28, tint(0xFFF7FA)),
				vdisc(40, 58, 3.5, ink),
				vdisc(60, 58, 3.5, ink),
				vpoly(bloom, 46, 68, 54, 68, 50, 73),
				vline(50, 73, 50, 77, 2, ink),
				vline(34, 68, 20, 64, 1.6, tint(0xC9A3B2)),
				vline(34, 71, 20, 73, 1.6, tint(0xC9A3B2)),
				vline(66, 68, 80, 64, 1.6, tint(0xC9A3B2)),
				vline(66, 71, 80, 73, 1.6, tint(0xC9A3B2)),
			},
		},
	},
	{
		ID: "bear", NameKey: "lanchat.avatar.preset.bear",
		Art: avatarArt{
			top: tint(0xF8E9D2), bottom: tint(0xB07C4C),
			polys: []vecPoly{
				vdisc(24, 32, 14, tint(0xA9764A)),
				vdisc(76, 32, 14, tint(0xA9764A)),
				vdisc(24, 32, 7, tint(0xD9B08A)),
				vdisc(76, 32, 7, tint(0xD9B08A)),
				vdisc(50, 58, 31, tint(0xBA8555)),
				vellipse(50, 70, 17, 13, tint(0xEBCDAE)),
				vdisc(40, 54, 3.5, ink),
				vdisc(60, 54, 3.5, ink),
				vellipse(50, 66, 5, 4, ink),
				vline(50, 70, 50, 74, 2, ink),
				vblob(ink, 50, 76, 45, 80, 55, 80),
			},
		},
	},
	{
		ID: "rocket", NameKey: "lanchat.avatar.preset.rocket",
		Art: avatarArt{
			top: tint(0xE3E8FA), bottom: tint(0x5568D0),
			polys: []vecPoly{
				vdisc(20, 22, 2, snow),
				vdisc(80, 18, 2.4, snow),
				vdisc(72, 80, 1.8, snow),
				vpoly(tint(0xFF8A5C), 32, 66, 18, 86, 34, 82),
				vpoly(tint(0xFF8A5C), 68, 66, 82, 86, 66, 82),
				vrect(36, 30, 28, 50, 12, tint(0xF7F7FB)),
				vpoly(tint(0xF7F7FB), 50, 10, 68, 34, 32, 34),
				vdisc(50, 48, 9, tint(0x2F4C8C)),
				vdisc(50, 48, 5, tint(0x8FD3EC)),
				vpoly(gold, 44, 82, 56, 82, 50, 96),
				vpoly(tint(0xFFD36B), 47, 82, 53, 82, 50, 90),
			},
		},
	},
	{
		ID: "planet", NameKey: "lanchat.avatar.preset.planet",
		Art: avatarArt{
			top: tint(0xE9E1FB), bottom: tint(0x6C5BC4),
			polys: []vecPoly{
				vdisc(20, 22, 1.8, snow),
				vdisc(78, 30, 1.6, snow),
				vdisc(84, 74, 1.4, snow),
				vellipse(50, 54, 46, 10, tint(0xC4B6F5)),
				vdisc(50, 52, 25, tint(0x8B7BE8)),
				// 环的「前半圈」用半透明覆盖：直接画实心椭圆会盖成一顶帽子。
				vellipse(50, 54, 46, 10, color.NRGBA{0xD8, 0xCE, 0xFA, 0xB0}),
				vdisc(42, 46, 6, tint(0x7566D8)),
				vdisc(60, 62, 4.5, tint(0x7566D8)),
				vdisc(53, 38, 3, tint(0xA79AF0)),
			},
		},
	},
	{
		ID: "cactus", NameKey: "lanchat.avatar.preset.cactus",
		Art: avatarArt{
			top: tint(0xFCEBCE), bottom: tint(0xD99A5B),
			polys: []vecPoly{
				vdisc(78, 22, 9, tint(0xFFE7A8)),
				vrect(40, 26, 20, 48, 10, leafGreen),
				vrect(30, 42, 12, 10, 5, leafGreen),
				vrect(26, 34, 10, 20, 5, leafGreen),
				vrect(58, 50, 12, 10, 5, leafGreen),
				vrect(66, 40, 10, 22, 5, leafGreen),
				vline(50, 36, 50, 48, 2, tint(0x2E8050)),
				vline(44, 52, 44, 64, 2, tint(0x2E8050)),
				vline(56, 58, 56, 70, 2, tint(0x2E8050)),
				vpoly(tint(0xB4653F), 28, 74, 72, 74, 64, 94, 36, 94),
				vrect(28, 72, 44, 8, 3, tint(0xC97A4C)),
			},
		},
	},
	{
		ID: "cloud", NameKey: "lanchat.avatar.preset.cloud",
		Art: avatarArt{
			top: tint(0xDCEBFF), bottom: tint(0x6EA8E8),
			polys: []vecPoly{
				vdisc(72, 26, 12, tint(0xFFE49B)),
				vblob(tint(0xFFFFFF), 30, 46, 42, 32, 60, 34, 72, 46, 74, 60, 30, 62),
				vdisc(38, 48, 16, tint(0xFFFFFF)),
				vdisc(54, 40, 18, tint(0xFFFFFF)),
				vdisc(68, 50, 13, tint(0xFFFFFF)),
				vrect(22, 54, 58, 16, 8, tint(0xFFFFFF)),
				vline(36, 24, 36, 34, 2, tint(0xEFF6FF)),
				vline(46, 22, 46, 30, 2, tint(0xEFF6FF)),
				vellipse(34, 82, 4, 6, tint(0xBFE6FF)),
				vellipse(50, 86, 4, 6, tint(0xBFE6FF)),
				vellipse(66, 82, 4, 6, tint(0xBFE6FF)),
			},
		},
	},
}

// bloom 是兔子内耳的粉色；单独起名避免和 blush 混用（前者更淡）。
var bloom = color.NRGBA{0xF7, 0xB8, 0xC8, 0xFF}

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
// 圆角裁切在渲染里完成（半径取边长的 22%）：头像在列表与气泡里都是方形贴图，
// 直角会显得像一张色块；圆角后和「首字占位」的圆形头像风格一致。
func presetAvatarImage(id string, size int) image.Image {
	preset, ok := presetByID(id)
	if !ok || size <= 0 {
		return nil
	}
	img := preset.Art.render(size)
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
//
// 结果按 id+尺寸缓存：气泡与列表每帧都会请求同一张头像，光栅化的开销
// 不能压在每帧上。
func presetAvatarBitmap(id string, size int) *gfx.Bitmap {
	if size <= 0 {
		return nil
	}
	key := fmt.Sprintf("%s@%d", id, size)
	if cached, ok := avatarBitmapCache.Load(key); ok {
		return cached.(*gfx.Bitmap)
	}
	img := presetAvatarImage(id, size)
	if img == nil {
		return nil
	}
	bitmap := bitmapFromImage(img, size)
	if bitmap != nil {
		avatarBitmapCache.Store(key, bitmap)
	}
	return bitmap
}
