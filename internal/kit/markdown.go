package kit

import (
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
)

// MarkdownLook 给出 Markdown 渲染器（ui/markdown）的配色。
//
// 框架自带的 components.MarkdownLookFor 拿 theme.Chart[1] 当链接色，而 Chart[1]
// 并不随配色方案变化，四套配色下链接会长得一模一样；这里把链接换成「在当前底色上
// 读得清的主色」，其余沿用框架从主题推导的结果，保证代码块、引用线、选区跟页面一致。
func MarkdownLook(theme gfx.Theme) components.MarkdownLook {
	look := components.MarkdownLookFor(theme)
	look.Link = EnsureContrast(theme.Primary, 4.5, theme.Background, theme.Card)

	// 代码着色（配合 kit.HighlightCode）：注释用次要文字色，其余取语义色与主色，
	// 统一在代码块底色上保底 4.5:1——染色后的底色会压低对比度，不能靠肉眼。
	fill := look.CodeFill
	look.Code[components.CodeComment] = theme.MutedForeground
	look.Code[components.CodeString] = EnsureContrast(theme.Success, 4.5, fill)
	look.Code[components.CodeNumber] = EnsureContrast(theme.WarningColor(), 4.5, fill)
	look.Code[components.CodeKeyword] = EnsureContrast(theme.Primary, 4.5, fill)
	look.Code[components.CodeFunction] = EnsureContrast(mix(theme.Primary, theme.Foreground, 0.35), 4.5, fill)
	look.Code[components.CodeKey] = EnsureContrast(theme.Chart[1], 4.5, fill)
	look.Code[components.CodeVariable] = EnsureContrast(theme.Chart[2], 4.5, fill)
	look.Code[components.CodeFlag] = EnsureContrast(theme.Chart[3], 4.5, fill)
	look.Code[components.CodeAdded] = EnsureContrast(theme.Success, 4.5, fill)
	look.Code[components.CodeRemoved] = EnsureContrast(theme.Danger, 4.5, fill)
	return look
}
