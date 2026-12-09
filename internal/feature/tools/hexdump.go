package tools

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// hexFileLimit 是 Hex 查看单次展示的上限：再长就没有阅读价值，也避免卡住界面。
const hexFileLimit = 64 * 1024

// hexState 是 Hex 查看的状态。
type hexState struct {
	text   string
	path   string
	output string
	err    string
}

// hexView 是 Hex 查看：文本框或文件 → 偏移 + 十六进制 + ASCII。
func (f *Feature) hexView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.hex.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.hex.generate")).Clicked() {
			f.runHexDump()
		}
		if ui.Button(c, i18n.T("tools.hex.pickFile")).Outline().Clicked() {
			f.pickHexFile(c)
		}
		ui.TextField(c, &f.hex.path, "", i18n.T("tools.hex.path")).FillWidth().Grow(1)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Clicked() {
			f.copyText(f.hex.output, &f.hex.err)
		}
	})

	ui.Text(c, i18n.T("tools.hex.text")).FontSize(11).Muted()
	ui.TextArea(c, &f.hex.text, "", i18n.T("tools.hex.textPlaceholder")).
		FillWidth().Height(110).Mono()

	ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
	ui.TextArea(c, &f.hex.output, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// runHexDump 把文本框内容排成十六进制视图。
func (f *Feature) runHexDump() {
	f.hex.output = hexDump([]byte(f.hex.text))
	f.hex.err = ""
	f.invalidate()
}

// pickHexFile 打开自绘文件选择器，选中后读取文件前 64 KB。
func (f *Feature) pickHexFile(c ui.C) {
	_ = c
	kit.OpenFilePicker(kit.FilePickerOptions{
		Title: f.deps.I18n.T("tools.hex.pickFile"),
		OnPick: func(path string) {
			f.hex.path = path
			f.readHexFile()
		},
	})
}

// readHexFile 在后台读取文件，避免网络盘或大文件卡住窗口线程。
func (f *Feature) readHexFile() {
	path := f.hex.path
	if path == "" {
		return
	}
	go func() {
		file, err := os.Open(path)
		if err != nil {
			f.post(func() {
				f.hex.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.hex.readFailed"), err)
				f.invalidate()
			})
			return
		}
		defer file.Close()

		data, err := io.ReadAll(io.LimitReader(file, hexFileLimit+1))
		if err != nil {
			f.post(func() {
				f.hex.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.hex.readFailed"), err)
				f.invalidate()
			})
			return
		}
		f.post(func() {
			truncated := len(data) > hexFileLimit
			if truncated {
				data = data[:hexFileLimit]
			}
			out := hexDump(data)
			if truncated {
				out += fmt.Sprintf("…\n%s", f.deps.I18n.Tf("tools.hex.truncated", "n", fmt.Sprintf("%d", hexFileLimit)))
			}
			f.hex.output = out
			f.hex.err = ""
			f.invalidate()
		})
	}()
}

// hexDump 生成标准的十六进制视图：8 位偏移、16 字节、ASCII。
func hexDump(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(data) * 4)
	for off := 0; off < len(data); off += 16 {
		end := min(off+16, len(data))
		fmt.Fprintf(&b, "%08x  ", off)
		for i := off; i < off+16; i++ {
			if i < end {
				fmt.Fprintf(&b, "%02x ", data[i])
			} else {
				b.WriteString("   ")
			}
			if i == off+7 {
				b.WriteByte(' ')
			}
		}
		b.WriteString(" |")
		for _, ch := range data[off:end] {
			if ch >= 32 && ch < 127 {
				b.WriteByte(ch)
				continue
			}
			b.WriteByte('.')
		}
		b.WriteString("|\n")
	}
	return b.String()
}
