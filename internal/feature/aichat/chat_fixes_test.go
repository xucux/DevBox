package aichat

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
)

// 环形缓冲只留最近 200 条，旧→新顺序，Sequence 单调递增；清空后归零。
func TestTraceRingKeepsLatest200(t *testing.T) {
	var ring traceRing
	for i := 0; i < 250; i++ {
		ring.add(aiagent.TraceEntry{Dir: aiagent.TraceRequest, Body: fmt.Sprintf("n=%d", i)})
	}
	if ring.len() != traceLimit {
		t.Fatalf("条数 = %d，want %d", ring.len(), traceLimit)
	}
	records := ring.entries()
	if len(records) != traceLimit {
		t.Fatalf("快照条数 = %d", len(records))
	}
	if records[0].Entry.Body != "n=50" || records[len(records)-1].Entry.Body != "n=249" {
		t.Fatalf("应保留最近 200 条（n=50..249），实际首尾 %q / %q", records[0].Entry.Body, records[len(records)-1].Entry.Body)
	}
	for i := 1; i < len(records); i++ {
		if records[i].Seq <= records[i-1].Seq {
			t.Fatalf("Seq 未递增: %d <= %d", records[i].Seq, records[i-1].Seq)
		}
	}
	ring.clear()
	if ring.len() != 0 || len(ring.entries()) != 0 {
		t.Fatal("clear 后应清空")
	}
	ring.add(aiagent.TraceEntry{Body: "after"})
	if got := ring.entries(); len(got) != 1 || got[0].Entry.Body != "after" || got[0].Seq <= records[len(records)-1].Seq {
		t.Fatalf("clear 后新条目不对: %+v", got)
	}
}

// 长用户消息 / 长工具卡不能把聊天列的最小宽度顶大：左会话栏保持 226、发送按钮留在窗口内。
func TestLongChatContentKeepsSidebar(t *testing.T) {
	f, _ := redesignFeature(t)
	f.providerID, f.modelID = "p1", "chat-high"
	f.syncThinkingDefaults()
	f.ensureSession()
	f.messages = []Message{
		{ID: "u1", Role: roleUser, Content: strings.Repeat("很长的一句话没有空格不断开来测试换行", 20)},
		{ID: "a1", Role: roleAssistant, Content: "收到", Calls: []ToolActivity{{
			ID: "c1", Name: "long_tool_name", Server: "本地文件",
			Args:  `{"path":"` + strings.Repeat("a/b/c/", 40) + `"}`,
			Text:  strings.Repeat("result line without spaces ", 20) + "\n" + strings.Repeat("y", 200),
			State: CallDone, Elapsed: 182 * time.Millisecond,
		}}},
	}
	f.resetMessageList()

	session := openChatSession(t, f, 720)
	newHit, err := session.Locate("新建")
	if err != nil {
		t.Fatalf("找不到新建按钮: %v", err)
	}
	if newHit.Bounds.X < 130 {
		t.Fatalf("左会话栏被长内容挤窄：新建按钮 x=%v（应约 144）", newHit.Bounds.X)
	}
	sendHit, err := session.Locate("发送")
	if err != nil {
		t.Fatalf("找不到发送按钮: %v", err)
	}
	if right := sendHit.Bounds.X + sendHit.Bounds.Width; right > 1180 {
		t.Fatalf("发送按钮溢出窗口：right=%v", right)
	}
}

// waitChatIdle 等后台 goroutine 回写完成。
func waitChatIdle(t *testing.T, f *Feature) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for f.sending && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if f.sending {
		t.Fatal("发送未在超时内完成")
	}
}

// 发出去的 messages 必须包含本轮提问：首条不为空，后续轮含完整历史，顺序正确。
func TestSendChatHistoryIncludesCurrentPrompt(t *testing.T) {
	var bodies []map[string]any
	replies := []string{"回答一", "回答二"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("请求体不是 JSON: %v", err)
		}
		idx := len(bodies)
		bodies = append(bodies, body)
		reply := ""
		if idx < len(replies) {
			reply = replies[idx]
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"`+reply+`"}}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	}))
	defer server.Close()

	f, cfg := redesignFeature(t)
	cfg.AIChat.Providers[0].BaseURL = server.URL
	f.deps.Client = server.Client()
	f.deps.LoadSecret = func(string, string) ([]byte, error) { return []byte("sk-test"), nil }
	f.providerID, f.modelID = "p1", "chat-high"
	f.mode = core.AIChatModeHTTP
	f.syncThinkingDefaults()

	f.input = "第一问"
	f.sendChat()
	waitChatIdle(t, f)

	if len(bodies) != 1 {
		t.Fatalf("应发出 1 次请求，实际 %d", len(bodies))
	}
	first := requestMessages(t, bodies[0])
	if len(first) != 1 || first[0][0] != "user" || first[0][1] != "第一问" {
		t.Fatalf("首条请求 messages 应只含本轮提问，实际 %v", first)
	}

	// 追踪日志：本次 HTTP 交换留下请求 + 响应两条明文。
	if f.trace.len() != 2 {
		t.Fatalf("追踪日志应记 2 条，实际 %d", f.trace.len())
	}
	records := f.trace.entries()
	if records[0].Entry.Dir != aiagent.TraceRequest || !strings.Contains(records[0].Entry.Body, "第一问") {
		t.Fatalf("请求追踪缺少本轮提问: %+v", records[0].Entry)
	}
	if records[1].Entry.Dir != aiagent.TraceResponse || records[1].Entry.Status != 200 ||
		!strings.Contains(records[1].Entry.Body, "回答一") {
		t.Fatalf("响应追踪不对: %+v", records[1].Entry)
	}

	f.input = "第二问"
	f.sendChat()
	waitChatIdle(t, f)

	if len(bodies) != 2 {
		t.Fatalf("应发出 2 次请求，实际 %d", len(bodies))
	}
	second := requestMessages(t, bodies[1])
	if len(second) != 3 ||
		second[0][0] != "user" || second[0][1] != "第一问" ||
		second[1][0] != "assistant" || second[1][1] != "回答一" ||
		second[2][0] != "user" || second[2][1] != "第二问" {
		t.Fatalf("第二轮历史不完整（上下文应逐轮累积且不含占位/思考）: %v", second)
	}
}

// requestMessages 把请求体里的 messages 压成 [role, content] 列表。
func requestMessages(t *testing.T, body map[string]any) [][2]string {
	t.Helper()
	raw, ok := body["messages"].([]any)
	if !ok {
		t.Fatalf("请求体缺少 messages: %v", body)
	}
	out := make([][2]string, 0, len(raw))
	for _, item := range raw {
		msg, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("messages 项格式不对: %v", item)
		}
		role, _ := msg["role"].(string)
		content, _ := msg["content"].(string)
		out = append(out, [2]string{role, content})
	}
	return out
}

// 发送中新建/切换会话：旧请求被取消、sending 立即复位，迟到结果不污染新会话的工作副本。
func TestSwitchSessionAbortsInFlightSend(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-release
	}))
	defer server.Close()

	f, cfg := redesignFeature(t)
	cfg.AIChat.Providers[0].BaseURL = server.URL
	f.deps.Client = server.Client()
	f.deps.LoadSecret = func(string, string) ([]byte, error) { return []byte("sk-test"), nil }
	f.providerID, f.modelID = "p1", "chat-high"
	f.mode = core.AIChatModeHTTP
	f.syncThinkingDefaults()

	f.ensureSession()
	oldID := f.sessionID
	f.input = "在途提问"
	f.sendChat()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("请求未发出")
	}

	f.newSession()
	if f.sending || f.cancel != nil {
		t.Fatal("新建会话后应取消在途请求并释放 sending")
	}
	if f.sessionID == oldID || len(f.messages) != 0 {
		t.Fatalf("应切到新的空会话: sessionID=%q messages=%d", f.sessionID, len(f.messages))
	}
	// 旧会话保留已发出的提问（含空占位，chatMessages 会跳过）。
	if idx := f.sessionIndex(oldID); idx < 0 || len(f.sessions[idx].Messages) != 2 {
		t.Fatalf("旧会话应已落盘当前进度: %+v", f.sessions)
	}

	// 放开卡住的 handler，等旧请求 goroutine 收尾：迟到的回调必须被 runID 校验丢弃，不能写进新会话。
	close(release)
	time.Sleep(80 * time.Millisecond)
	if len(f.messages) != 0 || f.sending {
		t.Fatalf("迟到结果污染了新会话: messages=%d sending=%v", len(f.messages), f.sending)
	}
}

// 聊天页工具条的追踪日志入口：打开弹窗、列出记录、点标题展开明文 body。
func TestTraceDialogShowsEntries(t *testing.T) {
	f, _ := redesignFeature(t)
	f.providerID, f.modelID = "p1", "chat-high"
	f.syncThinkingDefaults()
	f.ensureSession()
	f.resetMessageList()
	f.trace.add(aiagent.TraceEntry{
		At: time.Now(), Dir: aiagent.TraceRequest, Method: "POST", URL: "https://chat.example.com/v1/chat/completions",
		Body: "{\n  \"messages\": [\"请求体明文\"]\n}",
	})
	f.trace.add(aiagent.TraceEntry{
		At: time.Now(), Dir: aiagent.TraceResponse, Method: "POST", URL: "https://chat.example.com/v1/chat/completions",
		Status: 200, Body: "data: {\"choices\":[]}\n\ndata: [DONE]",
	})

	session := openChatSession(t, f, 720)
	if !session.HasText("追踪日志 2") {
		t.Fatal("聊天工具条缺少追踪日志入口")
	}
	if err := session.ClickLabel("追踪日志 2"); err != nil {
		t.Fatalf("点击追踪日志入口失败: %v", err)
	}
	if err := session.Wait(150 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"AI 聊天追踪日志", "请求", "响应", "https://chat.example.com/v1/chat/completions"} {
		if !session.HasText(text) {
			t.Fatalf("追踪日志弹窗缺少文本：%q", text)
		}
	}

	// 点击第一条摘要展开请求体明文。
	records := f.trace.entries()
	header := f.traceHeader(records[0].Entry)
	if err := session.ClickLabel(header); err != nil {
		t.Fatalf("点击追踪条目失败: %v", err)
	}
	if err := session.Wait(150 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("请求体明文") {
		t.Fatal("展开后应显示请求体明文")
	}
}
