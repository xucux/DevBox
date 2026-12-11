package lanchat

import (
	"strings"
	"unicode"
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
