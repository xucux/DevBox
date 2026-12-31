package tools

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"
	"software.sslmate.com/src/go-pkcs12"

	"github.com/xucux/devbox/internal/kit"
)

// pfxMaxFileBytes 是允许读取的 PFX 文件上限：证书容器正常只有几 KB 到几十 KB。
const pfxMaxFileBytes = 20 << 20

// pfxToPemState 是「Pfx To PEM」的状态。字段只在窗口线程读写。
type pfxToPemState struct {
	path     string
	password string

	certPEM string // 叶证书 + PFX 内附带的 CA 证书
	keyPEM  string // PKCS#8 私钥
	pubPEM  string // 由私钥导出的 PKIX 公钥
	err     string
}

// pfxResult 是一次转换的输出。
type pfxResult struct {
	certPEM   string
	keyPEM    string
	pubPEM    string
	certCount int // 证书链张数（叶 + CA）
}

// sslEncodePEM 把 DER 编码为指定类型的 PEM 文本。
func sslEncodePEM(blockType string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}

// convertPFX 解开 PKCS#12 并导出证书链 / PKCS#8 私钥 / PKIX 公钥三段 PEM。
// 密码错误与其它解码失败都返回已本地化的错误。
func convertPFX(data []byte, password string, i18n *kit.I18n) (pfxResult, error) {
	key, cert, caCerts, err := pkcs12.DecodeChain(data, password)
	if err != nil {
		if errors.Is(err, pkcs12.ErrIncorrectPassword) {
			return pfxResult{}, errors.New(i18n.T("tools.pfx.badPassword"))
		}
		return pfxResult{}, errors.New(i18n.Tf("tools.pfx.decodeFailed", "err", err.Error()))
	}
	if cert == nil {
		return pfxResult{}, errors.New(i18n.Tf("tools.pfx.decodeFailed", "err", "missing certificate"))
	}

	var certs strings.Builder
	certs.WriteString(sslEncodePEM("CERTIFICATE", cert.Raw))
	for _, ca := range caCerts {
		certs.WriteString(sslEncodePEM("CERTIFICATE", ca.Raw))
	}

	if key == nil {
		return pfxResult{}, errors.New(i18n.Tf("tools.pfx.decodeFailed", "err", "missing private key"))
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return pfxResult{}, errors.New(i18n.Tf("tools.pfx.decodeFailed", "err", err.Error()))
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return pfxResult{}, errors.New(i18n.Tf("tools.pfx.decodeFailed", "err", "unsupported private key type"))
	}
	pubDER, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return pfxResult{}, errors.New(i18n.Tf("tools.pfx.decodeFailed", "err", err.Error()))
	}
	return pfxResult{
		certPEM:   certs.String(),
		keyPEM:    sslEncodePEM("PRIVATE KEY", keyDER),
		pubPEM:    sslEncodePEM("PUBLIC KEY", pubDER),
		certCount: 1 + len(caCerts),
	}, nil
}

// pickPfxFile 打开内置文件选择器，只列 PFX / P12。
func (f *Feature) pickPfxFile() {
	kit.OpenFilePicker(kit.FilePickerOptions{
		Title:    f.deps.I18n.T("tools.pfx.pickTitle"),
		Patterns: []string{"*.pfx;*.p12"},
		OnPick: func(path string) {
			f.pfx.path = path
			f.pfx.err = ""
			f.invalidate()
		},
	})
}

// runPfxToPem 读取所选文件并转换；PFX 文件很小，读盘与解码在窗口线程同步完成。
func (f *Feature) runPfxToPem() {
	i18n := f.deps.I18n
	s := &f.pfx
	s.certPEM, s.keyPEM, s.pubPEM = "", "", ""
	path := strings.TrimSpace(s.path)
	if path == "" {
		s.err = i18n.T("tools.pfx.needFile")
		f.invalidate()
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		s.err = i18n.Tf("tools.pfx.readFailed", "err", err.Error())
		f.invalidate()
		return
	}
	if info.Size() > pfxMaxFileBytes {
		s.err = i18n.Tf("tools.pfx.tooLarge", "mb", strconv.Itoa(pfxMaxFileBytes>>20))
		f.invalidate()
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		s.err = i18n.Tf("tools.pfx.readFailed", "err", err.Error())
		f.invalidate()
		return
	}
	res, err := convertPFX(data, s.password, i18n)
	if err != nil {
		s.err = err.Error()
		f.invalidate()
		return
	}
	s.certPEM, s.keyPEM, s.pubPEM = res.certPEM, res.keyPEM, res.pubPEM
	s.err = ""
	f.toaster.Show(i18n.T("tools.pfx.converted"), "", ui.ToastSuccess)
	f.invalidate()
}

// clearPfxToPem 清空文件、密码、结果与错误。
func (f *Feature) clearPfxToPem() {
	f.pfx = pfxToPemState{}
	f.invalidate()
}

// pfxToPEMView 是「Pfx To PEM」页：文件行 + 密码 + 按钮 + 三段输出。
func (f *Feature) pfxToPEMView(c ui.C) {
	i18n := f.deps.I18n
	s := &f.pfx
	f.errorBar(c, &s.err)

	// 文件行：选择文件按钮 + 当前路径（未选时显示占位文案）。
	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.pfx.pickFile")).Outline().Icon(kit.IconActionFile).Clicked() {
			f.pickPfxFile()
		}
		if strings.TrimSpace(s.path) == "" {
			ui.Text(c, i18n.T("tools.pfx.noFile")).FontSize(12).Muted().Grow(1).Ellipsis()
		} else {
			ui.Text(c, s.path).FontSize(12).Mono().Grow(1).Ellipsis().EllipsisTooltip(true)
		}
	})

	// 密码行。
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.pfx.password")).FontSize(11).Muted().Shrink(0)
		pwd := ui.TextField(c, &s.password, "", i18n.T("tools.pfx.passwordPh")).Grow(1).Mono()
		if pwd.Submitted() {
			f.runPfxToPem()
		}
	})

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.pfx.convert")).Clicked() {
			f.runPfxToPem()
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Clicked() {
			f.clearPfxToPem()
		}
	})

	if s.certPEM == "" && s.keyPEM == "" && s.pubPEM == "" {
		ui.Text(c, i18n.T("tools.pfx.empty")).FontSize(11).Muted()
		return
	}

	ui.Scroll(c).Grow(1).FillWidth().Scrollbars().PadRight(8).Children(func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			f.sslPEMOutput(c, &s.certPEM, &s.err, i18n.T("tools.pfx.cert"), 104)
			f.sslPEMOutput(c, &s.keyPEM, &s.err, i18n.T("tools.pfx.privateKey"), 104)
			f.sslPEMOutput(c, &s.pubPEM, &s.err, i18n.T("tools.pfx.publicKey"), 74)
		})
	})
}
