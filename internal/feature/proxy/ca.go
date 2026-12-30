package proxy

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 根证书与叶子证书的参数（计划 §4.2 证书）。
const (
	caValidDays    = 3650 // 根证书 10 年
	leafValidDays  = 365  // 叶子证书 1 年
	leafCacheMax   = 256  // 叶子证书缓存条数（按域名）
	leafClockSkew  = 24 * time.Hour
	caCertFileName = "devbox-ca.crt"
	caKeyFileName  = "devbox-ca.key"
	caMetaFileName = "ca.json"
)

// caMeta 是根证书的元信息（给界面展示创建时间与指纹）。
type caMeta struct {
	Created time.Time `json:"created"`
	Subject string    `json:"subject"`
	SHA1    string    `json:"sha1"`
	SHA256  string    `json:"sha256"`
}

// CA 是抓包代理的私有根证书：持久化在数据目录，按目标域名签发叶子证书并缓存。
//
// 私钥只留在本机数据目录（0600）且不导出、不上传；删除目录里的 ca/ 即可作废重来。
type CA struct {
	dir string

	cert *x509.Certificate
	key  *rsa.PrivateKey
	der  []byte
	pem  []byte
	meta caMeta

	mu    sync.Mutex
	leaf  map[string]*leafCert
	order []string
}

type leafCert struct {
	cert tls.Certificate
	exp  time.Time
}

// LoadOrCreateCA 加载已有根证书；文件缺失或损坏时重新生成并覆盖。
func LoadOrCreateCA(dir string) (*CA, error) {
	ca := &CA{dir: dir, leaf: map[string]*leafCert{}}
	if err := ca.load(); err == nil {
		return ca, nil
	}
	if err := ca.generate(); err != nil {
		return nil, err
	}
	return ca, nil
}

// load 读取 devbox-ca.crt / devbox-ca.key 并校验二者匹配。
func (c *CA) load() error {
	certPEM, err := os.ReadFile(filepath.Join(c.dir, caCertFileName))
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(filepath.Join(c.dir, caKeyFileName))
	if err != nil {
		return err
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return errors.New("根证书文件格式不对")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil {
		return errors.New("根证书私钥格式不对")
	}
	key, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		return err
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return errors.New("根证书私钥类型不支持")
	}
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok || pub.N.Cmp(rsaKey.PublicKey.N) != 0 || pub.E != rsaKey.PublicKey.E {
		return errors.New("根证书与私钥不匹配")
	}
	if !cert.IsCA || time.Now().After(cert.NotAfter) {
		return errors.New("根证书不是有效的 CA 或已过期")
	}
	c.adopt(cert, rsaKey, certPEM, block.Bytes)
	c.readOrWriteMeta()
	return nil
}

// adopt 把加载/生成的证书与私钥放进内存字段。
func (c *CA) adopt(cert *x509.Certificate, key *rsa.PrivateKey, certPEM, der []byte) {
	c.cert = cert
	c.key = key
	c.pem = certPEM
	c.der = der
	sum1 := sha1.Sum(der)
	sum256 := sha256.Sum256(der)
	c.meta = caMeta{
		Created: cert.NotBefore.Add(leafClockSkew),
		Subject: cert.Subject.String(),
		SHA1:    strings.ToUpper(hex.EncodeToString(sum1[:])),
		SHA256:  strings.ToUpper(hex.EncodeToString(sum256[:])),
	}
}

// readOrWriteMeta 尽量读取 ca.json（保留首次创建时间）；缺失或不一致时按证书重写。
func (c *CA) readOrWriteMeta() {
	path := filepath.Join(c.dir, caMetaFileName)
	if raw, err := os.ReadFile(path); err == nil {
		var m caMeta
		if json.Unmarshal(raw, &m) == nil && m.SHA256 == c.meta.SHA256 {
			if !m.Created.IsZero() {
				c.meta.Created = m.Created
			}
			return
		}
	}
	_ = c.writeMeta()
}

func (c *CA) writeMeta() error {
	raw, err := json.MarshalIndent(c.meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.dir, caMetaFileName), append(raw, '\n'), 0o644)
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, err
	}
	if n.Sign() == 0 {
		return big.NewInt(1), nil
	}
	return n, nil
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "00000000"
	}
	return strings.ToUpper(hex.EncodeToString(buf))
}

// generate 生成新的 RSA 2048 根证书并落盘。
func (c *CA) generate() error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return fmt.Errorf("创建证书目录失败: %w", err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return fmt.Errorf("生成根证书密钥失败: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "DevBox Capture CA " + randomHex(4),
			Organization: []string{"DevBox"},
		},
		NotBefore:             now.Add(-leafClockSkew),
		NotAfter:              now.AddDate(0, 0, caValidDays),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return fmt.Errorf("签发根证书失败: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(filepath.Join(c.dir, caCertFileName), certPEM, 0o644); err != nil {
		return fmt.Errorf("写入根证书失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(c.dir, caKeyFileName), keyPEM, 0o600); err != nil {
		return fmt.Errorf("写入根证书私钥失败: %w", err)
	}
	c.adopt(cert, key, certPEM, der)
	c.meta.Created = now
	return c.writeMeta()
}

// normalizeCertHost 归一化签发目标主机名：去空白、小写、去端口与方括号。
func normalizeCertHost(host string) string {
	h, _, _ := splitHostPortStrict(strings.TrimSpace(host))
	h = strings.Trim(strings.ToLower(h), "[]")
	return h
}

// Issue 返回 host 对应的叶子证书（tls.Server 用），按域名缓存、并发安全。
func (c *CA) Issue(host string) (tls.Certificate, error) {
	host = normalizeCertHost(host)
	if host == "" {
		return tls.Certificate{}, errors.New("空主机名")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if lc, ok := c.leaf[host]; ok && time.Now().Add(time.Hour).Before(lc.exp) {
		return lc.cert, nil
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("生成叶子证书密钥失败: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	cn := host
	if len([]rune(cn)) > 64 {
		cn = string([]rune(cn)[:64])
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             now.Add(-leafClockSkew),
		NotAfter:              now.AddDate(0, 0, leafValidDays),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("签发叶子证书失败: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	for len(c.order) >= leafCacheMax {
		delete(c.leaf, c.order[0])
		c.order = c.order[1:]
	}
	c.leaf[host] = &leafCert{cert: tlsCert, exp: tmpl.NotAfter}
	c.order = append(c.order, host)
	return tlsCert, nil
}

// RootPEM 返回根证书的 PEM（下载页与导出用）。
func (c *CA) RootPEM() []byte { return append([]byte(nil), c.pem...) }

// RootDER 返回根证书的 DER（Windows 根存储/双击安装友好）。
func (c *CA) RootDER() []byte { return append([]byte(nil), c.der...) }

// ThumbSHA1 返回大写无分隔的 SHA-1 指纹（Windows 证书存储与 certutil 用）。
func (c *CA) ThumbSHA1() string { return c.meta.SHA1 }

// ThumbSHA256 返回大写无分隔的 SHA-256 指纹（界面展示）。
func (c *CA) ThumbSHA256() string { return c.meta.SHA256 }

// Subject 返回根证书主题（CN+O）。
func (c *CA) Subject() string { return c.meta.Subject }

// Created 返回根证书创建时间。
func (c *CA) Created() time.Time { return c.meta.Created }

// NotAfter 返回根证书到期时间。
func (c *CA) NotAfter() time.Time { return c.cert.NotAfter }

// CertPath 返回根证书 PEM 文件路径（导出/安装都指向它）。
func (c *CA) CertPath() string { return filepath.Join(c.dir, caCertFileName) }
