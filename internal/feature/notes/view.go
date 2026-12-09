package notes

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
)

// 自动保存的静默期：停手 800ms 才落盘，避免每个按键都写文件。
const saveDebounce = 800 * time.Millisecond

// Deps 是笔记模块的依赖。
type Deps struct {
	Store      *Store
	I18n       *kit.I18n
	Cfg        *core.Config
	SaveConfig func() error // 落盘「上次打开的笔记」；可为 nil
}

// Feature 是笔记页。所有字段只在窗口线程读写。
type Feature struct {
	deps Deps

	notes  []Note
	loaded bool
	query  string
	active string

	draft      string
	saved      string
	openedAt   time.Time
	openedSize int64

	preview    bool
	conflict   bool
	saveQueued bool
	status     string
	err        string

	// 重命名弹窗：只改当前笔记的文件名，不改所在目录。
	renameOpen bool
	renameText string
	renameErr  string

	application *app.Application
	// md 是预览渲染器的状态（解析/排版缓存、选区、指针回调），必须留在 model 里，
	// 不能每帧新建，也不能在声明后拷贝。
	md         mdview.State
	mdDragging bool
	mdMoved    bool
	mdDownX    float32
	mdDownY    float32
	// toaster 是操作反馈（已复制代码…）。
	toaster ui.Toaster
}

// New 构造笔记页。
func New(d Deps) *Feature {
	f := &Feature{deps: d}
	// 回调只在这里绑一次：每帧新建方法值会分配。
	f.md.Pointer = f.mdPointer
	return f
}

// Receive 接收其他功能的投递（便签「转笔记」走这里）。
//
// 实现 handoff.Receiver：新建笔记、刷新列表并打开它。
func (f *Feature) Receive(p handoff.Payload) error {
	content := p.Text
	if p.Kind == "markdown" && !strings.HasPrefix(strings.TrimSpace(content), "#") {
		if p.Title != "" {
			content = "# " + p.Title + "\n\n" + content
		}
	}
	note, err := f.deps.Store.CreateWithTitle(p.Title, content)
	if err != nil {
		return err
	}
	f.reload()
	f.open(note.Rel)
	return nil
}

// TopBar 隐藏外壳顶栏：笔记页自带左右分栏与标题。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

// View 声明整页：左侧列表 + 右侧编辑/预览。
func (f *Feature) View(c ui.C) {
	if f.application == nil {
		f.application = ui.Application(c)
	}
	if !f.loaded {
		f.bootstrap()
	}

	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Row(c).Fill().Children(func() {
		f.list(c)

		ui.Divider(c)

		ui.Column(c).Grow(1).FillHeight().Children(func() {
			ui.Row(c).FillWidth().PadX(16).PadY(10).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, f.activeTitle()).FontSize(14).Bold()
				ui.Text(c, f.statusText()).FontSize(11).Muted()
				ui.Spacer(c)
				if f.active != "" {
					if ui.Button(c, i18n.T("notes.rename")).Outline().Clicked() {
						f.openRenameDialog()
					}
				}
				label := i18n.T("notes.preview")
				if f.preview {
					label = i18n.T("notes.edit")
				}
				if ui.Button(c, label).Outline().Clicked() {
					f.preview = !f.preview
					f.clearSelection()
				}
			})
			ui.Divider(c)

			if f.conflict {
				ui.Row(c).FillWidth().PadX(16).PadY(8).Gap(8).Items(ui.Center).Background(theme.Muted).Children(func() {
					ui.Text(c, i18n.T("notes.conflict")).FontSize(12).Grow(1)
					if ui.Button(c, i18n.T("notes.overwrite")).Outline().Clicked() {
						f.conflict = false
						f.flush()
					}
					if ui.Button(c, i18n.T("notes.reload")).Outline().Clicked() {
						f.open(f.active)
					}
				})
			}

			if f.err != "" {
				ui.Text(c, f.err).FontSize(12).Muted().Pad(16)
			} else if f.active == "" {
				ui.Text(c, i18n.T("notes.empty")).FontSize(13).Muted().Pad(24)
			} else if f.preview {
				f.previewView(c)
			} else {
				ui.Column(c).Grow(1).FillWidth().Pad(16).Children(func() {
					ui.TextArea(c, &f.draft, "", i18n.T("notes.placeholder")).FillWidth().Grow(1)
				})
			}
		})
	})

	// Toast 声明在页面最后：它自带层级，压在内容之上。
	ui.Toasts(c, &f.toaster)
	f.renameDialog(c)

	// 内容变了就排一次保存；回调在窗口线程执行。
	if !f.conflict && f.draft != f.saved && !f.saveQueued {
		f.scheduleSave()
	}
}

// list 声明左侧笔记列表。
func (f *Feature) list(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Column(c).Width(260).FillHeight().Pad(12).Gap(6).Background(theme.Card).Children(func() {
		ui.Row(c).Gap(6).Children(func() {
			ui.TextField(c, &f.query, "", i18n.T("notes.search")).FillWidth().Grow(1)
			if ui.Button(c, i18n.T("notes.new")).Outline().Clicked() {
				f.create()
			}
		})

		visible := f.filtered()
		if len(visible) == 0 {
			ui.Text(c, i18n.T("notes.empty")).FontSize(12).Muted().PadTop(12)
			return
		}

		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			lastGroup := "\x00"
			for idx, note := range visible {
				if note.Group != lastGroup {
					lastGroup = note.Group
					label := note.Group
					if label == "" {
						label = i18n.T("notes.rootGroup")
					}
					ui.Text(c, label).FontSize(10).Muted().PadTop(8)
				}

				cc := c.KeyInt(idx)
				title := note.Title
				row := ui.Row(cc).FillWidth().PadX(8).PadY(6).Radius(6).
					Hit(ui.ID(cc), title).
					Hover(ui.Look{}.Background(theme.Hover))
				if note.Rel == f.active {
					row = row.Background(theme.Secondary)
				}
				if row.Clicked() {
					f.open(note.Rel)
				}
				row.Children(func() {
					text := ui.Text(cc, title).FontSize(13)
					if note.Rel == f.active {
						text = text.Bold()
					}
				})
			}
		})
	})
}

// bootstrap 首次进入：扫目录、恢复上次打开的笔记。
func (f *Feature) bootstrap() {
	f.loaded = true
	f.reload()

	want := ""
	if f.deps.Cfg != nil {
		want = f.deps.Cfg.Notes.LastOpened
	}
	for _, n := range f.notes {
		if n.Rel == want {
			f.open(n.Rel)
			return
		}
	}
	if len(f.notes) > 0 {
		f.open(f.notes[0].Rel)
	}
}

// reload 重新扫描目录。
func (f *Feature) reload() {
	list, err := f.deps.Store.List()
	if err != nil {
		f.err = err.Error()
		return
	}
	f.notes = list
	f.err = ""
}

// create 新建笔记并打开。
func (f *Feature) create() {
	group := ""
	for _, n := range f.notes {
		if n.Rel == f.active {
			group = n.Group
			break
		}
	}
	note, err := f.deps.Store.Create(group)
	if err != nil {
		f.err = err.Error()
		return
	}
	f.reload()
	f.open(note.Rel)
}

// openRenameDialog 打开重命名弹窗，预填当前文件名（不含 .md）。
func (f *Feature) openRenameDialog() {
	if f.active == "" {
		return
	}
	name := filepath.Base(filepath.FromSlash(f.active))
	f.renameText = strings.TrimSuffix(name, filepath.Ext(name))
	f.renameErr = ""
	f.renameOpen = true
}

// applyRename 先保存未落盘的内容，再改文件名并重新打开。
func (f *Feature) applyRename() {
	i18n := f.deps.I18n
	if strings.TrimSpace(f.renameText) == "" {
		f.renameErr = i18n.T("notes.renameEmpty")
		return
	}
	// 重命名会换路径，先把当前草稿写到旧文件，避免丢改动。
	if f.draft != f.saved {
		f.flush()
		if f.draft != f.saved {
			if f.conflict {
				f.renameErr = i18n.T("notes.renameConflict")
			} else if f.err != "" {
				f.renameErr = f.err
			} else {
				f.renameErr = i18n.T("notes.renameSaveFailed")
			}
			return
		}
	}

	note, err := f.deps.Store.Rename(f.active, f.renameText)
	if err != nil {
		f.renameErr = err.Error()
		return
	}
	f.renameOpen = false
	f.renameErr = ""
	f.reload()
	f.open(note.Rel)
}

// renameDialog 是文件名重命名弹窗。
func (f *Feature) renameDialog(c ui.C) {
	if !f.renameOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.renameOpen, i18n.T("notes.renameTitle"), ui.ModalSpec{Width: 460},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.TextField(c, &f.renameText, "", i18n.T("notes.renamePlaceholder")).FillWidth()
				ui.Text(c, i18n.T("notes.renameHint")).FontSize(10).Muted()
				if f.renameErr != "" {
					ui.Text(c, f.renameErr).FontSize(10).Color(c.Theme().Danger)
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.renameOpen = false
			}
			if ui.Button(c, i18n.T("common.save")).Outline().Clicked() {
				f.applyRename()
			}
		})
}

// open 打开一篇笔记；切走前先把当前内容落盘。
func (f *Feature) open(rel string) {
	if rel == "" {
		return
	}
	if f.draft != f.saved {
		f.flush()
	}

	content, info, err := f.deps.Store.Read(rel)
	if err != nil {
		f.err = err.Error()
		f.active = rel
		return
	}
	f.err = ""
	f.active = rel
	f.draft = content
	f.saved = content
	f.conflict = false
	f.openedAt = info.ModTime()
	f.openedSize = info.Size()
	f.saveQueued = false
	f.status = "saved"
	f.clearSelection()

	if f.deps.Cfg != nil && f.deps.Cfg.Notes.LastOpened != rel {
		f.deps.Cfg.Notes.LastOpened = rel
		if f.deps.SaveConfig != nil {
			_ = f.deps.SaveConfig()
		}
	}
}

// scheduleSave 排一次延后保存。每次只排一个；期间又有输入则排新的。
func (f *Feature) scheduleSave() {
	snapshot := f.draft
	f.saveQueued = true
	if f.application == nil {
		// 无头测试或页面未挂到应用：直接落盘，不依赖定时器。
		f.flush()
		f.saveQueued = false
		return
	}
	f.application.PostAfter(saveDebounce, func() {
		f.saveQueued = false
		if f.conflict {
			return
		}
		if f.draft != snapshot {
			f.scheduleSave()
			return
		}
		f.flush()
	})
}

// flush 落盘并把「已保存」基准更新为当前内容。
func (f *Feature) flush() {
	if f.active == "" || f.conflict {
		return
	}
	if f.draft == f.saved {
		return
	}

	// 外部修改检测：文件被别人改过就别静默覆盖。
	if path, err := f.deps.Store.path(f.active); err == nil {
		if info, statErr := os.Stat(path); statErr == nil {
			if info.ModTime().After(f.openedAt) && info.Size() != f.openedSize {
				f.conflict = true
				f.validate()
				return
			}
		}
	}

	if err := f.deps.Store.Write(f.active, f.draft); err != nil {
		f.err = fmt.Sprintf("保存失败: %v", err)
		return
	}
	f.saved = f.draft
	f.status = "saved"
	if info, err := os.Stat(mustPath(f)); err == nil {
		f.openedAt = info.ModTime()
		f.openedSize = info.Size()
	}
	f.reload()
	f.validate()
}

func mustPath(f *Feature) string {
	path, _ := f.deps.Store.path(f.active)
	return path
}

// validate 让待保存的输入节流后能重新触发一次绘制。
func (f *Feature) validate() {
	if f.application != nil {
		f.application.Post(func() {})
	}
}

// filtered 按搜索词过滤列表（标题与路径都参与匹配）。
func (f *Feature) filtered() []Note {
	q := strings.TrimSpace(strings.ToLower(f.query))
	if q == "" {
		return f.notes
	}
	out := make([]Note, 0, len(f.notes))
	for _, n := range f.notes {
		if strings.Contains(strings.ToLower(n.Title), q) || strings.Contains(strings.ToLower(n.Rel), q) {
			out = append(out, n)
		}
	}
	return out
}

// activeTitle 返回当前笔记的显示标题。
func (f *Feature) activeTitle() string {
	if f.active == "" {
		return f.deps.I18n.T("notes.title")
	}
	return f.active
}

// statusText 返回保存状态文案。
func (f *Feature) statusText() string {
	i18n := f.deps.I18n
	switch {
	case f.conflict:
		return i18n.T("notes.conflictShort")
	case f.draft != f.saved:
		return i18n.T("notes.unsaved")
	default:
		return i18n.T("notes.saved")
	}
}
