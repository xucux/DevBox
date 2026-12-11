package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// 日志控制台：环形缓冲，最多留 500 条。
//
// 调试用途决定了两条硬约束：
//   - 每条都要截断（一帧 tools/call 的响应可能有几 MB，直接塞进控件会卡死窗口线程）；
//   - 凭据必须打码（日志常被复制粘贴到工单里）：JSON 里像 token 的键、Bearer 头、URL 查询串。
const (
	logLimit      = 500
	logPayloadMax = 32 << 10
)

// 日志方向。
const (
	logRequest  = "req"
	logResponse = "resp"
	logNotify   = "notify"
	logError    = "err"
)

// LogEntry 是一条日志。
type LogEntry struct {
	At        time.Time
	Dir       string
	Method    string
	ID        string
	HTTP      int
	ElapsedMS int64
	Bytes     int
	Payload   string
	Err       string
}

// logRing 是固定大小的环形缓冲。
type logRing struct {
	buf  []LogEntry
	head int // 下一条要写入的位置
	n    int
}

func newLogRing() *logRing { return &logRing{buf: make([]LogEntry, logLimit)} }

// add 写入一条，满了就覆盖最旧的。
func (r *logRing) add(entry LogEntry) {
	entry.Payload = maskPayload(clipPayload(entry.Payload))
	entry.Err = maskPayload(entry.Err)
	r.buf[r.head] = entry
	r.head = (r.head + 1) % logLimit
	if r.n < logLimit {
		r.n++
	}
}

// entries 返回从旧到新的快照。
func (r *logRing) entries() []LogEntry {
	out := make([]LogEntry, 0, r.n)
	start := (r.head - r.n + logLimit) % logLimit
	for i := 0; i < r.n; i++ {
		out = append(out, r.buf[(start+i)%logLimit])
	}
	return out
}

func (r *logRing) clear() {
	r.head, r.n = 0, 0
}

// clipPayload 截断过长的帧，并标注原长度。
func clipPayload(text string) string {
	if len(text) <= logPayloadMax {
		return text
	}
	return text[:logPayloadMax] + "\n…（已截断，原始 " + itoa(len(text)) + " 字节）"
}

// isSecretName 判断查询参数名 / 头名是否像凭据。
func isSecretName(name string) bool {
	lower := strings.ToLower(name)
	for _, token := range []string{"token", "secret", "key", "password", "passwd", "auth", "cookie", "sig", "signature"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

var (
	// jsonSecretField 匹配 JSON 里键名像凭据的字符串值。
	jsonSecretField = regexp.MustCompile(`(?i)("(?:authorization|cookie|x-api-key|[a-z0-9_.-]*(?:token|secret|key|password|passwd|auth)[a-z0-9_.-]*)"\s*:\s*")([^"]*)(")`)
	// bearerValue 匹配纯文本里的 Bearer 令牌。
	bearerValue = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{6,}`)
)

// maskPayload 把一条帧里的凭据值打码（保留键名与 scheme，便于对照协议）。
func maskPayload(text string) string {
	if text == "" {
		return ""
	}
	text = jsonSecretField.ReplaceAllStringFunc(text, func(match string) string {
		value := jsonSecretField.FindStringSubmatch(match)
		if len(value) != 4 {
			return match
		}
		// 认证头的值是 "Bearer xxx" 时保留 scheme，和计划里的「Bearer ••••」一致。
		secret := value[2]
		lower := strings.ToLower(secret)
		for _, scheme := range []string{"bearer ", "basic ", "token "} {
			if strings.HasPrefix(lower, scheme) {
				secret = secret[:len(scheme)] + "••••"
				return value[1] + secret + value[3]
			}
		}
		return value[1] + "••••" + value[3]
	})
	text = bearerValue.ReplaceAllString(text, `${1}••••`)
	return redactText(text)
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
