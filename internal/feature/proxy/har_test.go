package proxy

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func harSampleFlow() Flow {
	return Flow{
		Start:  time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC),
		Method: "GET", Scheme: "http", Host: "api.example.com", Path: "/v1/users", Query: "page=2&tag=a%20b",
		URL: "http://api.example.com/v1/users?page=2&tag=a%20b", Proto: "HTTP/1.1", Status: 200,
		Duration: 86 * time.Millisecond, RemoteAddr: "93.184.216.34:80",
		Req: Message{
			Headers: []Header{{Name: "Host", Value: "api.example.com"}, {Name: "X-Token", Value: "t1"}},
			Cookies: []Cookie{{Name: "sid", Value: "s1"}},
		},
		Resp: Message{
			Headers:     []Header{{Name: "Content-Type", Value: "application/json"}, {Name: "Set-Cookie", Value: "a=b; Path=/; HttpOnly"}},
			Cookies:     []Cookie{{Name: "a", Value: "b", Path: "/", HTTPOnly: true}},
			ContentType: "application/json",
			Body:        []byte(`{"ok":true}`), BodySize: 11,
		},
	}
}

func TestBuildHAREntries(t *testing.T) {
	first := harSampleFlow()
	first.Start = time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	second := Flow{
		Start: first.Start.Add(5 * time.Second), Method: "POST", Scheme: "https", Host: "api.example.com",
		Path: "/v1/login", URL: "https://api.example.com/v1/login", Proto: "HTTP/1.1",
		Status: 201, Duration: 312 * time.Millisecond, TLS: true, Decrypted: true,
		RemoteAddr: "93.184.216.34:443",
		Req: Message{
			Headers:     []Header{{Name: "Content-Type", Value: "application/json"}},
			ContentType: "application/json", Body: []byte(`{"user":"devbox"}`), BodySize: 16,
		},
		Resp: Message{
			Headers:     []Header{{Name: "Content-Type", Value: "image/png"}},
			ContentType: "image/png", Body: []byte{0x89, 0x50, 0x4e, 0x47}, BodySize: 4,
		},
	}
	tunnel := Flow{
		Start: first.Start.Add(9 * time.Second), Method: "CONNECT", Scheme: "https", Host: "bank.example.com",
		URL: "https://bank.example.com:443", Proto: "HTTP/1.1", TLS: true, Tunnel: true,
		Duration: time.Second, Req: Message{BodySize: 100}, Resp: Message{BodySize: 200},
	}
	failed := Flow{
		Start: first.Start.Add(10 * time.Second), Method: "GET", Scheme: "http", Host: "down.example.com",
		Path: "/x", URL: "http://down.example.com/x", Proto: "HTTP/1.1",
		Err: "connection refused", Duration: 5 * time.Millisecond,
	}

	// 入参按 Store 的顺序：最新在前（failed 最晚，tunnel 次之…first 最早）。
	har := buildHAR([]Flow{failed, tunnel, second, first}, "9.9.9")
	if har.Log.Version != "1.2" || har.Log.Creator.Name != "DevBox" || har.Log.Creator.Version != "9.9.9" {
		t.Fatalf("HAR 头不对: %+v", har.Log)
	}
	if len(har.Log.Entries) != 4 {
		t.Fatalf("entry 数 = %d，想要 4", len(har.Log.Entries))
	}
	// 输出按时间正序：first(10:00:00) → second → tunnel → failed。
	e0 := har.Log.Entries[0]
	if e0.Request.Method != "GET" || !strings.HasPrefix(e0.StartedDateTime, "2026-12-30T10:00:00") {
		t.Fatalf("第一条 entry 不是最早的记录: %+v", e0.Request)
	}
	if e0.Request.URL != first.URL || e0.Response.Status != 200 || e0.Response.StatusText != "OK" {
		t.Errorf("entry 基本字段不对: %+v / %+v", e0.Request, e0.Response)
	}
	if len(e0.Request.QueryString) != 2 || e0.Request.QueryString[1].Value != "a b" {
		t.Errorf("queryString 不对: %+v", e0.Request.QueryString)
	}
	if len(e0.Request.Cookies) != 1 || e0.Request.Cookies[0].Name != "sid" {
		t.Errorf("请求 cookies 不对: %+v", e0.Request.Cookies)
	}
	if len(e0.Response.Cookies) != 1 || !e0.Response.Cookies[0].HTTPOnly || e0.Response.Cookies[0].Path != "/" {
		t.Errorf("响应 cookies 不对: %+v", e0.Response.Cookies)
	}
	if e0.Response.Content.Text != "{\"ok\":true}" || e0.Response.Content.MimeType != "application/json" {
		t.Errorf("JSON content.text 应为原文: %+v", e0.Response.Content)
	}
	if e0.ServerIPAddress != "93.184.216.34" {
		t.Errorf("serverIPAddress = %q", e0.ServerIPAddress)
	}
	if e0.Time < 80 || e0.Timings.Wait < 80 {
		t.Errorf("耗时毫秒不对: time=%v wait=%v", e0.Time, e0.Timings.Wait)
	}
	if e0.Devbox != nil {
		t.Errorf("普通成功请求不应有 _devbox 标记: %+v", e0.Devbox)
	}

	// 第二条：POST 正文 + 二进制响应 base64 + 解密标记。
	e1 := har.Log.Entries[1]
	if e1.Request.PostData == nil || e1.Request.PostData.Text != `{"user":"devbox"}` ||
		e1.Request.PostData.MimeType != "application/json" {
		t.Errorf("postData 不对: %+v", e1.Request.PostData)
	}
	if e1.Response.Status != 201 || e1.Response.Content.Encoding != "base64" ||
		e1.Response.Content.Text != base64.StdEncoding.EncodeToString([]byte{0x89, 0x50, 0x4e, 0x47}) {
		t.Errorf("二进制响应应 base64 导出: %+v", e1.Response)
	}
	if e1.Devbox == nil || !e1.Devbox.Decrypted {
		t.Errorf("解密请求应带 _devbox.decrypted: %+v", e1.Devbox)
	}

	// 第三条：隧道（CONNECT）带 _devbox.tunnel。
	e2 := har.Log.Entries[2]
	if e2.Request.Method != "CONNECT" || e2.Response.Status != 0 {
		t.Errorf("隧道 entry 不对: %+v %+v", e2.Request, e2.Response)
	}
	if e2.Devbox == nil || !e2.Devbox.Tunnel {
		t.Errorf("隧道应带 _devbox.tunnel: %+v", e2.Devbox)
	}

	// 第四条：失败请求带 error。
	e3 := har.Log.Entries[3]
	if e3.Devbox == nil || e3.Devbox.Error != "connection refused" {
		t.Errorf("失败请求应带 _devbox.error: %+v", e3.Devbox)
	}
}

func TestWriteHARFileRoundTrip(t *testing.T) {
	f := sampleFlow()
	har := buildHAR([]Flow{f}, "")
	if har.Log.Creator.Version != "1" {
		t.Errorf("空版本应回落 1，得到 %q", har.Log.Creator.Version)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, harSuggestedName(time.Now()))
	if err := writeHARFile(path, []Flow{f}, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("导出的 HAR 不是合法 JSON: %v", err)
	}
	logObj, ok := decoded["log"].(map[string]any)
	if !ok || logObj["version"] != "1.2" {
		t.Fatalf("导出的 HAR log.version 不对: %v", logObj["version"])
	}
	entries, _ := logObj["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("entries 数 = %d", len(entries))
	}
	if !strings.HasSuffix(path, ".har") {
		t.Errorf("默认文件名应以 .har 结尾: %q", path)
	}
}
