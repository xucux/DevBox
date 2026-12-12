package lanchat

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// 消息文本里的表情标记语法：
//
//	[微笑]          微信 emoji（名称取自 assets/emoji/manifest.json）
//	[贴图:p01-03]   表情包（ID 取自 assets/sticker/manifest.json）
//
// 解析只认这两个来源；其它形如 [xxx] 的内容原样留在文本里，
// 这样对端或旧版本不识别标记时也不会吞字。
const (
	stickerTokenPrefix = "贴图:"
	maxTokenRunes      = 24 // 标记内部最长 rune 数，超过就不当标记
)

type segKind uint8

const (
	segText segKind = iota
	segEmoji
	segSticker
	// segMention 是 @ 提及：Name 是昵称（或「所有人」），All 表示 @所有人。
	segMention
)

// segment 是消息文本切出来的一段。
type segment struct {
	Kind segKind
	Text string // segText：原文
	Name string // segEmoji：表情名称；segMention：被 @ 的昵称
	ID   string // segSticker：表情包 ID
	All  bool   // segMention：是否为「@所有人」
}

// emojiToken 返回一个 emoji 的标记文本。
func emojiToken(name string) string { return "[" + name + "]" }

// stickerToken 返回一个表情包的标记文本。
func stickerToken(id string) string { return "[" + stickerTokenPrefix + id + "]" }

// parseSegments 把消息文本切成文本 / emoji / 表情包片段。
//
// 没有 '[' 时走快路径直接返回单段；未命中清单的方括号内容留在文本里。
// 这是不带 @ 名单的版本（表情面板、测试用）；消息气泡另有 parseSegmentsWithMentions。
func parseSegments(text string) []segment {
	return parseSegmentsWithMentions(text, nil)
}

// parseSegmentsWithMentions 在切表情的同时切 @ 提及。
//
// mentions 是当前会话的成员昵称表；为空表（私聊、成员未加载）时 @ 原样留在文本里。
// 只有「行首或空白之后的 @ + 命中名单的昵称」才算提及，其余保持纯文本——
// 与本文件「未命中清单就原样留着」的约定一致。
func parseSegmentsWithMentions(text string, mentions *mentionMatcher) []segment {
	if !strings.ContainsRune(text, '[') {
		if mentions.empty() || !strings.ContainsRune(text, '@') {
			return []segment{{Kind: segText, Text: text}}
		}
	}
	runes := []rune(text)
	var out []segment
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			out = append(out, segment{Kind: segText, Text: buf.String()})
			buf.Reset()
		}
	}

	for i := 0; i < len(runes); {
		if runes[i] == '@' && (i == 0 || unicode.IsSpace(runes[i-1])) {
			if target, ok := mentions.at(runes, i+1); ok {
				flush()
				out = append(out, segment{Kind: segMention, Name: target.Name, All: target.All})
				i += 1 + len(target.Runes)
				continue
			}
		}
		if runes[i] != '[' {
			buf.WriteRune(runes[i])
			i++
			continue
		}
		end := -1
		for j := i + 1; j < len(runes) && j <= i+maxTokenRunes; j++ {
			if runes[j] == ']' {
				end = j
				break
			}
		}
		if end < 0 {
			buf.WriteRune(runes[i])
			i++
			continue
		}
		inner := string(runes[i+1 : end])
		if id, ok := strings.CutPrefix(inner, stickerTokenPrefix); ok && hasSticker(id) {
			flush()
			out = append(out, segment{Kind: segSticker, ID: id})
			i = end + 1
			continue
		}
		if hasEmoji(inner) {
			flush()
			out = append(out, segment{Kind: segEmoji, Name: inner})
			i = end + 1
			continue
		}
		buf.WriteRune(runes[i])
		i++
	}
	flush()
	return out
}

// hasStickerToken 报告文本里是否含表情包标记（用于会话摘要）。
func hasStickerToken(text string) bool {
	return strings.Contains(text, "["+stickerTokenPrefix)
}

// ---------- 链接 ----------

// textPart 是消息正文里的一段：普通文本，或者一段可以点开的链接。
type textPart struct {
	Text string
	Link bool
}

// linkNeedles 是能识别的链接前缀。https 在 http 之前：前缀匹配取「最靠前且最长」，
// 顺序只影响同一位置上的取舍。
var linkNeedles = []string{"https://", "http://", "www."}

// splitLinkParts 把纯文本切成「文本 / 链接」片段。
//
// 只认 http:// https:// 与 www.（大小写不敏感）；认不出的东西原样留在文本里，
// 与「未命中清单就当普通文本」的既有约定一致。链接到空白处结束，句尾标点不算进去。
func splitLinkParts(text string) []textPart {
	if text == "" {
		return nil
	}
	lower := strings.ToLower(text)
	var out []textPart
	for cursor := 0; cursor < len(text); {
		start := nextLinkStart(lower, cursor)
		if start < 0 {
			out = append(out, textPart{Text: text[cursor:]})
			break
		}
		if start > cursor {
			out = append(out, textPart{Text: text[cursor:start]})
		}
		end := linkEnd(text, start)
		out = append(out, textPart{Text: text[start:end], Link: true})
		cursor = end
	}
	return out
}

// nextLinkStart 从 from 起找下一个链接开头；找不到返回 -1。
func nextLinkStart(lower string, from int) int {
	best := -1
	for _, needle := range linkNeedles {
		idx := strings.Index(lower[from:], needle)
		if idx < 0 {
			continue
		}
		idx += from
		if !linkStartOK(lower, idx) {
			// 这个前缀不成立，从它后面继续找同一个前缀。
			next := nextLinkStartAt(lower, idx+len(needle), needle)
			if next < 0 {
				continue
			}
			idx = next
		}
		if best < 0 || idx < best {
			best = idx
		}
	}
	return best
}

// nextLinkStartAt 从 from 起找 needle，跳过前面一个字符不是边界的那些。
func nextLinkStartAt(lower string, from int, needle string) int {
	for from < len(lower) {
		idx := strings.Index(lower[from:], needle)
		if idx < 0 {
			return -1
		}
		idx += from
		if linkStartOK(lower, idx) {
			return idx
		}
		from = idx + len(needle)
	}
	return -1
}

// linkStartOK 判断 idx 处的前缀是不是真的链接开头：前面不能是字母、数字、点或下划线，
// 否则 `xwww.a.com` 里的 `www.` 也会被当成链接。
func linkStartOK(lower string, idx int) bool {
	if idx == 0 {
		return true
	}
	prev := lower[idx-1]
	if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || prev == '.' || prev == '_' || prev == '-' {
		return false
	}
	return true
}

// linkEnd 返回链接结尾的字节下标（不含）：到空白为止，再剔掉句尾标点与落单的右括号。
func linkEnd(text string, start int) int {
	end := len(text)
	for i := start; i < len(text); i++ {
		if isLinkBreak(text[i]) {
			end = i
			break
		}
	}
	return trimLinkTrail(text[start:end]) + start
}

// isLinkBreak 报告某个字节是否终止链接：空白、引号尖括号与控制字符。
func isLinkBreak(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '"', '\'', '<', '>', '`':
		return true
	}
	return b < 0x20
}

// trimLinkTrail 剔除链接末尾的句读标点，返回链接本身的字节长度。
//
// 右括号单独处理：链接里左括号比右括号多时，末尾的 `)` 属于链接（维基百科那种
// `..._(disambiguation)`），否则才算句子的括号。
func trimLinkTrail(link string) int {
	end := len(link)
	for end > 0 {
		r, size := utf8.DecodeLastRuneInString(link[:end])
		if !isLinkTrailRune(r) {
			break
		}
		if r == ')' && strings.Count(link[:end], "(") >= strings.Count(link[:end], ")") {
			break
		}
		end -= size
	}
	return end
}

// isLinkTrailRune 报告一个字符是不是「句尾标点」：出现在链接末尾时不属于链接。
func isLinkTrailRune(r rune) bool {
	switch r {
	case '.', ',', ';', ':', '!', '?', '\'', '"',
		'，', '。', '；', '：', '！', '？', '、', '）', '】', '》', '」', '』', '”', '’', ')', ']', '}':
		return true
	}
	return false
}

// linkURL 把界面上的链接文本换成交给浏览器的 URL：`www.` 补上 https://。
func linkURL(text string) string {
	if strings.HasPrefix(strings.ToLower(text), "www.") {
		return "https://" + text
	}
	return text
}
