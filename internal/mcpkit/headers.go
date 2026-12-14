package mcpkit

import "strings"

// ParseHeaderLines 把界面上的「Name: Value」多行文本解析成请求头。
//
// 空行与 # 开头的行忽略；不含冒号的行整行丢弃（宁可少发一个头，也不要发出畸形头）。
func ParseHeaderLines(text string) []Header {
	var out []Header
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out = append(out, Header{Name: name, Value: strings.TrimSpace(value)})
	}
	return out
}

// FormatHeaderLines 是 ParseHeaderLines 的逆操作。
//
// 凭据头的值在配置里是空的，回填时由调用方决定显示打码占位还是留空。
func FormatHeaderLines(headers []Header) string {
	lines := make([]string, 0, len(headers))
	for _, h := range headers {
		lines = append(lines, h.Name+": "+h.Value)
	}
	return strings.Join(lines, "\n")
}
