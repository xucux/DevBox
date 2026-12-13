package translate

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// 分片参数。
//
// 三家官方单次上限都是 5000 字符；留 1000 余量给「字符」与「字节」的口径差异
// （DeepL 按字符、腾讯按字符、阿里按字符，但换行与全角标点各家的计数偶有出入）。
const (
	engineChunkRunes = 4000
	// engineMaxChunks 是最多片数：32,000 字。再多就明确拒绝，
	// 而不是替用户打出十几个计费请求。
	engineMaxChunks = 8
)

// chunkPause 是分片之间的间隔，避开免费额度的 QPS（阿里 50、腾讯按套餐）。
//
// 是变量而不是常量：测试里改成 0，否则一个 8 片的用例要等近 1 秒。
var chunkPause = 120 * time.Millisecond

// Progress 是分片进度（Index 从 1 开始）。
type Progress struct {
	Index int
	Total int
}

// splitForEngine 把文本切成若干片，保证 strings.Join(结果, "") == 原文。
//
// 切点优先级：空行（段落）> 句末标点 > 任意空白 > 硬切。
// 保留所有字符（含空白），所以拼接时不需要再补分隔符，也不会丢字。
func splitForEngine(text string, limit int) []string {
	runes := []rune(text)
	if limit <= 0 {
		limit = engineChunkRunes
	}
	if len(runes) <= limit {
		return []string{text}
	}

	chunks := make([]string, 0, len(runes)/limit+1)
	for start := 0; start < len(runes); {
		end := start + limit
		if end > len(runes) {
			end = len(runes)
		}
		if end < len(runes) {
			if cut := lastBreak(runes, start, end); cut > start {
				end = cut
			}
		}
		chunks = append(chunks, string(runes[start:end]))
		start = end
	}
	return chunks
}

// lastBreak 在 [start, end) 里从后往前找一个「切了不难看」的位置（返回切点下标）。
//
// 只在后半段找：切得太碎会让每片都短得离谱，反而增加请求数。
func lastBreak(runes []rune, start, end int) int {
	floor := start + (end-start)/2

	// 1) 段落：空行之后（保留空行在切点前，原文的段落感不丢）。
	for i := end - 1; i >= floor+1; i-- {
		if runes[i] == '\n' && runes[i-1] == '\n' {
			return i + 1
		}
	}
	// 2) 句末标点（中英文都算），切在标点之后。
	for i := end - 1; i >= floor; i-- {
		switch runes[i] {
		case '。', '！', '？', '；', '…', '!', '?', ';':
			return i + 1
		case '.':
			// 英文句点：后面是空白才算句末，避免把 3.14 或 e.g. 切开。
			if i+1 >= len(runes) || unicode.IsSpace(runes[i+1]) {
				return i + 1
			}
		case '\n':
			return i + 1
		}
	}
	// 3) 任意空白（英文按词切）。
	for i := end - 1; i >= floor; i-- {
		if unicode.IsSpace(runes[i]) {
			return i + 1
		}
	}
	// 4) 没有可读的切点（长串代码/无空格 CJK）：硬切。
	return end
}

// joinTranslated 把各片译文拼回去。
//
// 原文的空白留在每片开头，但引擎通常会把它吃掉，所以这里按两侧字符决定补不补空格：
// 英文之间补一个空格，中文（或全角标点）之间不补。宁可多一个空格，也不要把
// "…proxy.Next" 粘在一起。
func joinTranslated(parts []string) string {
	var b strings.Builder
	var prevLast rune
	for i, part := range parts {
		if i > 0 && part != "" {
			first, _ := utf8.DecodeRuneInString(part)
			if needSpaceBetween(prevLast, first) {
				b.WriteByte(' ')
			}
		}
		b.WriteString(part)
		if part != "" {
			prevLast, _ = utf8.DecodeLastRuneInString(part)
		}
	}
	return b.String()
}

// needSpaceBetween 判断两段译文之间要不要补空格。
func needSpaceBetween(prev, next rune) bool {
	if prev == 0 || next == 0 {
		return false
	}
	if unicode.IsSpace(prev) || unicode.IsSpace(next) {
		return false
	}
	return !isWideRune(prev) && !isWideRune(next)
}

// isWideRune 判断是不是 CJK / 全角标点（这些字符之间不加空格）。
func isWideRune(r rune) bool {
	switch {
	case r >= 0x2E80 && r <= 0x9FFF, // CJK 部首、假名、汉字
		r >= 0xAC00 && r <= 0xD7AF, // 谚文
		r >= 0xF900 && r <= 0xFAFF, // 兼容汉字
		r >= 0xFE30 && r <= 0xFE4F, // 全角标点
		r >= 0xFF00 && r <= 0xFF60, // 全角字符
		r >= 0x3000 && r <= 0x303F: // CJK 标点
		return true
	}
	return false
}

// translateInChunks 按片请求并拼接结果。
//
// 顺序请求（不并发）：免费额度下并发容易撞 QPS，且顺序拼接天然保序。
// 单片失败立即返回该片的错误——不要吞掉中间某片，那样用户拿到的译文会缺一段。
func translateInChunks(ctx context.Context, eng Engine, req Request, onProgress func(Progress)) (Result, error) {
	start := time.Now()
	chunks := splitForEngine(req.Text, engineChunkRunes)
	if len(chunks) > engineMaxChunks {
		return Result{}, tooLongError(eng.ID(), utf8.RuneCountInString(req.Text))
	}

	parts := make([]string, 0, len(chunks))
	detected := LangAuto
	for i, chunk := range chunks {
		if i > 0 && chunkPause > 0 {
			select {
			case <-ctx.Done():
				return Result{}, ctx.Err()
			case <-time.After(chunkPause):
			}
		}
		if onProgress != nil {
			onProgress(Progress{Index: i + 1, Total: len(chunks)})
		}
		res, err := eng.Translate(ctx, Request{Text: chunk, Source: req.Source, Target: req.Target})
		if err != nil {
			return Result{}, err
		}
		parts = append(parts, res.Text)
		if detected == LangAuto && res.Detected != LangAuto {
			detected = res.Detected
		}
	}

	return Result{
		Text:     joinTranslated(parts),
		Detected: detected,
		Chars:    utf8.RuneCountInString(req.Text),
		Chunks:   len(chunks),
		Elapsed:  time.Since(start),
	}, nil
}

// tooLongError 是「分片后仍然太多」。
func tooLongError(id EngineID, runes int) *EngineError {
	return &EngineError{
		Engine:   id,
		Code:     "TextTooLong",
		Key:      "translate.err.tooLong",
		Fallback: fmt.Sprintf("文本太长（%d 字符），请拆成两次翻译", runes),
	}
}
