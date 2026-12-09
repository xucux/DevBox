package tools

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"

	"github.com/vivaui/viva/ui"
)

// rsaState 是 RSA 工具的状态。
type rsaState struct {
	tab        int // 0 生成，1 加密，2 解密
	size       int
	generating bool
	padding    int // 0 PKCS#1 v1.5，1 OAEP-SHA256

	privPEM string
	pubPEM  string

	pubKey string
	plain  string
	cipher string

	privKey   string
	cipherIn  string
	decrypted string

	err string
}

// rsaView 是 RSA：生成密钥 / 公钥加密 / 私钥解密。
func (f *Feature) rsaView(c ui.C) {
	i18n := f.deps.I18n
	tabs := []int{0, 1, 2}
	ui.Tabs(c, &f.rsa.tab, tabs, func(v int) string {
		switch v {
		case 1:
			return i18n.T("tools.rsa.encryptTab")
		case 2:
			return i18n.T("tools.rsa.decryptTab")
		default:
			return i18n.T("tools.rsa.generateTab")
		}
	}).Line()

	f.errorBar(c, &f.rsa.err)

	switch f.rsa.tab {
	case 1:
		f.rsaEncryptView(c)
	case 2:
		f.rsaDecryptView(c)
	default:
		f.rsaGenerateView(c)
	}
}

// rsaGenerateView 生成密钥对并展示 PEM。
func (f *Feature) rsaGenerateView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.rsa.size")).FontSize(11).Muted()
		ui.Select(c, &f.rsa.size, []int{2048, 3072, 4096}, intLabel)
		if ui.Button(c, i18n.T("tools.rsa.generate")).
			Loading(f.rsa.generating).Disabled(f.rsa.generating).Clicked() {
			f.startRSAKeygen()
		}
		if f.rsa.generating {
			ui.Spinner(c)
			ui.Text(c, i18n.T("tools.rsa.generating")).FontSize(11).Muted()
		}
		ui.Spacer(c)
	})

	ui.Row(c).FillWidth().Grow(1).Gap(10).Children(func() {
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.rsa.private")).FontSize(11).Muted()
			ui.TextArea(c, &f.rsa.privPEM, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(f.rsa.privPEM, &f.rsa.err)
			}
		})
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.rsa.public")).FontSize(11).Muted()
			ui.TextArea(c, &f.rsa.pubPEM, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
				f.copyText(f.rsa.pubPEM, &f.rsa.err)
			}
		})
	})
}

// rsaEncryptView 用公钥加密明文，输出 Base64 密文。
func (f *Feature) rsaEncryptView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.rsaPaddingChoice(c)
		if ui.Button(c, i18n.T("tools.rsa.encrypt")).Clicked() {
			f.runRSAEncrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.rsa.cipher, &f.rsa.err)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.publicKey")).FontSize(11).Muted()
	ui.TextArea(c, &f.rsa.pubKey, "", "-----BEGIN PUBLIC KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &f.rsa.plain, "", "").FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.rsa.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &f.rsa.cipher, "", "").FillWidth().Height(90).Mono().ReadOnly(true)
}

// rsaDecryptView 用私钥解密 Base64 密文。
func (f *Feature) rsaDecryptView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		f.rsaPaddingChoice(c)
		if ui.Button(c, i18n.T("tools.rsa.decrypt")).Clicked() {
			f.runRSADecrypt()
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.rsa.decrypted, &f.rsa.err)
		}
	})

	ui.Text(c, i18n.T("tools.rsa.privateKey")).FontSize(11).Muted()
	ui.TextArea(c, &f.rsa.privKey, "", "-----BEGIN RSA PRIVATE KEY-----").
		FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.ciphertext")).FontSize(11).Muted()
	ui.TextArea(c, &f.rsa.cipherIn, "", "").FillWidth().Height(90).Mono()

	ui.Text(c, i18n.T("tools.rsa.plaintext")).FontSize(11).Muted()
	ui.TextArea(c, &f.rsa.decrypted, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// rsaPaddingChoice 是两个标签共用的填充方式选择。
func (f *Feature) rsaPaddingChoice(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("tools.rsa.padding")).FontSize(11).Muted()
	ui.Choice(c, &f.rsa.padding, []int{0, 1}, func(v int) string {
		if v == 1 {
			return i18n.T("tools.rsa.oaep")
		}
		return i18n.T("tools.rsa.pkcs1")
	})
}

// startRSAKeygen 在后台生成密钥：4096 位可能要几秒，不能占着窗口线程。
func (f *Feature) startRSAKeygen() {
	if f.rsa.generating {
		return
	}
	bits := f.rsa.size
	f.rsa.generating = true
	f.rsa.err = ""
	f.invalidate()

	go func() {
		priv, pub, err := generateRSAKey(bits)
		f.post(func() {
			f.rsa.generating = false
			if err != nil {
				f.rsa.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.rsa.generateFailed"), err)
				f.invalidate()
				return
			}
			f.rsa.privPEM, f.rsa.pubPEM = priv, pub
			f.toaster.Show(f.deps.I18n.T("tools.rsa.generated"), "", ui.ToastSuccess)
			f.invalidate()
		})
	}()
}

// runRSAEncrypt 用公钥加密。
func (f *Feature) runRSAEncrypt() {
	if f.rsa.pubKey == "" || f.rsa.plain == "" {
		f.rsa.err = f.deps.I18n.T("tools.rsa.needInput")
		f.rsa.cipher = ""
		f.invalidate()
		return
	}
	out, err := rsaEncrypt(f.rsa.pubKey, f.rsa.plain, f.rsa.padding == 1)
	if err != nil {
		f.rsa.cipher = ""
		f.rsa.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.rsa.encryptFailed"), err)
		f.invalidate()
		return
	}
	f.rsa.cipher = out
	f.rsa.err = ""
	f.invalidate()
}

// runRSADecrypt 用私钥解密。
func (f *Feature) runRSADecrypt() {
	if f.rsa.privKey == "" || f.rsa.cipherIn == "" {
		f.rsa.err = f.deps.I18n.T("tools.rsa.needInput")
		f.rsa.decrypted = ""
		f.invalidate()
		return
	}
	out, err := rsaDecrypt(f.rsa.privKey, f.rsa.cipherIn, f.rsa.padding == 1)
	if err != nil {
		f.rsa.decrypted = ""
		f.rsa.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.rsa.decryptFailed"), err)
		f.invalidate()
		return
	}
	f.rsa.decrypted = out
	f.rsa.err = ""
	f.invalidate()
}

// generateRSAKey 生成密钥对：私钥 PKCS#1、公钥 PKIX，都是 PEM。
func generateRSAKey(bits int) (privPEM, pubPEM string, err error) {
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return "", "", err
	}
	privDER := x509.MarshalPKCS1PrivateKey(key)
	privPEM = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: privDER}))

	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	pubPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	return privPEM, pubPEM, nil
}

// parseRSAPublicKey 接受 PKIX 或 PKCS#1 公钥。
func parseRSAPublicKey(text string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("未找到 PEM 公钥")
	}
	if parsed, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		if key, ok := parsed.(*rsa.PublicKey); ok {
			return key, nil
		}
	}
	if key, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return key, nil
	}
	return nil, errors.New("无法解析 RSA 公钥")
}

// parseRSAPrivateKey 接受 PKCS#1 或 PKCS#8 私钥。
func parseRSAPrivateKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("未找到 PEM 私钥")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if key, ok := parsed.(*rsa.PrivateKey); ok {
			return key, nil
		}
	}
	return nil, errors.New("无法解析 RSA 私钥")
}

// rsaEncrypt 加密后输出标准 Base64。
func rsaEncrypt(pubText, plain string, oaep bool) (string, error) {
	key, err := parseRSAPublicKey(pubText)
	if err != nil {
		return "", err
	}
	var cipher []byte
	if oaep {
		cipher, err = rsa.EncryptOAEP(sha256.New(), rand.Reader, key, []byte(plain), nil)
	} else {
		cipher, err = rsa.EncryptPKCS1v15(rand.Reader, key, []byte(plain))
	}
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(cipher), nil
}

// rsaDecrypt 解密标准 Base64 密文。
func rsaDecrypt(privText, cipherB64 string, oaep bool) (string, error) {
	key, err := parseRSAPrivateKey(privText)
	if err != nil {
		return "", err
	}
	decoded, err := decodeBase64(cipherB64)
	if err != nil {
		return "", fmt.Errorf("密文不是合法 Base64: %w", err)
	}
	var plain []byte
	if oaep {
		plain, err = rsa.DecryptOAEP(sha256.New(), rand.Reader, key, []byte(decoded), nil)
	} else {
		plain, err = rsa.DecryptPKCS1v15(rand.Reader, key, []byte(decoded))
	}
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
