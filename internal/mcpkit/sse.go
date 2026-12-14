package mcpkit

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
)

// SSE（Server-Sent Events）解析。
//
// 三种传输共用：现代/握手代的 POST 响应可能是流，旧版 SSE 整条通道都是流。
// 只实现协议必需的部分：
//
//	event: <类型>        事件类型（缺省为 message）
//	data: <一行>         可多行，用 "\n" 拼接
//	id: <标识>           只记录，不做 Last-Event-ID 重放（2026-07-28 已移除）
//	: <注释>             心跳，忽略
//	<空行>               派发
//
// 行尾认 \r\n / \n / \r 三种（SSE 规范三种都合法，老 server 三种都出现过）。
// 单行上限 1 MiB：一条没有空行的畸形流会把内存吃光。

const sseMaxLineBytes = 1 << 20

// sseEvent 是一个已派发的事件。
type sseEvent struct {
	Type string
	ID   string
	Data string
}

// errSSELineTooLong 是行超长错误：对端不再是事件流，直接断开。
var errSSELineTooLong = errors.New("SSE 单行超过 1 MiB")

// readSSE 从 r 持续读事件，emit 返回 false 时停止（认为已拿到需要的响应）。
//
// ctx 取消时返回 ctx.Err()；对端正常关流返回 nil（调用方按「流结束」处理）。
func readSSE(ctx context.Context, r io.Reader, emit func(sseEvent) bool) error {
	br := bufio.NewReaderSize(r, 32<<10)
	var event sseEvent
	var data []string
	dispatched := false
	line := make([]byte, 0, 256)

	dispatch := func() bool {
		if !dispatched {
			return true
		}
		if event.Type == "" {
			event.Type = "message"
		}
		event.Data = strings.Join(data, "\n")
		keep := emit(event)
		event = sseEvent{}
		data = data[:0]
		dispatched = false
		return keep
	}

	// handleLine 处理一行（不含行尾），返回 false 表示调用方要求停止。
	handleLine := func(text string) bool {
		switch {
		case text == "":
			return dispatch()
		case strings.HasPrefix(text, ":"):
			return true // 注释 / 心跳
		}
		field, value := text, ""
		if index := strings.IndexByte(text, ':'); index >= 0 {
			field, value = text[:index], text[index+1:]
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "event":
			event.Type = value
		case "data":
			data = append(data, value)
			dispatched = true
		case "id":
			event.ID = value
		case "retry":
			// 重连间隔，我们不做自动重连
		}
		return true
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		byteValue, err := br.ReadByte()
		if err != nil {
			// 文件尾也要把最后一条（没跟空行的）事件交出去。
			if errors.Is(err, io.EOF) {
				if len(line) > 0 {
					if !handleLine(string(line)) {
						return nil
					}
				}
				if dispatched {
					dispatch()
				}
				return nil
			}
			return err
		}
		switch byteValue {
		case '\n':
			keep := handleLine(string(line))
			line = line[:0]
			if !keep {
				return nil
			}
		case '\r':
			// \r\n 视为一个行尾：把紧随的 \n 吃掉。
			if next, peekErr := br.Peek(1); peekErr == nil && next[0] == '\n' {
				_, _ = br.ReadByte()
			}
			keep := handleLine(string(line))
			line = line[:0]
			if !keep {
				return nil
			}
		default:
			line = append(line, byteValue)
			if len(line) > sseMaxLineBytes {
				return errSSELineTooLong
			}
		}
	}
}
