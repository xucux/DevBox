package tools

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"software.sslmate.com/src/go-pkcs12"
)

// pfxTestFixture 生成一份 PKCS12 数据及其证书 / 私钥，供转换测试复用。
func pfxTestFixture(t *testing.T) (pfxData []byte, certPEM, keyPEM string) {
	t.Helper()
	in := sslGenTestInput()
	out, err := generateSelfSigned(in)
	if err != nil {
		t.Fatalf("生成测试证书失败: %v", err)
	}
	return out.PFX, out.CertPEM, out.KeyPEM
}

// TestConvertPFX 覆盖 PKCS#12 解包：证书 / 私钥 / 公钥三段 PEM、链上的 CA 与密钥匹配。
func TestConvertPFX(t *testing.T) {
	i18n := mustI18n(t)
	pfxData, certPEM, _ := pfxTestFixture(t)

	res, err := convertPFX(pfxData, "12345678", i18n)
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	if res.certCount != 1 || !strings.Contains(res.certPEM, "BEGIN CERTIFICATE") {
		t.Errorf("证书输出不对: count=%d", res.certCount)
	}
	if !strings.Contains(res.keyPEM, "BEGIN PRIVATE KEY") || !strings.Contains(res.pubPEM, "BEGIN PUBLIC KEY") {
		t.Errorf("私钥 / 公钥 PEM 头不对:\n%s\n%s", res.keyPEM, res.pubPEM)
	}

	// 证书与输入一致。
	if res.certPEM != certPEM {
		t.Errorf("证书 PEM 与原始证书不一致")
	}
	gotBlock, _ := pem.Decode([]byte(res.certPEM))
	cert, err := x509.ParseCertificate(gotBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	keyBlock, _ := pem.Decode([]byte(res.keyPEM))
	keyAny, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	priv, ok := keyAny.(*rsa.PrivateKey)
	if !ok || !priv.PublicKey.Equal(cert.PublicKey) {
		t.Errorf("解出的私钥与证书公钥不匹配: %T", keyAny)
	}
	pubBlock, _ := pem.Decode([]byte(res.pubPEM))
	pubAny, err := x509.ParsePKIXPublicKey(pubBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok || !pub.Equal(cert.PublicKey) {
		t.Errorf("解出的公钥与证书不匹配: %T", pubAny)
	}
}

// TestConvertPFXWithCAChain 覆盖携带 CA 证书的 PFX：证书输出按链拼接、计数含 CA。
func TestConvertPFXWithCAChain(t *testing.T) {
	i18n := mustI18n(t)
	in := sslGenTestInput()
	in.Store = sslGenStorePEM
	out, err := generateSelfSigned(in)
	if err != nil {
		t.Fatal(err)
	}
	certBlock, _ := pem.Decode([]byte(out.CertPEM))
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	keyBlock, _ := pem.Decode([]byte(out.KeyPEM))
	keyAny, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	priv, ok := keyAny.(*rsa.PrivateKey)
	if !ok {
		t.Fatalf("私钥类型 = %T", keyAny)
	}
	pfx, err := pkcs12.Modern.Encode(priv, cert, []*x509.Certificate{cert}, "pw")
	if err != nil {
		t.Fatalf("打包 PKCS12 失败: %v", err)
	}
	res, err := convertPFX(pfx, "pw", i18n)
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	if res.certCount != 2 || strings.Count(res.certPEM, "BEGIN CERTIFICATE") != 2 {
		t.Errorf("带 CA 的 PFX 应输出两张证书: count=%d\n%s", res.certCount, res.certPEM)
	}
}

// TestConvertPFXErrors 覆盖错密码与非法数据。
func TestConvertPFXErrors(t *testing.T) {
	i18n := mustI18n(t)
	pfxData, _, _ := pfxTestFixture(t)
	if _, err := convertPFX(pfxData, "bad-password", i18n); err == nil || err.Error() != "解析 PFX 失败：密码错误" {
		t.Errorf("错密码错误 = %v", err)
	}
	if _, err := convertPFX([]byte("not a pfx"), "x", i18n); err == nil || !strings.HasPrefix(err.Error(), "解析 PFX 失败：") {
		t.Errorf("非法数据错误 = %v", err)
	}
}

// TestPfxToPemStateFlow 覆盖页面状态：文件 / 密码校验、成功输出、错密码清空输出与清空。
func TestPfxToPemStateFlow(t *testing.T) {
	f := newTestFeature(t)
	s := &f.pfx

	f.runPfxToPem()
	if s.err != "请选择 PFX/P12 文件" {
		t.Fatalf("未选文件应报错: %q", s.err)
	}
	s.path = filepath.Join(t.TempDir(), "missing.pfx")
	f.runPfxToPem()
	if !strings.Contains(s.err, "读取文件失败") {
		t.Fatalf("文件不存在应报读取失败: %q", s.err)
	}

	pfxData, _, _ := pfxTestFixture(t)
	path := filepath.Join(t.TempDir(), "demo.pfx")
	if err := os.WriteFile(path, pfxData, 0o600); err != nil {
		t.Fatal(err)
	}
	s.path, s.password = path, "12345678"
	f.runPfxToPem()
	if s.err != "" || s.certPEM == "" || s.keyPEM == "" || s.pubPEM == "" {
		t.Fatalf("转换失败: err=%q", s.err)
	}

	// 错密码：报错并清空上次输出。
	s.password = "wrong"
	f.runPfxToPem()
	if !strings.Contains(s.err, "密码错误") || s.certPEM != "" || s.keyPEM != "" || s.pubPEM != "" {
		t.Fatalf("错密码应报错并清空输出: err=%q cert=%d", s.err, len(s.certPEM))
	}

	f.clearPfxToPem()
	if s.path != "" || s.password != "" || s.certPEM != "" || s.err != "" {
		t.Fatalf("清空不彻底: %+v", s)
	}
}
