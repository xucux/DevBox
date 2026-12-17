package notes

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 快照预览的行高与 LCS 预算：超过预算的大文本退化为按行号对齐，避免卡住窗口线程。
const (
	snapshotRowHeight = 22
	snapshotDPBudget  = 1_000_000
)

// cellState 是一行中某一侧的显示状态。
type cellState uint8

const (
	cellSame cellState = iota
	cellRemoved
	cellAdded
	cellMissing
)

// diffCell 是并排对比里的一侧：行号（1 起，缺行时为 0）、文本与状态。
type diffCell struct {
	No    int
	Text  string
	State cellState
}

// diffRow 是一行并排对比：左快照、右当前。
type diffRow struct {
	Left  diffCell
	Right diffCell
}

// snapshotDiff 是两份文本的按行对比结果与增删统计。
type snapshotDiff struct {
	Rows    []diffRow
	Added   int
	Removed int
}

// splitDiffLines 把正文拆成用于对比的行：统一换行、去掉末尾单个换行（避免最后一行空白），
// 空文本视作 0 行。
func splitDiffLines(text string) []string {
	text = strings.TrimSuffix(normalizeNewlines(text), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// diffTexts 按行做 LCS 对比，输出左右对齐的行：删除与相邻的新增按顺序配对为「修改行」。
func diffTexts(oldText, newText string) snapshotDiff {
	oldLines := splitDiffLines(oldText)
	newLines := splitDiffLines(newText)
	if len(oldLines) == 0 && len(newLines) == 0 {
		return snapshotDiff{}
	}

	ops := diffOps(oldLines, newLines)
	var out snapshotDiff
	leftNo, rightNo := 0, 0
	for i := 0; i < len(ops); {
		if ops[i].kind == opEqual {
			leftNo++
			rightNo++
			line := ops[i].line
			out.Rows = append(out.Rows, diffRow{
				Left:  diffCell{No: leftNo, Text: line, State: cellSame},
				Right: diffCell{No: rightNo, Text: line, State: cellSame},
			})
			i++
			continue
		}
		// 收集本次不匹配区间里的全部删除与新增，再按位置配对成修改行。
		var removed, added []string
		for i < len(ops) && ops[i].kind != opEqual {
			if ops[i].kind == opDelete {
				removed = append(removed, ops[i].line)
			} else {
				added = append(added, ops[i].line)
			}
			i++
		}
		for k := 0; k < max(len(removed), len(added)); k++ {
			var row diffRow
			if k < len(removed) {
				leftNo++
				row.Left = diffCell{No: leftNo, Text: removed[k], State: cellRemoved}
				out.Removed++
			} else {
				row.Left = diffCell{State: cellMissing}
			}
			if k < len(added) {
				rightNo++
				row.Right = diffCell{No: rightNo, Text: added[k], State: cellAdded}
				out.Added++
			} else {
				row.Right = diffCell{State: cellMissing}
			}
			out.Rows = append(out.Rows, row)
		}
	}
	return out
}

type diffOpKind uint8

const (
	opEqual diffOpKind = iota
	opDelete
	opInsert
)

type diffOp struct {
	kind diffOpKind
	line string
}

// diffOps 计算从旧文本到新文本的行操作序列（相等/删除/新增）。
func diffOps(oldLines, newLines []string) []diffOp {
	n, m := len(oldLines), len(newLines)
	if n == 0 {
		ops := make([]diffOp, 0, m)
		for _, line := range newLines {
			ops = append(ops, diffOp{kind: opInsert, line: line})
		}
		return ops
	}
	if m == 0 {
		ops := make([]diffOp, 0, n)
		for _, line := range oldLines {
			ops = append(ops, diffOp{kind: opDelete, line: line})
		}
		return ops
	}
	if n*m > snapshotDPBudget {
		return positionalOps(oldLines, newLines)
	}

	// lcs[i*(m+1)+j] = oldLines[i:] 与 newLines[j:] 的最长公共子序列长度。
	stride := m + 1
	lcs := make([]int32, (n+1)*stride)
	for i := n - 1; i >= 0; i-- {
		row := i * stride
		next := (i + 1) * stride
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				lcs[row+j] = lcs[next+j+1] + 1
			} else if lcs[next+j] >= lcs[row+j+1] {
				lcs[row+j] = lcs[next+j]
			} else {
				lcs[row+j] = lcs[row+j+1]
			}
		}
	}

	ops := make([]diffOp, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		if oldLines[i] == newLines[j] {
			ops = append(ops, diffOp{kind: opEqual, line: oldLines[i]})
			i++
			j++
			continue
		}
		if lcs[(i+1)*stride+j] >= lcs[i*stride+j+1] {
			ops = append(ops, diffOp{kind: opDelete, line: oldLines[i]})
			i++
		} else {
			ops = append(ops, diffOp{kind: opInsert, line: newLines[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{kind: opDelete, line: oldLines[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{kind: opInsert, line: newLines[j]})
	}
	return ops
}

// positionalOps 是超大文本的退化方案：按行号逐行比较，不做跨行对齐。
func positionalOps(oldLines, newLines []string) []diffOp {
	ops := make([]diffOp, 0, max(len(oldLines), len(newLines)))
	for i := 0; i < max(len(oldLines), len(newLines)); i++ {
		switch {
		case i >= len(newLines):
			ops = append(ops, diffOp{kind: opDelete, line: oldLines[i]})
		case i >= len(oldLines):
			ops = append(ops, diffOp{kind: opInsert, line: newLines[i]})
		case oldLines[i] == newLines[i]:
			ops = append(ops, diffOp{kind: opEqual, line: oldLines[i]})
		default:
			ops = append(ops, diffOp{kind: opDelete, line: oldLines[i]}, diffOp{kind: opInsert, line: newLines[i]})
		}
	}
	return ops
}

// snapshotPreviewDialog 是历史快照的左右对比预览弹窗：左快照、右当前内容，按行高亮差异。
func (f *Feature) snapshotPreviewDialog(c ui.C) {
	if !f.snapPreview {
		return
	}
	i18n, theme := f.deps.I18n, c.Theme()
	ui.Modal(c, &f.snapPreview, i18n.T("notes.snapshotPreviewTitle"), ui.ModalSpec{Width: 920, Height: 520},
		func() {
			ui.Column(c).FillWidth().Grow(1).Gap(6).Children(func() {
				ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
					ui.Text(c, i18n.Tf("notes.snapshotSide", "time", f.snapSnap.Time.Format("2006-01-02 15:04:05"))).
						FontSize(12).Bold()
					ui.Text(c, i18n.Tf("notes.diffAdded", "n", strconv.Itoa(f.snapAdded))).
						FontSize(11).Color(theme.Success)
					ui.Text(c, i18n.Tf("notes.diffRemoved", "n", strconv.Itoa(f.snapRemoved))).
						FontSize(11).Color(theme.Danger)
					ui.Spacer(c)
					ui.Text(c, i18n.Tf("notes.snapshotChars", "n", strconv.Itoa(f.snapSnap.Runes))).
						FontSize(11).Muted()
				})
				// 列头与下方行保持同样的左右各半 + 中间分隔线。
				ui.Row(c).FillWidth().Gap(0).Children(func() {
					ui.Row(c).Grow(1).Basis(0).PadX(8).Children(func() {
						ui.Text(c, i18n.T("notes.snapshotColumn")).FontSize(11).Bold().Muted()
					})
					ui.Row(c).Width(1).Height(16).Background(theme.Border)
					ui.Row(c).Grow(1).Basis(0).PadX(8).Children(func() {
						ui.Text(c, i18n.T("notes.currentSide")).FontSize(11).Bold().Muted()
					})
				})
				ui.Divider(c)
				if len(f.snapRows) == 0 {
					ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
						ui.Text(c, i18n.T("notes.snapshotSame")).FontSize(12).Muted()
					})
					return
				}
				ui.List(c, &f.snapList, len(f.snapRows), func(row ui.ListRow) {
					f.snapshotDiffRow(row)
				}).Grow(1).FillWidth()
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.close")).Ghost().Clicked() {
				f.snapPreview = false
			}
			if ui.Button(c, i18n.T("notes.apply")).Outline().Color(theme.Primary).Clicked() {
				f.applyPreviewSnapshot()
			}
		})
}

// snapshotDiffRow 声明并排对比的一行。
func (f *Feature) snapshotDiffRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.snapRows) {
		return
	}
	r := f.snapRows[row.Index]
	theme := row.C.Theme()
	row.Element.FillWidth().Height(snapshotRowHeight).Gap(0)
	row.Element.Children(func() {
		f.snapshotDiffCell(row.C, r.Left, theme)
		ui.Row(row.C).Width(1).FillHeight().Background(theme.Border)
		f.snapshotDiffCell(row.C, r.Right, theme)
	})
}

// snapshotDiffCell 声明对比行的一侧：行号 + 单行文本（省略并带悬浮全文）。
func (f *Feature) snapshotDiffCell(c ui.C, cell diffCell, theme *gfx.Theme) {
	noColor := theme.MutedForeground
	box := ui.Row(c).Grow(1).Basis(0).FillHeight().Gap(6).PadX(8).Items(ui.Center)
	switch cell.State {
	case cellRemoved:
		noColor = theme.Danger
		box = box.Background(theme.Danger.WithAlpha(0.14))
	case cellAdded:
		noColor = theme.Success
		box = box.Background(theme.Success.WithAlpha(0.14))
	case cellMissing:
		box = box.Background(theme.Muted.WithAlpha(0.55))
	}
	box.Children(func() {
		no := ""
		if cell.No > 0 {
			no = strconv.Itoa(cell.No)
		}
		ui.Text(c, no).FontSize(10).Width(26).Color(noColor)
		if cell.State != cellMissing {
			ui.Text(c, cell.Text).FontSize(12).Grow(1).Basis(0).Ellipsis().EllipsisTooltip(true)
		}
	})
}
