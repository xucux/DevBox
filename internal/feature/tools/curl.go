package tools

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core/store"
)

// 请求 / 历史的两个 tab。
const (
	curlTabRequest = iota
	curlTabHistory
)

// cURL 工具的边界。
const (
	curlHistoryMax       = 100
	curlHistoryBucket    = "tools.curl"
	curlDefaultTimeoutS  = 15
	curlMaxTimeoutS      = 120
	curlReadLimit        = 4 << 20 // 最多读 4 MiB 响应
	curlMaxFileBytes     = 8 << 20
	curlMaxRedirectCount = 10
)

// curlDisplayBytes 是响应体展示上限：再大 TextArea 会拖慢窗口线程。
const curlDisplayBytes = 200 << 10

// curlState 是 cURL 工具的全部状态，只在窗口线程读写。
type curlState struct {
	loaded bool
	tab    int

	cmd      string
	parseErr string
	notes    []string

	urlText     string
	method      string
	headersText string
	bodyText    string
	insecure    bool
	follow      bool
	compress    bool
	timeoutS    int
	proxy       string
	form        []curlFormField

	sending bool
	gen     int
	resp    *curlResult
	pretty  bool
	// respHeaders / respBody 是响应区两个只读文本框的绑定值：
	// 控件需要稳定的绑定地址，所以结果回来时一次性写好。
	respHeaders string
	respBody    string
	err         string

	history   []curlHistoryEntry
	histTable ui.TableState
	histErr   string
}

// curlHeader 是一条请求/响应头。
type curlHeader struct {
	Name  string
	Value string
}

// curlFormField 是 -F 的一个字段；File 为真时 Value 是本地文件路径。
type curlFormField struct {
	Name  string
	Value string
	File  bool
}

// parsedCurl 是一条 curl 命令解析后的请求描述。
type parsedCurl struct {
	Method   string
	URL      string
	Headers  []curlHeader
	Body     string
	Form     []curlFormField
	Insecure bool
	Follow   bool
	Compress bool
	TimeoutS int
	Proxy    string
	Notes    []string
}

// curlResult 是一次请求的结果。
type curlResult struct {
	Status     int
	StatusText string
	Headers    []curlHeader
	RawBody    string
	Body       string
	ElapsedMS  int64
	Size       int64
	// Truncated 表示读响应时超过了 4 MiB 上限。
	Truncated bool
	// BodyCut 表示展示时又按 200 KiB 截了一刀。
	BodyCut bool
	Err     string
}

// curlHistoryEntry 是历史里的一条记录。
type curlHistoryEntry struct {
	AtUnixMS  int64  `json:"at"`
	Method    string `json:"method"`
	URL       string `json:"url"`
	Status    int    `json:"status"`
	ElapsedMS int64  `json:"elapsedMs"`
	Command   string `json:"command"`
	Err       string `json:"err,omitempty"`
}

// at 返回记录时间。
func (e curlHistoryEntry) at() time.Time { return time.UnixMilli(e.AtUnixMS) }

// ---------------------------------------------------------------------------
// 命令行解析
// ---------------------------------------------------------------------------

// parseCurlCommand 把一条 curl 命令拆成请求描述。
//
// 不做变量展开：命令里的 $TOKEN 原样发送（并记一条 Note），避免把本机环境变量
// 悄悄带进请求里。
func parseCurlCommand(cmd string) (*parsedCurl, error) {
	args, err := splitCurlArgs(cmd)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("命令为空")
	}
	// 允许粘贴 "curl …" / "curl.exe …" / 省略 curl 只贴参数。
	first := args[0]
	if isCurlBinary(first) || first == "curl" {
		args = args[1:]
		if len(args) == 0 {
			return nil, fmt.Errorf("命令里没有请求地址")
		}
	}

	p := &parsedCurl{TimeoutS: curlDefaultTimeoutS}
	data := make([]string, 0, 2)
	methodSet := false
	getMode := false

	note := func(format string, a ...any) {
		p.Notes = append(p.Notes, fmt.Sprintf(format, a...))
	}
	// value 取自内联值（--header=x / -Hx）或下一个参数。
	value := func(i *int, inline string, hasInline bool, option string) (string, bool) {
		if hasInline {
			return inline, true
		}
		if *i+1 >= len(args) {
			note("参数 %s 缺少取值", option)
			return "", false
		}
		*i++
		return args[*i], true
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "" {
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			if p.URL == "" {
				p.URL = arg
			} else {
				note("忽略了多余参数 %s", arg)
			}
			continue
		}

		name, inline, hasInline := splitCurlOption(arg)
		switch name {
		case "-X", "--request":
			if v, ok := value(&i, inline, hasInline, name); ok {
				p.Method = strings.ToUpper(strings.TrimSpace(v))
				methodSet = true
			}
		case "-H", "--header":
			if v, ok := value(&i, inline, hasInline, name); ok {
				addCurlHeader(p, v, note)
			}
		case "-d", "--data", "--data-ascii", "--data-raw", "--data-binary":
			if v, ok := value(&i, inline, hasInline, name); ok {
				v, ok = curlDataValue(v, note)
				if !ok {
					continue
				}
				data = append(data, v)
			}
		case "--data-urlencode":
			if v, ok := value(&i, inline, hasInline, name); ok {
				data = append(data, curlURLEncodeData(v))
			}
		case "--json":
			if v, ok := value(&i, inline, hasInline, name); ok {
				data = append(data, v)
				if !hasCurlHeader(p.Headers, "Content-Type") {
					p.Headers = append(p.Headers, curlHeader{"Content-Type", "application/json"})
				}
				if !hasCurlHeader(p.Headers, "Accept") {
					p.Headers = append(p.Headers, curlHeader{"Accept", "application/json"})
				}
			}
		case "-u", "--user":
			if v, ok := value(&i, inline, hasInline, name); ok {
				user, pass, _ := strings.Cut(v, ":")
				token := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
				replaceCurlHeader(p, curlHeader{"Authorization", "Basic " + token})
			}
		case "-A", "--user-agent":
			if v, ok := value(&i, inline, hasInline, name); ok {
				replaceCurlHeader(p, curlHeader{"User-Agent", v})
			}
		case "-e", "--referer":
			if v, ok := value(&i, inline, hasInline, name); ok {
				replaceCurlHeader(p, curlHeader{"Referer", v})
			}
		case "-b", "--cookie":
			if v, ok := value(&i, inline, hasInline, name); ok {
				if strings.HasPrefix(v, "@") {
					note("暂不支持从文件读取 Cookie（%s）", v)
					continue
				}
				replaceCurlHeader(p, curlHeader{"Cookie", v})
			}
		case "-F", "--form":
			if v, ok := value(&i, inline, hasInline, name); ok {
				if field, ok := parseCurlFormField(v, note); ok {
					p.Form = append(p.Form, field)
				}
			}
		case "-k", "--insecure":
			p.Insecure = true
		case "-L", "--location", "--location-trusted":
			p.Follow = true
		case "--compressed":
			p.Compress = true
		case "-m", "--max-time":
			if v, ok := value(&i, inline, hasInline, name); ok {
				if secs, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && secs > 0 {
					p.TimeoutS = int(secs + 0.5)
					if p.TimeoutS < 1 {
						p.TimeoutS = 1
					}
					if p.TimeoutS > curlMaxTimeoutS {
						p.TimeoutS = curlMaxTimeoutS
					}
				} else {
					note("无法识别的超时 %q，已用默认 %ds", v, curlDefaultTimeoutS)
				}
			}
		case "-x", "--proxy":
			if v, ok := value(&i, inline, hasInline, name); ok {
				p.Proxy = strings.TrimSpace(v)
			}
		case "-I", "--head":
			p.Method = "HEAD"
			methodSet = true
		case "-G", "--get":
			getMode = true
		case "--url":
			if v, ok := value(&i, inline, hasInline, name); ok {
				p.URL = v
			}
		case "-s", "--silent", "-S", "--show-error", "-v", "--verbose",
			"-i", "--include", "-N", "--no-buffer", "--raw", "-f", "--fail",
			"-g", "--globoff", "--http1.1", "--http2", "--tlsv1.2", "-4", "-6":
			// 只影响 curl 自己的输出行为，请求本身无需处理。
		case "-o", "--output", "-O", "--remote-name":
			_, _ = value(&i, inline, hasInline, name)
			note("已忽略 %s：本工具把响应直接显示在面板里", name)
		case "--cert", "--key", "-E", "--cacert", "--capath", "--resolve", "--connect-to",
			"--interface", "--limit-rate", "--retry", "--connect-timeout", "--max-redirs",
			"--proto", "--ciphers", "--cert-type", "--key-type", "--pass":
			if _, ok := value(&i, inline, hasInline, name); ok {
				note("暂不支持参数 %s，已忽略", name)
			}
		default:
			note("暂不支持参数 %s，已忽略", name)
		}
	}

	if p.URL == "" {
		return nil, fmt.Errorf("命令里没有请求地址（需要 http:// 或 https:// 开头的 URL）")
	}
	p.URL = normalizeCurlURL(p.URL)

	if len(data) > 0 {
		p.Body = strings.Join(data, "&")
	}
	if getMode {
		if !methodSet {
			p.Method = "GET"
		}
		if p.Body != "" {
			sep := "?"
			if strings.Contains(p.URL, "?") {
				sep = "&"
			}
			p.URL += sep + p.Body
			p.Body = ""
		}
	}
	if p.Method == "" {
		if p.Body != "" || len(p.Form) > 0 {
			p.Method = "POST"
		} else {
			p.Method = "GET"
		}
	}
	if strings.Contains(strings.Join(args, " "), "$") {
		note("命令里的 $变量 不会被展开，会按字面发送")
	}
	p.Notes = dedupStrings(p.Notes)
	return p, nil
}

// addCurlHeader 解析 -H 的取值。空值（"Name:" 或 "Name;"）在 curl 里表示删除该头。
func addCurlHeader(p *parsedCurl, raw string, note func(string, ...any)) {
	name, value, ok := strings.Cut(raw, ":")
	name = strings.TrimSpace(name)
	value = strings.TrimSpace(value)
	if !ok {
		// curl 用 "Header;" 表示发送空值。
		if trimmed := strings.TrimSuffix(name, ";"); trimmed != name {
			note("请求头 %s 被显式置空，已忽略", trimmed)
			return
		}
		note("无法识别的请求头 %q", raw)
		return
	}
	if name == "" {
		note("无法识别的请求头 %q", raw)
		return
	}
	if value == "" {
		// 删除默认头：我们的客户端本来就不加，忽略即可。
		return
	}
	replaceCurlHeader(p, curlHeader{name, value})
}

// replaceCurlHeader 覆盖同名头（curl 的 -A/-e/-u 语义是「等价于 -H」）。
func replaceCurlHeader(p *parsedCurl, h curlHeader) {
	for i := range p.Headers {
		if strings.EqualFold(p.Headers[i].Name, h.Name) {
			p.Headers[i] = h
			return
		}
	}
	p.Headers = append(p.Headers, h)
}

// hasCurlHeader 判断某个头已存在。
func hasCurlHeader(headers []curlHeader, name string) bool {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return true
		}
	}
	return false
}

// curlDataValue 处理 -d：@文件 读入内容，@- 不支持。
func curlDataValue(v string, note func(string, ...any)) (string, bool) {
	if !strings.HasPrefix(v, "@") {
		return v, true
	}
	path := strings.TrimPrefix(v, "@")
	if path == "-" {
		note("不支持从标准输入读取请求体（@-）")
		return "", false
	}
	raw, err := readCurlFile(path)
	if err != nil {
		note("读取请求体文件失败：%v", err)
		return "", false
	}
	note("已读取本地文件 %s 作为请求体（%d 字节）", path, len(raw))
	return string(raw), true
}

// curlURLEncodeData 处理 --data-urlencode：`name=value` 只编码 value，其余整段编码。
func curlURLEncodeData(v string) string {
	if name, value, ok := strings.Cut(v, "="); ok {
		return name + "=" + url.QueryEscape(value)
	}
	return url.QueryEscape(v)
}

// parseCurlFormField 解析 -F 的一个字段。
func parseCurlFormField(v string, note func(string, ...any)) (curlFormField, bool) {
	name, value, ok := strings.Cut(v, "=")
	if !ok || strings.TrimSpace(name) == "" {
		note("无法识别的表单字段 %q", v)
		return curlFormField{}, false
	}
	// 去掉 ;type=… 之类的附加参数（curl 支持，这里不实现）。
	if idx := strings.Index(value, ";type="); idx >= 0 {
		value = value[:idx]
		note("表单字段 %s 的 ;type= 参数已忽略", name)
	}
	if strings.HasPrefix(value, "@") {
		path := strings.TrimPrefix(value, "@")
		if _, err := readCurlFile(path); err != nil {
			note("读取表单文件失败：%v", err)
			return curlFormField{}, false
		}
		return curlFormField{Name: name, Value: path, File: true}, true
	}
	return curlFormField{Name: name, Value: value}, true
}

// readCurlFile 读取用户显式写在命令里的本地文件，带大小上限。
func readCurlFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s 是目录", path)
	}
	if info.Size() > curlMaxFileBytes {
		return nil, fmt.Errorf("%s 超过 %d MiB 上限", path, curlMaxFileBytes>>20)
	}
	return os.ReadFile(path)
}

// splitCurlOption 把 `--header=x` / `-Hx` 拆成名字与内联值。
func splitCurlOption(arg string) (name, inline string, hasInline bool) {
	if strings.HasPrefix(arg, "--") {
		if key, val, ok := strings.Cut(arg, "="); ok {
			return key, val, true
		}
		return arg, "", false
	}
	if len(arg) > 2 {
		return arg[:2], arg[2:], true
	}
	return arg, "", false
}

// normalizeCurlURL 补全协议：curl 允许省略 http://。
func normalizeCurlURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	if strings.Contains(raw, "://") {
		return raw
	}
	return "http://" + raw
}

// isCurlBinary 判断首个参数是不是 curl 可执行文件名（含路径）。
func isCurlBinary(token string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(token)))
	return base == "curl" || base == "curl.exe"
}

// dedupStrings 去重并保持顺序。
func dedupStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := in[:0]
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// splitCurlArgs 是 curl 命令的词法器：支持单引号、双引号、反斜杠转义、
// `$'…'` 常用转义，以及 bash 的 `\` 与 cmd 的 `^` 续行。
func splitCurlArgs(cmd string) ([]string, error) {
	var (
		args    []string
		current strings.Builder
		started bool
	)
	runes := []rune(cmd)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case ' ', '\t', '\r', '\n':
			if started {
				args = append(args, current.String())
				current.Reset()
				started = false
			}
		case '\\':
			// 续行：\ 后跟换行，直接吃掉；否则转义下一个字符。
			if i+1 < len(runes) && (runes[i+1] == '\n' || (runes[i+1] == '\r' && i+2 < len(runes) && runes[i+2] == '\n')) {
				if runes[i+1] == '\r' {
					i++
				}
				i++
				continue
			}
			if i+1 < len(runes) {
				i++
				current.WriteRune(runes[i])
				started = true
			}
		case '^':
			// cmd.exe 续行：^ 后跟换行。
			if i+1 < len(runes) && runes[i+1] == '\n' {
				i++
				continue
			}
			current.WriteRune(r)
			started = true
		case '\'':
			started = true
			i++
			for ; i < len(runes) && runes[i] != '\''; i++ {
				current.WriteRune(runes[i])
			}
			if i >= len(runes) {
				return nil, fmt.Errorf("单引号没有闭合")
			}
		case '"':
			started = true
			i++
			for ; i < len(runes) && runes[i] != '"'; i++ {
				if runes[i] == '\\' && i+1 < len(runes) {
					next := runes[i+1]
					switch next {
					case '"', '\\', '$', '`':
						current.WriteRune(next)
						i++
						continue
					case '\n':
						// 双引号里的续行
						i++
						continue
					}
				}
				current.WriteRune(runes[i])
			}
			if i >= len(runes) {
				return nil, fmt.Errorf("双引号没有闭合")
			}
		case '$':
			// $'…'：ANSI-C 风格转义，Chrome 在 Linux/macOS 上会这么转义。
			if i+1 < len(runes) && runes[i+1] == '\'' {
				started = true
				i += 2
				for ; i < len(runes) && runes[i] != '\''; i++ {
					if runes[i] != '\\' {
						current.WriteRune(runes[i])
						continue
					}
					if i+1 >= len(runes) {
						break
					}
					i++
					switch runes[i] {
					case 'n':
						current.WriteRune('\n')
					case 't':
						current.WriteRune('\t')
					case 'r':
						current.WriteRune('\r')
					case '\\':
						current.WriteRune('\\')
					case '\'':
						current.WriteRune('\'')
					case '"':
						current.WriteRune('"')
					case '0':
						current.WriteRune(0)
					default:
						current.WriteRune(runes[i])
					}
				}
				if i >= len(runes) {
					return nil, fmt.Errorf("$'…' 没有闭合")
				}
				continue
			}
			current.WriteRune(r)
			started = true
		default:
			current.WriteRune(r)
			started = true
		}
	}
	if started {
		args = append(args, current.String())
	}
	return args, nil
}

// ---------------------------------------------------------------------------
// 发送
// ---------------------------------------------------------------------------

// buildCurlRequest 把解析结果变成可以发送的 *http.Request。
func buildCurlRequest(p *parsedCurl) (*http.Request, error) {
	var body io.Reader
	contentType := ""
	if len(p.Form) > 0 {
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		for _, field := range p.Form {
			if !field.File {
				if err := writer.WriteField(field.Name, field.Value); err != nil {
					return nil, fmt.Errorf("构造表单字段 %s 失败: %w", field.Name, err)
				}
				continue
			}
			raw, err := readCurlFile(field.Value)
			if err != nil {
				return nil, fmt.Errorf("读取表单文件 %s 失败: %w", field.Value, err)
			}
			name := filepath.Base(field.Value)
			part, err := writer.CreateFormFile(field.Name, name)
			if err != nil {
				return nil, fmt.Errorf("构造文件字段 %s 失败: %w", field.Name, err)
			}
			if _, err := part.Write(raw); err != nil {
				return nil, fmt.Errorf("写入文件字段 %s 失败: %w", field.Name, err)
			}
		}
		if err := writer.Close(); err != nil {
			return nil, fmt.Errorf("结束表单失败: %w", err)
		}
		body = bytes.NewReader(buf.Bytes())
		contentType = writer.FormDataContentType()
	} else if p.Body != "" {
		body = strings.NewReader(p.Body)
	}

	req, err := http.NewRequest(p.Method, p.URL, body)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	if contentType != "" && !hasCurlHeader(p.Headers, "Content-Type") {
		req.Header.Set("Content-Type", contentType)
	}
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, "Host") {
			req.Host = h.Value
			continue
		}
		if strings.EqualFold(h.Name, "Content-Length") {
			// 交给 net/http 按实际 body 计算，手写的值容易错。
			continue
		}
		req.Header.Set(h.Name, h.Value)
	}
	return req, nil
}

// doCurl 发送请求并读回结果。body 读取有上限，超出部分标截断。
func doCurl(p *parsedCurl) (*curlResult, error) {
	req, err := buildCurlRequest(p)
	if err != nil {
		return nil, err
	}

	timeout := time.Duration(p.TimeoutS) * time.Second
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: p.Insecure, //nolint:gosec // 用户显式 -k 时才跳过证书校验
			MinVersion:         tls.VersionTLS12,
		},
		ForceAttemptHTTP2: true,
	}
	if strings.TrimSpace(p.Proxy) != "" {
		proxyURL, parseErr := url.Parse(normalizeCurlURL(p.Proxy))
		if parseErr != nil {
			return nil, fmt.Errorf("代理地址无效: %w", parseErr)
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}
	if !p.Follow {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	} else {
		client.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if len(via) >= curlMaxRedirectCount {
				return fmt.Errorf("重定向超过 %d 次", curlMaxRedirectCount)
			}
			return nil
		}
	}
	if p.Compress {
		req.Header.Set("Accept-Encoding", "gzip")
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	reader := io.Reader(resp.Body)
	if p.Compress && strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, gzErr := gzip.NewReader(resp.Body)
		if gzErr != nil {
			return nil, fmt.Errorf("解压 gzip 响应失败: %w", gzErr)
		}
		defer func() { _ = gz.Close() }()
		reader = gz
	}

	// 多读 1 字节用来判断是否被截断。
	raw, readErr := io.ReadAll(io.LimitReader(reader, curlReadLimit+1))
	elapsed := time.Since(start).Milliseconds()
	if readErr != nil {
		return nil, fmt.Errorf("读取响应失败: %w", readErr)
	}

	out := &curlResult{
		Status:     resp.StatusCode,
		StatusText: strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode))),
		ElapsedMS:  elapsed,
		Size:       int64(len(raw)),
	}
	if resp.ContentLength >= 0 && int64(len(raw)) <= curlReadLimit {
		out.Size = resp.ContentLength
	}
	for name, values := range resp.Header {
		out.Headers = append(out.Headers, curlHeader{name, strings.Join(values, ", ")})
	}
	sort.Slice(out.Headers, func(i, j int) bool {
		return strings.ToLower(out.Headers[i].Name) < strings.ToLower(out.Headers[j].Name)
	})

	if len(raw) > curlReadLimit {
		raw = raw[:curlReadLimit]
		out.Truncated = true
	}
	body := sanitizeCurlBody(string(raw))
	out.RawBody = body
	out.Body = body
	return out, nil
}

// sanitizeCurlBody 去掉会打断 TextArea 的 NUL 与控制字符；非 UTF-8 用占位符替换。
func sanitizeCurlBody(body string) string {
	body = strings.ToValidUTF8(body, "·")
	if strings.ContainsAny(body, "\x00") {
		body = strings.ReplaceAll(body, "\x00", "·")
	}
	var b strings.Builder
	b.Grow(len(body))
	for _, r := range body {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7F:
			// 丢掉其余控制字符
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// prettyJSONText 尝试把 JSON 缩进两格；不是合法 JSON 时返回 false。
func prettyJSONText(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return text, false
	}
	if !json.Valid([]byte(trimmed)) {
		return text, false
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
		return text, false
	}
	return buf.String(), true
}

// truncateForDisplay 按展示上限裁剪响应体。
func truncateForDisplay(text string) (string, bool) {
	if len(text) <= curlDisplayBytes {
		return text, false
	}
	cut := curlDisplayBytes
	// 不要切在多字节字符中间。
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "\n…", true
}

// ---------------------------------------------------------------------------
// 动作
// ---------------------------------------------------------------------------

// parseCurlPanel 解析粘贴框里的命令并填进可编辑字段。
func (f *Feature) parseCurlPanel() {
	if strings.TrimSpace(f.curl.cmd) == "" {
		f.curl.parseErr = "先粘贴一条 curl 命令"
		f.invalidate()
		return
	}
	p, err := parseCurlCommand(f.curl.cmd)
	if err != nil {
		f.curl.parseErr = err.Error()
		f.curl.notes = nil
		f.invalidate()
		return
	}
	f.curl.parseErr = ""
	f.curl.notes = p.Notes
	f.applyParsedCurl(p)
	f.curl.tab = curlTabRequest
	f.invalidate()
}

// applyParsedCurl 把解析结果写进可编辑字段。
func (f *Feature) applyParsedCurl(p *parsedCurl) {
	f.curl.urlText = p.URL
	f.curl.method = p.Method
	f.curl.bodyText = p.Body
	f.curl.insecure = p.Insecure
	f.curl.follow = p.Follow
	f.curl.compress = p.Compress
	f.curl.timeoutS = p.TimeoutS
	f.curl.proxy = p.Proxy
	f.curl.form = p.Form
	lines := make([]string, 0, len(p.Headers))
	for _, h := range p.Headers {
		lines = append(lines, h.Name+": "+h.Value)
	}
	f.curl.headersText = strings.Join(lines, "\n")
}

// parseHeaderLines 解析「Name: Value」多行文本。
func parseHeaderLines(text string) []curlHeader {
	var out []curlHeader
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if name == "" {
			continue
		}
		out = append(out, curlHeader{name, value})
	}
	return out
}

// requestFromState 用当前可编辑字段拼出请求（发送与历史共用）。
func (f *Feature) requestFromState() (*parsedCurl, error) {
	rawURL := strings.TrimSpace(f.curl.urlText)
	if rawURL == "" {
		return nil, fmt.Errorf("请求地址不能为空")
	}
	method := strings.ToUpper(strings.TrimSpace(f.curl.method))
	if method == "" {
		method = "GET"
	}
	if len(f.curl.form) > 0 && strings.TrimSpace(f.curl.bodyText) != "" {
		return nil, fmt.Errorf("不能同时发送请求体与 -F 表单：清空其中一处再发送")
	}
	timeout := f.curl.timeoutS
	if timeout <= 0 {
		timeout = curlDefaultTimeoutS
	}
	if timeout > curlMaxTimeoutS {
		timeout = curlMaxTimeoutS
	}
	return &parsedCurl{
		Method:   method,
		URL:      normalizeCurlURL(rawURL),
		Headers:  parseHeaderLines(f.curl.headersText),
		Body:     f.curl.bodyText,
		Form:     f.curl.form,
		Insecure: f.curl.insecure,
		Follow:   f.curl.follow,
		Compress: f.curl.compress,
		TimeoutS: timeout,
		Proxy:    f.curl.proxy,
	}, nil
}

// sendCurl 在后台发送请求；结果回到窗口线程再落历史。
func (f *Feature) sendCurl() {
	if f.curl.sending {
		return
	}
	p, err := f.requestFromState()
	if err != nil {
		f.curl.err = err.Error()
		f.invalidate()
		return
	}
	f.curl.gen++
	gen := f.curl.gen
	f.curl.sending = true
	f.curl.err = ""
	f.invalidate()

	go func() {
		res, doErr := doCurl(p)
		f.post(func() {
			if gen != f.curl.gen {
				return
			}
			f.curl.sending = false
			if doErr != nil {
				f.curl.resp = nil
				f.curl.err = doErr.Error()
				f.recordCurlHistory(p, nil, doErr)
				f.invalidate()
				return
			}
			f.curl.resp = res
			f.curl.pretty = true
			f.syncCurlResponseText()
			f.recordCurlHistory(p, res, nil)
			f.invalidate()
		})
	}()
}

// recordCurlHistory 记一条历史（最多 100 条，旧的先走）。
func (f *Feature) recordCurlHistory(p *parsedCurl, res *curlResult, runErr error) {
	if p == nil {
		return
	}
	entry := curlHistoryEntry{
		AtUnixMS: time.Now().UnixMilli(),
		Method:   p.Method,
		URL:      p.URL,
		// 存「实际发出去的请求」而不是粘贴框原文：用户可能改过字段，
		// 历史点回来必须重现真正发过的那一条。
		Command: curlCommandOf(p),
		Err:     "",
	}
	if res != nil {
		entry.Status = res.Status
		entry.ElapsedMS = res.ElapsedMS
	}
	if runErr != nil {
		entry.Err = runErr.Error()
	}

	// 先写内存（界面立刻能看到），再尽力落盘。
	f.curl.history = append([]curlHistoryEntry{entry}, f.curl.history...)
	if len(f.curl.history) > curlHistoryMax {
		f.curl.history = f.curl.history[:curlHistoryMax]
	}
	if f.deps.DB == nil {
		return
	}
	stored, err := appendCurlHistory(f.deps.DB, entry)
	if err != nil {
		f.curl.histErr = fmt.Sprintf("历史保存失败：%v", err)
		return
	}
	// 以库里的为准（可能淘汰了更旧的条目）。
	if stored != nil {
		f.curl.history = stored
	}
}

// curlCommandOf 在没有原始粘贴命令时拼一条等价命令，避免历史里出现空记录。
func curlCommandOf(p *parsedCurl) string {
	var b strings.Builder
	b.WriteString("curl -X " + p.Method + " " + strconv.Quote(p.URL))
	for _, h := range p.Headers {
		b.WriteString(" -H " + strconv.Quote(h.Name+": "+h.Value))
	}
	if p.Body != "" {
		b.WriteString(" --data-raw " + strconv.Quote(p.Body))
	}
	for _, field := range p.Form {
		value := field.Value
		if field.File {
			value = "@" + value
		}
		b.WriteString(" -F " + strconv.Quote(field.Name+"="+value))
	}
	return b.String()
}

// loadCurlHistory 从库里读历史（新的在前）。
func (f *Feature) loadCurlHistory() {
	if f.deps.DB == nil {
		return
	}
	entries, err := readCurlHistory(f.deps.DB)
	if err != nil {
		f.curl.histErr = fmt.Sprintf("历史读取失败：%v", err)
		return
	}
	f.curl.history = entries
}

// clearCurlHistory 清空历史（内存 + 库）。
func (f *Feature) clearCurlHistory() {
	f.curl.history = nil
	f.curl.histErr = ""
	if f.deps.DB == nil {
		f.invalidate()
		return
	}
	if err := wipeCurlHistory(f.deps.DB); err != nil {
		f.curl.histErr = fmt.Sprintf("清空历史失败：%v", err)
	}
	f.invalidate()
}

// replayCurlHistory 把一条历史重新装进请求面板。
func (f *Feature) replayCurlHistory(entry curlHistoryEntry) {
	if strings.TrimSpace(entry.Command) == "" {
		return
	}
	f.curl.cmd = entry.Command
	f.parseCurlPanel()
}

// syncCurlResponseText 把当前响应写进两个只读文本框的绑定值。
//
// 展示上限（200 KiB）在这里统一裁：TextArea 里的字多了会明显拖慢窗口线程，
// 复制按钮走的是未裁的原文。
func (f *Feature) syncCurlResponseText() {
	res := f.curl.resp
	if res == nil {
		f.curl.respHeaders, f.curl.respBody = "", ""
		return
	}
	f.curl.respHeaders = curlHeadersText(res.Headers)
	body, cut := truncateForDisplay(prettyOrRaw(res, f.curl.pretty))
	res.Body, res.BodyCut = body, cut
	f.curl.respBody = body
}

// prettyOrRaw 按开关给出响应体：开启时合法 JSON 缩进，否则原样。
func prettyOrRaw(res *curlResult, pretty bool) string {
	if res == nil {
		return ""
	}
	if !pretty {
		return res.RawBody
	}
	if text, ok := prettyJSONText(res.RawBody); ok {
		return text
	}
	return res.RawBody
}

// ---------------------------------------------------------------------------
// 历史持久化（bbolt 桶 tools.curl）
// ---------------------------------------------------------------------------

// curlHistoryKey 用纳秒时间戳构造有序键（新的键永远比旧的大，遍历即时间序）。
func curlHistoryKey(_ curlHistoryEntry) string {
	return fmt.Sprintf("%019d", time.Now().UnixNano())
}

// appendCurlHistory 写入一条并淘汰最旧的，返回最新的 100 条（新的在前）。
func appendCurlHistory(db *store.DB, entry curlHistoryEntry) ([]curlHistoryEntry, error) {
	raw, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	var entries []curlHistoryEntry
	err = db.Update(func(tx *store.Tx) error {
		bucket, err := tx.CreateBucket(curlHistoryBucket)
		if err != nil {
			return err
		}
		// 同一纳秒内连发两次会撞键：往后退一格，保证每条历史都有自己的位置。
		key := curlHistoryKey(entry)
		for bump := int64(1); bucket.Get(key) != nil; bump++ {
			key = fmt.Sprintf("%019d", time.Now().UnixNano()+bump)
		}
		if err := bucket.Put(key, raw); err != nil {
			return err
		}

		var keys []string
		if err := bucket.Each(func(key string, _ []byte) error {
			keys = append(keys, key)
			return nil
		}); err != nil {
			return err
		}
		for len(keys) > curlHistoryMax {
			if err := bucket.Delete(keys[0]); err != nil {
				return err
			}
			keys = keys[1:]
		}
		entries = make([]curlHistoryEntry, 0, len(keys))
		for i := len(keys) - 1; i >= 0; i-- {
			value := bucket.Get(keys[i])
			var item curlHistoryEntry
			if json.Unmarshal(value, &item) == nil {
				entries = append(entries, item)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// readCurlHistory 读出全部历史（新的在前）。
func readCurlHistory(db *store.DB) ([]curlHistoryEntry, error) {
	var entries []curlHistoryEntry
	err := db.View(func(tx *store.Tx) error {
		bucket := tx.Bucket(curlHistoryBucket)
		var keys []string
		if err := bucket.Each(func(key string, _ []byte) error {
			keys = append(keys, key)
			return nil
		}); err != nil {
			return err
		}
		for i := len(keys) - 1; i >= 0; i-- {
			var item curlHistoryEntry
			if json.Unmarshal(bucket.Get(keys[i]), &item) == nil {
				entries = append(entries, item)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(entries) > curlHistoryMax {
		entries = entries[:curlHistoryMax]
	}
	return entries, nil
}

// wipeCurlHistory 清空桶。
func wipeCurlHistory(db *store.DB) error {
	return db.Update(func(tx *store.Tx) error {
		bucket, err := tx.CreateBucket(curlHistoryBucket)
		if err != nil {
			return err
		}
		var keys []string
		if err := bucket.Each(func(key string, _ []byte) error {
			keys = append(keys, key)
			return nil
		}); err != nil {
			return err
		}
		for _, key := range keys {
			if err := bucket.Delete(key); err != nil {
				return err
			}
		}
		return nil
	})
}
