package tools

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"software.sslmate.com/src/go-pkcs12"

	"github.com/vivaui/viva/app"
	"github.com/xucux/devbox/internal/kit"
)

// TestSSLSplitTarget 覆盖检测页的目标归一：scheme、路径、显式端口、IPv6 与空输入。
func TestSSLSplitTarget(t *testing.T) {
	cases := []struct {
		in, host, port string
	}{
		{"example.com", "example.com", "443"},
		{"  Example.COM. ", "Example.COM", "443"},
		{"https://example.com/path?x=1", "example.com", "443"},
		{"https://example.com:8443/path", "example.com", "8443"},
		{"example.com:8443", "example.com", "8443"},
		{"example.com/", "example.com", "443"},
		{"[::1]:8443", "::1", "8443"},
		{"[::1]", "::1", "443"},
		{"::1", "::1", "443"},
		{"127.0.0.1:443", "127.0.0.1", "443"},
		{"", "", ""},
		{"   ", "", ""},
		{"https://", "", ""},
	}
	for _, tc := range cases {
		host, port := sslSplitTarget(tc.in)
		if host != tc.host || port != tc.port {
			t.Errorf("sslSplitTarget(%q) = (%q, %q)，想要 (%q, %q)", tc.in, host, port, tc.host, tc.port)
		}
	}
}

// TestSSLNormalizeHost 覆盖生成页的主机归一与合法性校验。
func TestSSLNormalizeHost(t *testing.T) {
	cases := []struct {
		in    string
		host  string
		isIP  bool
		valid bool
	}{
		{"example.com", "example.com", false, true},
		{"https://example.com:8443/path", "example.com", false, true},
		{"*.example.com", "*.example.com", false, true},
		{"localhost", "localhost", false, true},
		{"127.0.0.1", "127.0.0.1", true, true},
		{"[::1]:8443", "::1", true, true},
		{"::1", "::1", true, true},
		{"", "", false, false},
		{"bad host!", "", false, false},
		{"*", "", false, false},
		{"a..b", "", false, false},
		{"-a.com", "", false, false},
		{strings.Repeat("a", 64) + ".com", "", false, false},
	}
	for _, tc := range cases {
		host, ip, ok := sslNormalizeHost(tc.in)
		if ok != tc.valid || host != tc.host || (ip != nil) != tc.isIP {
			t.Errorf("sslNormalizeHost(%q) = (%q, %v, %v)，想要 (%q, isIP=%v, %v)", tc.in, host, ip, ok, tc.host, tc.isIP, tc.valid)
		}
	}
}

// TestSSLProbeLocalTLSServer 用本地自签 TLS 服务验证探测：握手、证书链、主机名与信任判定。
func TestSSLProbeLocalTLSServer(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	res, err := probeSSLCert(host, port, 3*time.Second)
	if err != nil {
		t.Fatalf("探测本地 TLS 服务失败: %v", err)
	}
	if len(res.Chain) == 0 {
		t.Fatal("未读到证书链")
	}
	if res.Host != host || res.Port != port || res.RemoteAddr == "" {
		t.Errorf("连接信息不完整: %+v", res)
	}
	if res.TLSVersion == "" || res.Cipher == "" {
		t.Errorf("TLS 信息为空: version=%q cipher=%q", res.TLSVersion, res.Cipher)
	}
	if res.Status != sslCertValid || res.Days <= 0 {
		t.Errorf("自签测试证书应在有效期内: status=%d days=%d", res.Status, res.Days)
	}
	if !res.HostMatch {
		t.Errorf("127.0.0.1 应匹配测试证书的 IP SAN: %s", res.HostErr)
	}
	if res.Verified {
		t.Fatal("自签测试证书不应被判为受系统信任")
	}
	if res.VerifyErr == "" {
		t.Fatal("不受信任时应给出原因")
	}
	leaf := res.Chain[0]
	if leaf.Subject == "" || leaf.Issuer == "" || leaf.SHA256 == "" || leaf.SHA1 == "" {
		t.Errorf("证书明细缺少字段: %+v", leaf)
	}
	if !leaf.IsSelfSigned {
		t.Error("测试证书应判为自签名")
	}
	if leaf.PublicKeyBits == 0 || leaf.SignatureAlgorithm == "" {
		t.Errorf("公钥 / 签名算法为空: %+v", leaf)
	}

	// 连接被拒：返回错误而不是空结果。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedHost, closedPort, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	if _, err := probeSSLCert(closedHost, closedPort, 300*time.Millisecond); err == nil {
		t.Fatal("连接已关闭的端口应报错")
	}
}

// TestSSLCheckStateFlow 覆盖检测页的状态机：输入校验、过期 gen 丢弃、错误与清空。
func TestSSLCheckStateFlow(t *testing.T) {
	f := newTestFeature(t)
	s := &f.sslcheck

	s.host = ""
	f.runSSLCheck()
	if s.err != "请输入域名或 IP" || s.result != nil {
		t.Fatalf("空主机应报错: err=%q", s.err)
	}
	s.host = "example.com:70000"
	f.runSSLCheck()
	if s.err == "" || !strings.Contains(s.err, "端口") {
		t.Fatalf("越界端口应报错: err=%q", s.err)
	}

	s.host = "example.com"
	s.gen = 5
	f.applySSLCheck(4, &sslCheckResult{Host: "stale"}, nil)
	if s.result != nil {
		t.Fatal("旧 gen 的结果应被丢弃")
	}
	s.checking = true
	f.applySSLCheck(5, &sslCheckResult{
		Host: "example.com", Port: "443", Status: sslCertValid, Days: 12, HostMatch: true, Verified: true,
		Chain: []certInfo{{CommonName: "example.com"}},
	}, nil)
	if s.result == nil || s.result.Host != "example.com" || s.checking || s.err != "" {
		t.Fatalf("结果未正确回写: %+v checking=%v err=%q", s.result, s.checking, s.err)
	}
	f.applySSLCheck(5, nil, errors.New("dial tcp: i/o timeout"))
	if s.result != nil || !strings.Contains(s.err, "检测失败") || !strings.Contains(s.err, "i/o timeout") {
		t.Fatalf("失败分支不对: result=%v err=%q", s.result, s.err)
	}
	f.clearSSLCheck()
	if s.host != "" || s.result != nil || s.err != "" || s.checking {
		t.Fatalf("清空不彻底: %+v", s)
	}
}

// TestSSLParseCertificatePEMs 覆盖解析：单张、证书链、跳过非证书块与各类错误。
func TestSSLParseCertificatePEMs(t *testing.T) {
	i18n := mustI18n(t)
	certs, skipped, err := parseCertificatePEMs(sampleCertPEM, i18n)
	if err != nil || len(certs) != 1 || skipped != 0 {
		t.Fatalf("示例证书解析失败: certs=%d skipped=%d err=%v", len(certs), skipped, err)
	}
	c := certs[0]
	if c.CommonName != "example.com" || len(c.Organization) != 1 || c.Organization[0] != "DevBox Demo" {
		t.Errorf("主体字段不对: %+v", c)
	}
	if len(c.DNSNames) != 2 || c.DNSNames[0] != "example.com" || c.DNSNames[1] != "www.example.com" {
		t.Errorf("DNS SAN 不对: %v", c.DNSNames)
	}
	if len(c.EmailAddresses) != 1 || c.EmailAddresses[0] != "admin@example.com" {
		t.Errorf("邮箱 SAN 不对: %v", c.EmailAddresses)
	}
	if len(c.Country) != 1 || c.Country[0] != "CN" || len(c.Province) != 1 || c.Province[0] != "Zhejiang" || len(c.Locality) != 1 || c.Locality[0] != "Hangzhou" {
		t.Errorf("主体地区字段不对: %+v", c)
	}
	if c.Version != 3 || c.SignatureAlgorithm != "SHA256-RSA" || c.PublicKeyAlgorithm != "RSA" || c.PublicKeyBits != 2048 {
		t.Errorf("版本 / 算法字段不对: %+v", c)
	}
	if !c.IsSelfSigned || c.IsCA || len(c.KeyUsage) != 2 || len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != "ServerAuth" {
		t.Errorf("签名 / 用途字段不对: %+v", c)
	}
	if len(strings.Split(c.SHA256, ":")) != 32 || len(strings.Split(c.SHA1, ":")) != 20 {
		t.Errorf("指纹长度不对: sha256=%q sha1=%q", c.SHA256, c.SHA1)
	}
	if c.Serial == "" || c.Serial != strings.ToUpper(c.Serial) {
		t.Errorf("序列号应为大写十六进制: %q", c.Serial)
	}
	// 示例证书的时间固定为 2025-01-01 至 2035-01-01。
	if c.NotBefore.UTC().Format("2006-01-02") != "2025-01-01" || c.NotAfter.UTC().Format("2006-01-02") != "2035-01-01" {
		t.Errorf("示例证书有效期不对: %v - %v", c.NotBefore, c.NotAfter)
	}

	// 两张证书拼成的链。
	certs, _, err = parseCertificatePEMs(sampleCertPEM+sampleCertPEM, i18n)
	if err != nil || len(certs) != 2 {
		t.Fatalf("多证书解析失败: certs=%d err=%v", len(certs), err)
	}

	// 夹杂非证书块：跳过并计数。
	mixed := "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n" + sampleCertPEM
	certs, skipped, err = parseCertificatePEMs(mixed, i18n)
	if err != nil || len(certs) != 1 || skipped != 1 {
		t.Fatalf("跳过非证书块失败: certs=%d skipped=%d err=%v", len(certs), skipped, err)
	}

	if _, _, err = parseCertificatePEMs("   ", i18n); err == nil || err.Error() != "请粘贴 PEM 格式证书" {
		t.Errorf("空输入错误 = %v", err)
	}
	if _, _, err = parseCertificatePEMs("hello world", i18n); err == nil || !strings.Contains(err.Error(), "未找到 PEM 格式的证书") {
		t.Errorf("非 PEM 输入错误 = %v", err)
	}
	badPEM := "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"
	if _, _, err = parseCertificatePEMs(badPEM, i18n); err == nil || !strings.Contains(err.Error(), "第 1 张证书解析失败") {
		t.Errorf("非法 DER 错误 = %v", err)
	}
}

// TestSSLExtractStateFlow 覆盖解析页的状态：示例填入即解析、非法输入报错、清空。
func TestSSLExtractStateFlow(t *testing.T) {
	f := newTestFeature(t)
	s := &f.sslextract
	f.fillSSLExample()
	if !s.parsed || len(s.certs) != 1 || s.err != "" || s.input != sampleCertPEM {
		t.Fatalf("示例解析失败: parsed=%v certs=%d err=%q", s.parsed, len(s.certs), s.err)
	}
	s.input = "not a certificate"
	f.runSSLExtract()
	if s.parsed || s.certs != nil || !strings.Contains(s.err, "未找到 PEM 格式的证书") {
		t.Fatalf("非法输入应报错并清空结果: parsed=%v err=%q", s.parsed, s.err)
	}
	f.clearSSLExtract()
	if s.input != "" || s.parsed || s.certs != nil || s.err != "" {
		t.Fatalf("清空不彻底: %+v", s)
	}
}

// sslGenTestInput 返回一份固定的 RSA 生成输入。
func sslGenTestInput() sslGenInput {
	nb := time.Date(2026, 1, 1, 8, 0, 0, 0, time.Local)
	return sslGenInput{
		Host: "example.com", Algo: sslGenAlgoRSA, RSABits: 2048, Curve: 0, SigAlg: 0, Store: sslGenStorePKCS12,
		Password: "12345678", Alias: "ssl-demo",
		Org: "DevBox", OrgUnit: "Tools", Email: "admin@example.com",
		Country: "CN", Province: "Zhejiang", City: "Hangzhou",
		NotBefore: nb, NotAfter: nb.AddDate(3, 0, 0),
	}
}

// TestSSLGenSelfSignedRSA 覆盖 RSA 自签证书 + PKCS12：字段、签名、密钥匹配与解包往返。
func TestSSLGenSelfSignedRSA(t *testing.T) {
	in := sslGenTestInput()
	out, err := generateSelfSigned(in)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	block, _ := pem.Decode([]byte(out.CertPEM))
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatalf("证书 PEM 不合法: %q", out.CertPEM)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("证书解析失败: %v", err)
	}
	if cert.Subject.CommonName != "example.com" || len(cert.Subject.Organization) != 1 || cert.Subject.Organization[0] != "DevBox" ||
		len(cert.Subject.OrganizationalUnit) != 1 || cert.Subject.OrganizationalUnit[0] != "Tools" ||
		len(cert.Subject.Country) != 1 || cert.Subject.Country[0] != "CN" ||
		len(cert.Subject.Province) != 1 || cert.Subject.Province[0] != "Zhejiang" ||
		len(cert.Subject.Locality) != 1 || cert.Subject.Locality[0] != "Hangzhou" {
		t.Errorf("主体字段不对: %+v", cert.Subject)
	}
	if len(cert.DNSNames) != 1 || cert.DNSNames[0] != "example.com" || len(cert.IPAddresses) != 0 {
		t.Errorf("SAN 不对: dns=%v ip=%v", cert.DNSNames, cert.IPAddresses)
	}
	if len(cert.EmailAddresses) != 1 || cert.EmailAddresses[0] != "admin@example.com" {
		t.Errorf("邮箱 SAN 不对: %v", cert.EmailAddresses)
	}
	if !cert.NotBefore.Equal(in.NotBefore) || !cert.NotAfter.Equal(in.NotAfter) {
		t.Errorf("有效期不对: %v - %v", cert.NotBefore, cert.NotAfter)
	}
	if cert.IsCA || !cert.BasicConstraintsValid {
		t.Errorf("CA 约束不对: isCA=%v basic=%v", cert.IsCA, cert.BasicConstraintsValid)
	}
	wantUsage := x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	if cert.KeyUsage != wantUsage {
		t.Errorf("KeyUsage = %v，想要 %v", cert.KeyUsage, wantUsage)
	}
	if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("ExtKeyUsage = %v", cert.ExtKeyUsage)
	}
	if cert.SignatureAlgorithm != x509.SHA256WithRSA {
		t.Errorf("签名算法 = %v", cert.SignatureAlgorithm)
	}
	if cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
		t.Error("自签名验签失败")
	}
	if info := certToInfo(cert); !info.IsSelfSigned || info.IsCA {
		t.Errorf("自签判定不对: %+v", info)
	}

	keyBlock, _ := pem.Decode([]byte(out.KeyPEM))
	if keyBlock == nil || keyBlock.Type != "PRIVATE KEY" {
		t.Fatalf("私钥应为 PKCS#8 PRIVATE KEY: %v", keyBlock)
	}
	keyAny, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatalf("私钥解析失败: %v", err)
	}
	priv, ok := keyAny.(*rsa.PrivateKey)
	if !ok {
		t.Fatalf("私钥类型 = %T", keyAny)
	}
	if !priv.PublicKey.Equal(cert.PublicKey) {
		t.Error("私钥与证书公钥不匹配")
	}
	pubBlock, _ := pem.Decode([]byte(out.PubPEM))
	if pubBlock == nil || pubBlock.Type != "PUBLIC KEY" {
		t.Fatalf("公钥应为 PUBLIC KEY: %v", pubBlock)
	}
	pubAny, err := x509.ParsePKIXPublicKey(pubBlock.Bytes)
	if err != nil {
		t.Fatalf("公钥解析失败: %v", err)
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok || !pub.Equal(cert.PublicKey) {
		t.Errorf("导出公钥与证书不匹配: %T", pubAny)
	}

	if len(out.PFX) == 0 || out.Alias != "ssl-demo" {
		t.Fatal("PKCS12 容器未生成")
	}
	key2, cert2, caCerts, err := pkcs12.DecodeChain(out.PFX, "12345678")
	if err != nil {
		t.Fatalf("PKCS12 解包失败: %v", err)
	}
	if !bytes.Equal(cert2.Raw, cert.Raw) || len(caCerts) != 0 {
		t.Error("PKCS12 里的证书与原证书不一致")
	}
	if _, ok := key2.(*rsa.PrivateKey); !ok {
		t.Errorf("PKCS12 私钥类型 = %T", key2)
	}
	if _, _, _, err := pkcs12.DecodeChain(out.PFX, "wrong-password"); !errors.Is(err, pkcs12.ErrIncorrectPassword) {
		t.Errorf("错密码应返回 ErrIncorrectPassword，得到 %v", err)
	}
}

// TestSSLGenECDSAIPAndPEMStore 覆盖 ECDSA + IP SAN + PEM 存储（不生成 PKCS12）。
func TestSSLGenECDSAIPAndPEMStore(t *testing.T) {
	in := sslGenTestInput()
	in.Host = "127.0.0.1"
	in.IP = net.ParseIP("127.0.0.1")
	in.Algo = sslGenAlgoECDSA
	in.Curve = 1 // P-384
	in.SigAlg = 2
	in.Store = sslGenStorePEM
	in.Email = ""
	in.Org, in.OrgUnit, in.Province, in.City = "", "", "", ""
	out, err := generateSelfSigned(in)
	if err != nil {
		t.Fatalf("ECDSA 生成失败: %v", err)
	}
	block, _ := pem.Decode([]byte(out.CertPEM))
	if block == nil {
		t.Fatal("证书 PEM 不合法")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if cert.PublicKeyAlgorithm != x509.ECDSA || certPublicKeyBits(cert) != 384 {
		t.Errorf("ECDSA 公钥不对: alg=%v bits=%d", cert.PublicKeyAlgorithm, certPublicKeyBits(cert))
	}
	if cert.SignatureAlgorithm != x509.ECDSAWithSHA512 {
		t.Errorf("签名算法 = %v", cert.SignatureAlgorithm)
	}
	if len(cert.IPAddresses) != 1 || !cert.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("IP SAN 不对: %v", cert.IPAddresses)
	}
	if len(cert.DNSNames) != 0 || len(cert.EmailAddresses) != 0 {
		t.Errorf("不应有 DNS / 邮箱 SAN: %v %v", cert.DNSNames, cert.EmailAddresses)
	}
	if cert.KeyUsage != x509.KeyUsageDigitalSignature {
		t.Errorf("ECDSA KeyUsage = %v", cert.KeyUsage)
	}
	if cert.Subject.CommonName != "127.0.0.1" {
		t.Errorf("CN = %q", cert.Subject.CommonName)
	}
	keyBlock, _ := pem.Decode([]byte(out.KeyPEM))
	keyAny, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	priv, ok := keyAny.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P384() {
		t.Errorf("ECDSA 私钥曲线不对: %T", keyAny)
	}
	if len(out.PFX) != 0 {
		t.Error("PEM 存储不应生成 PKCS12 容器")
	}
}

// TestSSLSigAlgMapping 覆盖算法与签名算法下标到 x509 枚举的映射。
func TestSSLSigAlgMapping(t *testing.T) {
	cases := []struct {
		algo, idx int
		want      x509.SignatureAlgorithm
	}{
		{sslGenAlgoRSA, 0, x509.SHA256WithRSA},
		{sslGenAlgoRSA, 1, x509.SHA384WithRSA},
		{sslGenAlgoRSA, 2, x509.SHA512WithRSA},
		{sslGenAlgoECDSA, 0, x509.ECDSAWithSHA256},
		{sslGenAlgoECDSA, 1, x509.ECDSAWithSHA384},
		{sslGenAlgoECDSA, 2, x509.ECDSAWithSHA512},
	}
	for _, tc := range cases {
		if got := sslSigAlg(tc.algo, tc.idx); got != tc.want {
			t.Errorf("sslSigAlg(%d,%d) = %v，想要 %v", tc.algo, tc.idx, got, tc.want)
		}
	}
	if got := sslCurve(1); got != elliptic.P384() {
		t.Errorf("sslCurve(1) = %v", got)
	}
	if got := sslCurve(9); got != elliptic.P256() {
		t.Errorf("越界曲线下标应回落 P-256")
	}
}

// TestSSLGenInputValidation 覆盖生成页的输入校验、主机归一与越界下标兜底。
func TestSSLGenInputValidation(t *testing.T) {
	f := newTestFeature(t)
	i18n := f.deps.I18n
	s := &f.sslgen
	f.sslGenLoadDefaults()
	if s.notBefore == "" || s.notAfter == "" || s.storePwd != "12345678" || s.alias != "ssl-demo" || s.rsaBits != 2048 {
		t.Fatalf("默认值不完整: %+v", s)
	}

	s.host = ""
	if _, err := s.input(i18n); err == nil || err.Error() != "请输入 IP 或域名" {
		t.Errorf("空主机错误 = %v", err)
	}
	s.host = "bad host!"
	if _, err := s.input(i18n); err == nil || err.Error() != "IP 或域名不合法" {
		t.Errorf("非法主机错误 = %v", err)
	}

	s.host = "https://Example.com:8443/path"
	in, err := s.input(i18n)
	if err != nil || in.Host != "Example.com" || in.IP != nil {
		t.Fatalf("主机归一不对: in=%+v err=%v", in, err)
	}

	s.notBefore = "2026/01/01 00:00:00"
	if _, err := s.input(i18n); err == nil || err.Error() != "时间格式应为 yyyy-MM-dd HH:mm:ss" {
		t.Errorf("时间格式错误 = %v", err)
	}
	s.notBefore = "2026-01-02 00:00:00"
	s.notAfter = "2026-01-01 00:00:00"
	if _, err := s.input(i18n); err == nil || err.Error() != "过期时间必须晚于生效时间" {
		t.Errorf("时间顺序错误 = %v", err)
	}

	s.notAfter = "2027-01-01 00:00:00"
	s.rsaBits, s.algo, s.store, s.sigAlg, s.curve = 1234, 9, 7, 9, 9
	in, err = s.input(i18n)
	if err != nil {
		t.Fatalf("合法输入应通过: %v", err)
	}
	if in.RSABits != 2048 || in.Algo != sslGenAlgoRSA || in.Store != sslGenStorePKCS12 || in.SigAlg != 0 || in.Curve != 0 {
		t.Errorf("越界下标未回落默认: %+v", in)
	}
}

// TestSSLGenStateFlow 覆盖生成页的状态回写：成功后字段齐全、旧 gen 丢弃、校验失败清结果、清空保留参数。
func TestSSLGenStateFlow(t *testing.T) {
	f := newTestFeature(t)
	s := &f.sslgen
	f.sslGenLoadDefaults()
	s.host = "localhost"
	s.notBefore = "2026-01-01 00:00:00"
	s.notAfter = "2027-01-01 00:00:00"
	in, err := s.input(f.deps.I18n)
	if err != nil {
		t.Fatal(err)
	}
	out, err := generateSelfSigned(in)
	if err != nil {
		t.Fatal(err)
	}

	f.applySSLGen(0, out, nil)
	if s.err != "" || s.certPEM == "" || s.keyPEM == "" || s.pubPEM == "" || len(s.pfx) == 0 ||
		s.pfxName != "ssl-demo" || s.generating {
		t.Fatalf("生成结果未正确回写: err=%q cert=%d key=%d pub=%d pfx=%d alias=%q",
			s.err, len(s.certPEM), len(s.keyPEM), len(s.pubPEM), len(s.pfx), s.pfxName)
	}
	// 旧 gen 的结果直接丢弃。
	f.applySSLGen(-1, sslGenOutput{}, errors.New("stale"))
	if s.err != "" || s.certPEM == "" {
		t.Fatalf("过期 gen 的结果应被丢弃: err=%q", s.err)
	}

	// 校验失败：报错并清空上次结果。
	s.host = ""
	f.runSSLGen()
	if s.err != "请输入 IP 或域名" || s.certPEM != "" || s.keyPEM != "" || s.pubPEM != "" || s.pfx != nil || s.pfxName != "" {
		t.Fatalf("校验失败应清空结果: err=%q cert=%q pfx=%d", s.err, s.certPEM, len(s.pfx))
	}

	// 清空：只清主机与结果，参数保留。
	s.host = "localhost"
	f.clearSSLGen()
	if s.host != "" || s.certPEM != "" || len(s.pfx) != 0 || s.err != "" {
		t.Fatalf("清空不彻底: %+v", s)
	}
	if s.alias != "ssl-demo" || s.storePwd != "12345678" || s.rsaBits != 2048 || !s.loaded {
		t.Fatal("清空不应重置参数")
	}
}

// TestSSLGenApplyError 覆盖生成失败时的错误文案与结果清空。
func TestSSLGenApplyError(t *testing.T) {
	f := newTestFeature(t)
	s := &f.sslgen
	s.certPEM, s.keyPEM, s.pubPEM, s.pfx = "c", "k", "p", []byte{1}
	s.generating = true
	f.applySSLGen(0, sslGenOutput{}, errors.New("boom"))
	if s.generating || s.certPEM != "" || s.keyPEM != "" || s.pubPEM != "" || s.pfx != nil {
		t.Fatalf("失败应清空结果并结束生成态: %+v", s)
	}
	if !strings.Contains(s.err, "生成失败") || !strings.Contains(s.err, "boom") {
		t.Errorf("失败文案 = %q", s.err)
	}
}

// TestSSLSearch 确认首页搜索能按名称 / 分组命中 SSL 工具，且 4 个工具都在 SSL 分组。
func TestSSLSearch(t *testing.T) {
	f := newTestFeature(t)
	for _, q := range []string{"ssl", "SSL", "SSL 证书"} {
		f.query = q
		groups, count := f.matchingTools()
		if count != 4 || len(groups[groupSSL]) != 4 {
			t.Errorf("搜索 %q 应命中 4 个 SSL 工具，得到 count=%d ssl组=%d", q, count, len(groups[groupSSL]))
		}
	}
	f.query = "pfx"
	groups, count := f.matchingTools()
	if count != 1 || len(groups[groupSSL]) != 1 || toolCatalog[groups[groupSSL][0]].id != toolPfxToPem {
		t.Errorf("搜索 pfx 应只命中 Pfx To PEM: count=%d", count)
	}
	f.query = "sslgen"
	groups, count = f.matchingTools()
	if count != 1 || toolCatalog[groups[groupSSL][0]].id != toolSSLGen {
		t.Errorf("搜索 sslgen 应只命中 SSL 证书生成: count=%d", count)
	}
}

// TestSSLUI 在无头会话里逐页验证四个 SSL 工具页的交互与结果展示。
func TestSSLUI(t *testing.T) {
	// 1) 解析页：示例 → 明细 → 清空。
	t.Run("extract", func(t *testing.T) {
		f := newTestFeature(t)
		f.active = toolSSLExtract
		s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 840)
		if !s.HasText("SSL 证书解析") || !s.HasText("示例") || !s.HasText("SSL PEM 格式证书") {
			t.Fatal("解析页缺少标题、输入提示或按钮")
		}
		if err := s.ClickLabel("示例"); err != nil {
			t.Fatalf("点击示例失败: %v", err)
		}
		if !f.sslextract.parsed || len(f.sslextract.certs) != 1 {
			t.Fatalf("示例应解析出一张证书: parsed=%v certs=%d err=%q", f.sslextract.parsed, len(f.sslextract.certs), f.sslextract.err)
		}
		if !s.HasText("DevBox Demo") || !s.HasText("SHA-256 指纹") || !s.HasText("共解析到 1 张证书") {
			t.Errorf("解析结果缺少主体 / 指纹 / 数量提示: %q", s.Texts())
		}
		if err := s.ClickLabel("清空"); err != nil {
			t.Fatalf("点击清空失败: %v", err)
		}
		if f.sslextract.parsed || f.sslextract.certs != nil || f.sslextract.input != "" {
			t.Fatalf("清空后仍有结果: %+v", f.sslextract)
		}
	})

	// 2) 检测页：本地自签 TLS 服务 → 后台探测 → 结果展示 → 清空。
	t.Run("check", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer srv.Close()
		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		host, port, err := net.SplitHostPort(u.Host)
		if err != nil {
			t.Fatal(err)
		}
		f := newTestFeature(t)
		f.active = toolSSLCheck
		f.sslcheck.host = net.JoinHostPort(host, port)
		s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 840)
		if !s.HasText("立即检测") || !s.HasText("清空") || !s.HasText("通过 TLS 握手") {
			t.Fatal("检测页缺少提示或按钮")
		}
		if err := s.ClickLabel("立即检测"); err != nil {
			t.Fatalf("点击立即检测失败: %v", err)
		}
		// 探测在后台 goroutine 完成，经 Post 回写；等结果落到状态后再重绘一帧。
		if err := s.WaitFor(func(app.Snapshot) bool { return f.sslcheck.result != nil || f.sslcheck.err != "" }, 5*time.Second); err != nil {
			t.Fatalf("等待检测结果超时: %v", err)
		}
		if err := s.Frame(); err != nil {
			t.Fatalf("重绘检测结果失败: %v", err)
		}
		res := f.sslcheck.result
		if res == nil || res.Verified || !res.HostMatch || res.Status != sslCertValid {
			t.Fatalf("自签本地服务的检测结果不对: %+v (err=%q)", res, f.sslcheck.err)
		}
		if !s.HasText("证书异常") || !s.HasText("不受信任") || !s.HasText("证书 #1") || !s.HasText("证书链（1 张）") {
			t.Errorf("检测结果缺少状态 / 信任判定 / 证书明细: %q", s.Texts())
		}
		if err := s.ClickLabel("清空"); err != nil {
			t.Fatalf("点击清空失败: %v", err)
		}
		if f.sslcheck.result != nil || f.sslcheck.host != "" || f.sslcheck.err != "" {
			t.Fatalf("清空后仍有残留: %+v", f.sslcheck)
		}
	})

	// 3) Pfx To PEM：先造 PFX 文件，再在页面上点「立即转换」。
	t.Run("pfxtopem", func(t *testing.T) {
		in := sslGenTestInput()
		out, err := generateSelfSigned(in)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "demo.pfx")
		if err := os.WriteFile(path, out.PFX, 0o600); err != nil {
			t.Fatal(err)
		}

		f := newTestFeature(t)
		f.active = toolPfxToPem
		f.pfx.path = path
		f.pfx.password = "12345678"
		s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 840)
		if !s.HasText("Pfx 密码") || !s.HasText("立即转换") || !s.HasText("选择文件") {
			t.Fatal("Pfx 页缺少标签或按钮")
		}
		if err := s.ClickLabel("立即转换"); err != nil {
			t.Fatalf("点击立即转换失败: %v", err)
		}
		if f.pfx.err != "" || f.pfx.certPEM == "" || f.pfx.keyPEM == "" || f.pfx.pubPEM == "" {
			t.Fatalf("转换失败: err=%q cert=%d key=%d pub=%d", f.pfx.err, len(f.pfx.certPEM), len(f.pfx.keyPEM), len(f.pfx.pubPEM))
		}
		if err := s.Expect("text", "证书 (PEM)", "within", "1500"); err != nil {
			t.Fatalf("转换结果未展示: %v", err)
		}
		if !s.HasText("私钥 (PEM)") || !s.HasText("公钥 (PEM)") {
			t.Error("缺少私钥 / 公钥输出标签")
		}
		// 错误密码：重新填入后再次点转换，输出清空并提示密码错误。
		f.pfx.password = "wrong-password"
		if err := s.ClickLabel("立即转换"); err != nil {
			t.Fatalf("再次点击立即转换失败: %v", err)
		}
		if !strings.Contains(f.pfx.err, "密码错误") || f.pfx.certPEM != "" {
			t.Fatalf("错密码应报错并清空输出: err=%q cert=%q", f.pfx.err, f.pfx.certPEM)
		}
	})

	// 4) 生成页：默认参数、点击生成（RSA 2048 后台）、结果与 PKCS12 提示。
	t.Run("gen", func(t *testing.T) {
		f := newTestFeature(t)
		f.active = toolSSLGen
		f.sslgen.host = "localhost"
		s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 900)
		if !s.HasText("SSL 证书参数") || !s.HasText("签名算法") || !s.HasText("存储类型") || !s.HasText("别名") || !s.HasText("生效时间") {
			t.Fatal("生成页缺少参数标签")
		}
		if f.sslgen.notBefore == "" || f.sslgen.notAfter == "" {
			t.Fatal("默认生效 / 过期时间未填")
		}
		if err := s.ClickLabel("生成 SSL 证书"); err != nil {
			t.Fatalf("点击生成 SSL 证书失败: %v", err)
		}
		if err := s.WaitFor(func(app.Snapshot) bool { return !f.sslgen.generating && (f.sslgen.certPEM != "" || f.sslgen.err != "") }, 10*time.Second); err != nil {
			t.Fatalf("等待生成结果超时: %v", err)
		}
		if err := s.Frame(); err != nil {
			t.Fatalf("重绘生成结果失败: %v", err)
		}
		if f.sslgen.err != "" || f.sslgen.certPEM == "" || f.sslgen.keyPEM == "" || f.sslgen.pubPEM == "" || len(f.sslgen.pfx) == 0 {
			t.Fatalf("生成结果不完整: err=%q", f.sslgen.err)
		}
		if !s.HasText("已生成 PKCS12 容器") || !s.HasText("保存 .pfx") || !s.HasText("证书 (PEM)") {
			t.Errorf("生成结果缺少容器提示 / 保存按钮 / PEM 输出: %q", s.Texts())
		}
	})
}
