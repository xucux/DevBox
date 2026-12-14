package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

func TestLogRingWraps(t *testing.T) {
	ring := newLogRing()
	for i := 0; i < logLimit+5; i++ {
		ring.add(mcpkit.LogEntry{Method: "m" + itoa(i)})
	}
	entries := ring.entries()
	if len(entries) != logLimit {
		t.Fatalf("条数 = %d, want %d", len(entries), logLimit)
	}
	// 最旧的 5 条被覆盖，第一条应是 m5，最后一条是 m504。
	if entries[0].Method != "m5" {
		t.Fatalf("第一条 = %q, want m5", entries[0].Method)
	}
	if entries[len(entries)-1].Method != "m"+itoa(logLimit+4) {
		t.Fatalf("最后一条 = %q", entries[len(entries)-1].Method)
	}
}

func TestLogClipPayload(t *testing.T) {
	text := strings.Repeat("x", logPayloadMax+10)
	clipped := mcpkit.ClipPayload(text)
	if len(clipped) <= logPayloadMax {
		t.Fatalf("没有截断: %d", len(clipped))
	}
	if !strings.Contains(clipped, "已截断") {
		t.Fatalf("截断标记缺失: %q", clipped[len(clipped)-40:])
	}
}

func TestMaskPayload(t *testing.T) {
	input := `{"authorization":"Bearer abcdef123456","params":{"apiKey":"secret-value","text":"hello"}}`
	masked := mcpkit.MaskPayload(input)
	if strings.Contains(masked, "abcdef123456") || strings.Contains(masked, "secret-value") {
		t.Fatalf("凭据没有打码: %s", masked)
	}
	if !strings.Contains(masked, "hello") {
		t.Fatalf("普通内容不该被改动: %s", masked)
	}
	if !strings.Contains(masked, "Bearer ••••") {
		t.Fatalf("Bearer 前缀应保留: %s", masked)
	}
}

func TestRedactURL(t *testing.T) {
	got := mcpkit.RedactURL("http://host/mcp?token=abc&x=1")
	if strings.Contains(got, "abc") {
		t.Fatalf("查询串凭据没有打码: %s", got)
	}
	if !strings.Contains(got, "x=1") {
		t.Fatalf("普通参数不该被改动: %s", got)
	}
	if got := mcpkit.RedactText("连接 http://host/mcp?token=abc 失败"); strings.Contains(got, "abc") {
		t.Fatalf("mcpkit.RedactText 没打码: %s", got)
	}
}

func TestExportLogs(t *testing.T) {
	root := t.TempDir()
	feature := New(Deps{Paths: core.Paths{Root: root}})
	feature.logs.add(mcpkit.LogEntry{At: time.Now(), Dir: mcpkit.DirRequest, Method: "tools/list",
		Payload: `{"authorization":"Bearer topsecret"}`})

	path, err := feature.exportLogs()
	if err != nil {
		t.Fatalf("exportLogs: %v", err)
	}
	if !strings.HasPrefix(path, root) {
		t.Fatalf("导出路径 = %q，应在 %q 下", path, root)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取导出文件: %v", err)
	}
	var payload struct {
		Entries []struct {
			Method  string `json:"method"`
			Payload string `json:"payload"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("导出不是合法 JSON: %v", err)
	}
	if len(payload.Entries) != 1 || payload.Entries[0].Method != "tools/list" {
		t.Fatalf("导出内容 = %+v", payload.Entries)
	}
	if strings.Contains(string(raw), "topsecret") {
		t.Fatal("导出文件里还有明文凭据")
	}
}

func TestSecretAccountDiffersByURL(t *testing.T) {
	first := headerSecretAccount("http://a/mcp", "Authorization")
	second := headerSecretAccount("http://b/mcp", "Authorization")
	if first == second {
		t.Fatal("不同服务器的同名头不该共用密钥链账号")
	}
	if !strings.Contains(first, "authorization") {
		t.Fatalf("账号应带小写头名: %q", first)
	}
}

func TestParseHeaderLines(t *testing.T) {
	headers := parseHeaderLines("Authorization: Bearer x\r\nX-Trace: 1\r\n# 注释\n坏行")
	if len(headers) != 2 {
		t.Fatalf("解析结果 = %+v", headers)
	}
	if headers[0].Name != "Authorization" || headers[0].Value != "Bearer x" {
		t.Fatalf("第一条 = %+v", headers[0])
	}
	// 凭据头的值不落配置：回填显示打码占位。
	lines := formatHeaderLines([]core.MCPHeader{{Name: "Authorization"}, {Name: "X-Trace", Value: "1"}})
	if !strings.Contains(lines, "Authorization: "+maskedValue) {
		t.Fatalf("凭据头应打码: %q", lines)
	}
	if !strings.Contains(lines, "X-Trace: 1") {
		t.Fatalf("普通头应保留值: %q", lines)
	}
}
