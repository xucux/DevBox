package tools

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/rc4"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/emmansun/gmsm/sm4"
	"github.com/vivaui/viva/ui"
	"golang.org/x/crypto/blowfish"

	"github.com/xucux/devbox/internal/kit"
)

// symAlgo 是对称工具支持的算法，顺序即左侧列表展示顺序。
type symAlgo int

const (
	symSM4 symAlgo = iota
	symDES
	symTripleDES
	symAES
	symRC2
	symRC4
	symRC5
	symRC6
	symBlowfish
	symRabbit
	symXOR
	symMorse
	symCaesar
)

var symAlgos = []symAlgo{
	symSM4, symDES, symTripleDES, symAES, symRC2, symRC4, symRC5,
	symRC6, symBlowfish, symRabbit, symXOR, symMorse, symCaesar,
}

// symKind 决定参数区与加解密路径。
type symKind int

const (
	symKindBlock symKind = iota
	symKindStream
	symKindXOR
	symKindMorse
	symKindCaesar
)

// 分组密码工作模式，顺序即下拉选项顺序。
const (
	symModeECB = iota
	symModeCBC
	symModeCFB
	symModeOFB
	symModeCTR
	symModeGCM
)

var symModeLabels = []string{"ECB", "CBC", "CFB", "OFB", "CTR", "GCM"}

// 密钥 / IV 的输入格式（共用同一个下拉）。
const (
	symFmtText = iota
	symFmtHex
	symFmtBase64
)

// 密文编码（加密输出与解密输入共用）。
const (
	symOutBase64 = iota
	symOutHex
)

// 填充方式。
const (
	symPadPKCS7 = iota
	symPadZero
	symPadNone
)

// symState 是对称工具的状态；字段只在窗口线程读写。
type symState struct {
	algo   symAlgo
	key    string
	iv     string
	mode   int
	pad    int
	keyFmt int
	outFmt int
	shift  int

	input  string
	output string
	err    string
}

// symView 是对称加密/解密页：左侧算法列表 + 右侧参数与输入输出。
func (f *Feature) symView(c ui.C) {
	i18n := f.deps.I18n
	labels := make([]string, len(symAlgos))
	for i, a := range symAlgos {
		labels[i] = symAlgoTitle(i18n, a)
	}
	ui.Row(c).FillWidth().Grow(1).Gap(16).Children(func() {
		f.algoList(c, 6200, labels, int(f.sym.algo), func(i int) { f.symPick(symAlgos[i]) })
		ui.Column(c).Grow(1).FillHeight().Gap(8).Children(func() {
			f.errorBar(c, &f.sym.err)
			f.symParams(c)
			ui.Text(c, i18n.T("tools.sym.input")).FontSize(11).Muted()
			ui.TextArea(c, &f.sym.input, "", i18n.T("tools.sym.inputPh")).FillWidth().Height(104).Mono()
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if ui.Button(c, i18n.T("tools.sym.encrypt")).Clicked() {
					f.runSym(true)
				}
				if ui.Button(c, i18n.T("tools.sym.decrypt")).Outline().Clicked() {
					f.runSym(false)
				}
				ui.Spacer(c)
				if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
					f.copyText(f.sym.output, &f.sym.err)
				}
			})
			ui.Text(c, i18n.T("tools.sym.output")).FontSize(11).Muted()
			ui.TextArea(c, &f.sym.output, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
		})
	})
}

// symPick 切换对称算法：新算法不支持当前模式时回退 ECB，清空上次结果与错误。
func (f *Feature) symPick(next symAlgo) {
	if f.sym.algo == next {
		return
	}
	f.sym.algo = next
	if f.sym.mode == symModeGCM && symAlgos[next].blockSize() != 16 {
		f.sym.mode = symModeECB
	}
	f.sym.output = ""
	f.sym.err = ""
	f.invalidate()
}

// symParams 按当前算法声明参数区。
func (f *Feature) symParams(c ui.C) {
	i18n := f.deps.I18n
	s := &f.sym
	a := symAlgos[s.algo]

	switch a.kind() {
	case symKindMorse:
		ui.Text(c, i18n.T("tools.sym.morseHint")).FontSize(11).Muted()
		return
	case symKindCaesar:
		shifts := make([]int, 25)
		for i := range shifts {
			shifts[i] = i + 1
		}
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("tools.sym.shift")).FontSize(11).Muted()
			ui.Select(c, &s.shift, shifts, intLabel)
		})
		ui.Text(c, i18n.T("tools.sym.caesarHint")).FontSize(11).Muted()
		return
	}

	// 密钥 + 密钥/IV 格式。
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.sym.key")).FontSize(11).Muted()
		ui.TextField(c, &s.key, "", i18n.T("tools.sym.keyPh")).Grow(1).Mono()
		ui.Text(c, i18n.T("tools.sym.keyFmt")).FontSize(11).Muted()
		ui.Select(c, &s.keyFmt, []int{symFmtText, symFmtHex, symFmtBase64}, func(v int) string {
			return symMaterialFormatLabel(i18n, v)
		})
	})

	if a.kind() == symKindBlock {
		modes := symModesFor(a)
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("tools.sym.mode")).FontSize(11).Muted()
			ui.Select(c, &s.mode, modes, func(v int) string { return symModeLabels[v] })
			if s.mode == symModeECB || s.mode == symModeCBC {
				ui.Text(c, i18n.T("tools.sym.padding")).FontSize(11).Muted()
				ui.Select(c, &s.pad, []int{symPadPKCS7, symPadZero, symPadNone}, func(v int) string {
					return symPaddingLabel(i18n, v)
				})
			}
			ui.Spacer(c)
			ui.Text(c, i18n.T("tools.sym.cipherFmt")).FontSize(11).Muted()
			ui.Select(c, &s.outFmt, []int{symOutBase64, symOutHex}, func(v int) string {
				return symOutputFormatLabel(i18n, v)
			})
		})
	} else {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("tools.sym.cipherFmt")).FontSize(11).Muted()
			ui.Select(c, &s.outFmt, []int{symOutBase64, symOutHex}, func(v int) string {
				return symOutputFormatLabel(i18n, v)
			})
			ui.Spacer(c)
		})
	}

	// IV：分组模式非 ECB，或 Rabbit 可选 IV。
	needIV := (a.kind() == symKindBlock && s.mode != symModeECB) || s.algo == symRabbit
	if needIV {
		hint := ""
		switch {
		case s.algo == symRabbit:
			hint = i18n.T("tools.sym.ivRabbitHint")
		case s.mode == symModeGCM:
			hint = i18n.T("tools.sym.ivGcmHint")
		default:
			hint = i18n.Tf("tools.sym.ivHint", "n", strconv.Itoa(a.blockSize()))
		}
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("tools.sym.iv")).FontSize(11).Muted()
			ui.TextField(c, &s.iv, "", i18n.T("tools.sym.ivPh")).Grow(1).Mono()
			ui.Text(c, hint).FontSize(10).Muted().Shrink(0)
		})
	}

	ui.Text(c, symKeyHint(i18n, a)).FontSize(10).Muted()
}

// symAlgoTitle 返回算法在列表里显示的名字（算法名不翻译，经典密码走文案）。
func symAlgoTitle(i18n *kit.I18n, a symAlgo) string {
	switch a {
	case symSM4:
		return "SM4"
	case symDES:
		return "DES"
	case symTripleDES:
		return "Triple DES"
	case symAES:
		return "AES"
	case symRC2:
		return "RC2"
	case symRC4:
		return "RC4"
	case symRC5:
		return "RC5"
	case symRC6:
		return "RC6"
	case symBlowfish:
		return "Blowfish"
	case symRabbit:
		return "Rabbit"
	case symXOR:
		return i18n.T("tools.sym.algo.xor")
	case symMorse:
		return i18n.T("tools.sym.algo.morse")
	default:
		return i18n.T("tools.sym.algo.caesar")
	}
}

// symKeyHint 描述当前算法的密钥长度要求。
func symKeyHint(i18n *kit.I18n, a symAlgo) string {
	switch a {
	case symSM4, symDES, symRabbit:
		return i18n.Tf("tools.sym.keyHint.fixed", "n", strconv.Itoa(a.keyBytes()))
	case symTripleDES:
		return i18n.T("tools.sym.keyHint.tdes")
	case symAES:
		return i18n.T("tools.sym.keyHint.aes")
	case symRC2:
		return i18n.Tf("tools.sym.keyHint.range", "min", "1", "max", "128")
	case symRC4:
		return i18n.Tf("tools.sym.keyHint.range", "min", "1", "max", "256")
	case symRC5, symRC6:
		return i18n.Tf("tools.sym.keyHint.range", "min", "1", "max", "255")
	case symBlowfish:
		return i18n.Tf("tools.sym.keyHint.range", "min", "1", "max", "56")
	default:
		return i18n.T("tools.sym.keyHint.xor")
	}
}

// kind 返回算法分类。
func (a symAlgo) kind() symKind {
	switch a {
	case symRC4, symRabbit:
		return symKindStream
	case symXOR:
		return symKindXOR
	case symMorse:
		return symKindMorse
	case symCaesar:
		return symKindCaesar
	default:
		return symKindBlock
	}
}

// blockSize 返回分组字节数；非分组算法为 0。
func (a symAlgo) blockSize() int {
	switch a {
	case symDES, symTripleDES, symRC2, symRC5, symBlowfish:
		return 8
	case symSM4, symAES, symRC6:
		return 16
	default:
		return 0
	}
}

// keyBytes 返回固定密钥长度算法的字节数；可变长度算法返回 0。
func (a symAlgo) keyBytes() int {
	switch a {
	case symSM4, symRabbit:
		return 16
	case symDES:
		return 8
	case symTripleDES:
		return 24
	default:
		return 0
	}
}

// symModesFor 返回算法可用的工作模式：GCM 仅适用于 16 字节分组。
func symModesFor(a symAlgo) []int {
	if a.blockSize() == 16 {
		return []int{symModeECB, symModeCBC, symModeCFB, symModeOFB, symModeCTR, symModeGCM}
	}
	return []int{symModeECB, symModeCBC, symModeCFB, symModeOFB, symModeCTR}
}

func symMaterialFormatLabel(i18n *kit.I18n, v int) string {
	switch v {
	case symFmtHex:
		return "Hex"
	case symFmtBase64:
		return "Base64"
	default:
		return i18n.T("tools.sym.fmtText")
	}
}

func symOutputFormatLabel(i18n *kit.I18n, v int) string {
	if v == symOutHex {
		return "Hex"
	}
	return "Base64"
}

func symPaddingLabel(i18n *kit.I18n, v int) string {
	switch v {
	case symPadZero:
		return i18n.T("tools.sym.padZero")
	case symPadNone:
		return i18n.T("tools.sym.padNone")
	default:
		return "PKCS#7"
	}
}

// runSym 按当前算法与参数执行加密或解密，把结果或错误写回状态。
func (f *Feature) runSym(encrypt bool) {
	i18n := f.deps.I18n
	out, err := symDo(f.sym, encrypt, i18n)
	if err != nil {
		f.sym.output = ""
		key := "tools.sym.decryptFailed"
		if encrypt {
			key = "tools.sym.encryptFailed"
		}
		f.sym.err = fmt.Sprintf("%s: %v", i18n.T(key), err)
		f.invalidate()
		return
	}
	f.sym.output = out
	f.sym.err = ""
	f.invalidate()
}

// symDo 是加解密入口（纯逻辑，方便单测）：返回输出文本或已本地化的错误。
func symDo(s symState, encrypt bool, i18n *kit.I18n) (string, error) {
	a := symAlgos[s.algo]
	switch a.kind() {
	case symKindMorse:
		return symDoMorse(s.input, encrypt, i18n)
	case symKindCaesar:
		if strings.TrimSpace(s.input) == "" {
			return "", errors.New(i18n.T("tools.sym.needInput"))
		}
		if encrypt {
			return caesarShift(s.input, s.shift), nil
		}
		return caesarShift(s.input, -s.shift), nil
	}

	if strings.TrimSpace(s.input) == "" {
		return "", errors.New(i18n.T("tools.sym.needInput"))
	}
	if s.key == "" {
		return "", errors.New(i18n.T("tools.sym.needKey"))
	}
	key, err := decodeSymMaterial(s.key, s.keyFmt, i18n)
	if err != nil {
		return "", err
	}

	if err := checkSymKey(a, len(key), i18n); err != nil {
		return "", err
	}
	if a == symTripleDES && len(key) == 16 {
		key = append(append([]byte{}, key...), key[:8]...)
	}

	if a.kind() == symKindXOR {
		data, err := symInputBytes(s.input, s.outFmt, encrypt, i18n)
		if err != nil {
			return "", err
		}
		out := xorBytes(data, key)
		return symOutputText(out, s.outFmt, encrypt)
	}

	if a.kind() == symKindStream {
		var iv []byte
		if a == symRabbit && strings.TrimSpace(s.iv) != "" {
			iv, err = decodeSymMaterial(s.iv, s.keyFmt, i18n)
			if err != nil {
				return "", err
			}
			if len(iv) != 8 {
				return "", errors.New(i18n.Tf("tools.sym.ivRabbitLen", "got", strconv.Itoa(len(iv))))
			}
		}
		data, err := symInputBytes(s.input, s.outFmt, encrypt, i18n)
		if err != nil {
			return "", err
		}
		out, err := symStreamCrypt(a, key, iv, data)
		if err != nil {
			return "", err
		}
		return symOutputText(out, s.outFmt, encrypt)
	}

	// 分组密码：先解析 IV（ECB 不需要）。
	var iv []byte
	if s.mode != symModeECB {
		if strings.TrimSpace(s.iv) == "" {
			need := a.blockSize()
			if s.mode == symModeGCM {
				need = 12
			}
			return "", errors.New(i18n.Tf("tools.sym.ivMissing", "n", strconv.Itoa(need)))
		}
		iv, err = decodeSymMaterial(s.iv, s.keyFmt, i18n)
		if err != nil {
			return "", err
		}
		if s.mode == symModeGCM {
			if len(iv) != 12 {
				return "", errors.New(i18n.Tf("tools.sym.ivLenGcm", "got", strconv.Itoa(len(iv))))
			}
		} else if len(iv) != a.blockSize() {
			return "", errors.New(i18n.Tf("tools.sym.ivLen", "n", strconv.Itoa(a.blockSize()), "got", strconv.Itoa(len(iv))))
		}
	}

	data, err := symInputBytes(s.input, s.outFmt, encrypt, i18n)
	if err != nil {
		return "", err
	}
	out, err := symBlockCrypt(a, key, iv, data, s.mode, s.pad, encrypt, i18n)
	if err != nil {
		return "", err
	}
	return symOutputText(out, s.outFmt, encrypt)
}

// symDoMorse 处理摩斯密码并把内部错误换成界面文案。
func symDoMorse(input string, encrypt bool, i18n *kit.I18n) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", errors.New(i18n.T("tools.sym.needInput"))
	}
	var (
		out string
		err error
	)
	if encrypt {
		out, err = morseEncode(input)
	} else {
		out, err = morseDecode(input)
	}
	if err != nil {
		var ce *morseCharError
		if errors.As(err, &ce) {
			return "", errors.New(i18n.Tf("tools.sym.morseBadChar", "ch", string(ce.ch)))
		}
		var te *morseTokenError
		if errors.As(err, &te) {
			return "", errors.New(i18n.Tf("tools.sym.morseBadToken", "token", te.token))
		}
		return "", err
	}
	return out, nil
}

// symInputBytes 取待处理字节：加密时输入是文本，解密时输入按密文编码解码。
func symInputBytes(input string, outFmt int, encrypt bool, i18n *kit.I18n) ([]byte, error) {
	if encrypt {
		return []byte(input), nil
	}
	raw := strings.TrimSpace(input)
	if outFmt == symOutHex {
		clean := strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\r', '\n':
				return -1
			}
			return r
		}, raw)
		clean = strings.TrimPrefix(strings.TrimPrefix(clean, "0x"), "0X")
		b, err := hex.DecodeString(clean)
		if err != nil {
			return nil, errors.New(i18n.Tf("tools.sym.badCipherFmt", "kind", "Hex"))
		}
		return b, nil
	}
	s, err := decodeBase64(raw)
	if err != nil {
		return nil, errors.New(i18n.Tf("tools.sym.badCipherFmt", "kind", "Base64"))
	}
	return []byte(s), nil
}

// symOutputText 把输出字节编码为界面文本：加密时按密文编码，解密时还原为 UTF-8 文本。
func symOutputText(out []byte, outFmt int, encrypt bool) (string, error) {
	if !encrypt {
		return string(out), nil
	}
	if outFmt == symOutHex {
		return hex.EncodeToString(out), nil
	}
	return base64.StdEncoding.EncodeToString(out), nil
}

// decodeSymMaterial 解析密钥 / IV：文本按 UTF-8 字节，Hex / Base64 按对应编码。
func decodeSymMaterial(text string, format int, i18n *kit.I18n) ([]byte, error) {
	switch format {
	case symFmtHex:
		clean := strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\r', '\n', ':', '-':
				return -1
			}
			return r
		}, strings.TrimSpace(text))
		clean = strings.TrimPrefix(strings.TrimPrefix(clean, "0x"), "0X")
		b, err := hex.DecodeString(clean)
		if err != nil {
			return nil, errors.New(i18n.Tf("tools.sym.badKeyFmt", "kind", "Hex"))
		}
		return b, nil
	case symFmtBase64:
		s, err := decodeBase64(strings.TrimSpace(text))
		if err != nil {
			return nil, errors.New(i18n.Tf("tools.sym.badKeyFmt", "kind", "Base64"))
		}
		return []byte(s), nil
	default:
		return []byte(text), nil
	}
}

// checkSymKey 按算法校验密钥长度，给出可读的本地化错误。
func checkSymKey(a symAlgo, n int, i18n *kit.I18n) error {
	got := strconv.Itoa(n)
	switch a {
	case symSM4, symDES, symRabbit:
		if n != a.keyBytes() {
			return errors.New(i18n.Tf("tools.sym.keyLenFixed", "n", strconv.Itoa(a.keyBytes()), "got", got))
		}
	case symAES:
		if n != 16 && n != 24 && n != 32 {
			return errors.New(i18n.Tf("tools.sym.keyLenAES", "got", got))
		}
	case symTripleDES:
		if n != 24 && n != 16 {
			return errors.New(i18n.Tf("tools.sym.keyLen3DES", "got", got))
		}
	case symRC2:
		if n < 1 || n > 128 {
			return errors.New(i18n.Tf("tools.sym.keyLenRange", "min", "1", "max", "128", "got", got))
		}
	case symRC4:
		if n < 1 || n > 256 {
			return errors.New(i18n.Tf("tools.sym.keyLenRange", "min", "1", "max", "256", "got", got))
		}
	case symRC5, symRC6:
		if n < 1 || n > 255 {
			return errors.New(i18n.Tf("tools.sym.keyLenRange", "min", "1", "max", "255", "got", got))
		}
	case symBlowfish:
		if n < 1 || n > 56 {
			return errors.New(i18n.Tf("tools.sym.keyLenRange", "min", "1", "max", "56", "got", got))
		}
	}
	return nil
}

// symBlock 按算法构造分组密码实例。
func symBlock(a symAlgo, key []byte) (cipher.Block, error) {
	switch a {
	case symSM4:
		return sm4.NewCipher(key)
	case symDES:
		return des.NewCipher(key)
	case symTripleDES:
		return des.NewTripleDESCipher(key)
	case symAES:
		return aes.NewCipher(key)
	case symRC2:
		return newRC2Cipher(key, 1024)
	case symRC5:
		return newRC5Cipher(key, 12)
	case symRC6:
		return newRC6Cipher(key, 20)
	case symBlowfish:
		return blowfish.NewCipher(key)
	default:
		return nil, fmt.Errorf("unsupported block cipher: %d", a)
	}
}

// symBlockCrypt 以指定模式 / 填充加解密一段数据。
func symBlockCrypt(a symAlgo, key, iv, data []byte, mode, pad int, encrypt bool, i18n *kit.I18n) ([]byte, error) {
	block, err := symBlock(a, key)
	if err != nil {
		return nil, err
	}
	bs := block.BlockSize()

	if mode == symModeGCM {
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		if encrypt {
			return gcm.Seal(nil, iv, data, nil), nil
		}
		plain, err := gcm.Open(nil, iv, data, nil)
		if err != nil {
			return nil, errors.New(i18n.T("tools.sym.gcmFailed"))
		}
		return plain, nil
	}

	if mode == symModeECB || mode == symModeCBC {
		if pad == symPadNone {
			if len(data)%bs != 0 {
				return nil, errors.New(i18n.Tf("tools.sym.padLen", "n", strconv.Itoa(bs), "got", strconv.Itoa(len(data))))
			}
		} else if encrypt {
			data = symPad(data, bs, pad)
		}
	}

	var out []byte
	switch mode {
	case symModeECB:
		out = make([]byte, len(data))
		for off := 0; off < len(data); off += bs {
			if encrypt {
				block.Encrypt(out[off:off+bs], data[off:off+bs])
			} else {
				block.Decrypt(out[off:off+bs], data[off:off+bs])
			}
		}
	case symModeCBC:
		out = make([]byte, len(data))
		if encrypt {
			cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, data)
		} else {
			cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
		}
	case symModeCFB:
		out = make([]byte, len(data))
		if encrypt {
			cipher.NewCFBEncrypter(block, iv).XORKeyStream(out, data)
		} else {
			cipher.NewCFBDecrypter(block, iv).XORKeyStream(out, data)
		}
	case symModeOFB:
		out = make([]byte, len(data))
		cipher.NewOFB(block, iv).XORKeyStream(out, data)
	case symModeCTR:
		out = make([]byte, len(data))
		cipher.NewCTR(block, iv).XORKeyStream(out, data)
	default:
		return nil, fmt.Errorf("unsupported cipher mode: %d", mode)
	}

	if !encrypt && (mode == symModeECB || mode == symModeCBC) {
		return symUnpad(out, bs, pad, i18n)
	}
	return out, nil
}

// symStreamCrypt 处理 RC4 / Rabbit 两类流密码（加解密都是异或密钥流）。
func symStreamCrypt(a symAlgo, key, iv, data []byte) ([]byte, error) {
	out := make([]byte, len(data))
	switch a {
	case symRC4:
		c, err := rc4.NewCipher(key)
		if err != nil {
			return nil, err
		}
		c.XORKeyStream(out, data)
	case symRabbit:
		r, err := newRabbitCipher(key, iv)
		if err != nil {
			return nil, err
		}
		r.xorKeyStream(out, data)
	default:
		return nil, fmt.Errorf("unsupported stream cipher: %d", a)
	}
	return out, nil
}

// symPad 按选定的填充方式补齐到块边界。
func symPad(data []byte, bs, pad int) []byte {
	rem := len(data) % bs
	switch pad {
	case symPadZero:
		if rem == 0 {
			return data
		}
		out := make([]byte, len(data)+bs-rem)
		copy(out, data)
		return out
	case symPadNone:
		return data
	default: // PKCS#7：总是补齐整块
		n := bs - rem
		out := make([]byte, len(data)+n)
		copy(out, data)
		for i := len(data); i < len(out); i++ {
			out[i] = byte(n)
		}
		return out
	}
}

// symUnpad 去掉填充并校验。
func symUnpad(data []byte, bs, pad int, i18n *kit.I18n) ([]byte, error) {
	switch pad {
	case symPadNone:
		return data, nil
	case symPadZero:
		end := len(data)
		for end > 0 && data[end-1] == 0 {
			end--
		}
		return data[:end], nil
	default:
		if len(data) == 0 || len(data)%bs != 0 {
			return nil, errors.New(i18n.T("tools.sym.padInvalid"))
		}
		n := int(data[len(data)-1])
		if n == 0 || n > bs || n > len(data) {
			return nil, errors.New(i18n.T("tools.sym.padInvalid"))
		}
		for _, b := range data[len(data)-n:] {
			if int(b) != n {
				return nil, errors.New(i18n.T("tools.sym.padInvalid"))
			}
		}
		return data[:len(data)-n], nil
	}
}
