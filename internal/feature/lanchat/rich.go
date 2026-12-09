package lanchat

import "strings"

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
)

// segment 是消息文本切出来的一段。
type segment struct {
	Kind segKind
	Text string // segText：原文
	Name string // segEmoji：表情名称
	ID   string // segSticker：表情包 ID
}

// emojiToken 返回一个 emoji 的标记文本。
func emojiToken(name string) string { return "[" + name + "]" }

// stickerToken 返回一个表情包的标记文本。
func stickerToken(id string) string { return "[" + stickerTokenPrefix + id + "]" }

// parseSegments 把消息文本切成文本 / emoji / 表情包片段。
//
// 没有 '[' 时走快路径直接返回单段；未命中清单的方括号内容留在文本里。
func parseSegments(text string) []segment {
	if !strings.ContainsRune(text, '[') {
		return []segment{{Kind: segText, Text: text}}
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
