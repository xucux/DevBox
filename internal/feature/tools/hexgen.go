package tools

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"
)

// hexGenMaxDigits 是位数上限：1024 位 = 512 字节，够造随机 ID、测试向量、
// 一次性的固定长度 token；再大就该用密码/密钥工具而不是「随手生成」。
const hexGenMaxDigits = 1024

// hexGenPresets 是快捷位数：UUID 去掉横线（32 位）、MD5 前缀（8 位）、
// IV（32 位）、8 字节整型（16 位）这些常见长度的直接命中。
var hexGenPresets = []int{2, 4, 8, 16, 32, 64}

// hexGenState 是 Hex 生成器的状态。
type hexGenState struct {
	// digitsText 是位数输入框的原文：非法输入要留在框里让人看见，不静默吞掉。
	digitsText string
	upper      bool
	prefix     bool
	items      []string
	err        string

	// 数值转换：十进制 ↔ 十六进制。输入即转换，不需要点按钮。
	convMode  string // 见 hexConvModes
	convInput string
}

// hexConvModes 是数值转换的两个方向，值即 ui.Choice 的绑定值。
const (
	hexConvDecToHex = "dec2hex"
	hexConvHexToDec = "hex2dec"
)

// hexgenView 是 Hex 生成：按位数出随机十六进制串，可大写、可带 0x。
func (f *Feature) hexgenView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	f.errorBar(c, &f.hexgen.err)

	digits, digitsErr := parseHexDigits(f.hexgen.digitsText)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.hexgen.digits")).FontSize(12)
		ui.TextField(c, &f.hexgen.digitsText, i18n.T("tools.hexgen.digits"), "16").
			Mono().Width(90)
		ui.Text(c, i18n.T("tools.hexgen.digitsHint")).FontSize(11).Muted()
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.hexgen.generate")).Clicked() {
			f.generateHex(digits, digitsErr, 1)
		}
		if ui.Button(c, i18n.T("tools.hexgen.generate5")).Outline().Clicked() {
			f.generateHex(digits, digitsErr, 5)
		}
	})

	// 快捷位数：当前位数对应的那颗改用描边样式，点一下就从这里开始生成。
	ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.hexgen.presets")).FontSize(12)
		for _, preset := range hexGenPresets {
			text := strconv.Itoa(preset)
			button := ui.Button(c, text).Small().Ghost()
			if preset == digits {
				button = ui.Button(c, text).Small().Outline()
			}
			if button.Clicked() {
				f.setHexDigits(preset)
			}
		}
	})

	ui.Row(c).FillWidth().Gap(14).Items(ui.Center).Children(func() {
		before := f.hexgen.upper
		if ui.Checkbox(c, &f.hexgen.upper, i18n.T("tools.hexgen.upper")).Clicked() &&
			f.hexgen.upper != before {
			f.reformatHex()
		}
		before = f.hexgen.prefix
		if ui.Checkbox(c, &f.hexgen.prefix, i18n.T("tools.hexgen.prefix")).Clicked() &&
			f.hexgen.prefix != before {
			f.reformatHex()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.hexgen.copyAll")).Ghost().Small().Clicked() {
			f.copyText(lineList(f.hexgen.items), &f.hexgen.err)
		}
	})

	if digitsErr != nil {
		ui.Text(c, digitsErr.Error()).FontSize(11).Color(theme.Danger)
	} else {
		// 位数与 bit/字节的换算写在界面上：说「位数」到底是字符还是 bit 是这东西最容易吵的地方。
		ui.Text(c, i18n.Tf("tools.hexgen.sizeHint",
			"digits", strconv.Itoa(digits),
			"bytes", strconv.Itoa((digits+1)/2),
			"bits", strconv.Itoa(digits*4),
		)).FontSize(11).Muted()
	}

	// 转换区在结果列表之前：两者都放在列表上面，结果区才能一直撑到底，
	// 不会出现「列表占满高度、转换区孤零零贴在窗口底」的空档。
	f.hexConvertView(c)

	ui.Divider(c)
	ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
	if len(f.hexgen.items) == 0 {
		ui.Text(c, i18n.T("tools.hexgen.empty")).FontSize(11).Muted()
		return
	}

	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		for i := range f.hexgen.items {
			cc := c.KeyInt(11000 + i)
			item := f.hexgen.items[i]
			ui.Row(cc).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(cc, item).Mono().FontSize(12)
				ui.Spacer(cc)
				if ui.Button(cc, f.deps.I18n.T("tools.copy")).Ghost().Small().Clicked() {
					f.copyText(item, &f.hexgen.err)
				}
			})
		}
	})
}

// hexConvertView 是页尾的「数值转换」：十进制 ↔ 十六进制，输入即出结果。
//
// 转的是任意精度整数（math/big），64 位 ID、超长整型都不会溢出；
// 十进制转十六进制时按上面的「位数」左补零，正好用来凑定长的 ID。
func (f *Feature) hexConvertView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Text(c, i18n.T("tools.hexgen.convTitle")).FontSize(13).Bold().PadTop(6)

	mode := f.hexgen.convMode
	if mode != hexConvHexToDec {
		mode = hexConvDecToHex
	}
	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		if ui.Choice(c, &mode, []string{hexConvDecToHex, hexConvHexToDec},
			func(value string) string {
				if value == hexConvHexToDec {
					return i18n.T("tools.hexgen.convHexToDec")
				}
				return i18n.T("tools.hexgen.convDecToHex")
			}).Width(260).Changed() {
			f.hexgen.convMode = mode
			f.invalidate()
		}
		convBefore := f.hexgen.convInput
		ui.TextField(c, &f.hexgen.convInput, i18n.T("tools.hexgen.convValue"),
			i18n.T("tools.hexgen.convPlaceholder")).Mono().FillWidth().Grow(1)
		// 值在同一帧内已写回；变了才请求下一帧，否则会一直重绘（空闲 CPU 不为 0）。
		if f.hexgen.convInput != convBefore {
			f.invalidate()
		}
	})

	out, err := f.convertHexValue()
	switch {
	case err != nil:
		ui.Text(c, err.Error()).FontSize(11).Color(theme.Danger)
	case out == "":
		ui.Text(c, i18n.T("tools.hexgen.convEmpty")).FontSize(11).Muted()
	default:
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, out).Mono().FontSize(13).Color(theme.Primary).Grow(1)
			if ui.Button(c, i18n.T("tools.copy")).Outline().Small().Clicked() {
				f.copyText(out, &f.hexgen.err)
			}
		})
	}
	if digits, err := parseHexDigits(f.hexgen.digitsText); err == nil && f.hexgen.convMode != hexConvHexToDec {
		ui.Text(c, i18n.Tf("tools.hexgen.convPadHint", "digits", strconv.Itoa(digits))).
			FontSize(11).Muted()
	}
}

// convertHexValue 按当前方向转换输入框里的数值；空输入返回空串、无错误。
func (f *Feature) convertHexValue() (string, error) {
	text := strings.TrimSpace(f.hexgen.convInput)
	if text == "" {
		return "", nil
	}
	if f.hexgen.convMode == hexConvHexToDec {
		return hexToDec(text)
	}
	padTo := 0
	if digits, err := parseHexDigits(f.hexgen.digitsText); err == nil {
		padTo = digits
	}
	return decToHex(text, padTo, f.hexgen.upper, f.hexgen.prefix)
}

// decToHex 十进制 → 十六进制，padTo > 0 时左补零到这个长度。
func decToHex(text string, padTo int, upper, prefix bool) (string, error) {
	value, ok := new(big.Int).SetString(strings.ReplaceAll(text, "_", ""), 10)
	if !ok {
		return "", fmt.Errorf("不是合法的十进制整数：%s", text)
	}
	if value.Sign() < 0 {
		return "", errors.New("只支持非负整数（负数没有定长的十六进制写法）")
	}
	digits := value.Text(16)
	if upper {
		digits = strings.ToUpper(digits)
	}
	if padTo > len(digits) {
		digits = strings.Repeat("0", padTo-len(digits)) + digits
	}
	if prefix {
		return "0x" + digits, nil
	}
	return digits, nil
}

// hexToDec 十六进制 → 十进制；接受 0x 前缀、空格与下划线分隔。
func hexToDec(text string) (string, error) {
	plain := strings.TrimSpace(text)
	plain = strings.TrimPrefix(strings.TrimPrefix(plain, "0x"), "0X")
	plain = strings.NewReplacer(" ", "", "_", "").Replace(plain)
	if plain == "" {
		return "", fmt.Errorf("请输入十六进制数值")
	}
	value, ok := new(big.Int).SetString(plain, 16)
	if !ok {
		return "", fmt.Errorf("不是合法的十六进制：%s", text)
	}
	return value.String(), nil
}

// setHexDigits 由快捷位数按钮写入位数并立刻出一条，点一下就拿到结果。
func (f *Feature) setHexDigits(digits int) {
	f.hexgen.digitsText = strconv.Itoa(digits)
	f.generateHex(digits, nil, 1)
}

// generateHex 追加 count 条随机十六进制串（最多保留 50 条）。
func (f *Feature) generateHex(digits int, digitsErr error, count int) {
	if digitsErr != nil {
		f.hexgen.err = digitsErr.Error()
		f.invalidate()
		return
	}
	for range count {
		text, err := randomHex(digits, f.hexgen.upper)
		if err != nil {
			f.hexgen.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.hexgen.failed"), err)
			f.invalidate()
			return
		}
		f.hexgen.items = append(f.hexgen.items, decorateHex(text, f.hexgen.upper, f.hexgen.prefix))
	}
	if len(f.hexgen.items) > 50 {
		f.hexgen.items = f.hexgen.items[len(f.hexgen.items)-50:]
	}
	f.hexgen.err = ""
	f.invalidate()
}

// reformatHex 按当前大小写与前缀重排已有条目：同一串十六进制，往返无损。
func (f *Feature) reformatHex() {
	for i, item := range f.hexgen.items {
		f.hexgen.items[i] = decorateHex(item, f.hexgen.upper, f.hexgen.prefix)
	}
	f.invalidate()
}

// parseHexDigits 解析位数输入。
func parseHexDigits(text string) (int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, errors.New("位数不能为空")
	}
	digits, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("位数必须是整数：%s", text)
	}
	if digits < 1 || digits > hexGenMaxDigits {
		return 0, fmt.Errorf("位数需在 1–%d 之间", hexGenMaxDigits)
	}
	return digits, nil
}

// randomHex 生成 digits 位随机十六进制串（每位 4 bit）。
func randomHex(digits int, upper bool) (string, error) {
	if digits < 1 {
		return "", fmt.Errorf("位数必须大于 0")
	}
	// 奇数位也要凑够字节：多出的半个字节截掉，长度才精确。
	buf := make([]byte, (digits+1)/2)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	text := hex.EncodeToString(buf)[:digits]
	if upper {
		text = strings.ToUpper(text)
	}
	return text, nil
}

// decorateHex 按选项给一串十六进制统一大小写、可加 0x 前缀。
func decorateHex(text string, upper, prefix bool) string {
	plain := strings.TrimPrefix(strings.TrimPrefix(text, "0x"), "0X")
	if upper {
		plain = strings.ToUpper(plain)
	} else {
		plain = strings.ToLower(plain)
	}
	if prefix {
		return "0x" + plain
	}
	return plain
}

// lineList 把列表拼成每行一条，供「复制全部」。
func lineList(items []string) string {
	return strings.Join(items, "\n")
}
