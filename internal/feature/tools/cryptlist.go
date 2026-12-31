package tools

import (
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// algoList 是加解密工具共用的左侧算法列表：宽度固定、整行可点、选中项高亮。
// 行不是 Button（Button 文字居中且不进 as 列表样式），按 AGENTS §4.10 用 Row+Hit 自绘。
func (f *Feature) algoList(c ui.C, keyBase int, labels []string, selected int, onPick func(int)) {
	theme := c.Theme()
	ui.Column(c).Width(148).Shrink(0).FillHeight().Gap(6).Children(func() {
		ui.Text(c, f.deps.I18n.T("tools.crypt.algo")).FontSize(11).Muted()
		ui.Scroll(c).Grow(1).FillWidth().Scrollbars().PadRight(4).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for i, label := range labels {
					cc := c.KeyInt(keyBase + i)
					on := i == selected
					row := ui.Row(cc).FillWidth().Height(30).PadX(10).Items(ui.Center).Radius(8).
						Hit(ui.ID(cc), label)
					if on {
						row = row.Background(theme.Secondary).Border(1, theme.Primary)
						row = row.Hover(ui.Look{}.Background(theme.Secondary))
					} else {
						row = row.Hover(ui.Look{}.Background(theme.Hover))
					}
					clicked := row.Clicked()
					row.Children(func() {
						text := ui.Text(cc, label).FontSize(12).Grow(1).Ellipsis()
						if on {
							text = text.Bold().Color(kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary))
						}
						_ = text
					})
					if clicked {
						onPick(i)
					}
				}
			})
		})
	})
}
