package tools

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// sampleCertPEM 是「示例」按钮填入的自签示例证书（example.com，2025–2035，RSA 2048）。
// 固定内容便于文档与测试引用，离线可用。
const sampleCertPEM = `-----BEGIN CERTIFICATE-----
MIID2DCCAsCgAwIBAgIPeCyhn/061aCyPgJuR8ewMA0GCSqGSIb3DQEBCwUAMG8x
CzAJBgNVBAYTAkNOMREwDwYDVQQIEwhaaGVqaWFuZzERMA8GA1UEBxMISGFuZ3po
b3UxFDASBgNVBAoTC0RldkJveCBEZW1vMQ4wDAYDVQQLEwVUb29sczEUMBIGA1UE
AxMLZXhhbXBsZS5jb20wHhcNMjUwMTAxMDAwMDAwWhcNMzUwMTAxMDAwMDAwWjBv
MQswCQYDVQQGEwJDTjERMA8GA1UECBMIWmhlamlhbmcxETAPBgNVBAcTCEhhbmd6
aG91MRQwEgYDVQQKEwtEZXZCb3ggRGVtbzEOMAwGA1UECxMFVG9vbHMxFDASBgNV
BAMTC2V4YW1wbGUuY29tMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA
y0a/QOuj++1jB/IY9RxfNiyo1FNlVsjebI6ZP7EjVMWx4+7kw0k3Du126IyJ+Ui8
MBVAGHiUYSn5X2q1pCtYJh3DzRAWx2wheOTABm9z5kHAMW85Fjj1ZqRgpqU6nzBO
Q9cuoPUDD1sZB5298NDyiMzLsduzUpeT3ckG2E0LqV/HAg2d9qV8EjqoLb42oDkW
h/ag67wG1RTPvcEDUvXvG9kVwraznlBrTroFAe4j69L4d5K+aQidx429aVPRJb32
zu5nyvYJFyiHXB7PDVFyzzT/lNJGF5zoi2XaWP0r30F7Ji2kmeelsAZ8+Kxdyhs0
5fRy6Dsf0oksIsyxvbXOSQIDAQABo3EwbzAOBgNVHQ8BAf8EBAMCBaAwEwYDVR0l
BAwwCgYIKwYBBQUHAwEwDAYDVR0TAQH/BAIwADA6BgNVHREEMzAxggtleGFtcGxl
LmNvbYIPd3d3LmV4YW1wbGUuY29tgRFhZG1pbkBleGFtcGxlLmNvbTANBgkqhkiG
9w0BAQsFAAOCAQEAKJ3fWPbIj6ax7ubHurCYuyQBkKirGOrdiaCs5uO0q4JLR6ma
VHg4KGZ0yaAfRDZwwJsJtXrjhUJkcgyu+is/En3IfEk+/ZHnGW7KwN4Y2Z/3J2LL
BT6OgI2+HC7H1wr76ciJer7FAbmSWNxZcyXqUrp2oIF9Vri46FF5CyqZSriXMSTR
QC6fxMwXgAU/zTDYLd4CtdH5klPOvEgI8mj+t6poQ78ARpkHR3IpsFlVZktSg78n
XXyJTKMmmCbJTkWk/HR8myyuZHBxKiHrBEGZSm0gtzDqvSYDzXnXcyE3X5zylKg5
HRepgHvAkUXkZyEmQm2gkMaHIc2w7MOPh2/DwA==
-----END CERTIFICATE-----
`

// sslExtractState 是「SSL 证书解析」的状态。
type sslExtractState struct {
	input   string
	certs   []certInfo
	skipped int // 输入里被跳过的非 CERTIFICATE PEM 块数量
	parsed  bool
	err     string
}

// parseCertificatePEMs 解析输入里的全部 CERTIFICATE PEM 块（支持整条证书链）。
// 返回证书信息、被跳过的非证书块数量与本地化错误。
func parseCertificatePEMs(text string, i18n *kit.I18n) ([]certInfo, int, error) {
	if strings.TrimSpace(text) == "" {
		return nil, 0, errors.New(i18n.T("tools.sslextract.needInput"))
	}
	rest := []byte(text)
	var out []certInfo
	skipped, index := 0, 0
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			skipped++
			continue
		}
		index++
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, skipped, errors.New(i18n.Tf("tools.sslextract.badCert", "n", strconv.Itoa(index), "err", err.Error()))
		}
		out = append(out, certToInfo(cert))
	}
	if len(out) == 0 {
		return nil, skipped, errors.New(i18n.T("tools.sslextract.noCert"))
	}
	return out, skipped, nil
}

// runSSLExtract 按输入框内容重新解析；错误写回状态并清空上次结果。
func (f *Feature) runSSLExtract() {
	s := &f.sslextract
	certs, skipped, err := parseCertificatePEMs(s.input, f.deps.I18n)
	if err != nil {
		s.certs = nil
		s.parsed = false
		s.skipped = 0
		s.err = err.Error()
		f.invalidate()
		return
	}
	s.certs = certs
	s.skipped = skipped
	s.parsed = true
	s.err = ""
	f.invalidate()
}

// fillSSLExample 填入内置示例证书并立即解析。
func (f *Feature) fillSSLExample() {
	f.sslextract.input = sampleCertPEM
	f.runSSLExtract()
}

// clearSSLExtract 清空输入、结果与错误。
func (f *Feature) clearSSLExtract() {
	f.sslextract = sslExtractState{}
	f.invalidate()
}

// sslExtractView 是「SSL 证书解析」页：上方 PEM 输入与按钮，下方滚动展示每张证书的明细。
func (f *Feature) sslExtractView(c ui.C) {
	i18n := f.deps.I18n
	s := &f.sslextract
	theme := c.Theme()
	f.errorBar(c, &s.err)

	ui.TextArea(c, &s.input, "", i18n.T("tools.sslextract.ph")).FillWidth().Height(150).Mono()
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.sslextract.example")).Outline().Clicked() {
			f.fillSSLExample()
		}
		if ui.Button(c, i18n.T("tools.sslextract.parse")).Clicked() {
			f.runSSLExtract()
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Clicked() {
			f.clearSSLExtract()
		}
		if s.parsed {
			count := i18n.Tf("tools.sslextract.count", "n", strconv.Itoa(len(s.certs)))
			if s.skipped > 0 {
				count += " · " + i18n.Tf("tools.sslextract.skipped", "n", strconv.Itoa(s.skipped))
			}
			ui.Text(c, count).FontSize(11).Muted()
		}
	})

	if !s.parsed || len(s.certs) == 0 {
		return
	}
	now := time.Now()
	ui.Scroll(c).Grow(1).FillWidth().Scrollbars().PadRight(8).Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, info := range s.certs {
				ui.Column(c).FillWidth().Gap(4).Pad(10).Radius(10).
					Background(theme.Card).Border(1, theme.Border).Children(func() {
					ui.Text(c, i18n.Tf("tools.sslextract.card", "n", strconv.Itoa(i+1))).FontSize(12).Bold()
					f.sslCertDetail(c, info, now)
				})
			}
		})
	})
}
