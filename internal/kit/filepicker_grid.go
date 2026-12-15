package kit

import (
	"strconv"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 图片选择器的网格视图与通用小部件。

const (
	gridColumns  = 4
	gridCellW    = 96
	gridThumbH   = 78
	gridCellGap  = 6
	gridRowPadY  = 3
	gridRowH     = gridThumbH + 18 + gridRowPadY*2
	gridRowTextH = 18
)

// pickerEntryIcon 画文件夹 / 通用文件的占位图标（与缩略图同尺寸，保持行高一致）。
func pickerEntryIcon(c ui.C, folder bool, theme *gfx.Theme) {
	box := ui.Column(c).Size(rowThumbSize, rowThumbSize).Radius(5).
		Items(ui.Center).Justify(ui.Center).Background(theme.Secondary)
	box.Children(func() {
		if folder {
			ui.Icon(c, IconActionFolder).Size(14, 14).Color(theme.Primary)
			return
		}
		ui.Icon(c, IconActionFile).Size(14, 14).Color(theme.MutedForeground)
	})
}

// gridView 声明图片选择器的四列缩略图网格：按行虚拟化，每行最多 4 格。
func (p *filePickerState) gridView(c ui.C, items []pickerView, selected int, picked map[string]bool, order map[string]int, labels FilePickerLabels, multiple bool) {
	rows := (len(items) + gridColumns - 1) / gridColumns
	if rows == 0 {
		return
	}
	ui.List(c, &p.gridList, rows, func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= rows {
			return
		}
		row.Element.PadX(4).PadY(gridRowPadY).FillWidth().Children(func() {
			ui.Row(row.C).FillWidth().Gap(gridCellGap).Items(ui.Start).Children(func() {
				for col := 0; col < gridColumns; col++ {
					idx := row.Index*gridColumns + col
					if idx >= len(items) {
						ui.Row(row.C).Grow(1).Height(gridRowH)
						continue
					}
					p.gridCell(row.C, items[idx], selected, picked, order, labels, multiple)
				}
			})
		})
	}).Grow(1).FillWidth()
}

// gridCell 是网格里的一格：缩略图 + 文件名，选中项右上角显示序号徽标。
func (p *filePickerState) gridCell(c ui.C, item pickerView, selected int, picked map[string]bool, order map[string]int, labels FilePickerLabels, multiple bool) {
	theme := c.Theme()
	entry := item.entry
	cc := c.Key("picker.grid." + entry.Path)
	active := item.idx == selected || picked[entry.Path]

	cell := ui.Column(cc).Grow(1).Height(gridRowH).Gap(2).Radius(6).
		Hit(ui.ID(cc), entry.Name).Hover(ui.Look{}.Background(theme.Hover))
	if active {
		cell = cell.Background(theme.Secondary)
	}
	if cell.Clicked() {
		if entry.Dir {
			p.navigate(entry.Path)
			return
		}
		if multiple {
			p.toggleEntry(item.idx)
		} else {
			p.selectEntry(item.idx)
			if cell.DoubleClicked() {
				p.confirm()
			}
		}
	}
	cell.Children(func() {
		// 缩略图容器：固定高度，未解码完成时画占位图标。
		thumb := ui.Column(cc).FillWidth().Height(gridThumbH).Radius(8).
			Background(theme.Card).Border(1, theme.Border).
			Items(ui.Center).Justify(ui.Center)
		if active {
			thumb = thumb.Border(2, theme.Primary)
		}
		thumb.Children(func() {
			switch {
			case entry.Dir:
				ui.Icon(cc, IconActionFolder).Size(26, 26).Color(theme.Primary)
			case IsImagePath(entry.Name):
				if bitmap := p.thumbFor(entry.Path); bitmap != nil {
					width, height := fitPickerThumb(bitmap.Width, bitmap.Height, gridCellW-8)
					if height > gridThumbH-6 {
						height = gridThumbH - 6
					}
					ui.Image(cc, *bitmap).Size(width, height)
					return
				}
				ui.Icon(cc, IconActionImage).Size(22, 22).Color(theme.MutedForeground)
			default:
				ui.Icon(cc, IconActionFile).Size(22, 22).Color(theme.MutedForeground)
			}
		})
		if multiple && !entry.Dir && order[entry.Path] > 0 {
			badge := ui.Row(cc).Absolute().Top(4).Right(4).Size(18, 18).Radius(9).
				Background(theme.Primary).Items(ui.Center).Justify(ui.Center)
			badge.Children(func() {
				ui.Text(cc, strconv.Itoa(order[entry.Path])).FontSize(10).Bold().
					Color(theme.PrimaryForeground)
			})
		}
		ui.Text(cc, entry.Name).FontSize(11).Ellipsis().FillWidth()
	})
}
