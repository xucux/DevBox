package proxy

import (
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCALoadOrCreatePersistsAndIssuesLeaves(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ca")
	ca, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ca.Subject(), "CN=DevBox Capture CA") {
		t.Fatalf("根证书主题不对: %q", ca.Subject())
	}
	if len(ca.ThumbSHA1()) != 40 || len(ca.ThumbSHA256()) != 64 {
		t.Fatalf("指纹长度不对: sha1=%d sha256=%d", len(ca.ThumbSHA1()), len(ca.ThumbSHA256()))
	}
	if ca.Created().IsZero() {
		t.Fatal("创建时间不应为零值")
	}
	// 重新加载：同一张证书（持久化可用）。
	ca2, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ca2.ThumbSHA1() != ca.ThumbSHA1() {
		t.Fatalf("重启后根证书变了: %s vs %s", ca2.ThumbSHA1(), ca.ThumbSHA1())
	}
	// 私钥文件权限：非 Windows 下必须是 0600。
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, caKeyFileName))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("根证书私钥权限过宽: %v", info.Mode().Perm())
		}
	}

	// 根证书本身是 CA，有效期约 10 年。
	block, _ := pem.Decode(ca.RootPEM())
	if block == nil {
		t.Fatal("根证书 PEM 解码失败")
	}
	root, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !root.IsCA || !root.BasicConstraintsValid {
		t.Fatal("根证书缺少 CA 基本约束")
	}
	if got := root.NotAfter.Sub(root.NotBefore); got.Hours() < 24*365*9 {
		t.Fatalf("根证书有效期太短: %v", got)
	}

	// 叶子证书：域名 SAN、由根证书签发、可用根证书验证通过。
	leaf, err := ca.Issue("api.example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	leafCert, err := x509.ParseCertificate(leaf.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(leafCert.DNSNames) != 1 || leafCert.DNSNames[0] != "api.example.com" {
		t.Fatalf("叶子证书 DNSNames = %v", leafCert.DNSNames)
	}
	if leafCert.Subject.CommonName != "api.example.com" {
		t.Fatalf("叶子证书 CN = %q", leafCert.Subject.CommonName)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	if _, err := leafCert.Verify(x509.VerifyOptions{Roots: roots, DNSName: "api.example.com"}); err != nil {
		t.Fatalf("叶子证书链校验失败: %v", err)
	}

	// 同一域名（大小写/端口不同）命中缓存：是同一张证书。
	leafAgain, err := ca.Issue("API.EXAMPLE.COM")
	if err != nil {
		t.Fatal(err)
	}
	againCert, _ := x509.ParseCertificate(leafAgain.Certificate[0])
	if againCert.SerialNumber.Cmp(leafCert.SerialNumber) != 0 {
		t.Fatal("同一域名应命中叶子证书缓存")
	}

	// IP 目标进 IPAddresses，可用 IP 验证。
	ipLeaf, err := ca.Issue("127.0.0.1:8443")
	if err != nil {
		t.Fatal(err)
	}
	ipCert, _ := x509.ParseCertificate(ipLeaf.Certificate[0])
	if len(ipCert.IPAddresses) != 1 || !ipCert.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Fatalf("IP 叶子证书 IPAddresses = %v", ipCert.IPAddresses)
	}
	if _, err := ipCert.Verify(x509.VerifyOptions{Roots: roots, DNSName: "127.0.0.1"}); err != nil {
		t.Fatalf("IP 叶子证书校验失败: %v", err)
	}

	// 损坏文件：重新生成而不是报错锁死。
	if err := os.WriteFile(filepath.Join(dir, caCertFileName), []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	ca3, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatalf("损坏后应重新生成: %v", err)
	}
	if ca3.ThumbSHA1() == ca.ThumbSHA1() {
		t.Fatal("损坏文件后应生成新的根证书")
	}
	// 新 CA 的叶子仍能用自己的根验证。
	roots3 := x509.NewCertPool()
	b3, _ := pem.Decode(ca3.RootPEM())
	root3, _ := x509.ParseCertificate(b3.Bytes)
	roots3.AddCert(root3)
	leaf3, err := ca3.Issue("a.example.com")
	if err != nil {
		t.Fatal(err)
	}
	c3, _ := x509.ParseCertificate(leaf3.Certificate[0])
	if _, err := c3.Verify(x509.VerifyOptions{Roots: roots3, DNSName: "a.example.com"}); err != nil {
		t.Fatalf("新根证书签发的叶子校验失败: %v", err)
	}
}
