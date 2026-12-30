package proxy

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"
)

// 详情四个 tab。
const (
	detailGeneral = iota
	detailRequest
	detailResponse
	detailCookies
)

// detailBodyHeight 是正文只读框的高度（固定高度内部滚动，长正文不把整页撑开）。
const detailBodyHeight = 240

// detailPane 是右栏：请求摘要 + General / Request / Response / Cookies。
func (f *Feature) detailPane(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	flow, ok := f.store.Get(f.selectedID)
	if !ok || f.selectedID == 0 {
		ui.Column(c).Fill().Center().Children(func() {
			ui.Text(c, i18n.T("proxy.detail.selectHint")).FontSize(12).Muted()
		})
		return
	}
	ui.Column(c).FillWidth().FillHeight().Children(func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, flow.Method).FontSize(9.5).Bold().Mono().Color(methodColor(theme, flow.Method))
			ui.Text(c, flow.URL).FontSize(11.5).Mono().Grow(1).Ellipsis()
			status, color := flowStatusLabel(theme, i18n, flow)
			ui.Text(c, status).FontSize(11).Bold().Mono().Color(color)
			ui.Text(c, formatDuration(flow.Duration)).FontSize(10.5).Mono().Muted()
			if sz := flow.respSize(); sz > 0 {
				ui.Text(c, formatSize(sz)).FontSize(10.5).Mono().Muted()
			}
		})

		ui.Tabs(c, &f.detailTab,
			[]int{detailGeneral, detailRequest, detailResponse, detailCookies},
			func(v int) string {
				switch v {
				case detailRequest:
					return i18n.T("proxy.tab.request")
				case detailResponse:
					return i18n.T("proxy.tab.response")
				case detailCookies:
					return i18n.T("proxy.tab.cookies")
				default:
					return i18n.T("proxy.tab.general")
				}
			}).Line()

		ui.Scroll(c).Grow(1).FillWidth().Scrollbars().PadTop(8).PadRight(8).Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				switch f.detailTab {
				case detailGeneral:
					f.generalTab(c, flow)
				case detailRequest:
					f.messageTab(c, flow, true)
				case detailResponse:
					f.messageTab(c, flow, false)
				case detailCookies:
					f.cookiesTab(c, flow)
				}
			})
		})
	})
}

// generalTab 以键值行展示连接与耗时信息。
func (f *Feature) generalTab(c ui.C, fl Flow) {
	i18n := f.deps.I18n
	kv := func(label, value string) {
		if value == "" {
			value = "—"
		}
		ui.Row(c).FillWidth().Gap(10).Items(ui.Start).Children(func() {
			ui.Text(c, label).Width(110).Shrink(0).FontSize(11).Muted()
			ui.Wrap(c, value).FontSize(12).Mono().Grow(1)
		})
	}
	status := "—"
	switch {
	case fl.Tunnel && fl.Status == 0:
		status = i18n.T("proxy.flow.tunnel")
	case fl.Status > 0:
		status = strconv.Itoa(fl.Status)
	case fl.Err != "":
		status = i18n.T("proxy.flow.failed") + " · " + fl.Err
	}
	conn := i18n.T("proxy.detail.connection.plain")
	switch {
	case fl.WebSocket:
		conn = i18n.T("proxy.detail.connection.ws")
	case fl.Tunnel:
		conn = i18n.T("proxy.detail.connection.tunnel")
	case fl.Decrypted:
		conn = i18n.T("proxy.detail.connection.mitm")
	}
	kv(i18n.T("proxy.detail.url"), fl.URL)
	kv(i18n.T("proxy.detail.method"), fl.Method)
	kv(i18n.T("proxy.detail.status"), status)
	kv(i18n.T("proxy.detail.protocol"), fl.Proto)
	kv(i18n.T("proxy.detail.host"), fl.Host)
	kv(i18n.T("proxy.detail.remote"), fl.RemoteAddr)
	kv(i18n.T("proxy.detail.client"), fl.ClientAddr)
	if !fl.Start.IsZero() {
		kv(i18n.T("proxy.detail.start"), fl.Start.Local().Format("2006-01-02 15:04:05.000"))
	}
	kv(i18n.T("proxy.detail.duration"), formatDuration(fl.Duration))
	kv(i18n.T("proxy.detail.size"), formatSize(fl.respSize()))
	if fl.Req.ContentType != "" {
		kv(i18n.T("proxy.detail.contentType"), fl.Req.ContentType)
	}
	kv(i18n.T("proxy.detail.connection"), conn)
	if fl.Tunnel || fl.WebSocket {
		kv(i18n.T("proxy.detail.traffic"),
			"↑ "+formatSize(fl.Req.BodySize)+" / ↓ "+formatSize(fl.Resp.BodySize))
	}
	if up := fl.Upstream; up != nil {
		trust := i18n.T("proxy.detail.upstreamUntrusted")
		if up.Trusted {
			trust = i18n.T("proxy.detail.upstreamTrusted")
		}
		kv(i18n.T("proxy.detail.upstreamCert"),
			fmt.Sprintf("%s · %s · %s · %s", up.Subject, up.Issuer,
				up.NotAfter.Local().Format("2006-01-02"), trust))
	}
}

// messageTab 是 Request / Response 页：头 + Query（仅请求）+ 正文。
func (f *Feature) messageTab(c ui.C, fl Flow, request bool) {
	i18n := f.deps.I18n
	if fl.Tunnel {
		ui.Text(c, i18n.T("proxy.detail.tunnelNote")).FontSize(11).Muted()
		return
	}
	msg := fl.Resp
	title := i18n.T("proxy.detail.headersResp")
	if request {
		msg = fl.Req
		title = i18n.T("proxy.detail.headers")
	}
	f.sectionTitle(c, title)
	if len(msg.Headers) == 0 {
		ui.Text(c, i18n.T("proxy.detail.none")).FontSize(11).Muted()
	} else {
		for _, h := range msg.Headers {
			kvPair(c, h.Name, h.Value)
		}
	}
	if request && fl.Query != "" {
		f.sectionTitle(c, i18n.T("proxy.detail.query"))
		for _, pair := range parseQueryPairs(fl.Query) {
			kvPair(c, pair[0], pair[1])
		}
	}
	f.sectionTitle(c, i18n.T("proxy.detail.body"))
	if fl.WebSocket {
		ui.Text(c, i18n.T("proxy.detail.wsNote")).FontSize(11).Muted()
		return
	}
	kind, text, truncated := displayBody(msg)
	switch kind {
	case bodyKindEmpty:
		ui.Text(c, i18n.T("proxy.detail.bodyEmpty")).FontSize(11).Muted()
	case bodyKindTrimmed:
		ui.Text(c, i18n.T("proxy.detail.bodyTrimmed")).FontSize(11).Muted()
	case bodyKindEncoded:
		ui.Text(c, i18n.Tf("proxy.detail.bodyEncoded", "enc", text)).FontSize(11).Muted()
	case bodyKindBinary:
		ui.Text(c, i18n.Tf("proxy.detail.bodyBinary", "size", formatSize(int64(len(msg.Body))))).
			FontSize(11).Muted()
	case bodyKindText:
		f.detailText = text
		ui.TextArea(c, &f.detailText, "", "").FillWidth().Height(detailBodyHeight).Mono().ReadOnly(true)
		if msg.Truncated {
			ui.Text(c, i18n.Tf("proxy.detail.bodyTruncated", "limit", formatSize(int64(len(msg.Body))))).
				FontSize(10.5).Muted()
		}
		if truncated {
			ui.Text(c, i18n.Tf("proxy.detail.truncatedDisplay", "limit", formatSize(maxDisplayBody))).
				FontSize(10.5).Muted()
		}
	}
}

// cookiesTab 展示请求 Cookie 与响应 Set-Cookie。
func (f *Feature) cookiesTab(c ui.C, fl Flow) {
	i18n := f.deps.I18n
	if len(fl.Req.Cookies) == 0 && len(fl.Resp.Cookies) == 0 {
		ui.Text(c, i18n.T("proxy.detail.cookiesEmpty")).FontSize(12).Muted()
		return
	}
	for _, sec := range []struct {
		title   string
		cookies []Cookie
	}{
		{i18n.T("proxy.detail.cookiesReq"), fl.Req.Cookies},
		{i18n.T("proxy.detail.cookiesResp"), fl.Resp.Cookies},
	} {
		f.sectionTitle(c, sec.title)
		if len(sec.cookies) == 0 {
			ui.Text(c, i18n.T("proxy.detail.none")).FontSize(11).Muted()
			continue
		}
		for _, ck := range sec.cookies {
			var attrs []string
			if ck.Domain != "" {
				attrs = append(attrs, "domain="+ck.Domain)
			}
			if ck.Path != "" {
				attrs = append(attrs, "path="+ck.Path)
			}
			if ck.Expires != "" {
				attrs = append(attrs, "expires="+ck.Expires)
			}
			if ck.Secure {
				attrs = append(attrs, "Secure")
			}
			if ck.HTTPOnly {
				attrs = append(attrs, "HttpOnly")
			}
			val := ck.Value
			if len(attrs) > 0 {
				val += "   ·   " + strings.Join(attrs, " ")
			}
			kvPair(c, ck.Name, val)
		}
	}
}

// sectionTitle 是详情里的小节标题。
func (f *Feature) sectionTitle(c ui.C, text string) {
	ui.Text(c, text).FontSize(11).Bold().Muted()
}

// kvPair 是详情里的一行键值（键固定宽、值自动换行）。
func kvPair(c ui.C, k, v string) {
	ui.Row(c).FillWidth().Gap(10).Items(ui.Start).Children(func() {
		ui.Text(c, k).Width(150).Shrink(0).FontSize(11.5).Mono().Muted().Ellipsis()
		ui.Wrap(c, v).FontSize(11.5).Mono().Grow(1)
	})
}

// parseQueryPairs 按原始顺序拆 query 串（url.Values 是 map，会打乱展示顺序）。
func parseQueryPairs(raw string) [][2]string {
	var out [][2]string
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		if uk, err := url.QueryUnescape(k); err == nil {
			k = uk
		}
		if uv, err := url.QueryUnescape(v); err == nil {
			v = uv
		}
		out = append(out, [2]string{k, v})
	}
	return out
}
