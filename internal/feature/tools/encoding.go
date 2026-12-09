package tools

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"
)

// 编码工具箱的标签页。
type encTab int

const (
	encTabCharset encTab = iota
	encTabMojibake
	encTabURL
	encTabBase64
	encTabImage
	encTabBaseX
	encTabUnicode
	encTabHex
)

// charsets 是字符编码标签支持的目标编码；不引 x/text，先覆盖最常见的四种。
var charsets = []string{"UTF-8", "UTF-16LE", "UTF-16BE", "ISO-8859-1"}

// encodingState 是编码工具箱的状态。
type encodingState struct {
	tab      encTab
	input    string
	output   string
	err      string
	charset  string
	fromBase int
	toBase   int
}

// encodingView 是编码工具箱：标签页 + 工具条 + 输入/结果。
func (f *Feature) encodingView(c ui.C) {
	i18n := f.deps.I18n
	tabs := []encTab{
		encTabCharset, encTabMojibake, encTabURL, encTabBase64,
		encTabImage, encTabBaseX, encTabUnicode, encTabHex,
	}
	ui.Tabs(c, &f.enc.tab, tabs, func(v encTab) string {
		switch v {
		case encTabCharset:
			return i18n.T("tools.tab.charset")
		case encTabMojibake:
			return i18n.T("tools.tab.mojibake")
		case encTabURL:
			return i18n.T("tools.tab.url")
		case encTabBase64:
			return i18n.T("tools.tab.base64")
		case encTabImage:
			return i18n.T("tools.tab.image")
		case encTabBaseX:
			return i18n.T("tools.tab.basex")
		case encTabUnicode:
			return i18n.T("tools.tab.unicode")
		default:
			return i18n.T("tools.tab.hex")
		}
	}).Line()

	// 图片标签与独立卡片共用一套界面。
	if f.enc.tab == encTabImage {
		f.imageBody(c)
		return
	}

	f.errorBar(c, &f.enc.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		switch f.enc.tab {
		case encTabCharset:
			ui.Select(c, &f.enc.charset, charsets, nil)
			if ui.Button(c, i18n.T("tools.charset.encode")).Clicked() {
				f.runCharset(false)
			}
			if ui.Button(c, i18n.T("tools.charset.decode")).Outline().Clicked() {
				f.runCharset(true)
			}
		case encTabMojibake:
			ui.Text(c, i18n.T("tools.mojibake.hint")).FontSize(11).Muted()
			if ui.Button(c, i18n.T("tools.mojibake.fix")).Clicked() {
				f.runMojibake()
			}
		case encTabURL:
			if ui.Button(c, i18n.T("tools.encode")).Clicked() {
				f.runURL(false)
			}
			if ui.Button(c, i18n.T("tools.decode")).Outline().Clicked() {
				f.runURL(true)
			}
		case encTabBase64:
			if ui.Button(c, i18n.T("tools.encode")).Clicked() {
				f.runBase64(false)
			}
			if ui.Button(c, i18n.T("tools.decode")).Outline().Clicked() {
				f.runBase64(true)
			}
		case encTabBaseX:
			ui.Text(c, i18n.T("tools.basex.from")).FontSize(11).Muted()
			ui.Select(c, &f.enc.fromBase, bases36, intLabel)
			ui.Text(c, i18n.T("tools.basex.to")).FontSize(11).Muted()
			ui.Select(c, &f.enc.toBase, bases36, intLabel)
			if ui.Button(c, i18n.T("tools.convert")).Clicked() {
				f.runBaseX()
			}
		case encTabUnicode:
			if ui.Button(c, i18n.T("tools.encode")).Clicked() {
				f.runUnicode(false)
			}
			if ui.Button(c, i18n.T("tools.decode")).Outline().Clicked() {
				f.runUnicode(true)
			}
		case encTabHex:
			if ui.Button(c, i18n.T("tools.encode")).Clicked() {
				f.runHex(false)
			}
			if ui.Button(c, i18n.T("tools.decode")).Outline().Clicked() {
				f.runHex(true)
			}
		}
	})

	ui.Column(c).Grow(1).FillWidth().Gap(8).Children(func() {
		f.encIO(c)
	})
}

// encIO 是编码工具共用的输入/结果两块。
func (f *Feature) encIO(c ui.C) {
	i18n := f.deps.I18n

	ui.Text(c, i18n.T("tools.input")).FontSize(11).Muted()
	ui.TextArea(c, &f.enc.input, "", i18n.T("tools.inputPlaceholder")).
		FillWidth().Grow(1).Mono()

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.enc.output, &f.enc.err)
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Small().Clicked() {
			f.enc.input, f.enc.output, f.enc.err = "", "", ""
		}
	})
	ui.TextArea(c, &f.enc.output, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// encResult 统一落结果或错误。
func (f *Feature) encResult(out string, err error) {
	if err != nil {
		f.enc.output = ""
		f.enc.err = err.Error()
		f.invalidate()
		return
	}
	f.enc.output = out
	f.enc.err = ""
	f.invalidate()
}

// runCharset 把文本按所选字符编码编成十六进制字节，或反向解码。
func (f *Feature) runCharset(decode bool) {
	if f.enc.input == "" {
		f.encResult("", nil)
		return
	}
	if !decode {
		data, err := encodeCharset(f.enc.input, f.enc.charset)
		if err != nil {
			f.encResult("", err)
			return
		}
		f.encResult(hex.EncodeToString(data), nil)
		return
	}
	data, err := decodeHexInput(f.enc.input)
	if err != nil {
		f.encResult("", err)
		return
	}
	out, err := decodeCharset(data, f.enc.charset)
	f.encResult(out, err)
}

// runMojibake 还原「被当作 Latin-1 解码的 UTF-8」文本。
func (f *Feature) runMojibake() {
	if f.enc.input == "" {
		f.encResult("", nil)
		return
	}
	out, err := mojibakeFix(f.enc.input)
	f.encResult(out, err)
}

// runURL 做 URL 百分号编解码。
func (f *Feature) runURL(decode bool) {
	if f.enc.input == "" {
		f.encResult("", nil)
		return
	}
	if !decode {
		f.encResult(url.QueryEscape(f.enc.input), nil)
		return
	}
	out, err := url.QueryUnescape(f.enc.input)
	if err != nil {
		f.encResult("", fmt.Errorf("URL 解码失败: %w", err))
		return
	}
	f.encResult(out, nil)
}

// runBase64 是原来单页 Base64 的行为：编码用标准表，解码宽容三种写法。
func (f *Feature) runBase64(decode bool) {
	f.enc.err = ""
	if strings.TrimSpace(f.enc.input) == "" {
		f.enc.output = ""
		f.invalidate()
		return
	}
	if !decode {
		f.enc.output = base64.StdEncoding.EncodeToString([]byte(f.enc.input))
		f.invalidate()
		return
	}
	out, err := decodeBase64(f.enc.input)
	if err != nil {
		f.enc.output = ""
		f.enc.err = f.deps.I18n.Tf("tools.decodeFailed", "err", err.Error())
		f.invalidate()
		return
	}
	f.enc.output = out
	f.invalidate()
}

// runBaseX 在任意两个 2~36 进制之间换算。
func (f *Feature) runBaseX() {
	if f.enc.input == "" {
		f.encResult("", nil)
		return
	}
	out, err := convertBase(f.enc.input, f.enc.fromBase, f.enc.toBase)
	f.encResult(out, err)
}

// runUnicode 做 \uXXXX 转义与还原。
func (f *Feature) runUnicode(decode bool) {
	if f.enc.input == "" {
		f.encResult("", nil)
		return
	}
	if !decode {
		f.encResult(unicodeEscape(f.enc.input), nil)
		return
	}
	out, err := unicodeUnescape(f.enc.input)
	f.encResult(out, err)
}

// runHex 做文本与十六进制字符串的互转。
func (f *Feature) runHex(decode bool) {
	if f.enc.input == "" {
		f.encResult("", nil)
		return
	}
	if !decode {
		f.encResult(hex.EncodeToString([]byte(f.enc.input)), nil)
		return
	}
	data, err := decodeHexInput(f.enc.input)
	if err != nil {
		f.encResult("", err)
		return
	}
	f.encResult(string(data), nil)
}

// encodeCharset 把文本编成所选字符编码的字节。
func encodeCharset(s, charset string) ([]byte, error) {
	switch charset {
	case "UTF-8":
		return []byte(s), nil
	case "UTF-16LE", "UTF-16BE":
		units := utf16.Encode([]rune(s))
		out := make([]byte, len(units)*2)
		for i, u := range units {
			if charset == "UTF-16LE" {
				out[2*i] = byte(u)
				out[2*i+1] = byte(u >> 8)
			} else {
				out[2*i] = byte(u >> 8)
				out[2*i+1] = byte(u)
			}
		}
		return out, nil
	case "ISO-8859-1":
		out := make([]byte, 0, len(s))
		for _, r := range s {
			if r > 0xFF {
				return nil, fmt.Errorf("字符 %q 不在 ISO-8859-1 范围内", r)
			}
			out = append(out, byte(r))
		}
		return out, nil
	default:
		return nil, fmt.Errorf("未知字符编码 %s", charset)
	}
}

// decodeCharset 把字节按所选字符编码还原成文本。
func decodeCharset(data []byte, charset string) (string, error) {
	switch charset {
	case "UTF-8":
		if !utf8.Valid(data) {
			return "", errors.New("不是合法的 UTF-8 字节")
		}
		return string(data), nil
	case "UTF-16LE", "UTF-16BE":
		if len(data)%2 != 0 {
			return "", errors.New("UTF-16 字节长度必须是偶数")
		}
		units := make([]uint16, len(data)/2)
		for i := range units {
			if charset == "UTF-16LE" {
				units[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
			} else {
				units[i] = uint16(data[2*i])<<8 | uint16(data[2*i+1])
			}
		}
		return string(utf16.Decode(units)), nil
	case "ISO-8859-1":
		runes := make([]rune, len(data))
		for i, b := range data {
			runes[i] = rune(b)
		}
		return string(runes), nil
	default:
		return "", fmt.Errorf("未知字符编码 %s", charset)
	}
}

// mojibakeFix 把「UTF-8 被当成 Latin-1 显示」的乱码还原。
func mojibakeFix(s string) (string, error) {
	data := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			return "", fmt.Errorf("字符 %q 超出 Latin-1 范围，无法还原", r)
		}
		data = append(data, byte(r))
	}
	if !utf8.Valid(data) {
		return "", errors.New("无法还原：字节序列不是合法 UTF-8")
	}
	return string(data), nil
}

// unicodeEscape 把每个字符转成 \uXXXX；非 BMP 字符写成代理对。
func unicodeEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 6)
	for _, r := range s {
		if r > 0xFFFF {
			r -= 0x10000
			hi := 0xD800 + (r >> 10)
			lo := 0xDC00 + (r & 0x3FF)
			fmt.Fprintf(&b, "\\u%04X\\u%04X", hi, lo)
			continue
		}
		fmt.Fprintf(&b, "\\u%04X", r)
	}
	return b.String()
}

// unicodeUnescape 还原 \uXXXX；非转义字符原样保留，支持代理对。
func unicodeUnescape(s string) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == 'u' || s[i+1] == 'U') {
			if i+6 > len(s) {
				return "", fmt.Errorf("位置 %d: \\u 转义不完整", i+1)
			}
			v, err := strconv.ParseUint(s[i+2:i+6], 16, 16)
			if err != nil {
				return "", fmt.Errorf("位置 %d: 非法的 \\u 转义", i+1)
			}
			r := rune(v)
			if utf16.IsSurrogate(r) && i+12 <= len(s) && s[i+6] == '\\' && s[i+7] == 'u' {
				v2, err2 := strconv.ParseUint(s[i+8:i+12], 16, 16)
				if err2 == nil {
					if dec := utf16.DecodeRune(r, rune(v2)); dec != utf8.RuneError {
						b.WriteRune(dec)
						i += 12
						continue
					}
				}
			}
			b.WriteRune(r)
			i += 6
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += size
	}
	return b.String(), nil
}

// convertBase 把 from 进制字符串换成 to 进制（2~36）。
func convertBase(s string, from, to int) (string, error) {
	if from < 2 || from > 36 || to < 2 || to > 36 {
		return "", errors.New("进制必须在 2~36 之间")
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "")
	if s == "" {
		return "", errors.New("输入为空")
	}
	n, ok := new(big.Int).SetString(strings.ToUpper(s), from)
	if !ok {
		return "", fmt.Errorf("不是合法的 %d 进制数", from)
	}
	return strings.ToUpper(n.Text(to)), nil
}

// decodeHexInput 宽容读取十六进制：忽略空白、冒号、逗号与 0x 前缀。
func decodeHexInput(s string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n', ':', ',':
			return -1
		}
		return r
	}, s)
	clean = strings.ReplaceAll(clean, "0x", "")
	clean = strings.ReplaceAll(clean, "0X", "")
	if clean == "" {
		return nil, errors.New("输入为空")
	}
	if len(clean)%2 != 0 {
		return nil, errors.New("十六进制长度必须是偶数")
	}
	data, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("不是合法的十六进制: %w", err)
	}
	return data, nil
}

// decodeBase64 宽容解码：忽略空白与换行，兼容标准/URL-safe/无填充三种写法。
func decodeBase64(text string) (string, error) {
	clean := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, text)
	if clean == "" {
		return "", errors.New("输入为空")
	}

	attempts := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	var last error
	for _, enc := range attempts {
		if out, err := enc.DecodeString(clean); err == nil {
			return string(out), nil
		} else {
			last = err
		}
	}
	return "", last
}
