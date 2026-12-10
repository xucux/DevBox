package notes

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
)

// 自动保存的静默期：停手 800ms 才落盘，避免每个按键都写文件。
const saveDebounce = 800 * time.Millisecond

// 视图模式：编辑 / 分屏 / 预览。
const (
	viewEdit    = 0
	viewSplit   = 1
	viewPreview = 2
)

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

	notes      []Note
	loaded     bool
	query      string
	active     string
	listHidden bool

	draft      string
	saved      string
	openedAt   time.Time
	openedSize int64

	// viewMode 是三态视图：viewEdit / viewSplit / viewPreview。
	viewMode int
	conflict bool
	// index 是全文搜索的正文缓存：rel → 小写正文（前 64KB）。
	// 增量维护：reload 补缺失项、flush 直接用草稿更新当前项。
	index map[string]string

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
	f := &Feature{deps: d, index: map[string]string{}}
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
		if !f.listHidden {
			f.list(c)
			ui.Divider(c)
		}

		ui.Column(c).Grow(1).FillHeight().Children(func() {
			f.header(c)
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
				f.emptyState(c)
			} else if f.viewMode == viewPreview {
				f.previewView(c)
			} else if f.viewMode == viewSplit {
				// 分屏：左右各半，中间一条分隔线。预览复用 previewView，
				// 它内部的 Scroll 在 Column（纵轴）里正好撑满剩余高度。
				ui.Row(c).Grow(1).FillHeight().Children(func() {
					ui.Column(c).Grow(1).FillHeight().PadX(14).PadY(20).Children(func() {
						ui.TextArea(c, &f.draft, "", i18n.T("notes.placeholder")).FillWidth().Grow(1)
					})
					ui.Divider(c)
					ui.Column(c).Grow(1).FillHeight().Children(func() {
						f.previewView(c)
					})
				})
			} else {
				ui.Column(c).Grow(1).FillWidth().PadX(28).PadY(20).Children(func() {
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

	// 视图模式与目录栏显隐落配置（有变化才写盘）。
	f.persistViewPrefs()
}

// list 声明左侧笔记列表。
//
// 排布参考 motty：顶部是「标题 + 条数 + 新建」一行，搜索框独占一行，
// 分组标题带计数，行内标题左、相对时间右。新建按钮用实心主色——它是这一屏
// 唯一的主动作，描边按钮在浅色列表里根本跳不出来。
func (f *Feature) list(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Column(c).Width(288).FillHeight().Pad(12).Gap(8).Background(theme.Card).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("notes.title")).FontSize(15).Bold()
			ui.Text(c, strconv.Itoa(len(f.notes))).FontSize(11).Muted()
			ui.Spacer(c)
			importLabel := i18n.T("notes.import")
			if ui.Button(c, importLabel).Icon(kit.IconActionImport).Ghost().Small().IconOnly().
				Tooltip(importLabel).Clicked() {
				f.startImport()
			}
			exportAllLabel := i18n.T("notes.exportAll")
			if ui.Button(c, exportAllLabel).Icon(kit.IconActionArchive).Ghost().Small().IconOnly().
				Tooltip(exportAllLabel).Clicked() {
				f.exportAll()
			}
			if ui.Button(c, i18n.T("notes.new")).Icon(kit.IconActionFile).Small().Clicked() {
				f.create()
			}
		})

		ui.TextField(c, &f.query, "", i18n.T("notes.search")).FillWidth()

		visible := f.filtered()
		if len(visible) == 0 {
			ui.Column(c).Grow(1).FillWidth().PadTop(24).Gap(6).Items(ui.Center).Children(func() {
				ui.Icon(c, kit.IconEmptyInbox).Size(28, 28).Color(theme.MutedForeground)
				ui.Text(c, i18n.T("notes.empty")).FontSize(12).Muted()
			})
			return
		}

		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			q := strings.TrimSpace(strings.ToLower(f.query))
			lastGroup := "\x00"
			counts := f.groupCounts(visible)
			for idx, note := range visible {
				if note.Group != lastGroup {
					lastGroup = note.Group
					label := note.Group
					if label == "" {
						label = i18n.T("notes.rootGroup")
					}
					ui.Row(cc2(c, idx)).FillWidth().PadTop(10).PadBottom(2).Gap(6).Items(ui.Center).Children(func() {
						ui.Text(cc2(c, idx), label).FontSize(10).Muted()
						ui.Text(cc2(c, idx), strconv.Itoa(counts[note.Group])).FontSize(10).Muted()
					})
				}

				// 正文命中的行在标题下补一行灰色摘要；标题/路径已命中的不再重复展示。
				titleMatch := strings.Contains(strings.ToLower(note.Title), q) ||
					strings.Contains(strings.ToLower(note.Rel), q)
				snippet := ""
				if q != "" && !titleMatch {
					snippet = f.contentSnippet(note.Rel, q)
				}

				cc := c.KeyInt(idx)
				selected := note.Rel == f.active
				ui.Column(cc).FillWidth().Gap(2).Children(func() {
					row := ui.Row(cc).FillWidth().PadY(6).PadRight(8).Radius(6).Gap(8).Items(ui.Center).
						Hit(ui.ID(cc), note.Title).
						Hover(ui.Look{}.Background(theme.Hover))
					if selected {
						row = row.Background(theme.Secondary)
					}
					if row.Clicked() {
						f.open(note.Rel)
					}
					row.Children(func() {
						// 选中行左侧的主色竖条：列表宽、行多时，靠底色分辨选中态不够快。
						// 未选中时画一条全透明竖条占位，避免选中/未选中之间文字横向跳动。
						bar := gfx.Color{}
						if selected {
							bar = theme.Primary
						}
						ui.Row(cc).Width(3).Height(16).Radius(1.5).Background(bar)
						ui.Text(cc, note.Title).FontSize(13).Grow(1).Ellipsis()
						ui.Text(cc, noteTimeLabel(i18n, note.ModTime)).FontSize(10).Muted()
					})
					if snippet != "" {
						ui.Text(cc, snippet).FontSize(11).Muted().Ellipsis().PadRight(8)
					}
				})
			}
		})
	})
}

// cc2 给分组标题生成稳定的 Key：分组标题不是循环里的叶子，但它和行共用 idx，
// 加一个后缀避免与行抢名字。
func cc2(c ui.C, idx int) ui.C { return c.Key("notes.group." + strconv.Itoa(idx)) }

// groupCounts 统计每个分组下的条数，分组标题右侧显示。
func (f *Feature) groupCounts(notes []Note) map[string]int {
	counts := make(map[string]int, len(notes))
	for _, note := range notes {
		counts[note.Group]++
	}
	return counts
}

// header 是内容区顶部：目录栏开关 / 分组文件名 / 保存状态 / 导出、重命名 / 三态视图切换。
func (f *Feature) header(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Row(c).FillWidth().PadX(20).PadY(10).Gap(8).Items(ui.Center).Children(func() {
		listLabel := i18n.T("notes.hideList")
		if f.listHidden {
			listLabel = i18n.T("notes.showList")
		}
		if ui.Button(c, listLabel).Icon(kit.IconActionSidebar).Ghost().Small().IconOnly().
			Tooltip(listLabel).Clicked() {
			f.toggleList()
		}

		ui.Column(c).Grow(1).Gap(1).Children(func() {
			group, name := splitRel(f.active)
			if group != "" {
				ui.Text(c, group).FontSize(10).Muted().Ellipsis()
			}
			title := name
			if title == "" {
				title = i18n.T("notes.title")
			}
			ui.Text(c, title).FontSize(14).Bold().Ellipsis()
		})
		// 状态用圆点 + 文案：把「已保存」缩成一颗绿点，顶栏才不会喧宾夺主。
		ui.Row(c).Size(6, 6).Radius(3).Background(f.statusColor(theme))
		ui.Text(c, f.statusText()).FontSize(11).Muted()
		if f.active != "" {
			exportLabel := i18n.T("notes.export")
			if ui.Button(c, exportLabel).Icon(kit.IconActionExport).Ghost().Small().IconOnly().
				Tooltip(exportLabel).Clicked() {
				f.exportCurrent()
			}
			if ui.Button(c, i18n.T("notes.rename")).Outline().Small().Clicked() {
				f.openRenameDialog()
			}
			// 编辑 | 分屏 | 预览：分段控件一次点中目标态，不再来回切换二态按钮。
			ui.Choice(c, &f.viewMode, []int{viewEdit, viewSplit, viewPreview}, func(m int) string {
				switch m {
				case viewSplit:
					return i18n.T("notes.modeSplit")
				case viewPreview:
					return i18n.T("notes.modePreview")
				default:
					return i18n.T("notes.modeEdit")
				}
			})
		}
	})
}

// statusColor 返回保存状态对应的语义色。
func (f *Feature) statusColor(theme *gfx.Theme) gfx.Color {
	switch {
	case f.conflict:
		return theme.Danger
	case f.draft != f.saved:
		return theme.WarningColor()
	default:
		return theme.Success
	}
}

// emptyState 是「没有打开任何笔记」的居中空态。
func (f *Feature) emptyState(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Gap(10).Children(func() {
		ui.Icon(c, kit.IconNavNotes).Size(36, 36).Color(theme.MutedForeground)
		ui.Text(c, i18n.T("notes.empty")).FontSize(13).Muted()
		if ui.Button(c, i18n.T("notes.new")).Icon(kit.IconActionFile).Small().Clicked() {
			f.create()
		}
	})
}

// splitRel 把「分组/文件名.md」拆成（分组, 文件名）。
func splitRel(rel string) (string, string) {
	if rel == "" {
		return "", ""
	}
	group, name := path.Split(rel)
	return strings.TrimSuffix(group, "/"), name
}

// noteTimeLabel 把修改时间压成列表里的短标签：今天给时分，昨天给「昨天」，
// 更早给月日，跨年给年月日。列表宽 288，时间列最多占 64px。
func noteTimeLabel(i18n *kit.I18n, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	now := time.Now()
	y, m, d := t.Date()
	ny, nm, nd := now.Date()
	today := time.Date(ny, nm, nd, 0, 0, 0, 0, now.Location())
	day := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case day.Equal(today):
		return t.Format("15:04")
	case day.Equal(today.AddDate(0, 0, -1)):
		return i18n.T("notes.timeYesterday")
	case y == ny:
		return t.Format("01-02")
	default:
		return t.Format("2006-01-02")
	}
}

// bootstrap 首次进入：恢复界面记忆、扫目录、打开上次的笔记。
func (f *Feature) bootstrap() {
	f.loaded = true
	if f.deps.Cfg != nil {
		f.listHidden = f.deps.Cfg.Notes.HideList
		switch f.deps.Cfg.Notes.View {
		case "split":
			f.viewMode = viewSplit
		case "preview":
			f.viewMode = viewPreview
		default:
			f.viewMode = viewEdit
		}
	}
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

// reload 重新扫描目录，并增量刷新全文索引。
func (f *Feature) reload() {
	list, err := f.deps.Store.List()
	if err != nil {
		f.err = err.Error()
		return
	}
	f.notes = list
	f.err = ""
	f.refreshIndex()
}

// refreshIndex 增量维护正文缓存：删失效项、补缺失项。
//
// 补缺失项要读文件，放 goroutine + Post 回窗口线程（窗口线程不阻塞）；
// 无头测试没有 application，同步补齐保证行为可断言。
func (f *Feature) refreshIndex() {
	current := make(map[string]bool, len(f.notes))
	for _, n := range f.notes {
		current[n.Rel] = true
	}
	for rel := range f.index {
		if !current[rel] {
			delete(f.index, rel)
		}
	}

	var missing []string
	for _, n := range f.notes {
		if _, ok := f.index[n.Rel]; !ok {
			missing = append(missing, n.Rel)
		}
	}
	if len(missing) == 0 {
		return
	}
	if f.application == nil {
		for _, rel := range missing {
			f.index[rel] = strings.ToLower(f.deps.Store.SearchBody(rel))
		}
		return
	}
	go func() {
		batch := make(map[string]string, len(missing))
		for _, rel := range missing {
			batch[rel] = strings.ToLower(f.deps.Store.SearchBody(rel))
		}
		f.application.Post(func() {
			for rel, body := range batch {
				f.index[rel] = body
			}
			f.validate()
		})
	}()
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
	// 索引里的正文直接用草稿更新，省一次磁盘重读。
	f.index[f.active] = strings.ToLower(f.draft)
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

// filtered 按搜索词过滤列表：标题、路径与正文（缓存索引）都参与匹配。
func (f *Feature) filtered() []Note {
	q := strings.TrimSpace(strings.ToLower(f.query))
	if q == "" {
		return f.notes
	}
	out := make([]Note, 0, len(f.notes))
	for _, n := range f.notes {
		if strings.Contains(strings.ToLower(n.Title), q) ||
			strings.Contains(strings.ToLower(n.Rel), q) ||
			strings.Contains(f.index[n.Rel], q) {
			out = append(out, n)
		}
	}
	return out
}

// contentSnippet 从正文缓存里截一段命中上下文：前后各约 40 字，
// 换行折成空格，两端超长加省略号。命中不了返回空串。
func (f *Feature) contentSnippet(rel, q string) string {
	body, ok := f.index[rel]
	if !ok {
		return ""
	}
	byteIdx := strings.Index(body, q)
	if byteIdx < 0 {
		return ""
	}

	runes := []rune(body)
	rIdx := utf8.RuneCountInString(body[:byteIdx])
	const radius = 40
	lo := rIdx - radius
	if lo < 0 {
		lo = 0
	}
	hi := rIdx + utf8.RuneCountInString(q) + radius
	if hi > len(runes) {
		hi = len(runes)
	}
	// 连续空白折成一个空格，摘要只占一行。
	snippet := strings.Join(strings.Fields(string(runes[lo:hi])), " ")
	if lo > 0 {
		snippet = "…" + snippet
	}
	if hi < len(runes) {
		snippet += "…"
	}
	return snippet
}

// viewName 把视图模式映射成配置里的取值。
func viewName(m int) string {
	switch m {
	case viewSplit:
		return "split"
	case viewPreview:
		return "preview"
	default:
		return "edit"
	}
}

// persistViewPrefs 把目录栏显隐与视图模式写回配置（有变化才写盘）。
func (f *Feature) persistViewPrefs() {
	if f.deps.Cfg == nil {
		return
	}
	view := viewName(f.viewMode)
	if f.deps.Cfg.Notes.View == view && f.deps.Cfg.Notes.HideList == f.listHidden {
		return
	}
	f.deps.Cfg.Notes.View = view
	f.deps.Cfg.Notes.HideList = f.listHidden
	if f.deps.SaveConfig != nil {
		_ = f.deps.SaveConfig()
	}
}

// toggleList 显隐左侧目录栏（含分隔线），状态写回配置。
func (f *Feature) toggleList() {
	f.listHidden = !f.listHidden
	f.persistViewPrefs()
	f.validate()
}

// startImport 打开自绘文件选择器多选 Markdown 文件；回调在窗口线程执行。
func (f *Feature) startImport() {
	i18n := f.deps.I18n
	kit.OpenFilePicker(kit.FilePickerOptions{
		Title:    i18n.T("notes.importTitle"),
		Patterns: []string{"*.md", "*.markdown"},
		Multiple: true,
		MaxCount: 100,
		OnPickMany: func(paths []string) {
			f.applyImport(paths)
		},
	})
}

// applyImport 拷贝选中的文件进笔记根目录，刷新列表并打开第一篇。
func (f *Feature) applyImport(paths []string) {
	i18n := f.deps.I18n
	if len(paths) == 0 {
		return
	}
	imported, err := f.deps.Store.Import(paths)
	f.reload()
	if len(imported) > 0 {
		f.open(imported[0].Rel)
		f.toaster.Show(fmt.Sprintf(i18n.T("notes.importDone"), len(imported)), "", ui.ToastSuccess)
	}
	if err != nil {
		f.toaster.Show(i18n.T("notes.importFailed")+": "+err.Error(), "", ui.ToastError)
	}
	f.validate()
}

// exportCurrent 把当前草稿（含未保存改动）导出为 .md。
func (f *Feature) exportCurrent() {
	i18n := f.deps.I18n
	if f.active == "" {
		return
	}
	name := filepath.Base(filepath.FromSlash(f.active))
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            i18n.T("notes.export"),
		SuggestedName:    name,
		DefaultExtension: "md",
		Filters:          []app.FileFilter{{Name: "Markdown", Pattern: "*.md"}},
	})
	if err != nil {
		if !errors.Is(err, app.ErrCanceled) {
			f.toaster.Show(i18n.T("notes.exportFailed")+": "+kit.Humanize(err), "", ui.ToastError)
		}
		f.validate()
		return
	}
	if err := os.WriteFile(path, []byte(f.draft), 0o644); err != nil {
		f.toaster.Show(i18n.T("notes.exportFailed")+": "+kit.Humanize(err), "", ui.ToastError)
		f.validate()
		return
	}
	f.toaster.Show(i18n.T("notes.exportDone"), "", ui.ToastSuccess)
	f.validate()
}

// exportAll 把全部笔记打成 zip（先落盘当前草稿，保证内容一致）。
func (f *Feature) exportAll() {
	i18n := f.deps.I18n
	if f.draft != f.saved && !f.conflict {
		f.flush()
	}
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            i18n.T("notes.exportAll"),
		SuggestedName:    "notes-" + time.Now().Format("20060102") + ".zip",
		DefaultExtension: "zip",
		Filters:          []app.FileFilter{{Name: "Zip", Pattern: "*.zip"}},
	})
	if err != nil {
		if !errors.Is(err, app.ErrCanceled) {
			f.toaster.Show(i18n.T("notes.exportFailed")+": "+kit.Humanize(err), "", ui.ToastError)
		}
		f.validate()
		return
	}
	if err := f.deps.Store.ExportZip(path); err != nil {
		f.toaster.Show(i18n.T("notes.exportFailed")+": "+kit.Humanize(err), "", ui.ToastError)
		f.validate()
		return
	}
	f.toaster.Show(i18n.T("notes.exportDone"), "", ui.ToastSuccess)
	f.validate()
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
