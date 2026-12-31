package tools

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
)

// SSL 证书工具共用的证书模型、状态判定与明细渲染：
// 检测（sslcheck）与解析（sslextract）都从这里取字段与行渲染。

// 证书有效期状态（按当前时间判定）。
const (
	sslCertValid = iota
	sslCertExpired
	sslCertNotYet
)

// certInfo 是证书的展示模型。
type certInfo struct {
	Subject            string
	Issuer             string
	CommonName         string
	Organization       []string
	OrganizationalUnit []string
	Country            []string
	Province           []string
	Locality           []string
	Serial             string
	Version            int
	SignatureAlgorithm string
	PublicKeyAlgorithm string
	PublicKeyBits      int
	NotBefore          time.Time
	NotAfter           time.Time
	DNSNames           []string
	IPAddresses        []string
	EmailAddresses     []string
	KeyUsage           []string
	ExtKeyUsage        []string
	IsCA               bool
	IsSelfSigned       bool
	SHA1               string
	SHA256             string
}

// certToInfo 把解析后的 x509 证书转成展示模型。
func certToInfo(cert *x509.Certificate) certInfo {
	info := certInfo{
		Subject:            cert.Subject.String(),
		Issuer:             cert.Issuer.String(),
		CommonName:         cert.Subject.CommonName,
		Organization:       append([]string(nil), cert.Subject.Organization...),
		OrganizationalUnit: append([]string(nil), cert.Subject.OrganizationalUnit...),
		Country:            append([]string(nil), cert.Subject.Country...),
		Province:           append([]string(nil), cert.Subject.Province...),
		Locality:           append([]string(nil), cert.Subject.Locality...),
		Version:            cert.Version,
		SignatureAlgorithm: cert.SignatureAlgorithm.String(),
		PublicKeyAlgorithm: cert.PublicKeyAlgorithm.String(),
		PublicKeyBits:      certPublicKeyBits(cert),
		NotBefore:          cert.NotBefore,
		NotAfter:           cert.NotAfter,
		DNSNames:           append([]string(nil), cert.DNSNames...),
		EmailAddresses:     append([]string(nil), cert.EmailAddresses...),
		KeyUsage:           certKeyUsageNames(cert.KeyUsage),
		ExtKeyUsage:        certExtKeyUsageNames(cert.ExtKeyUsage),
		IsCA:               cert.IsCA,
	}
	if cert.SerialNumber != nil {
		info.Serial = strings.ToUpper(cert.SerialNumber.Text(16))
	}
	for _, ip := range cert.IPAddresses {
		info.IPAddresses = append(info.IPAddresses, ip.String())
	}
	// 自签名 = 主体与颁发者相同，且能用自身公钥验签（不对 IsCA 提要求：
	// CheckSignatureFrom 会因叶子证书不是 CA 直接报错，不能用它判自签）。
	if cert.RawSubject != nil && string(cert.RawSubject) == string(cert.RawIssuer) &&
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil {
		info.IsSelfSigned = true
	}
	sha1Sum := sha1.Sum(cert.Raw)
	sha256Sum := sha256.Sum256(cert.Raw)
	info.SHA1 = sslFormatFingerprint(sha1Sum[:])
	info.SHA256 = sslFormatFingerprint(sha256Sum[:])
	return info
}

// sslFormatFingerprint 把摘要字节格式化为大写冒号分隔的十六进制（与 openssl 一致）。
func sslFormatFingerprint(sum []byte) string {
	if len(sum) == 0 {
		return ""
	}
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// certPublicKeyBits 返回公钥位数；未知算法返回 0。
func certPublicKeyBits(cert *x509.Certificate) int {
	switch pub := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		return pub.N.BitLen()
	case *ecdsa.PublicKey:
		return pub.Curve.Params().BitSize
	case ed25519.PublicKey:
		return 256
	default:
		return 0
	}
}

// certKeyUsageNames 把 KeyUsage 位图翻成技术名列表（技术名不翻译）。
func certKeyUsageNames(ku x509.KeyUsage) []string {
	if ku == 0 {
		return nil
	}
	var out []string
	for _, entry := range []struct {
		bit  x509.KeyUsage
		name string
	}{
		{x509.KeyUsageDigitalSignature, "DigitalSignature"},
		{x509.KeyUsageContentCommitment, "ContentCommitment"},
		{x509.KeyUsageKeyEncipherment, "KeyEncipherment"},
		{x509.KeyUsageDataEncipherment, "DataEncipherment"},
		{x509.KeyUsageKeyAgreement, "KeyAgreement"},
		{x509.KeyUsageCertSign, "CertSign"},
		{x509.KeyUsageCRLSign, "CRLSign"},
		{x509.KeyUsageEncipherOnly, "EncipherOnly"},
		{x509.KeyUsageDecipherOnly, "DecipherOnly"},
	} {
		if ku&entry.bit != 0 {
			out = append(out, entry.name)
		}
	}
	return out
}

// certExtKeyUsageNames 把 ExtKeyUsage 翻成技术名列表。
func certExtKeyUsageNames(ekus []x509.ExtKeyUsage) []string {
	if len(ekus) == 0 {
		return nil
	}
	out := make([]string, 0, len(ekus))
	for _, eku := range ekus {
		switch eku {
		case x509.ExtKeyUsageAny:
			out = append(out, "Any")
		case x509.ExtKeyUsageServerAuth:
			out = append(out, "ServerAuth")
		case x509.ExtKeyUsageClientAuth:
			out = append(out, "ClientAuth")
		case x509.ExtKeyUsageCodeSigning:
			out = append(out, "CodeSigning")
		case x509.ExtKeyUsageEmailProtection:
			out = append(out, "EmailProtection")
		case x509.ExtKeyUsageIPSECEndSystem:
			out = append(out, "IPSECEndSystem")
		case x509.ExtKeyUsageIPSECTunnel:
			out = append(out, "IPSECTunnel")
		case x509.ExtKeyUsageIPSECUser:
			out = append(out, "IPSECUser")
		case x509.ExtKeyUsageTimeStamping:
			out = append(out, "TimeStamping")
		case x509.ExtKeyUsageOCSPSigning:
			out = append(out, "OCSPSigning")
		default:
			out = append(out, fmt.Sprintf("Unknown(%d)", int(eku)))
		}
	}
	return out
}

// sslCertStatus 按当前时间判定证书状态并给出天数：
// 有效 → 剩余天数；已过期 → 已过期天数；尚未生效 → 距生效天数（均非负）。
func sslCertStatus(now, notBefore, notAfter time.Time) (status, days int) {
	switch {
	case now.After(notAfter):
		return sslCertExpired, int(now.Sub(notAfter).Hours() / 24)
	case now.Before(notBefore):
		return sslCertNotYet, int(notBefore.Sub(now).Hours() / 24)
	default:
		return sslCertValid, int(notAfter.Sub(now).Hours() / 24)
	}
}

// sslJoinOrDash 用 ", " 连接列表；空列表显示占位符。
func sslJoinOrDash(values []string) string {
	if len(values) == 0 {
		return "—"
	}
	return strings.Join(values, ", ")
}

// sslSplitTarget 把用户输入归一为「主机 + 端口」：容忍 https:// 前缀、路径与显式端口，默认 443。
// 输入为空或只剩空主机时返回两个空串。
func sslSplitTarget(raw string) (host, port string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "", ""
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		s, port = h, p
	} else if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	host = strings.TrimSuffix(s, ".")
	if host == "" {
		return "", ""
	}
	if port == "" {
		port = "443"
	}
	return host, port
}

// sslNormalizeHost 归一证书申请的主机（去 scheme / 路径 / 端口 / 末尾点）。
// 合法时返回主机名与解析出的 IP（域名时 ip 为 nil）；非法时 ok 为 false。
// 域名允许最左标签为通配符（*.example.com）与下划线（内网主机名常见），其余标签按 LDH 规则。
func sslNormalizeHost(raw string) (host string, ip net.IP, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil, false
	}
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "", nil, false
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	} else if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	host = strings.TrimSuffix(s, ".")
	if host == "" {
		return "", nil, false
	}
	if parsed := net.ParseIP(host); parsed != nil {
		return host, parsed, true
	}
	if !sslValidDNSName(host) {
		return "", nil, false
	}
	return host, nil, true
}

// sslValidDNSName 校验域名（含单标签内网名与最左通配符）。
func sslValidDNSName(name string) bool {
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	for i, label := range labels {
		if i == 0 && label == "*" && len(labels) > 1 {
			continue
		}
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				continue
			}
			return false
		}
	}
	return true
}

// sslFormatTime 是证书时间在界面上的统一格式（本地时区）。
func sslFormatTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04:05")
}

// sslKV 渲染一行「标签 + 值」；值较长时自动换行，空值显示占位符。
func sslKV(c ui.C, label, value string) {
	if strings.TrimSpace(value) == "" {
		value = "—"
	}
	ui.Row(c).FillWidth().Gap(10).Items(ui.Start).Children(func() {
		ui.Text(c, label).Width(104).Shrink(0).FontSize(11).Muted()
		ui.Paragraph(c, value, 0).FontSize(12).Mono().Grow(1)
	})
}

// sslStatusText 返回证书有效期状态文案。
func sslStatusText(i18n i18nTranslator, status, days int) string {
	switch status {
	case sslCertExpired:
		return i18n.Tf("tools.ssl.status.expired", "n", fmt.Sprintf("%d", days))
	case sslCertNotYet:
		return i18n.T("tools.ssl.status.notYet")
	default:
		return i18n.Tf("tools.ssl.status.valid", "n", fmt.Sprintf("%d", days))
	}
}

// i18nTranslator 只取证书文案要用到的两个方法，方便纯函数与测试注入。
type i18nTranslator interface {
	T(key string) string
	Tf(key string, kv ...string) string
}

// sslPEMOutput 声明一块只读 PEM 输出：标签 + 复制按钮 + 只读文本框。
// text 指向状态字段（只读文本框不会改写它），errField 接收复制失败文案。
func (f *Feature) sslPEMOutput(c ui.C, text, errField *string, label string, height float32) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(11).Muted().Grow(1)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(*text, errField)
		}
	})
	ui.TextArea(c, text, "", "").FillWidth().Height(height).Mono().ReadOnly(true)
}

// sslCertDetail 声明一张证书的全部明细行（检测页的证书链与解析页共用）。
func (f *Feature) sslCertDetail(c ui.C, info certInfo, now time.Time) {
	i18n := f.deps.I18n
	status, days := sslCertStatus(now, info.NotBefore, info.NotAfter)
	sslKV(c, i18n.T("tools.ssl.subject"), info.Subject)
	sslKV(c, i18n.T("tools.ssl.issuer"), info.Issuer)
	sslKV(c, i18n.T("tools.ssl.serial"), info.Serial)
	sslKV(c, i18n.T("tools.ssl.version"), fmt.Sprintf("V%d", info.Version))
	sslKV(c, i18n.T("tools.ssl.sigAlg"), info.SignatureAlgorithm)
	pubAlg := info.PublicKeyAlgorithm
	if info.PublicKeyBits > 0 {
		pubAlg = fmt.Sprintf("%s %d", pubAlg, info.PublicKeyBits)
	}
	sslKV(c, i18n.T("tools.ssl.pubAlg"), pubAlg)
	sslKV(c, i18n.T("tools.ssl.notBefore"), sslFormatTime(info.NotBefore))
	sslKV(c, i18n.T("tools.ssl.notAfter"), sslFormatTime(info.NotAfter))
	sslKV(c, i18n.T("tools.ssl.validity"), sslStatusText(i18n, status, days))
	sslKV(c, i18n.T("tools.ssl.dnsNames"), sslJoinOrDash(info.DNSNames))
	sslKV(c, i18n.T("tools.ssl.ipAddrs"), sslJoinOrDash(info.IPAddresses))
	sslKV(c, i18n.T("tools.ssl.emails"), sslJoinOrDash(info.EmailAddresses))
	sslKV(c, i18n.T("tools.ssl.keyUsage"), sslJoinOrDash(info.KeyUsage))
	sslKV(c, i18n.T("tools.ssl.extKeyUsage"), sslJoinOrDash(info.ExtKeyUsage))
	sslKV(c, i18n.T("tools.ssl.isCA"), sslYesNo(i18n, info.IsCA))
	sslKV(c, i18n.T("tools.ssl.selfSigned"), sslYesNo(i18n, info.IsSelfSigned))
	sslKV(c, i18n.T("tools.ssl.sha256"), info.SHA256)
	sslKV(c, i18n.T("tools.ssl.sha1"), info.SHA1)
}

// sslYesNo 把布尔值翻成「是 / 否」。
func sslYesNo(i18n i18nTranslator, v bool) string {
	if v {
		return i18n.T("tools.ssl.yes")
	}
	return i18n.T("tools.ssl.no")
}
