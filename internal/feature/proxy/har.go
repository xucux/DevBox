package proxy

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// HAR（HTTP Archive 1.2）导出：把内存里的抓包记录落成一个 .har 文件，供 Chrome DevTools、
// Charles、Fiddler 等工具导入查看。只导出调用时快照里的记录（按时间正序）。
//
// 非标准但有用的信息（隧道/WebSocket/是否解密/截断/失败原因）放在 `_devbox` 扩展字段里。

type harFile struct {
	Log harLog `json:"log"`
}

type harLog struct {
	Version string     `json:"version"`
	Creator harCreator `json:"creator"`
	Entries []harEntry `json:"entries"`
}

type harCreator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type harNameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harCookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Path     string `json:"path,omitempty"`
	Domain   string `json:"domain,omitempty"`
	Expires  string `json:"expires,omitempty"`
	HTTPOnly bool   `json:"httpOnly,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
}

type harPostData struct {
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
}

type harContent struct {
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
	Encoding string `json:"encoding,omitempty"`
}

type harRequest struct {
	Method      string         `json:"method"`
	URL         string         `json:"url"`
	HTTPVersion string         `json:"httpVersion"`
	Cookies     []harCookie    `json:"cookies"`
	Headers     []harNameValue `json:"headers"`
	QueryString []harNameValue `json:"queryString"`
	PostData    *harPostData   `json:"postData,omitempty"`
	HeadersSize int64          `json:"headersSize"`
	BodySize    int64          `json:"bodySize"`
}

type harResponse struct {
	Status      int            `json:"status"`
	StatusText  string         `json:"statusText"`
	HTTPVersion string         `json:"httpVersion"`
	Cookies     []harCookie    `json:"cookies"`
	Headers     []harNameValue `json:"headers"`
	Content     harContent     `json:"content"`
	RedirectURL string         `json:"redirectURL"`
	HeadersSize int64          `json:"headersSize"`
	BodySize    int64          `json:"bodySize"`
}

type harTimings struct {
	Send    float64 `json:"send"`
	Wait    float64 `json:"wait"`
	Receive float64 `json:"receive"`
}

type harDevbox struct {
	Tunnel    bool   `json:"tunnel,omitempty"`
	WebSocket bool   `json:"webSocket,omitempty"`
	Decrypted bool   `json:"decrypted,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Trimmed   bool   `json:"trimmed,omitempty"`
	Error     string `json:"error,omitempty"`
}

type harEntry struct {
	StartedDateTime string      `json:"startedDateTime"`
	Time            float64     `json:"time"`
	Request         harRequest  `json:"request"`
	Response        harResponse `json:"response"`
	Cache           struct{}    `json:"cache"`
	Timings         harTimings  `json:"timings"`
	ServerIPAddress string      `json:"serverIPAddress,omitempty"`
	Devbox          *harDevbox  `json:"_devbox,omitempty"`
}

// buildHAR 把记录（入参是 Store 的最新在前顺序）转成 HAR：输出按时间正序。
func buildHAR(flows []Flow, creatorVersion string) harFile {
	entries := make([]harEntry, 0, len(flows))
	for i := len(flows) - 1; i >= 0; i-- {
		entries = append(entries, flowToHAREntry(flows[i]))
	}
	if creatorVersion == "" {
		creatorVersion = "1"
	}
	return harFile{Log: harLog{
		Version: "1.2",
		Creator: harCreator{Name: "DevBox", Version: creatorVersion},
		Entries: entries,
	}}
}

func harHeaders(list []Header) []harNameValue {
	out := make([]harNameValue, 0, len(list))
	for _, h := range list {
		out = append(out, harNameValue{Name: h.Name, Value: h.Value})
	}
	return out
}

func harQuery(query string) []harNameValue {
	out := make([]harNameValue, 0, 4)
	for _, pair := range parseQueryPairs(query) {
		out = append(out, harNameValue{Name: pair[0], Value: pair[1]})
	}
	return out
}

func harCookies(list []Cookie) []harCookie {
	out := make([]harCookie, 0, len(list))
	for _, c := range list {
		out = append(out, harCookie{
			Name: c.Name, Value: c.Value, Path: c.Path, Domain: c.Domain,
			Expires: c.Expires, HTTPOnly: c.HTTPOnly, Secure: c.Secure,
		})
	}
	return out
}

// harContentOf 生成 response.content：文本给解码后文本，二进制给 base64 原始字节。
func harContentOf(m Message) harContent {
	c := harContent{Size: m.BodySize, MimeType: m.ContentType}
	if len(m.Body) == 0 || m.Trimmed {
		return c
	}
	kind, text, _ := decodeBody(m)
	switch kind {
	case bodyKindText:
		c.Text = text
	case bodyKindBinary:
		c.Text = base64.StdEncoding.EncodeToString(m.Body)
		c.Encoding = "base64"
	}
	return c
}

// flowToHAREntry 把一条记录转成 HAR entry。
func flowToHAREntry(fl Flow) harEntry {
	proto := fl.Proto
	if proto == "" {
		proto = "HTTP/1.1"
	}
	started := fl.Start
	if started.IsZero() {
		started = time.Now()
	}
	ms := float64(fl.Duration) / float64(time.Millisecond)

	req := harRequest{
		Method: fl.Method, URL: fl.URL, HTTPVersion: proto,
		Cookies: harCookies(fl.Req.Cookies), Headers: harHeaders(fl.Req.Headers),
		QueryString: harQuery(fl.Query), HeadersSize: -1, BodySize: fl.Req.BodySize,
	}
	if len(fl.Req.Body) > 0 && !fl.Req.Trimmed {
		pd := &harPostData{MimeType: fl.Req.ContentType}
		if kind, text, _ := decodeBody(fl.Req); kind == bodyKindText {
			pd.Text = text
		}
		req.PostData = pd
	}

	redirect := ""
	for _, h := range fl.Resp.Headers {
		if strings.EqualFold(h.Name, "Location") {
			redirect = h.Value
			break
		}
	}
	resp := harResponse{
		Status: fl.Status, StatusText: http.StatusText(fl.Status), HTTPVersion: proto,
		Cookies: harCookies(fl.Resp.Cookies), Headers: harHeaders(fl.Resp.Headers),
		Content: harContentOf(fl.Resp), RedirectURL: redirect,
		HeadersSize: -1, BodySize: fl.Resp.BodySize,
	}

	entry := harEntry{
		StartedDateTime: started.Format("2006-01-02T15:04:05.000Z07:00"),
		Time:            ms,
		Request:         req,
		Response:        resp,
		Timings:         harTimings{Send: 0, Wait: ms, Receive: 0},
	}
	if host, _, err := net.SplitHostPort(fl.RemoteAddr); err == nil {
		entry.ServerIPAddress = host
	} else if ip := net.ParseIP(fl.RemoteAddr); ip != nil {
		entry.ServerIPAddress = fl.RemoteAddr
	}
	dbg := &harDevbox{
		Tunnel: fl.Tunnel, WebSocket: fl.WebSocket, Decrypted: fl.Decrypted,
		Truncated: fl.Resp.Truncated || fl.Req.Truncated,
		Trimmed:   fl.Resp.Trimmed || fl.Req.Trimmed,
		Error:     fl.Err,
	}
	if *dbg != (harDevbox{}) {
		entry.Devbox = dbg
	}
	return entry
}

// writeHARFile 把快照写成缩进的 HAR JSON 文件。
func writeHARFile(path string, flows []Flow, creatorVersion string) error {
	raw, err := json.MarshalIndent(buildHAR(flows, creatorVersion), "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

// harSuggestedName 给出默认文件名：devbox-capture-20261230-234500.har。
func harSuggestedName(now time.Time) string {
	return "devbox-capture-" + now.Format("20060102-150405") + ".har"
}

// exportHAR 弹出保存位置选择器，把当前全部记录导出为 HAR 文件。
func (f *Feature) exportHAR() {
	i18n := f.deps.I18n
	if f.store.Count() == 0 {
		f.toaster.Show(i18n.T("proxy.export.empty"), "", ui.ToastWarning)
		return
	}
	flows := f.store.Snapshot()
	version := f.deps.Version
	kit.OpenSavePicker(kit.SaveFilePickerOptions{
		Title:            i18n.T("proxy.export.title"),
		SuggestedName:    harSuggestedName(time.Now()),
		DefaultExtension: "har",
		OnSave: func(path string) {
			if err := writeHARFile(path, flows, version); err != nil {
				f.toaster.Show(i18n.Tf("proxy.export.failed", "err", err.Error()), "", ui.ToastError)
				f.invalidate()
				return
			}
			f.toaster.Show(i18n.Tf("proxy.export.done",
				"n", strconv.Itoa(len(flows)), "path", path), "", ui.ToastSuccess)
			f.invalidate()
		},
	})
}

// exportHARTo 直接导出到指定路径（保存回调与测试共用）。
func (f *Feature) exportHARTo(path string) error {
	return writeHARFile(path, f.store.Snapshot(), f.deps.Version)
}
