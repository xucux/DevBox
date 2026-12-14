package aiagent

import "strings"

// 内联思考块的标签前缀。
//
// 有些供应商不按协议字段给思考内容，而是把它写在正文里：
// 腾讯混元是 `<think:6124c78e>…</think:6124c78e>`，也有 `<think>…</think>`、
// `<thinking>…</thinking>` 这类写法。三种都以 `<think` 开头、以 `</think` 收尾，
// 所以只认前缀，不认完整标签名（后缀那串十六进制每个会话都不一样）。
const (
	thinkOpenPrefix  = "<think"
	thinkClosePrefix = "</think"
)

// inlineThink 是流式正文里的内联思考块切分器。
//
// 必须能跨 delta：`<thi` 与 `nk>` 可能分在两条 chunk 里，标签没闭合成前先压着不输出，
// 否则正文里会冒出半截标签。只有「结尾可能是标签前缀」的那几个字节会被压住。
type inlineThink struct {
	inThink bool
	hold    string
}

// Feed 吃进一段正文增量，返回「正文」与「思考」两部分。
func (t *inlineThink) Feed(delta string) (text, think string) {
	if delta == "" {
		return "", ""
	}
	buf := t.hold + delta
	t.hold = ""
	for buf != "" {
		if !t.inThink {
			idx := indexTag(buf, thinkOpenPrefix)
			if idx < 0 {
				keep := partialTagSuffix(buf, thinkOpenPrefix)
				text += buf[:len(buf)-keep]
				t.hold = buf[len(buf)-keep:]
				return text, think
			}
			text += buf[:idx]
			buf = buf[idx:]
			end := strings.IndexByte(buf, '>')
			if end < 0 {
				// 起始标签还没收完（`<think:61`），整段压着等下一次增量。
				t.hold = buf
				return text, think
			}
			buf = buf[end+1:]
			t.inThink = true
			continue
		}

		idx := indexTag(buf, thinkClosePrefix)
		if idx < 0 {
			keep := partialTagSuffix(buf, thinkClosePrefix)
			think += buf[:len(buf)-keep]
			t.hold = buf[len(buf)-keep:]
			return text, think
		}
		think += buf[:idx]
		buf = buf[idx:]
		end := strings.IndexByte(buf, '>')
		if end < 0 {
			t.hold = buf
			return text, think
		}
		buf = buf[end+1:]
		t.inThink = false
	}
	return text, think
}

// Finish 把压着的尾巴按当前状态归位。
//
// 流结束时残留的半个标签按当前状态处理：在思考里就还给思考，否则按正文输出——
// 不能悄悄丢掉用户/模型真实产生的字符。
func (t *inlineThink) Finish() (text, think string) {
	hold := t.hold
	t.hold = ""
	if hold == "" {
		return "", ""
	}
	if t.inThink {
		return "", hold
	}
	return hold, ""
}

// splitInlineThink 把一段完整正文里的内联思考块拆到 reasoning 后面。
func splitInlineThink(text, reasoning string) (string, string) {
	var splitter inlineThink
	out, think := splitter.Feed(text)
	restText, restThink := splitter.Finish()
	return out + restText, reasoning + think + restThink
}

// indexTag 不区分大小写地找标签前缀（只处理 ASCII 标签，不改变字节长度）。
func indexTag(s, tag string) int {
	for i := 0; i+len(tag) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(tag)], tag) {
			return i
		}
	}
	return -1
}

// partialTagSuffix 返回 s 的最长后缀长度，该后缀正好是 tag 的前缀（不含完整 tag）。
func partialTagSuffix(s, tag string) int {
	max := len(tag) - 1
	if max > len(s) {
		max = len(s)
	}
	for n := max; n > 0; n-- {
		if strings.EqualFold(s[len(s)-n:], tag[:n]) {
			return n
		}
	}
	return 0
}
