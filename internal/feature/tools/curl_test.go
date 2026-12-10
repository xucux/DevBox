package tools

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestSplitCurlArgsQuoting(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		want []string
	}{
		{
			name: "单双引号与空格",
			cmd:  `curl 'https://a.example/x?y=1 2' -H "Accept: application/json"`,
			want: []string{"curl", "https://a.example/x?y=1 2", "-H", "Accept: application/json"},
		},
		{
			name: "bash 续行",
			cmd:  "curl 'https://a.example' \\\n  -H 'X: 1'",
			want: []string{"curl", "https://a.example", "-H", "X: 1"},
		},
		{
			name: "cmd 续行",
			cmd:  "curl \"https://a.example\" ^\n  -H \"X: 1\"",
			want: []string{"curl", "https://a.example", "-H", "X: 1"},
		},
		{
			name: "ANSI-C 转义",
			cmd:  `curl 'https://a.example' -d $'line1\nline2'`,
			want: []string{"curl", "https://a.example", "-d", "line1\nline2"},
		},
		{
			name: "双引号内的转义",
			cmd:  `curl "https://a.example" -d "{\"a\":1}"`,
			want: []string{"curl", "https://a.example", "-d", `{"a":1}`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := splitCurlArgs(tc.cmd)
			if err != nil {
				t.Fatalf("词法失败: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("参数数量 = %d，想要 %d：%q", len(got), len(tc.want), got)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("第 %d 个参数 = %q，想要 %q", i, got[i], tc.want[i])
				}
			}
		})
	}

	if _, err := splitCurlArgs("curl 'unclosed"); err == nil {
		t.Error("未闭合的单引号应当报错")
	}
}

func TestParseCurlChromeStyle(t *testing.T) {
	cmd := `curl 'https://api.example.com/users' \
  -H 'accept: application/json' \
  -H 'content-type: application/json' \
  --data-raw '{"name":"张三"}'`
	p, err := parseCurlCommand(cmd)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if p.Method != "POST" {
		t.Errorf("有请求体时应推断 POST，得到 %s", p.Method)
	}
	if p.URL != "https://api.example.com/users" {
		t.Errorf("URL = %q", p.URL)
	}
	if len(p.Headers) != 2 {
		t.Fatalf("请求头数量 = %d", len(p.Headers))
	}
	if p.Headers[0].Name != "accept" || p.Headers[0].Value != "application/json" {
		t.Errorf("第一个请求头 = %+v", p.Headers[0])
	}
	if p.Body != `{"name":"张三"}` {
		t.Errorf("请求体 = %q", p.Body)
	}
}

func TestParseCurlOptions(t *testing.T) {
	p, err := parseCurlCommand(`curl -X PUT -u alice:secret -A devbox/1.0 -m 7 -k -L https://a.example/x`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if p.Method != "PUT" || !p.Insecure || !p.Follow || p.TimeoutS != 7 {
		t.Errorf("开关解析不对: %+v", p)
	}
	if got := headerValue(p.Headers, "Authorization"); !strings.HasPrefix(got, "Basic ") {
		t.Errorf("Authorization = %q", got)
	}
	if got := headerValue(p.Headers, "User-Agent"); got != "devbox/1.0" {
		t.Errorf("User-Agent = %q", got)
	}

	// -G 把 -d 挪到查询串，方法仍是 GET。
	p, err = parseCurlCommand(`curl -G https://a.example/search -d q=go -d page=2`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if p.Method != "GET" || p.Body != "" {
		t.Errorf("-G 应当 GET 且把数据放进查询串: %+v", p)
	}
	if !strings.HasSuffix(p.URL, "?q=go&page=2") {
		t.Errorf("URL = %q", p.URL)
	}

	// --data-urlencode 只编码值。
	p, err = parseCurlCommand(`curl https://a.example --data-urlencode 'q=中文 空格'`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if p.Body != "q=%E4%B8%AD%E6%96%87+%E7%A9%BA%E6%A0%BC" {
		t.Errorf("urlencode 结果 = %q", p.Body)
	}

	// 未知参数不阻断解析，但要留提示。
	p, err = parseCurlCommand(`curl https://a.example --some-unknown-flag=1`)
	if err != nil {
		t.Fatalf("未知参数不应导致失败: %v", err)
	}
	if len(p.Notes) == 0 {
		t.Error("未知参数应当记进 Notes")
	}
}

func TestParseCurlMissingURL(t *testing.T) {
	if _, err := parseCurlCommand(`curl -X POST -d a=1`); err == nil {
		t.Error("没有 URL 时应当报错")
	}
	if _, err := parseCurlCommand(`   `); err == nil {
		t.Error("空命令应当报错")
	}
}

func TestParseHeaderLines(t *testing.T) {
	headers := parseHeaderLines("Content-Type: application/json\n\n# 注释\nAccept: */*\n坏行")
	if len(headers) != 2 {
		t.Fatalf("请求头数量 = %d: %+v", len(headers), headers)
	}
	if headers[1].Name != "Accept" || headers[1].Value != "*/*" {
		t.Errorf("第二个头 = %+v", headers[1])
	}
}

func TestDoCurlRoundTrip(t *testing.T) {
	var gotMethod, gotBody, gotHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotHeader = r.Method, r.Header.Get("X-Token")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	res, err := doCurl(&parsedCurl{
		Method:   "POST",
		URL:      server.URL + "/users",
		Headers:  []curlHeader{{"X-Token", "t-1"}},
		Body:     `{"name":"张三"}`,
		TimeoutS: 5,
	})
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if gotMethod != "POST" || gotBody != `{"name":"张三"}` || gotHeader != "t-1" {
		t.Errorf("服务端收到 method=%s body=%q header=%q", gotMethod, gotBody, gotHeader)
	}
	if res.Status != http.StatusCreated {
		t.Errorf("状态码 = %d", res.Status)
	}
	if res.StatusText != "Created" {
		t.Errorf("状态文本 = %q", res.StatusText)
	}
	if res.RawBody != `{"ok":true}` {
		t.Errorf("响应体 = %q", res.RawBody)
	}
}

func TestDoCurlRedirectAndGzip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old":
			http.Redirect(w, r, "/new", http.StatusFound)
		case "/new":
			_, _ = io.WriteString(w, "landed")
		case "/gzip":
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = io.WriteString(gz, "compressed body")
			_ = gz.Close()
		}
	}))
	defer server.Close()

	base := &parsedCurl{Method: "GET", TimeoutS: 5}
	notFollow := *base
	notFollow.URL = server.URL + "/old"
	res, err := doCurl(&notFollow)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if res.Status != http.StatusFound {
		t.Errorf("未 -L 时应停在 302，得到 %d", res.Status)
	}

	follow := *base
	follow.URL = server.URL + "/old"
	follow.Follow = true
	res, err = doCurl(&follow)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if res.Status != http.StatusOK || res.RawBody != "landed" {
		t.Errorf("-L 应跟随到 200/landed，得到 %d/%q", res.Status, res.RawBody)
	}

	zipped := *base
	zipped.URL = server.URL + "/gzip"
	zipped.Compress = true
	res, err = doCurl(&zipped)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	if res.RawBody != "compressed body" {
		t.Errorf("gzip 响应应被解开，得到 %q", res.RawBody)
	}
}

func TestCurlHistoryTrimAndOrder(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	defer func() { _ = db.Close() }()

	var last []curlHistoryEntry
	for i := 0; i < curlHistoryMax+5; i++ {
		entry := curlHistoryEntry{
			AtUnixMS: time.Now().UnixMilli(),
			Method:   "GET",
			URL:      "https://example.com/" + time.Now().Format("150405.000000000"),
			Status:   200,
			Command:  "curl https://example.com",
		}
		last, err = appendCurlHistory(db, entry)
		if err != nil {
			t.Fatalf("写入历史失败: %v", err)
		}
	}
	if len(last) != curlHistoryMax {
		t.Fatalf("历史条数 = %d，想要 %d", len(last), curlHistoryMax)
	}
	if last[0].Command != "curl https://example.com" {
		t.Errorf("最新的应在最前: %+v", last[0])
	}

	read, err := readCurlHistory(db)
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(read) != curlHistoryMax {
		t.Fatalf("读回条数 = %d", len(read))
	}

	if err := wipeCurlHistory(db); err != nil {
		t.Fatalf("清空失败: %v", err)
	}
	read, err = readCurlHistory(db)
	if err != nil {
		t.Fatalf("清空后读取失败: %v", err)
	}
	if len(read) != 0 {
		t.Fatalf("清空后仍有 %d 条", len(read))
	}
}

func TestCurlJSONPrettyAndBodyTruncate(t *testing.T) {
	pretty, ok := prettyJSONText(`{"a":1,"b":[2,3]}`)
	if !ok {
		t.Fatal("合法 JSON 应当被美化")
	}
	if !strings.Contains(pretty, "\n  \"a\": 1") {
		t.Errorf("美化结果 = %q", pretty)
	}
	if _, ok := prettyJSONText("not json"); ok {
		t.Error("非 JSON 不应被美化")
	}

	long := strings.Repeat("x", curlDisplayBytes+10)
	cut, truncated := truncateForDisplay(long)
	if !truncated || len(cut) > curlDisplayBytes+4 {
		t.Errorf("截断结果长度 = %d, truncated=%v", len(cut), truncated)
	}
}

// headerValue 取某个请求头的值（大小写不敏感）。
func headerValue(headers []curlHeader, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func TestRecordAndReplayCurlHistory(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	defer func() { _ = db.Close() }()

	feature := New(Deps{I18n: i18n, DB: db})
	req := &parsedCurl{
		Method:  "POST",
		URL:     "https://api.example.com/users",
		Headers: []curlHeader{{"Content-Type", "application/json"}},
		Body:    `{"name":"张三"}`,
	}
	feature.recordCurlHistory(req, &curlResult{Status: 201, ElapsedMS: 42}, nil)
	if len(feature.curl.history) != 1 {
		t.Fatalf("历史条数 = %d", len(feature.curl.history))
	}
	entry := feature.curl.history[0]
	if entry.Status != 201 || entry.ElapsedMS != 42 {
		t.Errorf("历史记录 = %+v", entry)
	}
	if !strings.Contains(entry.Command, "--data-raw") || !strings.Contains(entry.Command, "POST") {
		t.Errorf("历史命令 = %q", entry.Command)
	}

	// 重启后另一份 Feature 从库里读回同一条，并能把它装回请求面板。
	restarted := New(Deps{I18n: i18n, DB: db})
	restarted.loadCurlHistory()
	if len(restarted.curl.history) != 1 {
		t.Fatalf("重启后历史条数 = %d", len(restarted.curl.history))
	}
	restarted.replayCurlHistory(restarted.curl.history[0])
	if restarted.curl.method != "POST" || restarted.curl.urlText != req.URL {
		t.Errorf("复现结果 = %s %s", restarted.curl.method, restarted.curl.urlText)
	}
	if restarted.curl.bodyText != req.Body {
		t.Errorf("复现请求体 = %q", restarted.curl.bodyText)
	}
}

func TestRequestFromStateRejectsFormAndBody(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.curl.urlText = "https://api.example.com"
	feature.curl.bodyText = "a=1"
	feature.curl.form = []curlFormField{{Name: "file", Value: "x"}}
	if _, err := feature.requestFromState(); err == nil {
		t.Error("-F 与请求体同时存在时应当拒绝发送")
	}

	feature.curl.bodyText = ""
	if _, err := feature.requestFromState(); err != nil {
		t.Errorf("只有 -F 时应当可以发送: %v", err)
	}
}

// 表单字段必须写进历史命令，否则从历史复现时文件上传会静默丢掉。
func TestCurlCommandOfIncludesForm(t *testing.T) {
	cmd := curlCommandOf(&parsedCurl{
		Method: "POST",
		URL:    "https://api.example.com/upload",
		Form:   []curlFormField{{Name: "file", Value: "C:/tmp/a.txt", File: true}},
	})
	if !strings.Contains(cmd, "-F") || !strings.Contains(cmd, "@C:/tmp/a.txt") {
		t.Errorf("命令 = %q", cmd)
	}
}
