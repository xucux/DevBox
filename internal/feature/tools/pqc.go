package tools

import (
	"crypto/hpke"
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"
)

// PQC 加密/解密：NIST FIPS 203 ML-KEM 走 HPKE（RFC 9180）做混合加密。
//
// ML-KEM 是密钥封装（KEM），不能像 RSA 那样直接加密明文：这里固定
// KEM → HKDF-SHA256 派生 → AES-256-GCM，由标准库 crypto/hpke 的 Seal / Open 一次完成。
// 前三个算法里的混合 KEM（X-Wing = ML-KEM-768 + X25519、ML-KEM-1024 + P-384）在格假设
// 被攻破时仍由经典 ECDH 兜底，是推荐默认。

type pqcAlgo int

const (
	pqcXWing      pqcAlgo = iota // ML-KEM-768 + X25519（X-Wing，HPKE 混合）
	pqcMLKEM768                  // ML-KEM-768
	pqcHybrid1024                // ML-KEM-1024 + P-384（HPKE 混合）
	pqcMLKEM1024                 // ML-KEM-1024
)

var pqcAlgos = []pqcAlgo{pqcXWing, pqcMLKEM768, pqcHybrid1024, pqcMLKEM1024}

// pqcState 是「PQC 加密/解密」工具的状态。
type pqcState struct {
	algo pqcAlgo
	tab  int // 0 生成密钥, 1 加密, 2 解密
	enc  int // symOutBase64 / symOutHex：密钥与密文编码

	pubRaw  []byte // 最近生成的公钥原始字节
	privRaw []byte // 最近生成的私钥原始字节
	genPub  string // 生成页只读展示（按 enc 从原始字节派生）
	genPriv string

	pubKey   string // 加密：公钥
	plain    string // 加密：明文
	info     string // 加密 / 解密共用的上下文 info（可选）
	cipher   string // 加密：密文
	privKey  string // 解密：私钥
	cipherIn string // 解密：密文
	plainOut string // 解密：明文

	err string
}

// pqcSuite 把算法映射到 HPKE 的 KEM；KDF（HKDF-SHA256）与 AEAD（AES-256-GCM）对所有算法固定。
func pqcSuite(a pqcAlgo) hpke.KEM {
	switch a {
	case pqcMLKEM768:
		return hpke.MLKEM768()
	case pqcHybrid1024:
		return hpke.MLKEM1024P384()
	case pqcMLKEM1024:
		return hpke.MLKEM1024()
	default:
		return hpke.MLKEM768X25519()
	}
}

// pqcAlgoTitle 是算法列表里的名字（技术名不翻译）。
func pqcAlgoTitle(a pqcAlgo) string {
	switch a {
	case pqcMLKEM768:
		return "ML-KEM-768"
	case pqcHybrid1024:
		return "ML-KEM-1024+P384"
	case pqcMLKEM1024:
		return "ML-KEM-1024"
	default:
		return "ML-KEM-768+X25519"
	}
}

// pqcAlgoSuite 是页面顶部展示的套件说明（技术名不翻译）。
func pqcAlgoSuite(a pqcAlgo) string {
	switch a {
	case pqcMLKEM768:
		return "HPKE · KEM = ML-KEM-768 (FIPS 203) · HKDF-SHA256 · AES-256-GCM"
	case pqcHybrid1024:
		return "HPKE · KEM = ML-KEM-1024 + P-384 · HKDF-SHA256 · AES-256-GCM"
	case pqcMLKEM1024:
		return "HPKE · KEM = ML-KEM-1024 (FIPS 203) · HKDF-SHA256 · AES-256-GCM"
	default:
		return "HPKE · KEM = ML-KEM-768 + X25519 (X-Wing) · HKDF-SHA256 · AES-256-GCM"
	}
}

// pqcGenerate 生成密钥对，返回原始字节的公钥（封装密钥）与私钥（解封装密钥）。
// 纯 ML-KEM 的私钥是 64 字节 seed（d‖z），混合套件是 32 字节 seed，均由标准库序列化。
func pqcGenerate(a pqcAlgo) (pub, priv []byte, err error) {
	sk, err := pqcSuite(a).GenerateKey()
	if err != nil {
		return nil, nil, err
	}
	sb, err := sk.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return sk.PublicKey().Bytes(), sb, nil
}

// pqcSeal 用公钥混合加密：HPKE Seal。返回的密文 = 封装密钥（enc）|| AES-256-GCM 密文与标签。
func pqcSeal(a pqcAlgo, pubKey, info, plaintext []byte) ([]byte, error) {
	pk, err := pqcSuite(a).NewPublicKey(pubKey)
	if err != nil {
		return nil, err
	}
	return hpke.Seal(pk, hpke.HKDFSHA256(), hpke.AES256GCM(), info, plaintext)
}

// pqcOpen 用私钥解封装并解密：错密钥、密文被篡改、info 不符都返回错误。
func pqcOpen(a pqcAlgo, privKey, info, ciphertext []byte) ([]byte, error) {
	sk, err := pqcSuite(a).NewPrivateKey(privKey)
	if err != nil {
		return nil, err
	}
	return hpke.Open(sk, hpke.HKDFSHA256(), hpke.AES256GCM(), info, ciphertext)
}

// pqcEncode 把密钥 / 密文字节编码为 Base64 或 Hex。
func pqcEncode(raw []byte, enc int) string {
	return sm2EncodeBytes(raw, enc)
}

// pqcSyncGen 按当前编码重算生成页展示的公私钥文本：切 Base64/Hex 后展示随之刷新。
func (f *Feature) pqcSyncGen() {
	p := &f.pqc
	if len(p.pubRaw) == 0 {
		p.genPub, p.genPriv = "", ""
		return
	}
	p.genPub = pqcEncode(p.pubRaw, p.enc)
	p.genPriv = pqcEncode(p.privRaw, p.enc)
}

// pqcView 是 PQC 加密/解密页：左侧算法列表 + 右侧三标签，布局与对称 / 非对称页一致。
func (f *Feature) pqcView(c ui.C) {
	i18n := f.deps.I18n
	labels := make([]string, len(pqcAlgos))
	for i, a := range pqcAlgos {
		labels[i] = pqcAlgoTitle(a)
	}
	f.pqcSyncGen()
	ui.Row(c).FillWidth().Grow(1).Gap(16).Children(func() {
		f.algoList(c, 6500, labels, int(f.pqc.algo), func(i int) { f.pqcPick(pqcAlgos[i]) })
		ui.Column(c).Grow(1).FillHeight().Gap(10).Children(func() {
			ui.Tabs(c, &f.pqc.tab, []int{0, 1, 2}, func(v int) string {
				switch v {
				case 1:
					return i18n.T("tools.pqc.encryptTab")
				case 2:
					return i18n.T("tools.pqc.decryptTab")
				default:
					return i18n.T("tools.pqc.generateTab")
				}
			}).Line()
			f.errorBar(c, &f.pqc.err)
			ui.Text(c, pqcAlgoSuite(f.pqc.algo)).FontSize(11).Muted()
			switch f.pqc.tab {
			case 1:
				f.pqcEncryptView(c)
			case 2:
				f.pqcDecryptView(c)
			default:
				f.pqcGenerateView(c)
			}
		})
	})
}

// pqcPick 切换算法：清空上次生成的密钥与结果、错误；手填输入保留（编码与输入格式可继续用）。
func (f *Feature) pqcPick(next pqcAlgo) {
	if f.pqc.algo == next {
		return
	}
	p := &f.pqc
	p.algo = next
	p.pubRaw, p.privRaw = nil, nil
	p.genPub, p.genPriv = "", ""
	p.cipher = ""
	p.plainOut = ""
	p.err = ""
	f.invalidate()
}

// pqcEncodeSelect 是三个标签共用的「密钥/密文编码」选择。
func (f *Feature) pqcEncodeSelect(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("tools.pqc.encoding")).FontSize(11).Muted()
	ui.Select(c, &f.pqc.enc, []int{symOutBase64, symOutHex}, func(v int) string {
		return symOutputFormatLabel(i18n, v)
	})
}

// pqcGenerateView 生成密钥对并展示（只读、可复制）。
func (f *Feature) pqcGenerateView(c ui.C) {
	i18n := f.deps.I18n
	p := &f.pqc

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.pqcEncodeSelect(c)
		if ui.Button(c, i18n.T("tools.pqc.generate")).Clicked() {
			f.runPQCKeygen()
		}
		ui.Spacer(c)
	})

	ui.Row(c).FillWidth().Grow(1).Gap(10).Children(func() {
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.pqc.public")).FontSize(11).Muted()
			ui.TextArea(c, &p.genPub, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(p.genPub, &p.err)
			}
		})
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.pqc.private")).FontSize(11).Muted()
			ui.TextArea(c, &p.genPriv, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(p.genPriv, &p.err)
			}
		})
	})
}

// pqcEncryptView 用公钥混合加密明文。
func (f *Feature) pqcEncryptView(c ui.C) {
	i18n := f.deps.I18n
	p := &f.pqc

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.pqcEncodeSelect(c)
		ui.Text(c, i18n.T("tools.pqc.info")).FontSize(11).Muted()
		ui.TextField(c, &p.info, "", i18n.T("tools.pqc.infoPh")).Width(170).Mono()
		if ui.Button(c, i18n.T("tools.rsa.encrypt")).Clicked() {
			f.runPQCEncrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(p.cipher, &p.err)
		}
	})

	ui.Text(c, i18n.T("tools.pqc.publicKey")).FontSize(11).Muted()
	ui.TextArea(c, &p.pubKey, "", "").FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.pqc.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &p.plain, "", "").FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.pqc.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &p.cipher, "", "").FillWidth().Height(90).Mono().ReadOnly(true)
}

// pqcDecryptView 用私钥解封装并解密密文。
func (f *Feature) pqcDecryptView(c ui.C) {
	i18n := f.deps.I18n
	p := &f.pqc

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.pqcEncodeSelect(c)
		ui.Text(c, i18n.T("tools.pqc.info")).FontSize(11).Muted()
		ui.TextField(c, &p.info, "", i18n.T("tools.pqc.infoPh")).Width(170).Mono()
		if ui.Button(c, i18n.T("tools.rsa.decrypt")).Clicked() {
			f.runPQCDecrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(p.plainOut, &p.err)
		}
	})

	ui.Text(c, i18n.T("tools.pqc.privateKey")).FontSize(11).Muted()
	ui.TextArea(c, &p.privKey, "", "").FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.pqc.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &p.cipherIn, "", "").FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.pqc.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &p.plainOut, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// runPQCKeygen 生成密钥对：各套件均为亚毫秒级，直接在窗口线程完成。
func (f *Feature) runPQCKeygen() {
	i18n := f.deps.I18n
	p := &f.pqc
	pub, priv, err := pqcGenerate(p.algo)
	if err != nil {
		p.pubRaw, p.privRaw = nil, nil
		p.genPub, p.genPriv = "", ""
		p.err = fmt.Sprintf("%s: %v", i18n.T("tools.pqc.generateFailed"), err)
		f.invalidate()
		return
	}
	p.pubRaw, p.privRaw = pub, priv
	f.pqcSyncGen()
	p.err = ""
	f.toaster.Show(i18n.T("tools.pqc.generated"), "", ui.ToastSuccess)
	f.invalidate()
}

// runPQCEncrypt 用公钥混合加密：解码公钥 → HPKE Seal → 按所选编码输出密文。
func (f *Feature) runPQCEncrypt() {
	i18n := f.deps.I18n
	p := &f.pqc
	if strings.TrimSpace(p.pubKey) == "" || p.plain == "" {
		p.err = i18n.T("tools.pqc.needInput")
		p.cipher = ""
		f.invalidate()
		return
	}
	pub, err := sm2DecodeBytes(p.pubKey, p.enc, "tools.pqc.badKeyFmt", i18n)
	if err != nil {
		p.cipher = ""
		p.err = fmt.Sprintf("%s: %v", i18n.T("tools.rsa.encryptFailed"), err)
		f.invalidate()
		return
	}
	ct, err := pqcSeal(p.algo, pub, []byte(p.info), []byte(p.plain))
	if err != nil {
		p.cipher = ""
		p.err = fmt.Sprintf("%s: %v", i18n.T("tools.rsa.encryptFailed"), err)
		f.invalidate()
		return
	}
	p.cipher = pqcEncode(ct, p.enc)
	p.err = ""
	f.invalidate()
}

// runPQCDecrypt 用私钥解密：解码私钥与密文 → HPKE Open。
// 错密钥、密文被篡改、info 不符都落到同一句「解密失败」，不输出半截明文。
func (f *Feature) runPQCDecrypt() {
	i18n := f.deps.I18n
	p := &f.pqc
	if strings.TrimSpace(p.privKey) == "" || strings.TrimSpace(p.cipherIn) == "" {
		p.err = i18n.T("tools.pqc.needInput")
		p.plainOut = ""
		f.invalidate()
		return
	}
	priv, err := sm2DecodeBytes(p.privKey, p.enc, "tools.pqc.badKeyFmt", i18n)
	if err != nil {
		p.plainOut = ""
		p.err = fmt.Sprintf("%s: %v", i18n.T("tools.rsa.decryptFailed"), err)
		f.invalidate()
		return
	}
	ct, err := sm2DecodeBytes(p.cipherIn, p.enc, "tools.pqc.badCipherFmt", i18n)
	if err != nil {
		p.plainOut = ""
		p.err = fmt.Sprintf("%s: %v", i18n.T("tools.rsa.decryptFailed"), err)
		f.invalidate()
		return
	}
	out, err := pqcOpen(p.algo, priv, []byte(p.info), ct)
	if err != nil {
		p.plainOut = ""
		p.err = i18n.T("tools.rsa.decryptFailed")
		f.invalidate()
		return
	}
	p.plainOut = string(out)
	p.err = ""
	f.invalidate()
}
