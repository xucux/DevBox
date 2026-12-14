package mcpkit

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// newTestI18n 返回中文词典（测试里核对给人看的文案）。
func newTestI18n(t *testing.T) *kit.I18n {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatalf("加载词典失败: %v", err)
	}
	return i18n
}

// collectSSE 用 readSSE 读完整个输入并收集事件。
func collectSSE(t *testing.T, input string) []sseEvent {
	t.Helper()
	var events []sseEvent
	err := readSSE(context.Background(), strings.NewReader(input), func(event sseEvent) bool {
		events = append(events, event)
		return true
	})
	if err != nil {
		t.Fatalf("readSSE: %v", err)
	}
	return events
}

func TestReadSSELineEndings(t *testing.T) {
	for name, input := range map[string]string{
		"lf":   "event: message\ndata: a\n\ndata: b\n\n",
		"crlf": "event: message\r\ndata: a\r\n\r\ndata: b\r\n\r\n",
		"cr":   "event: message\rdata: a\r\rdata: b\r\r",
	} {
		t.Run(name, func(t *testing.T) {
			events := collectSSE(t, input)
			if len(events) != 2 {
				t.Fatalf("事件数 = %d, want 2: %+v", len(events), events)
			}
			if events[0].Type != "message" || events[0].Data != "a" {
				t.Fatalf("第一条 = %+v", events[0])
			}
			// 第二条没有 event: 行，类型应补成 message。
			if events[1].Type != "message" || events[1].Data != "b" {
				t.Fatalf("第二条 = %+v", events[1])
			}
		})
	}
}

func TestReadSSEMultilineAndComments(t *testing.T) {
	input := ": heartbeat\n\nevent: endpoint\ndata: /messages?x=1\nid: 7\n\ndata: line1\ndata: line2\n\n"
	events := collectSSE(t, input)
	if len(events) != 2 {
		t.Fatalf("事件数 = %d: %+v", len(events), events)
	}
	if events[0].Type != "endpoint" || events[0].Data != "/messages?x=1" || events[0].ID != "7" {
		t.Fatalf("endpoint 事件 = %+v", events[0])
	}
	if events[1].Data != "line1\nline2" {
		t.Fatalf("多行 data 拼接 = %q", events[1].Data)
	}
}

// oneByteReader 每次只吐一个字节，用来验证跨读边界解析。
type oneByteReader struct {
	data string
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	p[0] = r.data[0]
	r.data = r.data[1:]
	return 1, nil
}

func TestReadSSEOneByteAtATime(t *testing.T) {
	source := &oneByteReader{data: "event: message\r\ndata: 中文\n\n: ping\n\ndata: tail"}
	var events []sseEvent
	err := readSSE(context.Background(), source, func(event sseEvent) bool {
		events = append(events, event)
		return true
	})
	if err != nil {
		t.Fatalf("readSSE: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("事件数 = %d: %+v", len(events), events)
	}
	if events[0].Data != "中文" || events[0].Type != "message" {
		t.Fatalf("第一条 = %+v", events[0])
	}
	// 文件尾没有空行，也要把最后一条交出来。
	if events[1].Data != "tail" {
		t.Fatalf("EOF 前最后一条 = %+v", events[1])
	}
}

func TestReadSSELongLine(t *testing.T) {
	huge := strings.Repeat("x", sseMaxLineBytes+16)
	err := readSSE(context.Background(), strings.NewReader("data: "+huge),
		func(sseEvent) bool { return true })
	if err == nil {
		t.Fatal("超长行应报错")
	}
	if !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("错误 = %v", err)
	}
}

func TestReadSSEStopsWhenEmitReturnsFalse(t *testing.T) {
	seen := 0
	err := readSSE(context.Background(), strings.NewReader("data: a\n\ndata: b\n\n"), func(sseEvent) bool {
		seen++
		return false
	})
	if err != nil {
		t.Fatalf("readSSE: %v", err)
	}
	if seen != 1 {
		t.Fatalf("emit 调用次数 = %d, want 1", seen)
	}
}
