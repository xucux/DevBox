package aiagent

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"time"
	"unicode/utf8"
)

// 追踪日志方向：一次 HTTP 交换记「请求」「响应」两条。
const (
	TraceRequest  = "req"
	TraceResponse = "resp"
)

// 追踪明文上限：单条请求/响应最多保留 16KB；单条消息的 content 等长字段最多 800 字。
// 200 条 × 16KB 封顶约 3.2MB，界面虚拟化列表 + 按需展开，不会把窗口线程拖死。
const (
	traceBodyMax    = 16 << 10
	traceContentMax = 800
)

// TraceEntry 是一次模型 HTTP 交换的明文追踪记录。
//
// 这里只定义「记什么」，不定义怎么存：界面侧（aichat）用环形缓冲只留最近 200 条。
type TraceEntry struct {
	At        time.Time
	Dir       string // TraceRequest / TraceResponse
	Method    string
	URL       string
	Status    int
	ElapsedMS int64
	Bytes     int
	Body      string
	Err       string
}

// traceClipKeys 是请求体里允许截断的超长文本字段（messages[].content、Responses 的 input/instructions 等）。
var traceClipKeys = map[string]bool{
	"content":      true,
	"text":         true,
	"system":       true,
	"instructions": true,
	"arguments":    true,
}

// TraceRequestBody 把最终发出去的 JSON 请求体整理成「明文」追踪文本：
// 解析后递归截断超长 content 等字段（保留开头并标注省略字数），再缩进美化，最后整体限长。
func TraceRequestBody(raw []byte) string {
	text := string(raw)
	var value any
	if json.Unmarshal(raw, &value) == nil {
		clipTraceValue(value)
		if pretty, err := json.MarshalIndent(value, "", "  "); err == nil {
			text = string(pretty)
		}
	}
	return traceBodyText(text, len(text))
}

// TraceResponseBody 把已读到的响应头段与总字节数整理成明文追踪文本（超长标注截断）。
func TraceResponseBody(head string, total int) string {
	return traceBodyText(head, total)
}

// clipTraceValue 递归截断 JSON 里超长的 content/text 字符串字段。
func clipTraceValue(value any) {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if text, ok := child.(string); ok && traceClipKeys[key] {
				node[key] = clipTraceRunes(text, traceContentMax)
				continue
			}
			clipTraceValue(child)
		}
	case []any:
		for _, child := range node {
			clipTraceValue(child)
		}
	}
}

// clipTraceRunes 按字符（rune）保留前 max 个，并标注省略字数。
func clipTraceRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max || max <= 0 {
		return text
	}
	return string(runes[:max]) + "…（省略 " + strconv.Itoa(len(runes)-max) + " 字）"
}

// traceBodyText 把已保留的头部文本与原始总字节数整理成最终明文；超长或已读不全时标注截断。
func traceBodyText(head string, total int) string {
	if total <= 0 {
		total = len(head)
	}
	if len(head) <= traceBodyMax && total <= len(head) {
		return head
	}
	cut := len(head)
	if cut > traceBodyMax {
		cut = traceBodyMax
	}
	// 截在 UTF-8 字符边界上，避免把中文截成半个字（cut 等于 len(head) 时无需回退）。
	if cut < len(head) {
		for cut > 0 && !utf8.RuneStart(head[cut]) {
			cut--
		}
	}
	return head[:cut] + "\n…（已截断，原始 " + strconv.Itoa(total) + " 字节）"
}

// traceBody 包装响应体：Read 时保留头部明文（最多 traceBodyMax）并统计总字节数，
// EOF 或 Close 时回调一次 emit（流式 SSE 与非流式 JSON 都走这里）。
type traceBody struct {
	rc    io.ReadCloser
	buf   bytes.Buffer
	total int
	done  bool
	emit  func(head string, total int)
}

func (t *traceBody) Read(p []byte) (int, error) {
	n, err := t.rc.Read(p)
	if n > 0 {
		t.total += n
		if room := traceBodyMax - t.buf.Len(); room > 0 {
			if n > room {
				t.buf.Write(p[:room])
			} else {
				t.buf.Write(p[:n])
			}
		}
	}
	if err != nil {
		t.finish()
	}
	return n, err
}

func (t *traceBody) Close() error {
	t.finish()
	return t.rc.Close()
}

func (t *traceBody) finish() {
	if t.done {
		return
	}
	t.done = true
	if t.emit != nil {
		t.emit(t.buf.String(), t.total)
	}
}

// newTraceBody 给响应体套上追踪层；emit 只会被调用一次。
func newTraceBody(rc io.ReadCloser, emit func(head string, total int)) io.ReadCloser {
	if emit == nil {
		return rc
	}
	return &traceBody{rc: rc, emit: emit}
}
