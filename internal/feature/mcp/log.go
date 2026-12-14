package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/mcpkit"
)

// 日志控制台：环形缓冲，最多留 500 条。
//
// 调试用途决定了两条硬约束：
//   - 每条都要截断（一帧 tools/call 的响应可能有几 MB，直接塞进控件会卡死窗口线程）；
//   - 凭据必须打码（日志常被复制粘贴到工单里）：JSON 里像 token 的键、Bearer 头、URL 查询串。
//
// 协议层（LogEntry 与方向常量）在 internal/mcpkit：聊天页也要接同一份日志结构。
const (
	logLimit      = 500
	logPayloadMax = 32 << 10
)

// logRing 是固定大小的环形缓冲。
type logRing struct {
	buf  []mcpkit.LogEntry
	head int // 下一条要写入的位置
	n    int
}

func newLogRing() *logRing { return &logRing{buf: make([]mcpkit.LogEntry, logLimit)} }

// add 写入一条，满了就覆盖最旧的。
func (r *logRing) add(entry mcpkit.LogEntry) {
	entry.Payload = mcpkit.MaskPayload(mcpkit.ClipPayload(entry.Payload))
	entry.Err = mcpkit.MaskPayload(entry.Err)
	r.buf[r.head] = entry
	r.head = (r.head + 1) % logLimit
	if r.n < logLimit {
		r.n++
	}
}

// entries 返回从旧到新的快照。
func (r *logRing) entries() []mcpkit.LogEntry {
	out := make([]mcpkit.LogEntry, 0, r.n)
	start := (r.head - r.n + logLimit) % logLimit
	for i := 0; i < r.n; i++ {
		out = append(out, r.buf[(start+i)%logLimit])
	}
	return out
}

func (r *logRing) clear() {
	r.head, r.n = 0, 0
}

// exportLogs 把当前日志写成 JSON 文件（已脱敏、已截断），返回落盘路径。
//
// 目标目录是数据根目录；测试里 Paths 为零值时退回系统临时目录，保证调用不会失败在路径上。
func (f *Feature) exportLogs() (string, error) {
	entries := f.logEntries()
	payload := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		payload = append(payload, map[string]any{
			"at":        entry.At.Format(time.RFC3339),
			"dir":       entry.Dir,
			"method":    entry.Method,
			"id":        entry.ID,
			"http":      entry.HTTP,
			"elapsedMs": entry.ElapsedMS,
			"bytes":     entry.Bytes,
			"payload":   entry.Payload,
			"err":       entry.Err,
		})
	}
	raw, err := json.MarshalIndent(map[string]any{
		"exportedAt": time.Now().Format(time.RFC3339),
		"server":     f.url,
		"entries":    payload,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(f.deps.Paths.Root)
	if dir == "" {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, "mcp-log-"+time.Now().Format("20060102-150405")+".json")
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// itoa 是一个不引 strconv 的小工具（日志里只用到十进制正数）。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for v > 0 {
		i--
		digits[i] = byte('0' + v%10)
		v /= 10
	}
	return string(digits[i:])
}
