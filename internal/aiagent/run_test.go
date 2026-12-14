package aiagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

// fakeExecutor 记录模型要求的工具调用，返回预置文本。
type fakeExecutor struct {
	mu     sync.Mutex
	calls  []string
	args   []string
	text   string
	isErr  bool
	err    error
	closed bool
}

func (f *fakeExecutor) Call(_ context.Context, tool MCPTool, args json.RawMessage) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, tool.Tool.Name)
	f.args = append(f.args, string(args))
	return f.text, f.isErr, f.err
}

func (f *fakeExecutor) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

// fakeLLM 按请求次序返回预设响应，并记下每次请求体。
type fakeLLM struct {
	mu      sync.Mutex
	bodies  []map[string]any
	replies []string
	stream  bool
	status  int
}

func (f *fakeLLM) server(t *testing.T) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("请求体不是 JSON: %v", err)
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		index := len(f.bodies) - 1
		status := f.status
		stream := f.stream
		reply := ""
		if index < len(f.replies) {
			reply = f.replies[index]
		}
		f.mu.Unlock()

		if status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
			return
		}
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, reply)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func (f *fakeLLM) request(t *testing.T, index int) map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if index >= len(f.bodies) {
		t.Fatalf("第 %d 次请求不存在（共 %d 次）", index, len(f.bodies))
	}
	return f.bodies[index]
}

// toolsetFor 造一个含单个工具的集合，名字用 exposeName 的真实规则。
func toolsetFor(t *testing.T, serverID, serverName, tool string) Toolset {
	t.Helper()
	catalog := OpenCatalog("")
	catalog.store(serverID, CatalogEntry{Tools: []mcpkit.Tool{{
		Name:        tool,
		Description: "Read a file",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
	}}})
	return BuildToolset([]core.MCPServer{{ID: serverID, Name: serverName, URL: "http://x", Enabled: true}}, catalog)
}

// OpenAI：先要工具，拿到结果后再给最终回答。请求体要按协议回填。
func TestRunOpenAIToolLoop(t *testing.T) {
	set := toolsetFor(t, "s1", "files", "read_file")
	exposed := set.Tools[0].Exposed
	llm := &fakeLLM{replies: []string{
		fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":"我看一下","tool_calls":[{"id":"call_1","type":"function","function":{"name":%q,"arguments":"{\"path\":\"D:\\\\a.txt\"}"}}]}}]}`, exposed),
		`{"choices":[{"message":{"role":"assistant","content":"文件里是 hello"}}]}`,
	}}
	server := llm.server(t)

	exec := &fakeExecutor{text: "hello"}
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: server.URL},
		Model:    "gpt",
		Messages: []ChatMessage{{Role: RoleUser, Content: "读一下 a.txt"}},
		Toolset:  set,
		Executor: exec,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Rounds != 2 || !strings.Contains(result.Text, "文件里是 hello") {
		t.Fatalf("轮次/最终文本不对: %+v", result)
	}
	if len(result.Calls) != 1 || result.Calls[0].Text != "hello" {
		t.Fatalf("调用记录不对: %+v", result.Calls)
	}
	if len(exec.calls) != 1 || exec.calls[0] != "read_file" {
		t.Fatalf("执行器收到的工具不对: %+v", exec.calls)
	}
	if !exec.closed {
		t.Fatal("整轮结束应关闭执行器")
	}

	// 第一次请求必须带 tools + tool_choice。
	first := llm.request(t, 0)
	if _, ok := first["tools"]; !ok {
		t.Fatal("请求里没有 tools")
	}
	if first["tool_choice"] != "auto" {
		t.Fatalf("tool_choice = %v", first["tool_choice"])
	}

	// 第二次请求要带上「助手调工具」与「工具结果」两条消息。
	second := llm.request(t, 1)
	messages, _ := second["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("第二次请求应有 3 条消息，实际 %d: %+v", len(messages), messages)
	}
	assistant, _ := messages[1].(map[string]any)
	if assistant["role"] != "assistant" {
		t.Fatalf("第二条应是 assistant: %+v", assistant)
	}
	if _, ok := assistant["tool_calls"]; !ok {
		t.Fatalf("assistant 消息缺 tool_calls: %+v", assistant)
	}
	toolMsg, _ := messages[2].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" {
		t.Fatalf("工具结果消息不对: %+v", toolMsg)
	}
	if toolMsg["content"] != "hello" {
		t.Fatalf("工具结果内容不对: %v", toolMsg["content"])
	}
}

// OpenAI 流式：arguments 会被拆成多个分片，必须按 index 累加。
func TestRunOpenAIStreamFragmentedArguments(t *testing.T) {
	set := toolsetFor(t, "s1", "files", "read_file")
	exposed := set.Tools[0].Exposed
	chunk := func(delta string) string {
		return "data: " + delta + "\n\n"
	}
	var body strings.Builder
	body.WriteString(chunk(fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":%q,"arguments":"{\"pa"}}]}}]}`, exposed)))
	body.WriteString(chunk(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a"}}]}}]}`))
	body.WriteString(chunk(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":".txt\"}"}}]}}]}`))
	body.WriteString(chunk(`[DONE]`))
	llm := &fakeLLM{stream: true, replies: []string{body.String(),
		"data: {\"choices\":[{\"delta\":{\"content\":\"好了\"}}]}\n\ndata: [DONE]\n\n"}}
	server := llm.server(t)

	exec := &fakeExecutor{text: "ok"}
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: server.URL},
		Model:    "gpt",
		Messages: []ChatMessage{{Role: RoleUser, Content: "读"}},
		Toolset:  set,
		Stream:   true,
		Executor: exec,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(exec.args) != 1 {
		t.Fatalf("应执行一次工具: %+v", exec.args)
	}
	var args map[string]string
	if err := json.Unmarshal([]byte(exec.args[0]), &args); err != nil {
		t.Fatalf("参数没有被完整拼起来: %q (%v)", exec.args[0], err)
	}
	if args["path"] != "a.txt" {
		t.Fatalf("参数内容不对: %+v", args)
	}
	if !strings.Contains(result.Text, "好了") {
		t.Fatalf("最终文本丢了: %q", result.Text)
	}
}

// Anthropic：tool_use 必须是 content 块、input 是对象；tool_result 要合并进一条 user 消息。
func TestRunAnthropicToolLoop(t *testing.T) {
	set := toolsetFor(t, "s1", "files", "read_file")
	exposed := set.Tools[0].Exposed
	llm := &fakeLLM{replies: []string{
		fmt.Sprintf(`{"content":[{"type":"text","text":"我看看"},{"type":"tool_use","id":"toolu_1","name":%q,"input":{"path":"a.txt"}}]}`, exposed),
		`{"content":[{"type":"text","text":"内容是 hello"}]}`,
	}}
	server := llm.server(t)

	exec := &fakeExecutor{text: "hello"}
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: core.AIProvider{Type: core.AIProtocolAnthropic, BaseURL: server.URL},
		Model:    "claude",
		Messages: []ChatMessage{{Role: RoleUser, Content: "读一下"}},
		Toolset:  set,
		Executor: exec,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Rounds != 2 || !strings.Contains(result.Text, "内容是 hello") {
		t.Fatalf("结果不对: %+v", result)
	}

	second := llm.request(t, 1)
	messages, _ := second["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("应有三条消息（user/assistant/user），实际 %d", len(messages))
	}
	assistant, _ := messages[1].(map[string]any)
	blocks, _ := assistant["content"].([]any)
	found := false
	for _, block := range blocks {
		item, _ := block.(map[string]any)
		if item["type"] == "tool_use" {
			found = true
			if item["id"] != "toolu_1" || item["name"] != exposed {
				t.Fatalf("tool_use 块不对: %+v", item)
			}
			input, _ := item["input"].(map[string]any)
			if input["path"] != "a.txt" {
				t.Fatalf("input 应是对象: %+v", item["input"])
			}
		}
	}
	if !found {
		t.Fatalf("assistant 里没有 tool_use 块: %+v", blocks)
	}
	last, _ := messages[2].(map[string]any)
	if last["role"] != "user" {
		t.Fatalf("tool_result 应放在 user 消息里: %+v", last)
	}
	results, _ := last["content"].([]any)
	if len(results) != 1 {
		t.Fatalf("应合并成一个 tool_result 块: %+v", results)
	}
	block, _ := results[0].(map[string]any)
	if block["type"] != "tool_result" || block["tool_use_id"] != "toolu_1" {
		t.Fatalf("tool_result 块不对: %+v", block)
	}
}

// 模型点名一个不存在的工具：不要崩，回填一句可读的错误让它换路。
func TestRunUnknownToolIsFedBack(t *testing.T) {
	set := toolsetFor(t, "s1", "files", "read_file")
	llm := &fakeLLM{replies: []string{
		`{"choices":[{"message":{"content":"","tool_calls":[{"id":"c1","function":{"name":"mcp__nope__x","arguments":"{}"}}]}}]}`,
		`{"choices":[{"message":{"content":"换个办法"}}]}`,
	}}
	server := llm.server(t)
	exec := &fakeExecutor{text: "should not run"}
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: server.URL},
		Model:    "gpt",
		Messages: []ChatMessage{{Role: RoleUser, Content: "读"}},
		Toolset:  set,
		Executor: exec,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) != 0 {
		t.Fatalf("未知工具不该被执行: %+v", exec.calls)
	}
	if len(result.Calls) != 1 || !result.Calls[0].IsError || result.Calls[0].Err == "" {
		t.Fatalf("应记录一次失败调用: %+v", result.Calls)
	}
	second := llm.request(t, 1)
	messages, _ := second["messages"].([]any)
	last, _ := messages[len(messages)-1].(map[string]any)
	if last["role"] != "tool" || !strings.Contains(fmt.Sprint(last["content"]), "未知工具") {
		t.Fatalf("回填内容不对: %+v", last)
	}
}

// 用户拒绝：执行器不应被调用，模型收到「用户拒绝」。
func TestRunConfirmRejected(t *testing.T) {
	set := toolsetFor(t, "s1", "files", "read_file")
	exposed := set.Tools[0].Exposed
	llm := &fakeLLM{replies: []string{
		fmt.Sprintf(`{"choices":[{"message":{"content":"","tool_calls":[{"id":"c1","function":{"name":%q,"arguments":"{}"}}]}}]}`, exposed),
		`{"choices":[{"message":{"content":"好的，不做"}}]}`,
	}}
	server := llm.server(t)
	exec := &fakeExecutor{text: "should not run"}
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider: core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: server.URL},
		Model:    "gpt",
		Messages: []ChatMessage{{Role: RoleUser, Content: "读"}},
		Toolset:  set,
		Confirm:  func(context.Context, ToolCall, MCPTool) bool { return false },
		Executor: exec,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) != 0 {
		t.Fatalf("拒绝后不该执行: %+v", exec.calls)
	}
	if len(result.Calls) != 1 || !result.Calls[0].Rejected {
		t.Fatalf("应记录一次被拒绝的调用: %+v", result.Calls)
	}
}

// 轮数上限：到顶就停，并标记 Exceeded（界面据此提示还能继续）。
func TestRunMaxRounds(t *testing.T) {
	set := toolsetFor(t, "s1", "files", "read_file")
	exposed := set.Tools[0].Exposed
	reply := fmt.Sprintf(`{"choices":[{"message":{"content":"","tool_calls":[{"id":"c1","function":{"name":%q,"arguments":"{}"}}]}}]}`, exposed)
	llm := &fakeLLM{replies: []string{reply, reply, reply, reply}}
	server := llm.server(t)
	exec := &fakeExecutor{text: "again"}
	result, err := Run(context.Background(), server.Client(), RunRequest{
		Provider:  core.AIProvider{Type: core.AIProtocolOpenAI, BaseURL: server.URL},
		Model:     "gpt",
		Messages:  []ChatMessage{{Role: RoleUser, Content: "读"}},
		Toolset:   set,
		Executor:  exec,
		MaxRounds: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Exceeded {
		t.Fatalf("应标记达到上限: %+v", result)
	}
	if result.Rounds != 3 {
		t.Fatalf("MaxRounds=2 时应发 3 轮（0/1/2），实际 %d", result.Rounds)
	}
}

// 执行器要真的连上服务器、调工具、把 content 转成文本。
func TestMCPExecutorCallsTool(t *testing.T) {
	const version = "2026-07-28"
	var called []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		if err := json.Unmarshal(raw, &request); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		reply := func(result any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		}
		switch request.Method {
		case "server/discover":
			reply(map[string]any{
				"supportedVersions": []string{version},
				"capabilities":      map[string]any{"tools": map[string]any{}},
				"_meta": map[string]any{
					"io.modelcontextprotocol/serverInfo": map[string]string{"name": "stub", "version": "1"},
				},
			})
		case "tools/call":
			called = append(called, request.Params.Name+":"+string(request.Params.Arguments))
			reply(map[string]any{"content": []map[string]any{{"type": "text", "text": "文件内容：" + request.Params.Name}}})
		default:
			reply(map[string]any{})
		}
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	servers := []core.MCPServer{{ID: "s1", Name: "files", URL: server.URL, Transport: "auto", Enabled: true, TimeoutS: 5}}
	exec := NewMCPExecutor(servers, nil, "test", nil)
	defer exec.Close()

	tool := MCPTool{ServerID: "s1", ServerName: "files", Tool: mcpkit.Tool{Name: "read_file"}}
	text, isError, err := exec.Call(context.Background(), tool, json.RawMessage(`{"path":"a.txt"}`))
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if isError || !strings.Contains(text, "文件内容：read_file") {
		t.Fatalf("结果转换不对: %q (isError=%v)", text, isError)
	}
	if len(called) != 1 || called[0] != `read_file:{"path":"a.txt"}` {
		t.Fatalf("发出去的工具调用不对: %+v", called)
	}

	// 再调一次应复用同一条会话（不重新握手）。
	if _, _, err := exec.Call(context.Background(), tool, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if len(called) != 2 {
		t.Fatalf("第二次调用没发出去: %+v", called)
	}
}
