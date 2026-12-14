package mcpkit

import (
	"regexp"
	"strings"
	"time"
)

// 日志方向：界面按它分类着色，导出 JSON 也用它当分类字段。
const (
	DirRequest  = "req"
	DirResponse = "resp"
	DirNotify   = "notify"
	DirError    = "err"
)

// 日志截断上限：一帧 tools/call 的响应可能有几 MB，直接进控件会卡死窗口线程。
const logPayloadMax = 32 << 10

// LogEntry 是一条 JSON-RPC 帧日志。
//
// 这里只定义「记录什么」，不定义怎么存：测试台用环形缓冲 + 打码后展示，
// 聊天页只把 logf 接到应用日志（slog），两边共用同一个结构。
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

// ClipPayload 截断过长的帧，并标注原长度。
func ClipPayload(text string) string {
	if len(text) <= logPayloadMax {
		return text
	}
	return text[:logPayloadMax] + "\n…（已截断，原始 " + itoa(len(text)) + " 字节）"
}

var (
	// jsonSecretField 匹配 JSON 里键名像凭据的字符串值。
	jsonSecretField = regexp.MustCompile(`(?i)("(?:authorization|cookie|x-api-key|[a-z0-9_.-]*(?:token|secret|key|password|passwd|auth)[a-z0-9_.-]*)"\s*:\s*")([^"]*)(")`)
	// bearerValue 匹配纯文本里的 Bearer 令牌。
	bearerValue = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{6,}`)
)

// MaskPayload 把一条帧里的凭据值打码（保留键名与 scheme，便于对照协议）。
//
// 放在共享层而不是测试台里：聊天页的日志同样会把 Authorization 与 token 打到应用日志，
// 打码逻辑各写一份迟早漏一处。
func MaskPayload(text string) string {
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
	return RedactText(text)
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
