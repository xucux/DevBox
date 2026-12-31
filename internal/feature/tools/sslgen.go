package tools

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
	"software.sslmate.com/src/go-pkcs12"

	"github.com/xucux/devbox/internal/kit"
)

// 生成算法与存储类型（下拉选项下标即这些常量）。
const (
	sslGenAlgoRSA = iota
	sslGenAlgoECDSA
)

const (
	sslGenStorePKCS12 = iota
	sslGenStorePEM
)

// sslGenTimeLayout 是生效 / 过期时间输入框的格式。
const sslGenTimeLayout = "2006-01-02 15:04:05"

var (
	sslRSABitsOptions = []int{2048, 3072, 4096}
	sslCurveLabels    = []string{"P-256", "P-384", "P-521"}
	sslSigLabelsRSA   = []string{"SHA256WithRSA", "SHA384WithRSA", "SHA512WithRSA"}
	sslSigLabelsECDSA = []string{"ECDSA-SHA256", "ECDSA-SHA384", "ECDSA-SHA512"}
)

// sslGenState 是「SSL 证书生成」的状态。字段只在窗口线程读写。
type sslGenState struct {
	host string

	algo    int // sslGenAlgoRSA / sslGenAlgoECDSA
	rsaBits int // RSA 密钥长度：2048 / 3072 / 4096
	curve   int // ECDSA 曲线下标：0 P-256 / 1 P-384 / 2 P-521
	sigAlg  int // 签名算法在对应列表里的下标
	store   int // sslGenStorePKCS12 / sslGenStorePEM

	storePwd string
	alias    string

	org      string
	orgUnit  string
	email    string
	country  string
	province string
	city     string

	notBefore string
	notAfter  string
	loaded    bool // 默认时间只在首次打开页面时填一次

	generating bool
	gen        int // 每次开跑自增，丢掉上一轮的迟到结果
	err        string

	certPEM string
	keyPEM  string
	pubPEM  string
	pfx     []byte
	pfxName string // 生成时的别名快照（用于提示与保存文件名）
}

// sslGenInput 是一次生成的全部输入（已通过校验与归一）。
type sslGenInput struct {
	Host string // 归一后的主机（域名或 IP 字面量）
	IP   net.IP // 域名时为 nil

	Algo    int
	RSABits int
	Curve   int
	SigAlg  int
	Store   int

	Password string
	Alias    string

	Org      string
	OrgUnit  string
	Email    string
	Country  string
	Province string
	City     string

	NotBefore time.Time
	NotAfter  time.Time
}

// sslGenOutput 是一次生成的输出。
type sslGenOutput struct {
	CertPEM string
	KeyPEM  string
	PubPEM  string
	PFX     []byte // 仅 PKCS12 存储类型
	Alias   string
}

// sslGenLoadDefaults 在首次打开页面时填默认时间（当前时刻与 +3 年）及基础默认值。
func (f *Feature) sslGenLoadDefaults() {
	s := &f.sslgen
	if s.loaded {
		return
	}
	s.loaded = true
	now := time.Now()
	if strings.TrimSpace(s.notBefore) == "" {
		s.notBefore = now.Format(sslGenTimeLayout)
	}
	if strings.TrimSpace(s.notAfter) == "" {
		s.notAfter = now.AddDate(3, 0, 0).Format(sslGenTimeLayout)
	}
	if s.rsaBits == 0 {
		s.rsaBits = 2048
	}
	if s.storePwd == "" {
		s.storePwd = "12345678"
	}
	if s.alias == "" {
		s.alias = "ssl-demo"
	}
	if s.country == "" {
		s.country = "CN"
	}
}

// sslSigAlg 把「算法 + 签名算法下标」映射为 x509 签名算法。
func sslSigAlg(algo, idx int) x509.SignatureAlgorithm {
	if algo == sslGenAlgoECDSA {
		switch idx {
		case 1:
			return x509.ECDSAWithSHA384
		case 2:
			return x509.ECDSAWithSHA512
		default:
			return x509.ECDSAWithSHA256
		}
	}
	switch idx {
	case 1:
		return x509.SHA384WithRSA
	case 2:
		return x509.SHA512WithRSA
	default:
		return x509.SHA256WithRSA
	}
}

// sslCurve 把曲线下标映射为椭圆曲线。
func sslCurve(idx int) elliptic.Curve {
	switch idx {
	case 1:
		return elliptic.P384()
	case 2:
		return elliptic.P521()
	default:
		return elliptic.P256()
	}
}

// input 从当前状态构造生成输入并做本地化校验。
func (s *sslGenState) input(i18n *kit.I18n) (sslGenInput, error) {
	raw := strings.TrimSpace(s.host)
	if raw == "" {
		return sslGenInput{}, errors.New(i18n.T("tools.sslgen.needHost"))
	}
	host, ip, ok := sslNormalizeHost(raw)
	if !ok {
		return sslGenInput{}, errors.New(i18n.T("tools.sslgen.badHost"))
	}
	nb, err := time.ParseInLocation(sslGenTimeLayout, strings.TrimSpace(s.notBefore), time.Local)
	if err != nil {
		return sslGenInput{}, errors.New(i18n.T("tools.sslgen.badTime"))
	}
	na, err := time.ParseInLocation(sslGenTimeLayout, strings.TrimSpace(s.notAfter), time.Local)
	if err != nil {
		return sslGenInput{}, errors.New(i18n.T("tools.sslgen.badTime"))
	}
	if !na.After(nb) {
		return sslGenInput{}, errors.New(i18n.T("tools.sslgen.timeOrder"))
	}
	in := sslGenInput{
		Host: host, IP: ip,
		Algo: s.algo, RSABits: s.rsaBits, Curve: s.curve, SigAlg: s.sigAlg, Store: s.store,
		Password: s.storePwd, Alias: strings.TrimSpace(s.alias),
		Org: strings.TrimSpace(s.org), OrgUnit: strings.TrimSpace(s.orgUnit), Email: strings.TrimSpace(s.email),
		Country: strings.TrimSpace(s.country), Province: strings.TrimSpace(s.province), City: strings.TrimSpace(s.city),
		NotBefore: nb, NotAfter: na,
	}
	// 兜底：界面外构造的状态可能带越界下标，回落到默认项。
	if in.Algo != sslGenAlgoRSA && in.Algo != sslGenAlgoECDSA {
		in.Algo = sslGenAlgoRSA
	}
	if in.RSABits != 2048 && in.RSABits != 3072 && in.RSABits != 4096 {
		in.RSABits = 2048
	}
	if in.Curve < 0 || in.Curve > 2 {
		in.Curve = 0
	}
	if in.SigAlg < 0 || in.SigAlg > 2 {
		in.SigAlg = 0
	}
	if in.Store != sslGenStorePKCS12 && in.Store != sslGenStorePEM {
		in.Store = sslGenStorePKCS12
	}
	return in, nil
}

// sslNonEmpty 把可选文本包成单元素切片；空串返回 nil。
func sslNonEmpty(v string) []string {
	if v == "" {
		return nil
	}
	return []string{v}
}

// sslRandomSerial 生成 127 位正随机序列号。
func sslRandomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 127)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, err
	}
	if n.Sign() == 0 {
		n = big.NewInt(1)
	}
	return n, nil
}

// generateSelfSigned 生成自签名证书与密钥对；存储类型为 PKCS12 时额外打包 .pfx。
func generateSelfSigned(in sslGenInput) (sslGenOutput, error) {
	var (
		priv crypto.Signer
		pub  crypto.PublicKey
	)
	switch in.Algo {
	case sslGenAlgoECDSA:
		key, err := ecdsa.GenerateKey(sslCurve(in.Curve), rand.Reader)
		if err != nil {
			return sslGenOutput{}, err
		}
		priv, pub = key, &key.PublicKey
	default:
		bits := in.RSABits
		if bits == 0 {
			bits = 2048
		}
		key, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			return sslGenOutput{}, err
		}
		priv, pub = key, &key.PublicKey
	}

	serial, err := sslRandomSerial()
	if err != nil {
		return sslGenOutput{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:         in.Host,
			Organization:       sslNonEmpty(in.Org),
			OrganizationalUnit: sslNonEmpty(in.OrgUnit),
			Locality:           sslNonEmpty(in.City),
			Province:           sslNonEmpty(in.Province),
			Country:            sslNonEmpty(in.Country),
		},
		NotBefore:             in.NotBefore,
		NotAfter:              in.NotAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		SignatureAlgorithm:    sslSigAlg(in.Algo, in.SigAlg),
	}
	if in.Algo == sslGenAlgoRSA {
		tmpl.KeyUsage |= x509.KeyUsageKeyEncipherment
	}
	if in.IP != nil {
		tmpl.IPAddresses = []net.IP{in.IP}
	} else {
		tmpl.DNSNames = []string{in.Host}
	}
	if in.Email != "" {
		tmpl.EmailAddresses = []string{in.Email}
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return sslGenOutput{}, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return sslGenOutput{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return sslGenOutput{}, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return sslGenOutput{}, err
	}
	out := sslGenOutput{
		CertPEM: sslEncodePEM("CERTIFICATE", der),
		KeyPEM:  sslEncodePEM("PRIVATE KEY", keyDER),
		PubPEM:  sslEncodePEM("PUBLIC KEY", pubDER),
		Alias:   in.Alias,
	}
	if in.Store == sslGenStorePKCS12 {
		pfx, err := pkcs12.Modern.Encode(priv, cert, nil, in.Password)
		if err != nil {
			return sslGenOutput{}, err
		}
		out.PFX = pfx
	}
	return out, nil
}

// runSSLGen 校验输入并在后台生成密钥 / 证书；结果经 applySSLGen 回写窗口线程。
func (f *Feature) runSSLGen() {
	i18n := f.deps.I18n
	s := &f.sslgen
	if s.generating {
		return
	}
	in, err := s.input(i18n)
	if err != nil {
		s.err = err.Error()
		s.certPEM, s.keyPEM, s.pubPEM = "", "", ""
		s.pfx, s.pfxName = nil, ""
		f.invalidate()
		return
	}
	s.gen++
	gen := s.gen
	s.generating = true
	s.err = ""
	f.invalidate()

	go func() {
		out, gerr := generateSelfSigned(in)
		f.post(func() { f.applySSLGen(gen, out, gerr) })
	}()
}

// applySSLGen 把一轮生成结果写回状态；不是最新一轮（gen 不符）的结果直接丢弃。
func (f *Feature) applySSLGen(gen int, out sslGenOutput, err error) {
	s := &f.sslgen
	if gen != s.gen {
		return
	}
	s.generating = false
	if err != nil {
		s.certPEM, s.keyPEM, s.pubPEM = "", "", ""
		s.pfx, s.pfxName = nil, ""
		s.err = f.deps.I18n.Tf("tools.sslgen.failed", "err", err.Error())
		f.invalidate()
		return
	}
	s.certPEM, s.keyPEM, s.pubPEM = out.CertPEM, out.KeyPEM, out.PubPEM
	s.pfx, s.pfxName = out.PFX, out.Alias
	s.err = ""
	f.toaster.Show(f.deps.I18n.T("tools.sslgen.generated"), "", ui.ToastSuccess)
	f.invalidate()
}

// clearSSLGen 清空主机与生成结果，保留参数（参数是用户的常用配置）。
func (f *Feature) clearSSLGen() {
	s := &f.sslgen
	s.gen++
	s.host = ""
	s.generating = false
	s.certPEM, s.keyPEM, s.pubPEM = "", "", ""
	s.pfx, s.pfxName = nil, ""
	s.err = ""
	f.invalidate()
}

// sslSafeFileName 把别名清洗成可用作文件名的片段。
func sslSafeFileName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// saveSSLPFX 打开保存对话框把 PKCS12 容器写盘（二进制不能复制，只能保存）。
func (f *Feature) saveSSLPFX() {
	i18n := f.deps.I18n
	s := &f.sslgen
	if len(s.pfx) == 0 {
		return
	}
	data := append([]byte(nil), s.pfx...)
	name := sslSafeFileName(s.pfxName)
	if name == "" {
		name = sslSafeFileName(s.host)
	}
	if name == "" {
		name = "cert"
	}
	kit.OpenSavePicker(kit.SaveFilePickerOptions{
		Title:            i18n.T("tools.sslgen.pfxSave"),
		SuggestedName:    name + ".pfx",
		DefaultExtension: "pfx",
		OnSave: func(path string) {
			err := os.WriteFile(path, data, 0o600)
			f.post(func() {
				if err != nil {
					s.err = i18n.Tf("tools.sslgen.pfxSaveFailed", "err", err.Error())
				} else {
					s.err = ""
					f.toaster.Show(i18n.Tf("tools.sslgen.pfxSaved", "path", path), "", ui.ToastSuccess)
				}
				f.invalidate()
			})
		},
	})
}

// sslGenField 是参数卡片里的「上标签 + 下控件」等宽字段单元。
func sslGenField(c ui.C, label string, control func()) {
	ui.Column(c).Grow(1).Gap(4).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		control()
	})
}

// sslGenView 是「SSL 证书生成」页：主机输入 + 参数卡片 + 操作按钮 + 结果。
func (f *Feature) sslGenView(c ui.C) {
	i18n := f.deps.I18n
	s := &f.sslgen
	f.sslGenLoadDefaults()
	theme := c.Theme()
	f.errorBar(c, &s.err)

	ui.Scroll(c).Grow(1).FillWidth().Scrollbars().PadRight(8).Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				tf := ui.TextField(c, &s.host, "", i18n.T("tools.sslgen.hostPh")).Grow(1).Mono()
				if tf.Submitted() && !s.generating {
					f.runSSLGen()
				}
			})

			ui.Column(c).FillWidth().Gap(8).Pad(12).Radius(10).
				Background(theme.Card).Border(1, theme.Border).Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, i18n.T("tools.sslgen.params")).FontSize(12).Bold().Grow(1)
					ui.Text(c, i18n.T("tools.sslgen.timeHint")).FontSize(10).Muted()
				})
				f.sslGenParams(c)
			})

			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				label := i18n.T("tools.sslgen.generate")
				if s.generating {
					label = i18n.T("tools.sslgen.generating")
				}
				if ui.Button(c, label).Disabled(s.generating).Clicked() {
					f.runSSLGen()
				}
				if ui.Button(c, i18n.T("tools.clear")).Ghost().Clicked() {
					f.clearSSLGen()
				}
			})

			if s.certPEM == "" && s.keyPEM == "" {
				return
			}
			f.sslPEMOutput(c, &s.certPEM, &s.err, i18n.T("tools.sslgen.cert"), 96)
			f.sslPEMOutput(c, &s.keyPEM, &s.err, i18n.T("tools.sslgen.privateKey"), 96)
			f.sslPEMOutput(c, &s.pubPEM, &s.err, i18n.T("tools.sslgen.publicKey"), 70)
			if len(s.pfx) > 0 {
				alias := s.pfxName
				if alias == "" {
					alias = i18n.T("tools.ssl.unnamed")
				}
				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, i18n.Tf("tools.sslgen.pfxInfo", "n", strconv.Itoa(len(s.pfx)), "alias", alias)).
						FontSize(11).Muted().Grow(1)
					if ui.Button(c, i18n.T("tools.sslgen.pfxSave")).Outline().Small().
						Icon(kit.IconActionSave).Clicked() {
						f.saveSSLPFX()
					}
				})
			} else if s.store == sslGenStorePEM {
				ui.Text(c, i18n.T("tools.sslgen.pemHint")).FontSize(10).Muted()
			}
		})
	})
}

// sslGenParams 声明参数卡片：算法 / 密钥长度或曲线 / 签名算法 / 存储 / 主体信息 / 时间。
func (f *Feature) sslGenParams(c ui.C) {
	i18n := f.deps.I18n
	s := &f.sslgen

	ui.Row(c).FillWidth().Gap(10).Children(func() {
		sslGenField(c, i18n.T("tools.sslgen.algo"), func() {
			prev := s.algo
			ui.Select(c, &s.algo, []int{sslGenAlgoRSA, sslGenAlgoECDSA}, func(v int) string {
				if v == sslGenAlgoECDSA {
					return "ECDSA"
				}
				return "RSA"
			}).FillWidth()
			if s.algo != prev {
				s.sigAlg = 0 // 切算法时签名算法回到该算法的第一项
			}
		})
		if s.algo == sslGenAlgoECDSA {
			sslGenField(c, i18n.T("tools.sslgen.curve"), func() {
				ui.Select(c, &s.curve, []int{0, 1, 2}, func(v int) string { return sslCurveLabels[v] }).FillWidth()
			})
		} else {
			sslGenField(c, i18n.T("tools.sslgen.keyBits"), func() {
				ui.Select(c, &s.rsaBits, sslRSABitsOptions, intLabel).FillWidth()
			})
		}
		sslGenField(c, i18n.T("tools.sslgen.sigAlg"), func() {
			labels := sslSigLabelsRSA
			if s.algo == sslGenAlgoECDSA {
				labels = sslSigLabelsECDSA
			}
			ui.Select(c, &s.sigAlg, []int{0, 1, 2}, func(v int) string { return labels[v] }).FillWidth()
		})
	})

	ui.Row(c).FillWidth().Gap(10).Children(func() {
		sslGenField(c, i18n.T("tools.sslgen.store"), func() {
			ui.Select(c, &s.store, []int{sslGenStorePKCS12, sslGenStorePEM}, func(v int) string {
				if v == sslGenStorePEM {
					return "PEM"
				}
				return "PKCS12"
			}).FillWidth()
		})
		if s.store == sslGenStorePKCS12 {
			sslGenField(c, i18n.T("tools.sslgen.storePwd"), func() {
				ui.TextField(c, &s.storePwd, "", "").FillWidth().Mono()
			})
			sslGenField(c, i18n.T("tools.sslgen.alias"), func() {
				ui.TextField(c, &s.alias, "", "").FillWidth().Mono()
			})
		} else {
			ui.Column(c).Grow(1).Justify(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.sslgen.pemHint")).FontSize(11).Muted()
			})
		}
	})

	ui.Row(c).FillWidth().Gap(10).Children(func() {
		sslGenField(c, i18n.T("tools.sslgen.org"), func() {
			ui.TextField(c, &s.org, "", "").FillWidth()
		})
		sslGenField(c, i18n.T("tools.sslgen.orgUnit"), func() {
			ui.TextField(c, &s.orgUnit, "", "").FillWidth()
		})
		sslGenField(c, i18n.T("tools.sslgen.email"), func() {
			ui.TextField(c, &s.email, "", "").FillWidth().Mono()
		})
	})

	ui.Row(c).FillWidth().Gap(10).Children(func() {
		sslGenField(c, i18n.T("tools.sslgen.country"), func() {
			ui.TextField(c, &s.country, "", "CN").FillWidth().Mono()
		})
		sslGenField(c, i18n.T("tools.sslgen.province"), func() {
			ui.TextField(c, &s.province, "", "").FillWidth()
		})
		sslGenField(c, i18n.T("tools.sslgen.city"), func() {
			ui.TextField(c, &s.city, "", "").FillWidth()
		})
	})

	ui.Row(c).FillWidth().Gap(10).Children(func() {
		sslGenField(c, i18n.T("tools.sslgen.notBefore"), func() {
			ui.TextField(c, &s.notBefore, "", sslGenTimeLayout).FillWidth().Mono()
		})
		sslGenField(c, i18n.T("tools.sslgen.notAfter"), func() {
			ui.TextField(c, &s.notAfter, "", sslGenTimeLayout).FillWidth().Mono()
		})
	})
}
