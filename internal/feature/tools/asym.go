package tools

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 非对称加密/解密：左侧算法列表（RSA / SM2），右侧「生成密钥 / 加密 / 解密」三标签。

type asymAlgo int

const (
	asymRSA asymAlgo = iota
	asymSM2
)

var asymAlgos = []asymAlgo{asymRSA, asymSM2}

// sm2DefaultUID 是 GM/T 标准推荐的默认签名用户 ID（GB/T 32918.2）。
const sm2DefaultUID = "1234567812345678"

// sm2State 是 SM2 面板的状态。
type sm2State struct {
	order  int // 0 C1C3C2，1 C1C2C3
	enc    int // 0 Base64，1 Hex（密文）
	sigFmt int // 0 Base64，1 Hex（签名）
	uid    string

	privPEM string
	pubPEM  string

	pubKey string
	plain  string
	cipher string

	privKey   string
	cipherIn  string
	decrypted string

	signPrivKey string
	signMsg     string
	signature   string

	verifyPubKey string
	verifyMsg    string
	verifySig    string
	verifyResult int // 0 未验证，1 通过，2 不通过
}

// asymState 是非对称工具的状态。
type asymState struct {
	algo asymAlgo
	tab  int // 0 生成，1 加密，2 解密
	err  string
	rsa  rsaState
	sm2  sm2State
}

// asymView 是非对称加密/解密页。
func (f *Feature) asymView(c ui.C) {
	i18n := f.deps.I18n
	labels := []string{"RSA", "SM2"}
	ui.Row(c).FillWidth().Grow(1).Gap(16).Children(func() {
		f.algoList(c, 6400, labels, int(f.asym.algo), func(i int) { f.asymPick(asymAlgos[i]) })
		ui.Column(c).Grow(1).FillHeight().Gap(10).Children(func() {
			tabs := []int{0, 1, 2}
			if f.asym.algo == asymSM2 {
				tabs = []int{0, 1, 2, 3, 4}
			}
			ui.Tabs(c, &f.asym.tab, tabs, func(v int) string {
				switch v {
				case 1:
					return i18n.T("tools.rsa.encryptTab")
				case 2:
					return i18n.T("tools.rsa.decryptTab")
				case 3:
					return i18n.T("tools.asym.sm2.signTab")
				case 4:
					return i18n.T("tools.asym.sm2.verifyTab")
				default:
					return i18n.T("tools.rsa.generateTab")
				}
			}).Line()
			f.errorBar(c, &f.asym.err)
			if f.asym.algo == asymSM2 {
				switch f.asym.tab {
				case 1:
					f.sm2EncryptView(c)
				case 2:
					f.sm2DecryptView(c)
				case 3:
					f.sm2SignView(c)
				case 4:
					f.sm2VerifyView(c)
				default:
					f.sm2GenerateView(c)
				}
				return
			}
			switch f.asym.tab {
			case 1:
				f.rsaEncryptView(c)
			case 2:
				f.rsaDecryptView(c)
			default:
				f.rsaGenerateView(c)
			}
		})
	})
}

// asymPick 切换算法：两边各自的输入保留，只清错误；RSA 没有签名/验签标签，回落生成密钥。
func (f *Feature) asymPick(next asymAlgo) {
	if f.asym.algo == next {
		return
	}
	f.asym.algo = next
	if next == asymRSA && f.asym.tab > 2 {
		f.asym.tab = 0
	}
	f.asym.err = ""
	f.invalidate()
}

// ---------- RSA ----------

// rsaGenerateView 生成密钥对并展示 PEM。
func (f *Feature) rsaGenerateView(c ui.C) {
	i18n := f.deps.I18n
	rsa := &f.asym.rsa

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.rsa.size")).FontSize(11).Muted()
		ui.Select(c, &rsa.size, []int{2048, 3072, 4096}, intLabel)
		if ui.Button(c, i18n.T("tools.rsa.generate")).
			Loading(rsa.generating).Disabled(rsa.generating).Clicked() {
			f.startRSAKeygen()
		}
		if rsa.generating {
			ui.Spinner(c)
			ui.Text(c, i18n.T("tools.rsa.generating")).FontSize(11).Muted()
		}
		ui.Spacer(c)
	})

	ui.Row(c).FillWidth().Grow(1).Gap(10).Children(func() {
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.rsa.private")).FontSize(11).Muted()
			ui.TextArea(c, &rsa.privPEM, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(rsa.privPEM, &f.asym.err)
			}
		})
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.rsa.public")).FontSize(11).Muted()
			ui.TextArea(c, &rsa.pubPEM, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(rsa.pubPEM, &f.asym.err)
			}
		})
	})
}

// rsaEncryptView 用公钥加密明文，输出 Base64 密文。
func (f *Feature) rsaEncryptView(c ui.C) {
	i18n := f.deps.I18n
	rsa := &f.asym.rsa

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.rsaPaddingChoice(c)
		if ui.Button(c, i18n.T("tools.rsa.encrypt")).Clicked() {
			f.runRSAEncrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(rsa.cipher, &f.asym.err)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.publicKey")).FontSize(11).Muted()
	ui.TextArea(c, &rsa.pubKey, "", "-----BEGIN PUBLIC KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &rsa.plain, "", "").FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.rsa.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &rsa.cipher, "", "").FillWidth().Height(90).Mono().ReadOnly(true)
}

// rsaDecryptView 用私钥解密 Base64 密文。
func (f *Feature) rsaDecryptView(c ui.C) {
	i18n := f.deps.I18n
	rsa := &f.asym.rsa

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.rsaPaddingChoice(c)
		if ui.Button(c, i18n.T("tools.rsa.decrypt")).Clicked() {
			f.runRSADecrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(rsa.decrypted, &f.asym.err)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.privateKey")).FontSize(11).Muted()
	ui.TextArea(c, &rsa.privKey, "", "-----BEGIN RSA PRIVATE KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &rsa.cipherIn, "", "").FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &rsa.decrypted, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// rsaPaddingChoice 是两个标签共用的填充方式选择。
func (f *Feature) rsaPaddingChoice(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("tools.rsa.padding")).FontSize(11).Muted()
	ui.Choice(c, &f.asym.rsa.padding, []int{0, 1}, func(v int) string {
		if v == 1 {
			return i18n.T("tools.rsa.oaep")
		}
		return i18n.T("tools.rsa.pkcs1")
	})
}

// startRSAKeygen 在后台生成密钥：4096 位可能要几秒，不能占着窗口线程。
func (f *Feature) startRSAKeygen() {
	if f.asym.rsa.generating {
		return
	}
	bits := f.asym.rsa.size
	f.asym.rsa.generating = true
	f.asym.err = ""
	f.invalidate()

	go func() {
		priv, pub, err := generateRSAKey(bits)
		f.post(func() {
			f.asym.rsa.generating = false
			if err != nil {
				f.asym.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.rsa.generateFailed"), err)
				f.invalidate()
				return
			}
			f.asym.rsa.privPEM, f.asym.rsa.pubPEM = priv, pub
			f.toaster.Show(f.deps.I18n.T("tools.rsa.generated"), "", ui.ToastSuccess)
			f.invalidate()
		})
	}()
}

// runRSAEncrypt 用公钥加密。
func (f *Feature) runRSAEncrypt() {
	rsa := &f.asym.rsa
	if rsa.pubKey == "" || rsa.plain == "" {
		f.asym.err = f.deps.I18n.T("tools.rsa.needInput")
		rsa.cipher = ""
		f.invalidate()
		return
	}
	out, err := rsaEncrypt(rsa.pubKey, rsa.plain, rsa.padding == 1)
	if err != nil {
		rsa.cipher = ""
		f.asym.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.rsa.encryptFailed"), err)
		f.invalidate()
		return
	}
	rsa.cipher = out
	f.asym.err = ""
	f.invalidate()
}

// runRSADecrypt 用私钥解密。
func (f *Feature) runRSADecrypt() {
	rsa := &f.asym.rsa
	if rsa.privKey == "" || rsa.cipherIn == "" {
		f.asym.err = f.deps.I18n.T("tools.rsa.needInput")
		rsa.decrypted = ""
		f.invalidate()
		return
	}
	out, err := rsaDecrypt(rsa.privKey, rsa.cipherIn, rsa.padding == 1)
	if err != nil {
		rsa.decrypted = ""
		f.asym.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.rsa.decryptFailed"), err)
		f.invalidate()
		return
	}
	rsa.decrypted = out
	f.asym.err = ""
	f.invalidate()
}

// ---------- SM2 ----------

// sm2GenerateView 生成 SM2 密钥并展示 PEM（PKCS#8 私钥 + PKIX 公钥）。
func (f *Feature) sm2GenerateView(c ui.C) {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.rsa.size")).FontSize(11).Muted()
		ui.Text(c, "SM2 (256)").FontSize(12)
		if ui.Button(c, i18n.T("tools.rsa.generate")).Clicked() {
			f.runSM2Keygen()
		}
		ui.Spacer(c)
	})

	ui.Row(c).FillWidth().Grow(1).Gap(10).Children(func() {
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.asym.sm2.private")).FontSize(11).Muted()
			ui.TextArea(c, &sm2.privPEM, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(sm2.privPEM, &f.asym.err)
			}
		})
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.asym.sm2.public")).FontSize(11).Muted()
			ui.TextArea(c, &sm2.pubPEM, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(sm2.pubPEM, &f.asym.err)
			}
		})
	})
}

// sm2Options 是 SM2 加密/解密共用的密文编码与拼接顺序选择。
func (f *Feature) sm2Options(c ui.C) {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2
	ui.Text(c, i18n.T("tools.asym.sm2.cipherFmt")).FontSize(11).Muted()
	ui.Select(c, &sm2.enc, []int{symOutBase64, symOutHex}, func(v int) string {
		return symOutputFormatLabel(i18n, v)
	})
	ui.Text(c, i18n.T("tools.asym.sm2.order")).FontSize(11).Muted()
	ui.Select(c, &sm2.order, []int{0, 1}, func(v int) string {
		if v == 1 {
			return "C1C2C3"
		}
		return "C1C3C2"
	})
}

// sm2EncryptView 用 SM2 公钥加密明文。
func (f *Feature) sm2EncryptView(c ui.C) {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.sm2Options(c)
		if ui.Button(c, i18n.T("tools.rsa.encrypt")).Clicked() {
			f.runSM2Encrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(sm2.cipher, &f.asym.err)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.publicKey")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.pubKey, "", "-----BEGIN PUBLIC KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.plain, "", "").FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.asym.sm2.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.cipher, "", "").FillWidth().Height(90).Mono().ReadOnly(true)
}

// sm2DecryptView 用 SM2 私钥解密密文。
func (f *Feature) sm2DecryptView(c ui.C) {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.sm2Options(c)
		if ui.Button(c, i18n.T("tools.rsa.decrypt")).Clicked() {
			f.runSM2Decrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(sm2.decrypted, &f.asym.err)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.privateKey")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.privKey, "", "-----BEGIN PRIVATE KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.asym.sm2.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.cipherIn, "", "").FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.decrypted, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// runSM2Keygen 生成 SM2 密钥对（P-256 阶乘很快，直接在窗口线程完成）。
func (f *Feature) runSM2Keygen() {
	i18n := f.deps.I18n
	priv, pub, err := generateSM2Key()
	if err != nil {
		f.asym.err = fmt.Sprintf("%s: %v", i18n.T("tools.asym.sm2.generateFailed"), err)
		f.invalidate()
		return
	}
	f.asym.sm2.privPEM, f.asym.sm2.pubPEM = priv, pub
	f.asym.err = ""
	f.toaster.Show(i18n.T("tools.asym.sm2.generated"), "", ui.ToastSuccess)
	f.invalidate()
}

// runSM2Encrypt 用 SM2 公钥加密。
func (f *Feature) runSM2Encrypt() {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2
	if strings.TrimSpace(sm2.pubKey) == "" || sm2.plain == "" {
		f.asym.err = i18n.T("tools.asym.sm2.needInput")
		sm2.cipher = ""
		f.invalidate()
		return
	}
	raw, err := sm2Encrypt(sm2.pubKey, []byte(sm2.plain), sm2.order == 1)
	if err != nil {
		sm2.cipher = ""
		f.asym.err = fmt.Sprintf("%s: %v", i18n.T("tools.rsa.encryptFailed"), err)
		f.invalidate()
		return
	}
	sm2.cipher = sm2EncodeBytes(raw, sm2.enc)
	f.asym.err = ""
	f.invalidate()
}

// runSM2Decrypt 用 SM2 私钥解密。
func (f *Feature) runSM2Decrypt() {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2
	if strings.TrimSpace(sm2.privKey) == "" || strings.TrimSpace(sm2.cipherIn) == "" {
		f.asym.err = i18n.T("tools.asym.sm2.needInput")
		sm2.decrypted = ""
		f.invalidate()
		return
	}
	raw, err := sm2DecodeBytes(sm2.cipherIn, sm2.enc, "tools.sym.badCipherFmt", i18n)
	if err != nil {
		sm2.decrypted = ""
		f.asym.err = fmt.Sprintf("%s: %v", i18n.T("tools.rsa.decryptFailed"), err)
		f.invalidate()
		return
	}
	out, err := sm2Decrypt(sm2.privKey, raw, sm2.order == 1)
	if err != nil {
		sm2.decrypted = ""
		f.asym.err = fmt.Sprintf("%s: %v", i18n.T("tools.rsa.decryptFailed"), err)
		f.invalidate()
		return
	}
	sm2.decrypted = string(out)
	f.asym.err = ""
	f.invalidate()
}

// sm2EncodeBytes 把 SM2 密文 / 签名字节编码为 Base64 或 Hex。
func sm2EncodeBytes(raw []byte, enc int) string {
	if enc == symOutHex {
		return hex.EncodeToString(raw)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// sm2DecodeBytes 按所选编码解码 SM2 密文 / 签名；badKey 是格式错误时的 i18n 键。
func sm2DecodeBytes(text string, enc int, badKey string, i18n *kit.I18n) ([]byte, error) {
	clean := strings.TrimSpace(text)
	if enc == symOutHex {
		clean = strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\r', '\n':
				return -1
			}
			return r
		}, clean)
		clean = strings.TrimPrefix(strings.TrimPrefix(clean, "0x"), "0X")
		b, err := hex.DecodeString(clean)
		if err != nil {
			return nil, errors.New(i18n.Tf(badKey, "kind", "Hex"))
		}
		return b, nil
	}
	s, err := decodeBase64(clean)
	if err != nil {
		return nil, errors.New(i18n.Tf(badKey, "kind", "Base64"))
	}
	return []byte(s), nil
}

// sm2UIDBytes 把界面上的用户 ID 转为字节；留空表示使用标准默认 UID。
func sm2UIDBytes(uid string) []byte {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return nil
	}
	return []byte(uid)
}

// sm2SignView 用 SM2 私钥对消息签名。
func (f *Feature) sm2SignView(c ui.C) {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.asym.sm2.sigFmt")).FontSize(11).Muted()
		ui.Select(c, &sm2.sigFmt, []int{symOutBase64, symOutHex}, func(v int) string {
			return symOutputFormatLabel(i18n, v)
		})
		ui.Text(c, i18n.T("tools.asym.sm2.uid")).FontSize(11).Muted()
		ui.TextField(c, &sm2.uid, "", sm2DefaultUID).Width(150).Mono()
		if ui.Button(c, i18n.T("tools.asym.sm2.sign")).Clicked() {
			f.runSM2Sign()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(sm2.signature, &f.asym.err)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.privateKey")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.signPrivKey, "", "-----BEGIN PRIVATE KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.asym.sm2.message")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.signMsg, "", "").FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.asym.sm2.signature")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.signature, "", "").FillWidth().Height(90).Mono().ReadOnly(true)
}

// sm2VerifyView 用 SM2 公钥验证签名。
func (f *Feature) sm2VerifyView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	sm2 := &f.asym.sm2

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.asym.sm2.sigFmt")).FontSize(11).Muted()
		ui.Select(c, &sm2.sigFmt, []int{symOutBase64, symOutHex}, func(v int) string {
			return symOutputFormatLabel(i18n, v)
		})
		ui.Text(c, i18n.T("tools.asym.sm2.uid")).FontSize(11).Muted()
		ui.TextField(c, &sm2.uid, "", sm2DefaultUID).Width(150).Mono()
		if ui.Button(c, i18n.T("tools.asym.sm2.verify")).Clicked() {
			f.runSM2Verify()
		}
		ui.Spacer(c)
		switch sm2.verifyResult {
		case 1:
			ui.Text(c, i18n.T("tools.asym.sm2.verifyOK")).FontSize(12).Bold().Color(theme.Success)
		case 2:
			ui.Text(c, i18n.T("tools.asym.sm2.verifyBad")).FontSize(12).Bold().Color(theme.Danger)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.publicKey")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.verifyPubKey, "", "-----BEGIN PUBLIC KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.asym.sm2.message")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.verifyMsg, "", "").FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.asym.sm2.signature")).FontSize(11).Muted()
	ui.TextArea(c, &sm2.verifySig, "", "").FillWidth().Grow(1).Mono()
}

// runSM2Sign 用 SM2 私钥签名。
func (f *Feature) runSM2Sign() {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2
	if strings.TrimSpace(sm2.signPrivKey) == "" || sm2.signMsg == "" {
		f.asym.err = i18n.T("tools.asym.sm2.needInput")
		sm2.signature = ""
		f.invalidate()
		return
	}
	sig, err := sm2Sign(sm2.signPrivKey, []byte(sm2.signMsg), sm2UIDBytes(sm2.uid))
	if err != nil {
		sm2.signature = ""
		f.asym.err = fmt.Sprintf("%s: %v", i18n.T("tools.asym.sm2.signFailed"), err)
		f.invalidate()
		return
	}
	sm2.signature = sm2EncodeBytes(sig, sm2.sigFmt)
	f.asym.err = ""
	f.invalidate()
}

// runSM2Verify 用 SM2 公钥验签：结果写入 verifyResult（1 通过 / 2 不通过）。
func (f *Feature) runSM2Verify() {
	i18n := f.deps.I18n
	sm2 := &f.asym.sm2
	sm2.verifyResult = 0
	if strings.TrimSpace(sm2.verifyPubKey) == "" || strings.TrimSpace(sm2.verifySig) == "" || sm2.verifyMsg == "" {
		f.asym.err = i18n.T("tools.asym.sm2.needInput")
		f.invalidate()
		return
	}
	raw, err := sm2DecodeBytes(sm2.verifySig, sm2.sigFmt, "tools.asym.sm2.badSigFmt", i18n)
	if err != nil {
		f.asym.err = fmt.Sprintf("%s: %v", i18n.T("tools.asym.sm2.verifyFailed"), err)
		f.invalidate()
		return
	}
	ok, err := sm2Verify(sm2.verifyPubKey, []byte(sm2.verifyMsg), sm2UIDBytes(sm2.uid), raw)
	if err != nil {
		f.asym.err = fmt.Sprintf("%s: %v", i18n.T("tools.asym.sm2.verifyFailed"), err)
		f.invalidate()
		return
	}
	f.asym.err = ""
	if ok {
		sm2.verifyResult = 1
	} else {
		sm2.verifyResult = 2
	}
	f.invalidate()
}
