//go:build visual

package aichat

import (
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
)

// 追踪日志弹窗基线：展开一条请求明文 + 一条 400 错误响应。
func TestRenderTraceDialog(t *testing.T) {
	f, _ := redesignFeature(t)
	f.providerID, f.modelID = "p1", "chat-high"
	f.syncThinkingDefaults()
	f.ensureSession()
	f.resetMessageList()
	f.trace.add(aiagent.TraceEntry{
		At: time.Now(), Dir: aiagent.TraceRequest, Method: "POST",
		URL: "https://chat.example.com/v1/chat/completions", Bytes: 1024,
		Body: "{\n  \"model\": \"qwen3.5-9b\",\n  \"stream\": true,\n  \"messages\": [\n    {\"role\": \"user\", \"content\": \"你好\"}\n  ]\n}",
	})
	f.trace.add(aiagent.TraceEntry{
		At: time.Now(), Dir: aiagent.TraceResponse, Method: "POST",
		URL: "https://chat.example.com/v1/chat/completions", Status: 200, ElapsedMS: 320, Bytes: 860,
		Body: "data: {\"choices\":[{\"delta\":{\"content\":\"你好！\"}}]}\n\ndata: [DONE]",
	})
	f.trace.add(aiagent.TraceEntry{
		At: time.Now(), Dir: aiagent.TraceResponse, Method: "POST",
		URL: "https://chat.example.com/v1/chat/completions", Status: 400, ElapsedMS: 12, Bytes: 140,
		Body: `{"error":{"message":"messages must be a non-empty list. (parameter=messages)","type":"BadRequestError","code":400}}`,
	})
	f.traceExpanded[1] = true
	f.traceOpen = true
	f.resetTraceList()

	session := openVisualSession(t, f, 1180, 760)
	if !session.HasText("AI 聊天追踪日志") || !session.HasText("400") || !session.HasText(strings.TrimSpace(`"model"`)) {
		t.Fatal("追踪日志弹窗未渲染")
	}
	saveVisual(t, session, "aichat-trace-log.png")
}
