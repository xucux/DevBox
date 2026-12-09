// Package clipboard 是剪贴板历史：捕获、去重、搜索、置顶、回写与「带入」。
//
// 数据落 data.db（bbolt），条目按内容哈希去重（D-12）；图片只落缓存目录（D-13）。
// 监听用 Viva 的系统剪贴板事件，回调线程未定义，统一 Post 回窗口线程再动状态。
package clipboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xucux/devbox/internal/kit"
)

// 条目类型。文本会再细分成 url/path/json，列表上用徽标展示。
const (
	KindText  = "text"
	KindURL   = "url"
	KindPath  = "path"
	KindJSON  = "json"
	KindImage = "image"
	KindFile  = "file"
)

// Item 是一条剪贴板记录。
type Item struct {
	// ID 是「纳秒时间戳-hash8」，同时用作 bbolt 的 key（字节序即时间序）。
	ID string `json:"id"`
	// Kind 是展示用的类型，见上方常量。
	Kind string `json:"kind"`
	// Text 是完整文本（image/file 为空）；超上限时被截断。
	Text string `json:"text,omitempty"`
	// Preview 是单行预览，列表只画它。
	Preview string `json:"preview"`
	// Hash 是内容 sha256（文本按全文算，图片按 PNG 字节算，文件按路径列表算）。
	Hash string `json:"hash"`
	// Source 是复制时前台应用的 exe 名，取不到为空。
	Source string `json:"source,omitempty"`
	// Size 是原始内容字节数。
	Size int `json:"size"`
	// Truncated 标记 Text 被截断过。
	Truncated bool `json:"truncated,omitempty"`
	// Pinned 的条目排在最前，且不参与淘汰。
	Pinned bool `json:"pinned,omitempty"`
	// CreatedAt 是收录时间（重复复制会更新它，从而回到最前）。
	CreatedAt time.Time `json:"createdAt"`
	// Path 是图片的 PNG 缓存路径。
	Path string `json:"path,omitempty"`
	// Files 是文件条目的路径列表。
	Files []string `json:"files,omitempty"`
	// Width/Height 是图片像素尺寸（展示用）。
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

// IsText 报告条目能否「带入」工具：图片和文件没有可投递的文本。
func (it *Item) IsText() bool {
	return it != nil && it.Kind != KindImage && it.Kind != KindFile
}

// searchText 是搜索用的小写串：正文 + 预览 + 路径 + 来源。
// 在加载/写入时算好，避免每帧对上千条做 ToLower。
func (it *Item) searchText() string {
	var b strings.Builder
	b.WriteString(strings.ToLower(it.Text))
	b.WriteByte('\n')
	b.WriteString(strings.ToLower(it.Preview))
	b.WriteByte('\n')
	b.WriteString(strings.ToLower(it.Source))
	for _, p := range it.Files {
		b.WriteByte('\n')
		b.WriteString(strings.ToLower(p))
	}
	return b.String()
}

// hashBytes 返回内容的 sha256 十六进制串。
func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// hashStrings 把一组字符串串成一个哈希（文件条目用路径列表）。
func hashStrings(values []string) string {
	h := sha256.New()
	for _, v := range values {
		h.Write([]byte(v))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// itemKey 生成 bbolt key：纳秒时间戳定宽 + hash 前 8 位，避免同刻碰撞。
func itemKey(t time.Time, hash string) string {
	short := hash
	if len(short) > 8 {
		short = short[:8]
	}
	return fmt.Sprintf("%019d-%s", t.UnixNano(), short)
}

// maxPreviewRunes 是预览的最大字符数（不是字节，中文不会被切坏）。
const maxPreviewRunes = 120

// previewText 把多行文本压成一行预览。
func previewText(text string) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if len(runes) <= maxPreviewRunes {
		return collapsed
	}
	return string(runes[:maxPreviewRunes]) + "…"
}

// previewFiles 把文件列表压成一行预览。
func previewFiles(paths []string) string {
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		name := p
		if idx := strings.LastIndexAny(p, `/\`); idx >= 0 && idx+1 < len(p) {
			name = p[idx+1:]
		}
		names = append(names, name)
	}
	text := strings.Join(names, "、")
	runes := []rune(text)
	if len(runes) > maxPreviewRunes {
		return string(runes[:maxPreviewRunes]) + "…"
	}
	return text
}

// detectKind 对文本做轻量类型识别：url / json / path / text。
//
// 只看形状，不做语义判断：JSON 需要能真解析（限制长度，避免复制大文件时卡），
// 路径必须单行且带盘符/根/家目录前缀。识别错了只是徽标不对，不影响复制。
func detectKind(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return KindText
	}

	lower := strings.ToLower(trimmed)
	if !strings.ContainsAny(trimmed, " \t\r\n") {
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
			strings.HasPrefix(lower, "ftp://") || strings.HasPrefix(lower, "www.") {
			return KindURL
		}
		if looksLikePath(trimmed) {
			return KindPath
		}
	}

	if looksLikeJSON(trimmed) {
		return KindJSON
	}
	return KindText
}

// looksLikePath 判断单行文本是否像一个绝对路径。
func looksLikePath(text string) bool {
	if strings.ContainsAny(text, "\r\n") {
		return false
	}
	if len(text) > 260 {
		return false
	}
	// Windows: C:\ 或 C:/，UNC: \\server\share
	if len(text) >= 3 && isASCIILetter(text[0]) && text[1] == ':' && (text[2] == '\\' || text[2] == '/') {
		return true
	}
	if strings.HasPrefix(text, `\\`) {
		return true
	}
	// Unix: / 开头的单段以上路径；~/ 家目录
	if strings.HasPrefix(text, "/") && len(text) > 1 {
		return true
	}
	return strings.HasPrefix(text, "~/")
}

// looksLikeJSON 只对「像 JSON 且不太大」的文本尝试解析。
func looksLikeJSON(text string) bool {
	if len(text) < 2 || len(text) > 256*1024 {
		return false
	}
	if text[0] != '{' && text[0] != '[' {
		return false
	}
	var probe any
	return json.Unmarshal([]byte(text), &probe) == nil
}

// ageText 把时间翻成「刚刚 / N 分钟前 / N 小时前 / 日期」。
func ageText(i18n *kit.I18n, t, now time.Time) string {
	diff := now.Sub(t)
	if diff < 0 {
		diff = 0
	}
	switch {
	case diff < time.Minute:
		return i18n.T("clipboard.age.now")
	case diff < time.Hour:
		return i18n.Tf("clipboard.age.minutes", "n", fmt.Sprintf("%d", int(diff.Minutes())))
	case diff < 24*time.Hour:
		return i18n.Tf("clipboard.age.hours", "n", fmt.Sprintf("%d", int(diff.Hours())))
	}
	if t.Year() == now.Year() {
		return t.Format("01-02 15:04")
	}
	return t.Format("2006-01-02")
}

// sizeText 把字节数翻成人话。
func sizeText(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// truncateUTF8 按字节上限截断，且不切坏多字节字符。
func truncateUTF8(text string, limit int) (string, bool) {
	if limit <= 0 || len(text) <= limit {
		return text, false
	}
	cut := text[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut, true
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
