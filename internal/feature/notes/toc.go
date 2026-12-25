package notes

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// tocBarHeight 是目录栏底部「文章目录」切换栏的高度。
const tocBarHeight = 38

// tocHeading 是文章目录里的一条标题。
type tocHeading struct {
	Level int    // 1..6
	Text  string // 去掉 # 与行尾闭合 # 的标题文本
	Byte  int    // 行首的字节偏移（用于预览 YAtSource）
	Rune  int    // 行首的 rune 偏移（用于编辑器光标）
}

// parseTOC 按行解析 Markdown 的 ATX 标题（1–6 个 #），跳过围栏代码块；
// 语法与 ui/markdown 渲染器支持的标题一致。
func parseTOC(source string) []tocHeading {
	var out []tocHeading
	var fenceChar byte
	fenceLen := 0
	byteOff, runeOff := 0, 0
	for _, raw := range strings.Split(source, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trimmed)
		if indent <= 3 {
			if fenceChar == 0 {
				if c, n := fenceOpen(trimmed); n > 0 {
					fenceChar, fenceLen = c, n
				} else if level, text, ok := atxHeading(trimmed); ok {
					out = append(out, tocHeading{Level: level, Text: text, Byte: byteOff, Rune: runeOff})
				}
			} else if fenceClose(trimmed, fenceChar, fenceLen) {
				fenceChar, fenceLen = 0, 0
			}
		}
		byteOff += len(raw) + 1
		runeOff += utf8.RuneCountInString(raw) + 1
	}
	return out
}

// fenceOpen 识别围栏代码块起始行（``` 或 ~~~，至少 3 个），返回围栏字符与长度。
func fenceOpen(trimmed string) (byte, int) {
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0
	}
	c := trimmed[0]
	n := 0
	for n < len(trimmed) && trimmed[n] == c {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	// 反引号围栏的 info 串里不能再出现反引号（CommonMark 规则）。
	if c == '`' && strings.IndexByte(trimmed[n:], '`') >= 0 {
		return 0, 0
	}
	return c, n
}

// fenceClose 判断一行是否闭合了当前围栏：同种字符、长度不少于起始、后面只有空白。
func fenceClose(trimmed string, c byte, openLen int) bool {
	n := 0
	for n < len(trimmed) && trimmed[n] == c {
		n++
	}
	if n < openLen {
		return false
	}
	return strings.TrimSpace(trimmed[n:]) == ""
}

// atxHeading 解析一行 ATX 标题，返回层级与清理后的文本。
func atxHeading(trimmed string) (int, string, bool) {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, "", false
	}
	if level < len(trimmed) && trimmed[level] != ' ' && trimmed[level] != '\t' {
		return 0, "", false
	}
	text := strings.TrimSpace(trimmed[level:])
	// 去掉可选的闭合 #（前面必须是空白或整行只有 #）。
	if strings.HasSuffix(text, "#") {
		i := len(text)
		for i > 0 && text[i-1] == '#' {
			i--
		}
		if i == 0 || text[i-1] == ' ' || text[i-1] == '\t' {
			text = strings.TrimSpace(text[:i])
		}
	}
	if text == "" {
		return 0, "", false
	}
	return level, text, true
}

// tocBar 是目录栏底部的「文章目录」切换栏：默认折叠，点击展开/收起覆盖面板。
func (f *Feature) tocBar(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	ui.Divider(c)
	cc := c.Key("notes.toc.toggle")
	label := i18n.T("notes.toc")
	row := ui.Row(cc).FillWidth().Height(tocBarHeight).PadX(8).Gap(8).Items(ui.Center).Radius(8).
		Hit(ui.ID(cc), label).
		Focus(ui.Look{}.Ring(1, theme.Ring)).
		Hover(ui.Look{}.Background(theme.Hover)).
		Tooltip(label)
	if row.Clicked() {
		f.tocOpen = !f.tocOpen
		f.validate()
	}
	row.Children(func() {
		ui.Icon(cc, kit.IconActionToc).Size(15, 15).Color(theme.MutedForeground)
		ui.Text(cc, label).FontSize(13).Grow(1).Basis(0).Ellipsis()
		chevron := kit.IconActionUp
		if f.tocOpen {
			chevron = kit.IconChevronDown
		}
		ui.Icon(cc, chevron).Size(14, 14).Color(theme.MutedForeground)
	})
}

// tocPanel 是展开后的文章目录面板：绝对定位覆盖在文件/文件夹内容区之上，
// 不改变底层目录树的滚动状态。
func (f *Feature) tocPanel(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	headings := parseTOC(f.draftText())

	panel := ui.Column(c).Absolute().Inset(0).Background(theme.Card).
		Border(1, theme.Border).Radius(8).Pad(6)
	panel.Children(func() {
		ui.Row(c).FillWidth().Height(28).PadX(4).Gap(6).Items(ui.Center).Children(func() {
			ui.Icon(c, kit.IconActionToc).Size(14, 14).Color(theme.MutedForeground)
			ui.Text(c, i18n.T("notes.toc")).FontSize(12).Bold()
			ui.Spacer(c)
			if len(headings) > 0 {
				ui.Text(c, strconv.Itoa(len(headings))).FontSize(11).Muted()
			}
		})
		if len(headings) == 0 {
			ui.Text(c, i18n.T("notes.tocEmpty")).FontSize(12).Muted().Pad(10)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Gap(1).Children(func() {
			for idx, h := range headings {
				cc := c.Key("notes.toc.item." + strconv.Itoa(idx))
				label := h.Text
				indent := float32(8 + min(h.Level-1, 5)*12)
				row := ui.Row(cc).FillWidth().PadY(6).PadLeft(indent).PadRight(6).Gap(6).Items(ui.Center).Radius(6).
					Hit(ui.ID(cc), label).
					Hover(ui.Look{}.Background(theme.Hover))
				if row.Clicked() {
					f.jumpToHeading(h)
				}
				row.Children(func() {
					size := float32(13)
					if h.Level >= 3 {
						size = 12
					}
					title := ui.Text(cc, label).FontSize(size).Grow(1).Basis(0).Ellipsis().EllipsisTooltip(true)
					if h.Level == 1 {
						title.Bold()
					} else if h.Level >= 3 {
						title.Muted()
					}
				})
			}
		})
	})
}

// jumpToHeading 跳到当前笔记的某一标题：编辑/分屏移动编辑器光标，
// 分屏/预览滚动预览区到对应标题位置。
func (f *Feature) jumpToHeading(h tocHeading) {
	s := f.cur()
	if s == nil {
		return
	}
	if f.viewMode != viewPreview {
		pos := min(h.Rune, s.editor.RuneCount())
		s.editor.MoveTo(pos, false)
	}
	if f.viewMode != viewEdit {
		if y, ok := f.md.View.YAtSource(f.draftText(), h.Byte); ok {
			f.tocScrollPending = true
			f.tocScrollY = max(y-8, 0)
		}
	}
	f.validate()
}
