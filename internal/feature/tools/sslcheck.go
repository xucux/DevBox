package tools

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/vivaui/viva/ui"
)

// sslCheckTimeout 是检测一个站点证书的拨号 + 握手总超时。
const sslCheckTimeout = 8 * time.Second

// sslCheckState 是「SSL 证书检测」的状态。字段只在窗口线程读写。
type sslCheckState struct {
	host     string // 输入框里的域名 / IP（可带 scheme 与端口）
	checking bool
	gen      int // 每次开跑自增，丢掉上一轮的迟到结果
	err      string
	result   *sslCheckResult
}

// sslCheckResult 是一次检测的完整结果。
type sslCheckResult struct {
	Host       string
	Port       string
	RemoteAddr string
	TLSVersion string
	Cipher     string
	Chain      []certInfo // 叶证书在最前
	Status     int        // 叶证书有效期状态：sslCertValid / Expired / NotYet
	Days       int        // 剩余 / 过期 / 距生效天数
	HostMatch  bool
	HostErr    string
	Verified   bool // 证书链能否用系统根证书验通（不含主机名）
	VerifyErr  string
	CheckedAt  time.Time
}

// probeSSLCert 拨号并完成 TLS 握手，读取服务端证书链后手工判定各校验项。
//
// 握手固定 InsecureSkipVerify：过期、自签名、主机名不匹配的证书也要能读出来展示，
// 再由 sslCertStatus / VerifyHostname / Verify 逐项给出判定，而不是只报一句握手失败。
func probeSSLCert(host, port string, timeout time.Duration) (*sslCheckResult, error) {
	if timeout <= 0 {
		timeout = sslCheckTimeout
	}
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(host, port), &tls.Config{
		ServerName:         host,
		InsecureSkipVerify: true, // 校验在握手后手工逐项做
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	state := conn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return nil, errors.New("服务器未提供证书")
	}
	now := time.Now()
	res := &sslCheckResult{
		Host:       host,
		Port:       port,
		RemoteAddr: conn.RemoteAddr().String(),
		TLSVersion: tls.VersionName(state.Version),
		Cipher:     tls.CipherSuiteName(state.CipherSuite),
		CheckedAt:  now,
	}
	for _, pc := range state.PeerCertificates {
		res.Chain = append(res.Chain, certToInfo(pc))
	}

	leaf := state.PeerCertificates[0]
	res.Status, res.Days = sslCertStatus(now, leaf.NotBefore, leaf.NotAfter)
	if err := leaf.VerifyHostname(host); err != nil {
		res.HostErr = err.Error()
	} else {
		res.HostMatch = true
	}
	inter := x509.NewCertPool()
	for _, pc := range state.PeerCertificates[1:] {
		inter.AddCert(pc)
	}
	roots, rootErr := x509.SystemCertPool()
	if rootErr != nil {
		res.VerifyErr = rootErr.Error()
	} else if _, err := leaf.Verify(x509.VerifyOptions{Intermediates: inter, Roots: roots}); err != nil {
		res.VerifyErr = err.Error()
	} else {
		res.Verified = true
	}
	return res, nil
}

// runSSLCheck 校验输入并在后台线程探测；结果经 applySSLCheck 回写窗口线程。
func (f *Feature) runSSLCheck() {
	i18n := f.deps.I18n
	s := &f.sslcheck
	if s.checking {
		return
	}
	host, port := sslSplitTarget(s.host)
	if host == "" {
		s.err = i18n.T("tools.sslcheck.needHost")
		s.result = nil
		f.invalidate()
		return
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		s.err = i18n.T("tools.sslcheck.badPort")
		s.result = nil
		f.invalidate()
		return
	}
	s.gen++
	gen := s.gen
	s.checking = true
	s.err = ""
	s.result = nil
	f.invalidate()

	go func() {
		res, err := probeSSLCert(host, port, sslCheckTimeout)
		f.post(func() { f.applySSLCheck(gen, res, err) })
	}()
}

// applySSLCheck 把一轮探测结果写回状态；不是最新一轮（gen 不符）的结果直接丢弃。
func (f *Feature) applySSLCheck(gen int, res *sslCheckResult, err error) {
	s := &f.sslcheck
	if gen != s.gen {
		return
	}
	s.checking = false
	if err != nil {
		s.result = nil
		s.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.sslcheck.failed"), err)
		f.invalidate()
		return
	}
	s.result = res
	s.err = ""
	f.invalidate()
}

// clearSSLCheck 清空输入、结果与错误，并作废在途请求。
func (f *Feature) clearSSLCheck() {
	s := &f.sslcheck
	s.gen++
	s.host = ""
	s.checking = false
	s.result = nil
	s.err = ""
	f.invalidate()
}

// sslCheckView 是「SSL 证书检测」页：输入一行 + 结果滚动区。
func (f *Feature) sslCheckView(c ui.C) {
	i18n := f.deps.I18n
	s := &f.sslcheck
	f.errorBar(c, &s.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		tf := ui.TextField(c, &s.host, "", i18n.T("tools.sslcheck.hostPh")).Grow(1).Mono()
		if tf.Submitted() && !s.checking {
			f.runSSLCheck()
		}
		label := i18n.T("tools.sslcheck.check")
		if s.checking {
			label = i18n.T("tools.sslcheck.checking")
		}
		if ui.Button(c, label).Disabled(s.checking).Clicked() {
			f.runSSLCheck()
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Clicked() {
			f.clearSSLCheck()
		}
	})
	ui.Text(c, i18n.T("tools.sslcheck.hint")).FontSize(10).Muted()

	r := s.result
	if r == nil {
		return
	}

	ui.Scroll(c).Grow(1).FillWidth().Scrollbars().PadRight(8).Children(func() {
		f.sslCheckResultBody(c, r)
	})
}

// sslCheckResultBody 渲染检测结果：状态行 + 连接信息 + 三项判定 + 证书链明细。
func (f *Feature) sslCheckResultBody(c ui.C, r *sslCheckResult) {
	i18n := f.deps.I18n
	theme := c.Theme()

	allOK := r.Status == sslCertValid && r.HostMatch && r.Verified
	statusText := i18n.T("tools.sslcheck.invalid")
	statusColor := theme.Warning
	if allOK {
		statusText = i18n.T("tools.sslcheck.valid")
		statusColor = theme.Success
	}
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Row(c).Size(8, 8).Radius(4).Background(statusColor)
			ui.Text(c, statusText).FontSize(13).Bold().Color(statusColor)
			ui.Text(c, net.JoinHostPort(r.Host, r.Port)).FontSize(11).Muted()
		})

		sslKV(c, i18n.T("tools.sslcheck.port"), r.Port)
		sslKV(c, i18n.T("tools.sslcheck.addr"), r.RemoteAddr)
		sslKV(c, i18n.T("tools.sslcheck.tls"), r.TLSVersion)
		sslKV(c, i18n.T("tools.sslcheck.cipher"), r.Cipher)
		sslKV(c, i18n.T("tools.sslcheck.checkedAt"), sslFormatTime(r.CheckedAt))
		sslKV(c, i18n.T("tools.sslcheck.validity"), sslStatusText(i18n, r.Status, r.Days))
		if r.HostMatch {
			sslKV(c, i18n.T("tools.sslcheck.host"), i18n.T("tools.sslcheck.hostOK"))
		} else {
			sslKV(c, i18n.T("tools.sslcheck.host"), i18n.Tf("tools.sslcheck.hostFail", "err", r.HostErr))
		}
		if r.Verified {
			sslKV(c, i18n.T("tools.sslcheck.chain"), i18n.T("tools.sslcheck.chainOK"))
		} else {
			sslKV(c, i18n.T("tools.sslcheck.chain"), i18n.Tf("tools.sslcheck.chainFail", "err", r.VerifyErr))
		}

		ui.Divider(c)
		ui.Text(c, i18n.Tf("tools.sslcheck.chainTitle", "n", strconv.Itoa(len(r.Chain)))).FontSize(12).Bold()
		for i, info := range r.Chain {
			ui.Column(c).FillWidth().Gap(4).Pad(10).Radius(10).
				Background(theme.Card).Border(1, theme.Border).Children(func() {
				ui.Text(c, i18n.Tf("tools.sslcheck.chainItem", "n", strconv.Itoa(i+1))).FontSize(12).Bold()
				f.sslCertDetail(c, info, r.CheckedAt)
			})
		}
	})
}
