package kit

import (
	"bytes"
	"image/png"
	"sync"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/assets"
)

// LogoSize 是应用图标的原始像素格数。标题栏与托盘共用同一份只读缩略图。
const LogoSize = 32

// AppLogo 按像素画的格心采样，保留透明圆角。需要叠加未读标记时先复制 Pix。
var AppLogo = sync.OnceValue(func() gfx.Bitmap {
	b := gfx.Bitmap{Width: LogoSize, Height: LogoSize, Stride: LogoSize * 4, Pix: make([]byte, LogoSize*LogoSize*4)}
	img, err := png.Decode(bytes.NewReader(assets.AppIcon))
	if err != nil {
		return b
	}
	bounds := img.Bounds()
	for y := range LogoSize {
		for x := range LogoSize {
			sx := bounds.Min.X + (2*x+1)*bounds.Dx()/(2*LogoSize)
			sy := bounds.Min.Y + (2*y+1)*bounds.Dy()/(2*LogoSize)
			r, g, blue, a := img.At(sx, sy).RGBA()
			i := y*b.Stride + x*4
			b.Pix[i], b.Pix[i+1], b.Pix[i+2], b.Pix[i+3] = byte(blue>>8), byte(g>>8), byte(r>>8), byte(a>>8)
		}
	}
	return b
})
