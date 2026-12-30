package proxy

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStripHopHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Proxy-Connection", "keep-alive")
	h.Set("Connection", "keep-alive, X-Custom-Hop")
	h.Set("X-Custom-Hop", "1")
	h.Set("Keep-Alive", "timeout=5")
	h.Set("X-Keep", "yes")
	out := stripHopHeaders(h)
	for _, gone := range []string{"Proxy-Connection", "Connection", "X-Custom-Hop", "Keep-Alive"} {
		if out.Get(gone) != "" {
			t.Errorf("逐跳头 %s 未剥离: %v", gone, out)
		}
	}
	if out.Get("X-Keep") != "yes" {
		t.Errorf("普通头被误删: %v", out)
	}
	if h.Get("Proxy-Connection") == "" {
		t.Error("stripHopHeaders 不应修改原 Header")
	}
}

func TestContentKind(t *testing.T) {
	cases := map[string]int{
		"application/json; charset=utf-8":   typeXHR,
		"application/problem+json":          typeXHR,
		"application/x-www-form-urlencoded": typeXHR,
		"application/javascript":            typeAsset,
		"text/css":                          typeAsset,
		"image/png":                         typeImage,
		"text/html; charset=utf-8":          typeDoc,
		"text/event-stream":                 typeDoc,
		"application/octet-stream":          typeOther,
		"":                                  typeOther,
	}
	for ct, want := range cases {
		if got := contentKind(ct); got != want {
			t.Errorf("contentKind(%q) = %d，想要 %d", ct, got, want)
		}
	}
}

func TestSplitHostPortLoose(t *testing.T) {
	cases := map[string]string{
		"api.example.com:443": "api.example.com",
		"192.168.1.10:8888":   "192.168.1.10",
		"[2001:db8::1]:443":   "2001:db8::1",
		"example.com":         "example.com",
		"":                    "",
	}
	for in, want := range cases {
		if got := splitHostPortLoose(in); got != want {
			t.Errorf("splitHostPortLoose(%q) = %q，想要 %q", in, got, want)
		}
	}
}

func TestDisplayBodyKinds(t *testing.T) {
	// 压缩的 JSON：先解压再缩进
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(`{"a":1}`))
	_ = zw.Close()
	kind, text, _ := displayBody(Message{
		ContentType: "application/json", Encoding: "gzip", Body: gz.Bytes(),
	})
	if kind != bodyKindText || !strings.Contains(text, "\n  \"a\": 1") {
		t.Fatalf("gzip JSON 展示不对: kind=%s text=%q", kind, text)
	}
	// 空正文 / 预算裁剪 / 未知压缩 / 二进制
	if k, _, _ := displayBody(Message{}); k != bodyKindEmpty {
		t.Errorf("空正文 kind = %s", k)
	}
	if k, _, _ := displayBody(Message{Trimmed: true, Body: []byte("x")}); k != bodyKindTrimmed {
		t.Errorf("裁剪正文 kind = %s", k)
	}
	if k, enc, _ := displayBody(Message{Encoding: "br", Body: []byte("x")}); k != bodyKindEncoded || enc != "br" {
		t.Errorf("br 应提示编码: kind=%s enc=%s", k, enc)
	}
	if k, _, _ := displayBody(Message{ContentType: "image/png", Body: []byte{0x89, 0x50, 0x4e, 0x47, 0x00}}); k != bodyKindBinary {
		t.Errorf("二进制正文 kind = %s，想要 binary", k)
	}
	// 未知类型但字节是文本：按文本展示
	if k, text, _ := displayBody(Message{Body: []byte("plain text")}); k != bodyKindText || text != "plain text" {
		t.Errorf("未知类型的文本正文 kind=%s text=%q", k, text)
	}
}

func TestParseQueryPairsKeepsOrder(t *testing.T) {
	pairs := parseQueryPairs("x=1&y=hello%20world&flag")
	if len(pairs) != 3 {
		t.Fatalf("拆出 %d 项: %v", len(pairs), pairs)
	}
	if pairs[0] != [2]string{"x", "1"} || pairs[1] != [2]string{"y", "hello world"} || pairs[2] != [2]string{"flag", ""} {
		t.Fatalf("查询参数解析不对: %v", pairs)
	}
}

func TestAggregateHosts(t *testing.T) {
	flows := []Flow{
		{Host: "b.example.com"}, {Host: "a.example.com"}, {Host: "b.example.com"},
		{Host: "c.example.com"}, {Host: "a.example.com"}, {Host: "b.example.com"},
	}
	stats := aggregateHosts(flows)
	if len(stats) != 3 || stats[0].Host != "b.example.com" || stats[0].Count != 3 ||
		stats[1].Count != 2 || stats[2].Host != "c.example.com" {
		t.Fatalf("域名聚合排序不对: %+v", stats)
	}
}

func TestStatusAndSearchMatching(t *testing.T) {
	ok := Flow{Status: 200, URL: "https://api.example.com/v1/users", Method: "GET", Host: "api.example.com"}
	bad := Flow{Status: 0, Err: "connection refused", URL: "http://127.0.0.1:1/x", Method: "POST", Host: "127.0.0.1:1"}
	if !statusMatches(ok, status2xx) || statusMatches(ok, statusFail) || !statusMatches(bad, statusFail) {
		t.Fatal("状态筛选不匹配")
	}
	if !flowMatches(ok, "users") || !flowMatches(ok, "get") || !flowMatches(ok, "200") || !flowMatches(bad, "refused") {
		t.Fatal("搜索匹配不完整")
	}
	if flowMatches(ok, "refused") {
		t.Fatal("不该命中不相关词")
	}
}

func TestFormatSizeAndDuration(t *testing.T) {
	if formatSize(0) != "0 B" || formatSize(1023) != "1023 B" || formatSize(1536) != "1.5 KB" {
		t.Errorf("formatSize 不对: %s %s %s", formatSize(0), formatSize(1023), formatSize(1536))
	}
	if formatDuration(86*time.Millisecond) != "86 ms" || formatDuration(1800*time.Millisecond) != "1.8 s" {
		t.Errorf("formatDuration 不对: %s %s", formatDuration(86*time.Millisecond), formatDuration(1800*time.Millisecond))
	}
}
