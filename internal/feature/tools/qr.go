package tools

import (
	"bytes"
	"errors"
	"image/png"
	"strings"

	"github.com/skip2/go-qrcode"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// qrState 是二维码工具的状态。
type qrState struct {
	text   string
	size   int
	bitmap *gfx.Bitmap
	err    string
}

// qrView 是二维码生成：文本 → 位图，文本可复制。
func (f *Feature) qrView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.qr.err)

	ui.TextArea(c, &f.qr.text, "", i18n.T("tools.qr.textPlaceholder")).
		FillWidth().Height(90).Mono()

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.qr.size")).FontSize(11).Muted()
		ui.Select(c, &f.qr.size, []int{256, 384, 512}, intLabel)
		if ui.Button(c, i18n.T("tools.qr.generate")).Clicked() {
			f.runQR()
		}
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.qr.text, &f.qr.err)
		}
		ui.Spacer(c)
	})

	if f.qr.bitmap == nil {
		ui.Text(c, i18n.T("tools.qr.empty")).FontSize(11).Muted()
		return
	}
	ui.Row(c).FillWidth().Grow(1).Center().Children(func() {
		ui.Image(c, *f.qr.bitmap).Size(280, 280)
	})
}

// runQR 生成二维码位图。
func (f *Feature) runQR() {
	if strings.TrimSpace(f.qr.text) == "" {
		f.qr.bitmap = nil
		f.qr.err = f.deps.I18n.T("tools.qr.emptyInput")
		f.invalidate()
		return
	}
	bitmap, err := generateQR(f.qr.text, f.qr.size)
	if err != nil {
		f.qr.bitmap = nil
		f.qr.err = err.Error()
		f.invalidate()
		return
	}
	f.qr.bitmap = bitmap
	f.qr.err = ""
	f.invalidate()
}

// generateQR 用 go-qrcode 生成 PNG，再转成预览位图。
func generateQR(text string, size int) (*gfx.Bitmap, error) {
	data, err := qrcode.Encode(text, qrcode.Medium, size)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	bitmap := bitmapFromImage(img, 0)
	if bitmap == nil {
		return nil, errors.New("二维码位图生成失败")
	}
	return bitmap, nil
}
