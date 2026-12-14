package aiagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/xucux/devbox/internal/core"
)

// 消息角色。
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// ChatMessage 是发给供应商的一条消息。
type ChatMessage struct {
	Role    string
	Content string
}

// ChatRequest 是一次对话请求。
type ChatRequest struct {
	Provider    core.AIProvider
	APIKey      string
	Model       string
	Messages    []ChatMessage
	Temperature float64
	Stream      bool
	MaxTokens   int
}

// Chat 调用供应商并返回完整回复；流式模式下每收到一段增量就调用 onDelta。
//
// onDelta 在调用方 goroutine 上执行，可能不在窗口线程；调用方自行切线程。
func Chat(ctx context.Context, client *http.Client, req ChatRequest, onDelta func(string)) (string, error) {
	if strings.TrimSpace(req.Provider.BaseURL) == "" {
		return "", fmt.Errorf("供应商未配置 Base URL")
	}
	if strings.TrimSpace(req.Model) == "" {
		return "", fmt.Errorf("未选择模型")
	}
	if client == nil {
		client = http.DefaultClient
	}

	payload := buildPayload(req)
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("序列化请求失败: %w", err)
	}

	endpoint := chatEndpoint(req.Provider)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return "", fmt.Errorf("创建请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if req.Provider.Type == core.AIProtocolAnthropic {
		httpReq.Header.Set("anthropic-version", "2023-06-01")
	}
	applyAuth(httpReq, req.Provider, req.APIKey)
	for k, v := range req.Provider.Headers {
		if strings.TrimSpace(k) != "" {
			httpReq.Header.Set(k, v)
		}
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("网络请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", responseError(resp)
	}

	if req.Stream {
		return readStream(resp.Body, req.Provider.Type, onDelta)
	}
	return readOnce(resp.Body, req.Provider.Type)
}

// TestConnection 用一次极短的非流式请求验证供应商可用。
func TestConnection(ctx context.Context, client *http.Client, p core.AIProvider, key, model string) error {
	_, err := Chat(ctx, client, ChatRequest{
		Provider:  p,
		APIKey:    key,
		Model:     model,
		Messages:  []ChatMessage{{Role: RoleUser, Content: "ping"}},
		MaxTokens: 8,
		Stream:    false,
	}, nil)
	return err
}

// chatEndpoint 拼接对话接口地址。
//
// UseRawBaseURL 为真时只补 endpoint；否则补 /v1。Base URL 已带 /v1 或完整
// endpoint 时不再重复拼接，兼容用户直接把文档里的完整地址粘进来。
func chatEndpoint(p core.AIProvider) string {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	path := "/chat/completions"
	if p.Type == core.AIProtocolAnthropic {
		path = "/messages"
	}
	if strings.HasSuffix(base, path) {
		return base
	}
	if !p.UseRawBaseURL && !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base + path
}

// applyAuth 按协议族设置认证头。
func applyAuth(req *http.Request, p core.AIProvider, key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	if p.Type == core.AIProtocolAnthropic {
		req.Header.Set("x-api-key", key)
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
}

// buildPayload 组装请求体；供应商附加 body 最后合并，允许覆盖默认字段。
func buildPayload(req ChatRequest) map[string]any {
	messages := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, map[string]string{"role": m.Role, "content": m.Content})
	}
	payload := map[string]any{
		"model":    req.Model,
		"messages": messages,
		"stream":   req.Stream,
	}
	if req.Temperature > 0 {
		payload["temperature"] = req.Temperature
	}
	if req.Provider.Type == core.AIProtocolAnthropic {
		maxTokens := req.MaxTokens
		if maxTokens <= 0 {
			maxTokens = 4096
		}
		payload["max_tokens"] = maxTokens
	} else if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	for k, v := range req.Provider.Body {
		if strings.TrimSpace(k) != "" {
			payload[k] = v
		}
	}
	return payload
}

// responseError 把非 2xx 响应转成带服务端原文的错误。
func responseError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	text := strings.TrimSpace(string(raw))
	message := text
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &parsed) == nil && strings.TrimSpace(parsed.Error.Message) != "" {
		message = parsed.Error.Message
	}
	if message == "" {
		message = resp.Status
	}
	return fmt.Errorf("%s: %s", resp.Status, message)
}

// readOnce 解析非流式响应。
func readOnce(body io.Reader, protocol string) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(body, 32<<20))
	if err != nil {
		return "", fmt.Errorf("读取响应失败: %w", err)
	}
	if protocol == core.AIProtocolAnthropic {
		var chunk struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &chunk); err != nil {
			return "", fmt.Errorf("解析响应失败: %w", err)
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return "", fmt.Errorf("%s", chunk.Error.Message)
		}
		var out strings.Builder
		for _, part := range chunk.Content {
			if part.Type == "text" {
				out.WriteString(part.Text)
			}
		}
		return out.String(), nil
	}

	var chunk struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return "", fmt.Errorf("解析响应失败: %w", err)
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return "", fmt.Errorf("%s", chunk.Error.Message)
	}
	if len(chunk.Choices) == 0 {
		return "", fmt.Errorf("响应里没有 choices")
	}
	if content := chunk.Choices[0].Message.Content; content != "" {
		return content, nil
	}
	return chunk.Choices[0].Text, nil
}

// readStream 逐行解析 SSE。
//
// 不假设 chunk 边界：bufio.Scanner 按行切分，空行结束一个事件；
// 一个事件里多条 data 行按行拼接（SSE 规范）。
func readStream(body io.Reader, protocol string, onDelta func(string)) (string, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)

	var (
		out   strings.Builder
		event string
		data  []string
	)
	emit := func() error {
		if len(data) == 0 {
			event = ""
			return nil
		}
		payload := strings.Join(data, "\n")
		eventName := event
		event, data = "", nil
		return handleStreamEvent(payload, eventName, protocol, &out, onDelta)
	}

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if err := emit(); err != nil {
				if err == errStreamDone {
					return out.String(), nil
				}
				return out.String(), err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			data = append(data, value)
		}
	}
	if err := scanner.Err(); err != nil {
		return out.String(), fmt.Errorf("读取流式响应失败: %w", err)
	}
	if err := emit(); err != nil && err != errStreamDone {
		return out.String(), err
	}
	return out.String(), nil
}

// errStreamDone 是 SSE 的结束标记（内部使用，不返回给调用方）。
var errStreamDone = fmt.Errorf("stream done")

// handleStreamEvent 处理一个 SSE 事件。
func handleStreamEvent(payload, event, protocol string, out *strings.Builder, onDelta func(string)) error {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil
	}
	if payload == "[DONE]" {
		return errStreamDone
	}
	if protocol == core.AIProtocolAnthropic {
		var chunk struct {
			Type  string `json:"type"`
			Delta struct {
				Text string `json:"text"`
			} `json:"delta"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return nil
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return fmt.Errorf("%s", chunk.Error.Message)
		}
		if chunk.Type == "content_block_delta" || event == "content_block_delta" {
			if chunk.Delta.Text != "" {
				out.WriteString(chunk.Delta.Text)
				if onDelta != nil {
					onDelta(chunk.Delta.Text)
				}
			}
		}
		return nil
	}

	var chunk struct {
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
		// 少数供应商会发 ping/注释类事件，解析不了就跳过。
		return nil
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return fmt.Errorf("%s", chunk.Error.Message)
	}
	if len(chunk.Choices) == 0 {
		return nil
	}
	delta := chunk.Choices[0].Delta.Content
	if delta == "" {
		return nil
	}
	out.WriteString(delta)
	if onDelta != nil {
		onDelta(delta)
	}
	return nil
}
