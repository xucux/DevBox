package proxy

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// 过滤用的内容类型分类（与界面「类型」下拉一一对应；typeAll 不会由分类函数返回）。
const (
	typeAll = iota
	typeXHR
	typeAsset
	typeImage
	typeDoc
	typeOther
)

// 列表用「状态」筛选档位。
const (
	statusAll = iota
	status2xx
	status3xx
	status4xx
	status5xx
	statusFail // 无响应（错误行）
)

// maxDisplayBody 是正文展示时最多解码的字节数，防止压缩炸弹把界面拖死。
const maxDisplayBody = 2 << 20

// hopHeaders 是逐跳头：只对单条连接有意义，代理转发时必须剥掉（RFC 7230 §6.1）。
var hopHeaders = map[string]bool{
	"connection":          true,
	"proxy-connection":    true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"te":                  true,
	"trailer":             true,
	"transfer-encoding":   true,
	"upgrade":             true,
	"keep-alive":          true,
}

// stripHopHeaders 复制一份请求/响应头并去掉逐跳头（含 Connection 里点名的头）。
func stripHopHeaders(h http.Header) http.Header {
	extra := map[string]bool{}
	for _, v := range h.Values("Connection") {
		for _, name := range strings.Split(v, ",") {
			if n := strings.ToLower(strings.TrimSpace(name)); n != "" {
				extra[n] = true
			}
		}
	}
	out := make(http.Header, len(h))
	for k, vals := range h {
		lk := strings.ToLower(k)
		if hopHeaders[lk] || extra[lk] {
			continue
		}
		out[k] = append([]string(nil), vals...)
	}
	return out
}

// headerList 把 http.Header 展平成按名字排序、多值拆行的展示列表。
func headerList(h http.Header) []Header {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return strings.ToLower(keys[i]) < strings.ToLower(keys[j])
	})
	out := make([]Header, 0, len(keys))
	for _, k := range keys {
		for _, v := range h[k] {
			out = append(out, Header{Name: k, Value: v})
		}
	}
	return out
}

// requestCookies 解析请求头里的 Cookie。
func requestCookies(h http.Header) []Cookie {
	req := http.Request{Header: h}
	cs := req.Cookies()
	out := make([]Cookie, 0, len(cs))
	for _, c := range cs {
		out = append(out, Cookie{Name: c.Name, Value: c.Value})
	}
	return out
}

// responseCookies 解析响应头里的 Set-Cookie（net/http 负责过期时间与属性）。
func responseCookies(resp *http.Response) []Cookie {
	cs := resp.Cookies()
	out := make([]Cookie, 0, len(cs))
	for _, c := range cs {
		ck := Cookie{
			Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path,
			Secure: c.Secure, HTTPOnly: c.HttpOnly,
		}
		if !c.Expires.IsZero() {
			ck.Expires = c.Expires.Local().Format("2006-01-02 15:04:05")
		}
		out = append(out, ck)
	}
	return out
}

// contentKind 按响应 Content-Type 归类，供列表过滤。
func contentKind(contentType string) int {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch {
	case ct == "":
		return typeOther
	case strings.HasPrefix(ct, "image/"):
		return typeImage
	case strings.Contains(ct, "javascript"), strings.HasPrefix(ct, "text/css"):
		return typeAsset
	case strings.Contains(ct, "json"), strings.Contains(ct, "x-www-form-urlencoded"), strings.Contains(ct, "graphql"):
		return typeXHR
	case strings.HasPrefix(ct, "text/"), strings.Contains(ct, "xml"):
		return typeDoc
	default:
		return typeOther
	}
}

// mediaType 取 Content-Type 的分号前部分（小写）。
func mediaType(contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return ct
}

// looksLikeText 判断是否按文本展示：明确的文本类型，或未知类型且字节像 UTF-8 文本。
func looksLikeText(contentType string, body []byte) bool {
	ct := mediaType(contentType)
	switch {
	case strings.HasPrefix(ct, "text/"):
		return true
	case ct == "application/json", ct == "application/xml", ct == "application/javascript",
		ct == "application/x-javascript", ct == "application/x-www-form-urlencoded",
		ct == "image/svg+xml", strings.HasSuffix(ct, "+json"), strings.HasSuffix(ct, "+xml"):
		return true
	case ct != "" && ct != "application/octet-stream":
		return false
	}
	if len(body) == 0 {
		return true
	}
	if bytes.IndexByte(body, 0) >= 0 || !utf8.Valid(body) {
		return false
	}
	return true
}

// 正文字节在界面里的展示形态。
const (
	bodyKindEmpty   = "empty"
	bodyKindText    = "text"
	bodyKindBinary  = "binary"
	bodyKindTrimmed = "trimmed"
	bodyKindEncoded = "encoded" // 如 br：不引入解压库，只提示编码与大小
)

// decodeBody 解压正文并判定文本/二进制（不格式化）：gzip/deflate 先解压，超长截断。
//
// 返回的形态由 bodyKind* 描述；encoded 时 text 是压缩编码名。
func decodeBody(m Message) (kind, text string, truncated bool) {
	if m.Trimmed {
		return bodyKindTrimmed, "", false
	}
	if len(m.Body) == 0 {
		return bodyKindEmpty, "", false
	}
	data := m.Body
	enc := strings.ToLower(strings.TrimSpace(m.Encoding))
	switch enc {
	case "", "identity":
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return bodyKindBinary, "", false
		}
		defer zr.Close()
		dec, err := io.ReadAll(io.LimitReader(zr, maxDisplayBody+1))
		if err != nil {
			return bodyKindBinary, "", false
		}
		if len(dec) > maxDisplayBody {
			dec = dec[:maxDisplayBody]
			truncated = true
		}
		data = dec
	case "deflate":
		zr, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return bodyKindBinary, "", false
		}
		defer zr.Close()
		dec, err := io.ReadAll(io.LimitReader(zr, maxDisplayBody+1))
		if err != nil {
			return bodyKindBinary, "", false
		}
		if len(dec) > maxDisplayBody {
			dec = dec[:maxDisplayBody]
			truncated = true
		}
		data = dec
	default:
		return bodyKindEncoded, enc, false
	}
	if !looksLikeText(m.ContentType, data) {
		return bodyKindBinary, "", false
	}
	return bodyKindText, string(data), truncated
}

// displayBody 生成界面展示用的正文文本：decodeBody 的结果再对 JSON 做缩进（便于阅读）。
//
// 导出 HAR 用 decodeBody 保留原始文本，不套缩进。
func displayBody(m Message) (kind, text string, truncated bool) {
	kind, text, truncated = decodeBody(m)
	if kind != bodyKindText {
		return kind, text, truncated
	}
	if strings.Contains(mediaType(m.ContentType), "json") || looksLikeJSON([]byte(text)) {
		if pretty, ok := prettyJSON([]byte(text)); ok {
			text = string(pretty)
		}
	}
	return kind, text, truncated
}

// looksLikeJSON 判断字节是否是一个合法 JSON 文档（对象/数组/标量）。
func looksLikeJSON(data []byte) bool {
	t := bytes.TrimSpace(data)
	if len(t) < 2 {
		return false
	}
	if t[0] != '{' && t[0] != '[' {
		return false
	}
	return json.Valid(t)
}

// prettyJSON 缩进 JSON；非法或结果过大时返回 false，退回原文展示。
func prettyJSON(data []byte) ([]byte, bool) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, bytes.TrimSpace(data), "", "  "); err != nil {
		return nil, false
	}
	if buf.Len() > maxDisplayBody {
		return nil, false
	}
	return buf.Bytes(), true
}

// splitHostPortLoose 从 CONNECT 的 host:port 里拆出 host（兼容 IPv6 方括号）。
func splitHostPortLoose(hostport string) string {
	if h, _, err := splitHostPortStrict(hostport); err == nil {
		return h
	}
	return hostport
}

// splitHostPortStrict 拆 host:port；没有端口时把整个串当 host。
func splitHostPortStrict(hostport string) (host, port string, err error) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", "", errEmptyHost
	}
	if strings.HasPrefix(hostport, "[") {
		end := strings.IndexByte(hostport, ']')
		if end < 0 {
			return strings.Trim(hostport, "[]"), "", nil
		}
		host = hostport[1:end]
		rest := hostport[end+1:]
		if strings.HasPrefix(rest, ":") {
			return host, rest[1:], nil
		}
		return host, "", nil
	}
	if i := strings.LastIndexByte(hostport, ':'); i > 0 && strings.Count(hostport, ":") == 1 {
		return hostport[:i], hostport[i+1:], nil
	}
	return hostport, "", nil
}

type hostErr string

func (e hostErr) Error() string { return string(e) }

const errEmptyHost = hostErr("空主机名")

// formatSize 把字节数格式化成 0 B / 1.2 KB / 3.4 MB。
func formatSize(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	units := []string{"KB", "MB", "GB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 || u == "GB" {
			return strconv.FormatFloat(v, 'f', 1, 64) + " " + u
		}
	}
	return strconv.FormatInt(n, 10) + " B"
}

// formatDuration 把耗时格式化成 86 ms / 1.8 s。
func formatDuration(d time.Duration) string {
	if d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
}

// matchPassthrough 判断 host 是否命中透传规则（不区分大小写）。
//
// 规则写法：`*.example.com` 匹配其子域（sub.example.com，不含 example.com 本身）；
// 其它写法按主机名精确匹配（`example.com` 只匹配它自己）。
func matchPassthrough(host string, patterns []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}
	for _, raw := range patterns {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "*.") {
			if strings.HasSuffix(host, p[1:]) && len(host) > len(p)-1 {
				return true
			}
			continue
		}
		if host == p {
			return true
		}
	}
	return false
}

// requestPath 返回请求路径，空路径记作 "/"。
func requestPath(u *url.URL) string {
	if u == nil || u.Path == "" {
		return "/"
	}
	return u.Path
}

// errorSummary 把网络错误压缩成一句人话（去掉 *url.Error 的外层包装细节）。
func errorSummary(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if ue, ok := err.(*url.Error); ok && ue.Err != nil {
		msg = ue.Err.Error()
	}
	return msg
}
