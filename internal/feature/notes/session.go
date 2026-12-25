package notes

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// noteSession 是一篇笔记的编辑会话：独立编辑器（撤销/重做历史按篇隔离）、
// 独立草稿与落盘基线。切换笔记不丢未保存内容，也不会把撤销栈带到别的笔记。
type noteSession struct {
	editor *ui.TextEditor
	field  ui.Field
	// saved 是磁盘基线（最近一次读取/保存的内容）。
	saved string
	// openedAt / openedSize 是读取或保存时的磁盘状态，用于外部修改检测。
	openedAt   time.Time
	openedSize int64
	conflict   bool
	saveQueued bool
}

// newNoteSession 用已落盘内容建一个干净会话（撤销栈为空）。
func newNoteSession(content string) *noteSession {
	s := &noteSession{editor: text.NewEditor(content), saved: content}
	s.field.Bind(s.editor)
	return s
}

// draft 返回编辑器里的当前草稿。
func (s *noteSession) draft() string { return s.editor.String() }

// dirty 报告草稿是否偏离最近一次保存的内容。
func (s *noteSession) dirty() bool { return s.editor.String() != s.saved }

// replaceEditor 整体替换内容并重置撤销历史（外部重新载入用）。
func (s *noteSession) replaceEditor(content string) {
	ed := text.NewEditor(content)
	s.editor = ed
	s.field.Bind(ed)
}

// cur 返回当前笔记的会话（没有则 nil）。
func (f *Feature) cur() *noteSession {
	if f.active == "" {
		return nil
	}
	return f.sessions[f.active]
}

// draftText 返回当前笔记的草稿（没有打开笔记时为空）。
func (f *Feature) draftText() string {
	if s := f.cur(); s != nil {
		return s.draft()
	}
	return ""
}

// savedText 返回某篇笔记的磁盘基线内容。
func (f *Feature) savedText(rel string) string {
	if s := f.sessions[rel]; s != nil {
		return s.saved
	}
	return ""
}

// undo 撤销当前笔记的最近一次编辑；只作用于当前选中的笔记。
func (f *Feature) undo() bool {
	s := f.cur()
	if s == nil || !s.editor.CanUndo() {
		return false
	}
	if !s.editor.Undo() {
		return false
	}
	f.validate()
	return true
}

// redo 恢复当前笔记上一次撤销的编辑。
func (f *Feature) redo() bool {
	s := f.cur()
	if s == nil || !s.editor.CanRedo() {
		return false
	}
	if !s.editor.Redo() {
		return false
	}
	f.validate()
	return true
}

// requestSave 是保存图标 / Ctrl(⌘)+S 的入口：先按最近快照做 40% 删除告警检查，
// 通过或确认后真正落盘。
func (f *Feature) requestSave() {
	s := f.cur()
	if s == nil {
		return
	}
	draft := s.draft()
	if draft == s.saved {
		return
	}
	if !s.conflict {
		if latest, ok := f.deps.Store.LatestSnapshot(f.active); ok && latest.Content != "" {
			if ratio := deletionRatio(latest.Content, draft); ratio > deleteWarnRatio {
				f.saveWarnOpen = true
				f.saveWarnRel = f.active
				f.saveWarnPct = int(math.Round(ratio * 100))
				f.validate()
				return
			}
		}
	}
	f.flush()
}

// confirmSaveWarn 确认「仍然保存」：关闭告警并落盘。
func (f *Feature) confirmSaveWarn() {
	f.saveWarnOpen = false
	f.saveWarnRel = ""
	f.flush()
	f.validate()
}

// cancelSaveWarn 取消告警：不落盘，草稿保持未保存。
func (f *Feature) cancelSaveWarn() {
	f.saveWarnOpen = false
	f.saveWarnRel = ""
	f.validate()
}

// persistAutoSave 把自动保存开关写回配置。
func (f *Feature) persistAutoSave() {
	if f.deps.Cfg != nil && f.deps.Cfg.Notes.AutoSave != f.autoSave {
		f.deps.Cfg.Notes.AutoSave = f.autoSave
		if f.deps.SaveConfig != nil {
			_ = f.deps.SaveConfig()
		}
	}
	if f.autoSave {
		// 打开后当前未保存草稿会在下一帧按节流落盘。
		f.validate()
	}
}

// toolbarItems 是顶栏左侧的编辑操作：撤销 / 恢复 / 保存 / 历史快照 / 自动保存胶囊。
// 历史快照紧挨保存图标右侧；自动保存不显示文字，用胶囊包住图标与开关，悬停提示说明。
func (f *Feature) toolbarItems(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	s := f.cur()
	if s == nil {
		return
	}

	undoLabel := i18n.T("notes.undo")
	if ui.Button(c.Key("notes.undo"), undoLabel).Icon(kit.IconActionUndo).Ghost().Small().IconOnly().
		Tooltip(undoLabel).Disabled(!s.editor.CanUndo()).Clicked() {
		f.undo()
	}
	redoLabel := i18n.T("notes.redo")
	if ui.Button(c.Key("notes.redo"), redoLabel).Icon(kit.IconActionRedo).Ghost().Small().IconOnly().
		Tooltip(redoLabel).Disabled(!s.editor.CanRedo()).Clicked() {
		f.redo()
	}

	saveLabel := i18n.T("notes.save")
	save := ui.Button(c.Key("notes.save"), saveLabel).Icon(kit.IconActionSave).Small().IconOnly().Tooltip(saveLabel)
	if s.dirty() {
		save = save.Outline().Color(theme.Primary)
	} else {
		save = save.Ghost().Color(theme.MutedForeground).Disabled(true)
	}
	if save.Clicked() {
		f.requestSave()
	}
	f.historyButton(c)

	ui.Row(c).Width(1).Height(18).Background(theme.Border)

	autoLabel := i18n.T("notes.autoSave")
	cc := c.Key("notes.autoSave.capsule")
	capsule := ui.Row(cc).Height(34).PadX(8).Gap(6).Items(ui.Center).Radius(17).
		Background(theme.Muted)
	capsule.Children(func() {
		iconColor := theme.MutedForeground
		if f.autoSave {
			iconColor = kit.EnsureContrast(theme.Primary, 3, theme.Muted)
		}
		ui.Icon(cc, kit.IconActionRefresh).Size(15, 15).Color(iconColor)
		swKey := c.Key("notes.autoSave")
		if ui.Switch(swKey, &f.autoSave, "").
			Hit(ui.ID(swKey), autoLabel).
			Tooltip(i18n.T("notes.autoSaveHint")).
			Changed() {
			f.persistAutoSave()
		}
	})
}

// historyButton 是顶栏左侧的历史快照入口：只显示图标，悬停提示保留上限说明。
func (f *Feature) historyButton(c ui.C) {
	i18n := f.deps.I18n
	historyLabel := i18n.T("notes.history")
	if ui.Button(c.Key("notes.history"), historyLabel).Icon(kit.IconActionHistory).Ghost().Small().IconOnly().
		Tooltip(i18n.Tf("notes.historyHint", "max", strconv.Itoa(MaxSnapshots))).Clicked() {
		f.openHistory()
	}
}

// openHistory 打开历史快照弹窗并读取最新快照列表。
func (f *Feature) openHistory() {
	if f.active == "" {
		return
	}
	f.historyRel = f.active
	f.snapshots = f.deps.Store.Snapshots(f.active)
	f.historyOpen = true
}

// restoreSnapshot 把一份快照内容放回编辑器（作为一次可撤销编辑，不直接落盘）。
func (f *Feature) restoreSnapshot(snap Snapshot) {
	f.historyOpen = false
	f.applySnapshot(f.historyRel, snap, "notes.restored")
}

// openSnapshotPreview 打开快照的左右对比预览弹窗：左快照、右当前内容。
//
// 只看当前笔记：预览期间若切走，应用时会校验 rel 并按「未应用」处理。
func (f *Feature) openSnapshotPreview(snap Snapshot) {
	rel := f.historyRel
	if rel == "" {
		rel = f.active
	}
	current := f.draftText()
	if rel != f.active {
		current = f.savedText(rel)
	}
	f.historyOpen = false
	f.snapRel = rel
	f.snapSnap = snap
	diff := diffTexts(snap.Content, current)
	f.snapRows = diff.Rows
	f.snapAdded = diff.Added
	f.snapRemoved = diff.Removed
	f.snapPreview = true
	f.snapList.ScrollTo(0, ui.ListStart)
	f.validate()
}

// applyPreviewSnapshot 把预览中的快照应用到编辑器并关闭预览弹窗。
func (f *Feature) applyPreviewSnapshot() {
	rel, snap := f.snapRel, f.snapSnap
	f.snapPreview = false
	f.applySnapshot(rel, snap, "notes.applied")
}

// applySnapshot 把快照正文作为一次可撤销的编辑放回当前编辑器（不直接落盘）。
func (f *Feature) applySnapshot(rel string, snap Snapshot, toastKey string) {
	s := f.cur()
	if rel == "" || rel != f.active || s == nil {
		f.validate()
		return
	}
	if s.draft() != snap.Content {
		err := s.editor.ReplaceRanges([]text.Replacement{{
			Range: text.Range{Start: 0, End: s.editor.RuneCount()},
			Text:  snap.Content,
		}})
		if err != nil {
			s.field.SetText(snap.Content)
		}
	}
	f.toaster.Show(f.deps.I18n.T(toastKey), "", ui.ToastSuccess)
	f.validate()
}

// snapshotPreview 取快照正文的首个非空行作列表摘要。
func snapshotPreview(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "# "))
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > 40 {
			return string(runes[:40]) + "…"
		}
		return line
	}
	return ""
}

// historyDialog 是历史快照列表弹窗：时间、字数、首行摘要与「还原」按钮。
func (f *Feature) historyDialog(c ui.C) {
	if !f.historyOpen {
		return
	}
	i18n, theme := f.deps.I18n, c.Theme()
	ui.Modal(c, &f.historyOpen, i18n.T("notes.historyTitle"), ui.ModalSpec{Width: 560},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("notes.historyHint", "max", strconv.Itoa(MaxSnapshots))).FontSize(11).Muted()
				if len(f.snapshots) == 0 {
					ui.Text(c, i18n.T("notes.historyEmpty")).FontSize(12).Muted().PadY(14)
					return
				}
				saved := f.savedText(f.historyRel)
				ui.Scroll(c).FillWidth().Height(300).Children(func() {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						for idx, snap := range f.snapshots {
							rc := c.KeyInt(idx)
							ui.Row(rc).FillWidth().PadY(7).PadX(8).Gap(8).Items(ui.Center).Radius(6).
								Hover(ui.Look{}.Background(theme.Hover)).
								Children(func() {
									ui.Column(rc).Grow(1).Basis(0).Gap(2).Children(func() {
										ui.Row(rc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
											ui.Icon(rc, kit.IconActionHistory).Size(13, 13).Color(theme.MutedForeground)
											ui.Text(rc, snap.Time.Format("2006-01-02 15:04:05")).FontSize(12)
											ui.Text(rc, i18n.Tf("notes.snapshotChars", "n", strconv.Itoa(snap.Runes))).
												FontSize(11).Muted()
											if snap.Content == saved {
												ui.Text(rc, i18n.T("notes.snapshotCurrent")).FontSize(10).Muted()
											}
										})
										if preview := snapshotPreview(snap.Content); preview != "" {
											ui.Text(rc, preview).FontSize(11).Muted().Ellipsis().EllipsisTooltip(true).Grow(1)
										}
									})
									// 每行按钮用快照名作稳定键，避免同标签按钮互相串位。
									if ui.Button(c.Key("notes.previewSnap."+snap.Name), i18n.T("notes.previewSnapshot")).
										Ghost().Small().Clicked() {
										f.openSnapshotPreview(snap)
									}
									if ui.Button(c.Key("notes.restore."+snap.Name), i18n.T("notes.restore")).
										Outline().Small().Clicked() {
										f.restoreSnapshot(snap)
									}
								})
						}
					})
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.close")).Ghost().Clicked() {
				f.historyOpen = false
			}
		})
}

// saveWarnDialog 是「删除超过最近快照 40%」的保存确认弹窗。
func (f *Feature) saveWarnDialog(c ui.C) {
	if !f.saveWarnOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.saveWarnOpen, i18n.T("notes.saveWarnTitle"), ui.ModalSpec{Width: 460},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Wrap(c, i18n.Tf("notes.saveWarnBody", "percent", strconv.Itoa(f.saveWarnPct))).FontSize(12)
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.cancelSaveWarn()
			}
			if ui.Button(c, i18n.T("notes.saveWarnConfirm")).Outline().Color(c.Theme().Danger).Clicked() {
				f.confirmSaveWarn()
			}
		})
}
