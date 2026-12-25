package notes

import (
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

// 目录栏宽度约束：拖拽分栏时的默认值与两侧最小宽度。
const (
	defaultListWidth = 280
	minListWidth     = 200
	minContentWidth  = 480
)

// 视图模式：编辑 / 分屏 / 预览；目录弹窗的模式。
const (
	viewEdit    = 0
	viewSplit   = 1
	viewPreview = 2

	groupCreate = 0
	groupRename = 1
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
	// split 是左侧目录栏与右侧编辑区之间的可拖拽分栏（Pos = 目录栏宽度）。
	split ui.SplitterState
	// tocOpen 是「文章目录」覆盖面板是否展开：默认折叠，仅会话内记忆。
	tocOpen bool
	// tocScrollPending / tocScrollY 是点击目录条目后待预览滚动区应用的目标偏移。
	tocScrollPending bool
	tocScrollY       float32

	// viewMode 是三态视图：viewEdit / viewSplit / viewPreview。
	viewMode int
	// index 是全文搜索的正文缓存：rel → 小写正文（前 64KB）。
	// 增量维护：reload 补缺失项、flush 直接用草稿更新当前项。
	index map[string]string

	// sessions 按篇保存编辑会话（独立编辑器 + 独立撤销/重做历史 + 未保存草稿）。
	// 切换笔记时各篇保持自己的撤销栈与草稿，撤销/恢复只作用于当前选中笔记。
	sessions map[string]*noteSession
	// autoSave 是自动保存开关（配置记忆，缺省关闭）；关闭时只有显式保存才落盘。
	autoSave bool

	// 历史快照弹窗：historyRel 是打开弹窗时的笔记，snapshots 是当时的快照列表。
	historyOpen bool
	historyRel  string
	snapshots   []Snapshot

	// 快照预览弹窗：左右对比（左快照 / 右当前草稿），支持应用。
	snapPreview bool
	snapRel     string
	snapSnap    Snapshot
	snapRows    []diffRow
	snapAdded   int
	snapRemoved int
	snapList    ui.ListState

	// 保存告警弹窗：删除内容超过最近快照 40% 时拦截显式保存。
	saveWarnOpen bool
	saveWarnRel  string
	saveWarnPct  int

	err string

	// 重命名弹窗：只改当前笔记的文件名，不改所在目录。
	renameOpen bool
	renameText string
	renameErr  string

	// 目录树展开状态：目录路径 → 是否展开。会话内记忆，不落配置。
	treeExpanded map[string]bool

	// 目录新建/重命名弹窗。groupParent 是新建时的父目录（"" = 根目录）。
	groupOpen   bool
	groupMode   int
	groupParent string
	groupOld    string
	groupText   string
	groupErr    string

	// 移动弹窗：笔记或目录，单选目标目录。
	moveOpen     bool
	moveIsNote   bool
	moveSource   string
	moveChoices  []string
	moveSelected int
	moveErr      string

	// 删除确认弹窗：笔记或目录（目录连其中的笔记一起处理）。
	// confirmHard 是「彻底删除」：默认进备份目录（软删除），勾了就直接删、不可恢复。
	confirmOpen   bool
	confirmIsNote bool
	confirmPath   string
	confirmName   string
	confirmHard   bool

	// 代码块复制按钮的对勾态：最近复制的块序号与时刻。
	codeCopiedIdx int
	codeCopiedAt  time.Time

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

	// 缩略透明导航：状态、源码行缓存与挂起的预览滚动目标。
	minimap           minimapState
	miniSrc           miniSourceCache
	miniScrollPending bool
	miniScrollY       float32
	// previewView 每帧记下的滚动指标，供缩略导航绘制（预览/分屏模式）。
	previewOffset   float32
	previewViewport float32
	previewContent  float32
}

// New 构造笔记页。
func New(d Deps) *Feature {
	f := &Feature{
		deps:          d,
		index:         map[string]string{},
		sessions:      map[string]*noteSession{},
		treeExpanded:  map[string]bool{},
		codeCopiedIdx: -1,
	}
	// 回调只在这里绑一次：每帧新建方法值会分配。
	f.md.Pointer = f.mdPointer
	f.minimap.handlers = ui.Handlers{
		Pointer: f.minimapPointer,
		Scroll:  f.minimapScroll,
		Cursor:  gfx.PointerCursorHand,
	}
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

// OnShow 每次切到笔记页时重扫一次目录。
//
// 外部改动（聊天里「保存到我的笔记」新建的文件、编辑器里手动存盘的 md）
// 只有重扫才看得到。自动保存开启时沿用旧行为先把草稿落盘；关闭时保留各篇草稿，
// 不静默写盘。
func (f *Feature) OnShow() {
	if !f.loaded {
		return
	}
	if f.autoSave {
		if s := f.cur(); s != nil && s.dirty() {
			f.flush()
		}
	}
	f.reload()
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

	// Ctrl/⌘+S 保存当前笔记：走与保存图标一致的 40% 删除告警检查。
	if f.active != "" && ui.Shortcut(c, ui.Primary, "s") {
		f.requestSave()
	}

	ui.Row(c).Fill().Children(func() {
		if !f.listHidden {
			ui.Column(c).Width(f.split.Pos).Shrink(0).FillHeight().Children(func() {
				f.list(c)
			})
			ui.Splitter(c, &f.split).Mins(minListWidth, minContentWidth).SplitterThickness(1)
		}

		ui.Column(c).Grow(1).Basis(0).FillHeight().Background(theme.Card).Children(func() {
			f.header(c)
			ui.Divider(c)

			if s := f.cur(); s != nil && s.conflict {
				ui.Row(c).FillWidth().PadX(16).PadY(8).Gap(8).Items(ui.Center).Background(theme.Muted).Children(func() {
					ui.Text(c, i18n.T("notes.conflict")).FontSize(12).Grow(1)
					if ui.Button(c, i18n.T("notes.overwrite")).Outline().Clicked() {
						s.conflict = false
						f.flush()
					}
					if ui.Button(c, i18n.T("notes.reload")).Outline().Clicked() {
						f.reloadActiveFromDisk()
					}
				})
			}

			if f.err != "" {
				ui.Text(c, f.err).FontSize(12).Muted().Pad(16)
			} else if f.active == "" {
				f.emptyState(c)
			} else {
				// Stack 让缩略导航浮在正文之上（右上角），正文自己占满整个内容区。
				ui.Stack(c).Grow(1).FillWidth().Children(func() {
					if f.viewMode == viewPreview {
						f.previewView(c)
					} else if f.viewMode == viewSplit {
						// 分屏：左右各半，中间一条分隔线。预览复用 previewView，
						// 它内部的 Scroll 在 Column（纵轴）里正好撑满剩余高度。
						ui.Row(c).Grow(1).FillWidth().Children(func() {
							ui.Column(c).Grow(1).Basis(0).FillHeight().Children(func() { f.editor(c) })
							ui.Divider(c)
							ui.Column(c).Grow(1).Basis(0).FillHeight().Children(func() {
								f.previewView(c)
							})
						})
					} else {
						f.editor(c)
					}
					f.minimapView(c)
				})
			}
		})
	})

	// Toast 声明在页面最后：它自带层级，压在内容之上。
	ui.Toasts(c, &f.toaster)
	f.renameDialog(c)
	f.groupDialog(c)
	f.moveDialog(c)
	f.confirmDeleteDialog(c)
	f.historyDialog(c)
	f.snapshotPreviewDialog(c)
	f.saveWarnDialog(c)

	// 自动保存开启时：内容变了就排一次保存；告警弹窗未决时先挂起，避免绕过确认。
	if s := f.cur(); s != nil && f.autoSave && !s.conflict && s.dirty() && !s.saveQueued &&
		!(f.saveWarnOpen && f.saveWarnRel == f.active) {
		f.scheduleSave()
	}

	// 视图模式与目录栏显隐落配置（有变化才写盘）。
	f.persistViewPrefs()
}

// 编辑与预览共用同一张纸面，分屏时收窄页边距，留出更多正文宽度。
func (f *Feature) documentInset() float32 {
	if f.viewMode == viewSplit {
		return 16
	}
	return 28
}

func (f *Feature) editor(c ui.C) {
	s := f.cur()
	if s == nil {
		return
	}
	i18n, theme := f.deps.I18n, c.Theme()
	area := ui.TextArea(c, &s.field, i18n.T("notes.body"), i18n.T("notes.placeholder")).
		FillWidth().Grow(1).PadX(f.documentInset()).PadY(22).FontSize(15).
		Background(theme.Card).Radius(0).Border(0, theme.Card).Shadow(gfx.ShadowNone)
	// 点过缩略导航后把键盘焦点还给编辑器，避免点击后退回不能打字。
	if f.viewMode == viewEdit && f.minimap.focusContent {
		area.RequestFocus()
		f.minimap.focusContent = false
	}
	// 撤销/恢复控件级快捷键：只在焦点位于当前笔记编辑器内时接管，
	// 不会抢走左侧搜索框的撤销；切换笔记后编辑器已换成另一篇自己的，历史互不串。
	if area.Shortcut(ui.Primary, "z") {
		f.undo()
	}
	if area.Shortcut(ui.Primary, "y") || area.Shortcut(ui.Primary|ui.Shift, "z") {
		f.redo()
	}
}

// list 声明左侧目录树。
//
// 排布参考 motty：顶部是「标题 + 条数 + 工具按钮」一行，搜索框独占一行，
// 下面是目录树——目录行（chevron + 文件夹图标 + 计数）可折叠展开，
// 笔记行带缩进。搜索时树退化为平铺过滤结果。右键目录/笔记行出操作菜单。
// 底部是「文章目录」切换栏：展开后覆盖在目录树之上，只影响左侧列表区域。
func (f *Feature) list(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Column(c).FillWidth().FillHeight().PadX(12).PadBottom(8).Children(func() {
		ui.Row(c).FillWidth().Height(56).Items(ui.Center).Gap(4).Children(func() {
			ui.Text(c, i18n.T("notes.title")).FontSize(16).Bold()
			ui.Row(c).PadX(6).Radius(6).Background(theme.Card).Children(func() {
				ui.Text(c, strconv.Itoa(len(f.notes))).FontSize(11).Muted()
			})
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
			newGroupLabel := i18n.T("notes.newGroup")
			if ui.Button(c, newGroupLabel).Icon(kit.IconActionFolderPlus).Ghost().Small().IconOnly().
				Tooltip(newGroupLabel).Clicked() {
				f.openGroupDialog(groupCreate, "")
			}
			newNoteLabel := i18n.T("notes.new")
			if ui.Button(c, newNoteLabel).Icon(kit.IconActionPlus).Small().IconOnly().
				Tooltip(newNoteLabel).Clicked() {
				f.create()
			}
		})

		search := i18n.T("notes.search")
		previous := f.query
		field := ui.TextField(c, &f.query, search, search).FillWidth().Icon(kit.IconActionSearch).FontSize(13)
		if f.query != "" && field.Action(kit.IconActionClose, i18n.T("notes.clearSearch")).ActionClicked() {
			f.query = ""
		}

		ui.Stack(c).Grow(1).FillWidth().Children(func() {
			results := ui.Scroll(c).Fill().PadTop(10).Gap(2).FocusGroup(ui.FocusVertical)
			if previous != f.query {
				results.ScrollState().ScrollTo(0)
			}
			results.Children(func() {
				q := strings.TrimSpace(strings.ToLower(f.query))
				if q != "" {
					// 搜索态：平铺过滤结果，树折叠不再参与。
					visible := f.filtered()
					if len(visible) == 0 {
						ui.Column(c).FillWidth().PadTop(28).Gap(8).Items(ui.Center).Children(func() {
							ui.Icon(c, kit.IconActionSearch).Size(24, 24).Color(theme.MutedForeground)
							ui.Text(c, i18n.T("notes.noMatch")).FontSize(13).Muted()
						})
						return
					}
					counts := f.groupCounts(visible)
					lastGroup := "\x00"
					for idx, note := range visible {
						if note.Group != lastGroup {
							lastGroup = note.Group
							label := note.Group
							if label == "" {
								label = i18n.T("notes.rootGroup")
							}
							gc := c.Key("search.group." + strconv.Itoa(idx))
							ui.Row(gc).FillWidth().PadX(8).PadY(4).Gap(6).Items(ui.Center).Children(func() {
								ui.Icon(gc, kit.IconActionFolderOpen).Size(15, 15).Color(theme.MutedForeground)
								ui.Text(gc, label).FontSize(12).Muted().Grow(1).Basis(0).Ellipsis().EllipsisTooltip(true)
								ui.Text(gc, strconv.Itoa(counts[note.Group])).FontSize(11).Muted()
							})
						}
						// 正文命中的行在标题下补一行灰色摘要；标题/路径已命中的不再重复展示。
						titleMatch := strings.Contains(strings.ToLower(note.Title), q) ||
							strings.Contains(strings.ToLower(note.Rel), q)
						snippet := ""
						if !titleMatch {
							snippet = f.contentSnippet(note.Rel, q)
						}
						f.noteRow(c, note, 0, snippet)
					}
					return
				}

				// 目录树态：目录行 + 展开的笔记行。
				for _, entry := range f.buildTree() {
					if entry.folder {
						f.folderRow(c, entry)
					} else {
						f.noteRow(c, entry.note, entry.depth, "")
					}
				}
			})
			if f.tocOpen {
				f.tocPanel(c)
			}
		})
		f.tocBar(c)
	})
}

// treeEntry 是目录树的一个扁平行。
type treeEntry struct {
	folder bool
	// folder 时 path 是目录路径；note 时 rel 是笔记相对路径。
	path string
	note Note
	// label 是展示名：目录取最后一段，笔记用文件名（Note.Title）。
	label string
	depth int
}

// buildTree 把目录与笔记展平成树行：目录按字典序天然形成 DFS 前序
// （"a" < "a/b" < "ab"），父目录收起时跳过整棵子树；根目录笔记排最后。
func (f *Feature) buildTree() []treeEntry {
	notesByGroup := make(map[string][]Note, len(f.notes))
	for _, n := range f.notes {
		notesByGroup[n.Group] = append(notesByGroup[n.Group], n)
	}

	var rows []treeEntry
	for _, g := range f.deps.Store.Groups() {
		if !f.ancestorsExpanded(g) {
			continue
		}
		rows = append(rows, treeEntry{
			folder: true,
			path:   g,
			label:  filepath.Base(filepath.FromSlash(g)),
			depth:  strings.Count(g, "/"),
		})
		if f.treeExpanded[g] {
			for _, n := range notesByGroup[g] {
				rows = append(rows, treeEntry{note: n, label: n.Title, depth: strings.Count(g, "/") + 1})
			}
		}
	}
	for _, n := range notesByGroup[""] {
		rows = append(rows, treeEntry{note: n, label: n.Title, depth: 0})
	}
	return rows
}

// ancestorsExpanded 报告目录的每一级父目录都处于展开状态。
func (f *Feature) ancestorsExpanded(group string) bool {
	for g := parentOf(group); g != ""; g = parentOf(g) {
		if !f.treeExpanded[g] {
			return false
		}
	}
	return true
}

// parentOf 返回目录的父目录（"" = 根目录）。
func parentOf(group string) string {
	if idx := strings.LastIndex(group, "/"); idx > 0 {
		return group[:idx]
	}
	return ""
}

// folderCount 统计目录（含子目录）里的笔记总数，目录行右侧展示。
func (f *Feature) folderCount(group string) int {
	count := 0
	prefix := group + "/"
	for _, n := range f.notes {
		if n.Group == group || strings.HasPrefix(n.Group, prefix) {
			count++
		}
	}
	return count
}

// 限制深层目录的缩进，窄窗下仍给标题和日期留出空间。
func treeIndent(depth int) float32 { return float32(14*min(depth, 5) + 6) }

// folderRow 声明目录行：chevron + 文件夹图标 + 名称 + 笔记数；点击折叠/展开，
// 右键出操作菜单。空目录也显示（新建后立即可见）。
func (f *Feature) folderRow(c ui.C, entry treeEntry) {
	i18n := f.deps.I18n
	theme := c.Theme()

	expanded := f.treeExpanded[entry.path]
	cc := c.Key("notes.tree.f." + entry.path)
	row := ui.Row(cc).FillWidth().PadY(7).PadRight(8).PadLeft(treeIndent(entry.depth)).Radius(8).
		Gap(6).Items(ui.Center).
		HitWith(ui.ID(cc), entry.label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
		Focus(ui.Look{}.Ring(1, theme.Ring)).
		Hover(ui.Look{}.Background(theme.Hover))
	if row.Clicked() {
		if expanded {
			delete(f.treeExpanded, entry.path)
		} else {
			f.treeExpanded[entry.path] = true
		}
	}
	row.Children(func() {
		chevron := kit.IconChevronRight
		if expanded {
			chevron = kit.IconChevronDown
		}
		ui.Icon(cc, chevron).Size(12, 12).Color(theme.MutedForeground)
		folderIcon := kit.IconActionFolder
		if expanded {
			folderIcon = kit.IconActionFolderOpen
		}
		ui.Icon(cc, folderIcon).Size(16, 16).Color(theme.MutedForeground)
		ui.Text(cc, entry.label).FontSize(13).Grow(1).Basis(0).Ellipsis().EllipsisTooltip(true)
		ui.Text(cc, strconv.Itoa(f.folderCount(entry.path))).FontSize(11).Muted()
	})
	ui.ContextMenu(c, row, func(menu *ui.MenuItems) {
		if menu.Item(i18n.T("notes.newSubGroup")).Icon(kit.IconActionFolderPlus).Clicked() {
			f.openGroupDialog(groupCreate, entry.path)
		}
		if menu.Item(i18n.T("notes.renameGroup")).Icon(kit.IconActionFolder).Clicked() {
			f.openGroupDialog(groupRename, entry.path)
		}
		if menu.Item(i18n.T("notes.moveGroup")).Icon(kit.IconActionFolderUp).Clicked() {
			f.openMoveDialog(false, entry.path)
		}
		menu.Separator()
		if menu.Item(i18n.T("notes.deleteGroup")).Icon(kit.IconActionTrash).Destructive().Clicked() {
			f.openConfirmDelete(false, entry.path)
		}
	})
}

// noteRow 声明笔记行：文件图标 + 标题 + 相对时间（+可选摘要）；点击打开，
// 右键出操作菜单。snippet 非空时在标题下补一行灰色摘要。
func (f *Feature) noteRow(c ui.C, note Note, depth int, snippet string) {
	i18n := f.deps.I18n
	theme := c.Theme()

	cc := c.Key("notes.tree.n." + note.Rel)
	selected := note.Rel == f.active
	row := ui.Row(cc).FillWidth().PadY(8).PadRight(8).PadLeft(treeIndent(depth)+18).Radius(8).
		Gap(6).Items(ui.Center).
		HitWith(ui.ID(cc), note.Title, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand, Selected: selected}).
		Focus(ui.Look{}.Ring(1, theme.Ring))
	icon, meta := theme.MutedForeground, theme.MutedForeground
	if selected {
		row = row.Background(theme.Secondary)
		icon = kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary)
		meta = kit.EnsureContrast(meta, 4.5, theme.Secondary)
	} else {
		row = row.Hover(ui.Look{}.Background(theme.Hover))
	}
	if row.Clicked() {
		f.open(note.Rel)
	}
	row.Children(func() {
		if selected {
			ui.Row(cc).Absolute().Left(3).Top(9).Size(3, 18).Radius(1.5).Background(icon)
		}
		ui.Icon(cc, kit.IconActionFile).Size(16, 16).Color(icon)
		// 摘要属于同一命中区，鼠标点到正文片段也能打开笔记。
		ui.Column(cc).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				title := ui.Text(cc, note.Title).FontSize(13).Grow(1).Basis(0).Ellipsis().EllipsisTooltip(true)
				if selected {
					title.Bold().Color(icon)
				}
				ui.Text(cc, noteTimeLabel(i18n, note.ModTime)).FontSize(11).Color(meta)
			})
			if snippet != "" {
				ui.Text(cc, snippet).FontSize(12).Color(meta).Ellipsis().EllipsisTooltip(true)
			}
		})
	})
	ui.ContextMenu(c, row, func(menu *ui.MenuItems) {
		if menu.Item(i18n.T("notes.rename")).Icon(kit.IconActionRename).Clicked() {
			f.active = note.Rel
			f.openRenameDialog()
		}
		if menu.Item(i18n.T("notes.moveNote")).Icon(kit.IconActionFolderUp).Clicked() {
			f.openMoveDialog(true, note.Rel)
		}
		if menu.Item(i18n.T("notes.exportNote")).Icon(kit.IconActionExport).Clicked() {
			f.exportNote(note.Rel)
		}
		menu.Separator()
		if menu.Item(i18n.T("notes.deleteNote")).Icon(kit.IconActionTrash).Destructive().Clicked() {
			f.openConfirmDelete(true, note.Rel)
		}
	})
}

// groupCounts 统计每个分组下的条数，分组标题右侧显示。
func (f *Feature) groupCounts(notes []Note) map[string]int {
	counts := make(map[string]int, len(notes))
	for _, note := range notes {
		counts[note.Group]++
	}
	return counts
}

// header 是内容区顶部唯一操作栏：目录栏开关 / 撤销恢复保存、自动保存胶囊与历史快照 /
// 保存状态与重命名、导出 / 三态视图切换；不再显示文件名（文件名在左侧列表里）。
// 自动保存只显示图标 + 开关，历史快照只显示图标；窄窗下状态只留圆点。
func (f *Feature) header(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	// 右上内容区宽度 = 整页宽度减左侧目录栏（与分栏器同宽）；窄于此收成紧凑样式。
	paneWidth := c.Bounds().Width
	if !f.listHidden {
		paneWidth -= f.split.Pos + 1
	}
	compact := paneWidth < 620
	padX, gap := float32(14), float32(6)
	if compact {
		padX, gap = 10, 4
	}

	ui.Row(c).FillWidth().Height(56).PadX(padX).Gap(gap).Items(ui.Center).Children(func() {
		listLabel := i18n.T("notes.hideList")
		if f.listHidden {
			listLabel = i18n.T("notes.showList")
		}
		if ui.Button(c, listLabel).Icon(kit.IconActionSidebar).Ghost().IconOnly().Color(theme.MutedForeground).
			Tooltip(listLabel).Clicked() {
			f.toggleList()
		}

		if f.active != "" {
			f.toolbarItems(c)
			f.historyButton(c)
			ui.Spacer(c)

			status := f.statusText()
			ui.Row(c).Size(6, 6).Radius(3).Background(f.statusColor(theme))
			if !compact {
				ui.Text(c, status).FontSize(12).Muted().PadRight(4)
			}
			renameLabel := i18n.T("notes.rename")
			if ui.Button(c, renameLabel).Icon(kit.IconActionRename).Ghost().IconOnly().Color(theme.MutedForeground).
				Tooltip(renameLabel).Clicked() {
				f.openRenameDialog()
			}
			exportLabel := i18n.T("notes.export")
			if ui.Button(c, exportLabel).Icon(kit.IconActionExport).Ghost().IconOnly().Color(theme.MutedForeground).
				Tooltip(exportLabel).Clicked() {
				f.exportCurrent()
			}
			f.modeSwitch(c)
		}
	})
}

// modeSwitch 是「编辑 | 分屏 | 预览」的图标分段。
// 选中项用纸面底色和主色图标。按钮保留键盘焦点，悬停显示对应模式名称。
func (f *Feature) modeSwitch(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	modes := []struct {
		mode  int
		icon  gfx.Icon
		label string
	}{
		{viewEdit, kit.IconActionPencil, i18n.T("notes.modeEdit")},
		{viewSplit, kit.IconActionSplit, i18n.T("notes.modeSplit")},
		{viewPreview, kit.IconActionPreview, i18n.T("notes.modePreview")},
	}
	ui.Row(c).Pad(3).Gap(2).Radius(9).Background(theme.Muted).Children(func() {
		for _, m := range modes {
			mc := c.Key("notes.mode." + viewName(m.mode))
			btn := ui.Button(mc, m.label).Ghost().Icon(m.icon).IconOnly().Size(32, 28).Radius(6).Tooltip(m.label)
			if f.viewMode == m.mode {
				btn.Background(theme.Card).Shadow(gfx.ShadowXS).Color(kit.EnsureContrast(theme.Primary, 4.5, theme.Card))
			} else {
				btn.Color(theme.MutedForeground)
			}
			if btn.Clicked() {
				f.viewMode = m.mode
				f.clearSelection()
			}
		}
	})
}

// statusColor 返回保存状态对应的语义色。
func (f *Feature) statusColor(theme *gfx.Theme) gfx.Color {
	s := f.cur()
	switch {
	case s != nil && s.conflict:
		return theme.Danger
	case s != nil && s.dirty():
		return theme.WarningColor()
	default:
		return theme.Success
	}
}

// emptyState 是「没有打开任何笔记」的居中空态。
func (f *Feature) emptyState(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).Grow(1).FillWidth().Center().Gap(8).Children(func() {
		ui.Row(c).Size(56, 56).Center().Radius(16).Background(theme.Secondary).Children(func() {
			ui.Icon(c, kit.IconNavNotes).Size(30, 30).Color(kit.EnsureContrast(theme.Primary, 3, theme.Secondary))
		})
		ui.Text(c, i18n.T("notes.empty")).FontSize(18).Bold().PadTop(6)
		ui.Text(c, i18n.T("notes.emptyHint")).FontSize(13).Muted()
		ui.Row(c).Gap(10).PadTop(10).Children(func() {
			if ui.Button(c, i18n.T("notes.newNote")).Icon(kit.IconActionPlus).Clicked() {
				f.create()
			}
			if ui.Button(c, i18n.T("notes.importFiles")).Icon(kit.IconActionImport).Outline().Clicked() {
				f.startImport()
			}
		})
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
// 更早给月日，跨年给年月日。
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
	f.split.Pos = defaultListWidth
	if f.deps.Cfg != nil {
		if w := f.deps.Cfg.Notes.ListWidth; w > 0 {
			f.split.Pos = w
		}
		f.listHidden = f.deps.Cfg.Notes.HideList
		f.autoSave = f.deps.Cfg.Notes.AutoSave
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
	s := f.cur()
	if s != nil && s.dirty() {
		f.flush()
		if s.dirty() {
			if s.conflict {
				f.renameErr = i18n.T("notes.renameConflict")
			} else if f.err != "" {
				f.renameErr = f.err
			} else {
				f.renameErr = i18n.T("notes.renameSaveFailed")
			}
			return
		}
	}

	oldRel := f.active
	note, err := f.deps.Store.Rename(oldRel, f.renameText)
	if err != nil {
		f.renameErr = err.Error()
		return
	}
	// 会话（含撤销栈与未保存草稿）跟随新路径。
	if s := f.sessions[oldRel]; s != nil {
		delete(f.sessions, oldRel)
		f.sessions[note.Rel] = s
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

// openGroupDialog 打开目录新建/重命名弹窗。groupPath：新建时是父目录，
// 重命名时是要改名的目录。
func (f *Feature) openGroupDialog(mode int, groupPath string) {
	f.groupMode = mode
	f.groupErr = ""
	if mode == groupCreate {
		f.groupParent = groupPath
		f.groupText = ""
	} else {
		f.groupParent = ""
		f.groupOld = groupPath
		f.groupText = filepath.Base(filepath.FromSlash(groupPath))
	}
	f.groupOpen = true
}

// applyGroupDialog 落盘目录操作并刷新列表；active 在被改目录里时自动跟随。
func (f *Feature) applyGroupDialog() {
	i18n := f.deps.I18n
	name := strings.TrimSpace(f.groupText)
	if name == "" {
		f.groupErr = i18n.T("notes.groupEmpty")
		return
	}
	if f.groupMode == groupCreate {
		target := name
		if f.groupParent != "" {
			target = f.groupParent + "/" + name
		}
		if err := f.deps.Store.CreateGroup(target); err != nil {
			f.groupErr = err.Error()
			return
		}
		f.groupOpen = false
		f.reload()
		f.treeExpanded[f.groupParent] = true
		return
	}

	// 重命名：只改最后一段，父目录保持。
	newPath := name
	if parent := parentOf(f.groupOld); parent != "" {
		newPath = parent + "/" + name
	}
	newPath, err := f.deps.Store.RenameGroup(f.groupOld, newPath)
	if err != nil {
		f.groupErr = err.Error()
		return
	}
	f.groupOpen = false
	f.reload()
	f.remapAfterGroupMove(f.groupOld, newPath)
}

// remapAfterGroupMove 在目录改名/移动后把展开态与 active 迁移到新路径。
func (f *Feature) remapAfterGroupMove(oldPath, newPath string) {
	prefix := oldPath + "/"
	remap := func(p string) string {
		if p == oldPath {
			return newPath
		}
		if strings.HasPrefix(p, prefix) {
			return newPath + strings.TrimPrefix(p, oldPath)
		}
		return p
	}
	expanded := make(map[string]bool, len(f.treeExpanded))
	for g, v := range f.treeExpanded {
		expanded[remap(g)] = v
	}
	f.treeExpanded = expanded

	// 会话键（含撤销栈与草稿）跟着目录路径一起迁移。
	if len(f.sessions) > 0 {
		migrated := make(map[string]*noteSession, len(f.sessions))
		for rel, s := range f.sessions {
			migrated[remap(rel)] = s
		}
		f.sessions = migrated
	}
	if f.active != "" {
		if remapped := remap(f.active); remapped != f.active {
			f.active = remapped
			f.clearSelection()
			f.rememberLastOpened(remapped)
		}
	}
}

// openMoveDialog 打开移动弹窗。isNote：移动的是笔记（rel）还是目录（路径）。
func (f *Feature) openMoveDialog(isNote bool, source string) {
	f.moveIsNote = isNote
	f.moveSource = source
	f.moveErr = ""

	// 候选 = 根目录 + 全部目录；移动目录时排除自身与子目录。
	choices := []string{""}
	current := ""
	if isNote {
		_, current = splitRel(source)
	} else {
		current = source
	}
	for _, g := range f.deps.Store.Groups() {
		if !isNote && (g == current || strings.HasPrefix(g+"/", current+"/")) {
			continue
		}
		choices = append(choices, g)
	}
	f.moveChoices = choices
	f.moveSelected = 0
	for idx, g := range choices {
		if g == current {
			f.moveSelected = idx
			break
		}
	}
	f.moveOpen = true
}

// applyMoveDialog 执行移动并刷新；active 跟随。
func (f *Feature) applyMoveDialog() {
	if f.moveSelected < 0 || f.moveSelected >= len(f.moveChoices) {
		f.moveOpen = false
		return
	}
	target := f.moveChoices[f.moveSelected]
	if f.moveIsNote {
		oldRel := f.moveSource
		note, err := f.deps.Store.MoveNote(oldRel, target)
		if err != nil {
			f.moveErr = err.Error()
			return
		}
		// 会话（含撤销栈与未保存草稿）跟随新路径，避免写回旧路径或丢撤销历史。
		if s := f.sessions[oldRel]; s != nil {
			delete(f.sessions, oldRel)
			f.sessions[note.Rel] = s
		}
		f.moveOpen = false
		f.reload()
		if f.treeExpanded != nil && target != "" {
			f.treeExpanded[target] = true
		}
		if f.active == oldRel {
			f.active = note.Rel
			f.clearSelection()
			f.rememberLastOpened(note.Rel)
		}
		return
	}

	newPath, err := f.deps.Store.MoveGroup(f.moveSource, target)
	if err != nil {
		f.moveErr = err.Error()
		return
	}
	f.moveOpen = false
	f.reload()
	if target != "" {
		f.treeExpanded[target] = true
	}
	f.remapAfterGroupMove(f.moveSource, newPath)
}

// openConfirmDelete 打开删除确认弹窗。
func (f *Feature) openConfirmDelete(isNote bool, source string) {
	f.confirmIsNote = isNote
	f.confirmPath = source
	if isNote {
		f.confirmName = filepath.Base(filepath.FromSlash(source))
	} else {
		f.confirmName = filepath.Base(filepath.FromSlash(source)) + "/"
	}
	// 每次都从「进备份」开始：上一次勾了彻底删除，不该影响下一次的默认选择。
	f.confirmHard = false
	f.confirmOpen = true
}

// applyConfirmDelete 执行删除（默认进备份目录，勾了彻底删除就直接删）并刷新；
// active 失效时回落第一篇。
func (f *Feature) applyConfirmDelete() {
	i18n := f.deps.I18n
	wasActive := false
	if f.confirmIsNote {
		wasActive = f.active == f.confirmPath
		backup := f.deps.Store.backupRoot()
		if f.confirmHard {
			backup = ""
		}
		if err := f.deps.Store.Delete(f.confirmPath, backup); err != nil {
			f.toaster.Show(i18n.T("notes.deleteFailed")+": "+kit.Humanize(err), "", ui.ToastError)
			return
		}
		delete(f.sessions, f.confirmPath)
	} else {
		group, _ := splitRel(f.active)
		wasActive = group == f.confirmPath || strings.HasPrefix(group+"/", f.confirmPath+"/")
		removeGroup := f.deps.Store.DeleteGroup
		if f.confirmHard {
			removeGroup = f.deps.Store.DeleteGroupHard
		}
		if err := removeGroup(f.confirmPath); err != nil {
			f.toaster.Show(i18n.T("notes.deleteFailed")+": "+kit.Humanize(err), "", ui.ToastError)
			return
		}
		// 目录内的会话一并丢弃（撤销栈不再有意义）。
		prefix := f.confirmPath + "/"
		for rel := range f.sessions {
			group, _ := splitRel(rel)
			if group == f.confirmPath || strings.HasPrefix(group+"/", prefix) {
				delete(f.sessions, rel)
			}
		}
	}
	f.confirmOpen = false
	f.reload()
	if wasActive {
		// 被删的正是当前笔记或其所在目录：回落到第一篇（没有就空态）。
		f.active = ""
		if len(f.notes) > 0 {
			f.open(f.notes[0].Rel)
		}
	}
}

// groupDialog 是目录的新建/重命名弹窗。
func (f *Feature) groupDialog(c ui.C) {
	if !f.groupOpen {
		return
	}
	i18n := f.deps.I18n
	title := i18n.T("notes.newGroupTitle")
	if f.groupMode == groupRename {
		title = i18n.T("notes.renameGroup")
	}
	ui.Modal(c, &f.groupOpen, title, ui.ModalSpec{Width: 460},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				if f.groupMode == groupCreate {
					label := i18n.T("notes.rootGroup")
					if f.groupParent != "" {
						label = f.groupParent
					}
					ui.Text(c, i18n.T("notes.groupUnder")+label).FontSize(11).Muted()
				}
				ui.TextField(c, &f.groupText, "", i18n.T("notes.groupNamePlaceholder")).FillWidth()
				if f.groupErr != "" {
					ui.Text(c, f.groupErr).FontSize(10).Color(c.Theme().Danger)
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.groupOpen = false
			}
			if ui.Button(c, i18n.T("common.save")).Outline().Clicked() {
				f.applyGroupDialog()
			}
		})
}

// moveDialog 是「移动到目录」弹窗：单选目标目录，按深度缩进。
func (f *Feature) moveDialog(c ui.C) {
	if !f.moveOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Modal(c, &f.moveOpen, i18n.T("notes.moveTitle"), ui.ModalSpec{Width: 460},
		func() {
			ui.Scroll(c).FillWidth().Height(260).Children(func() {
				for idx, g := range f.moveChoices {
					label := i18n.T("notes.rootGroup")
					if g != "" {
						label = filepath.Base(filepath.FromSlash(g))
					}
					depth := strings.Count(g, "/")
					mc := c.KeyInt(idx)
					row := ui.Row(mc).FillWidth().PadY(8).PadLeft(float32(16*depth+12)).PadRight(12).
						Radius(6).Gap(8).Items(ui.Center).
						Hit(ui.ID(mc), label).
						Hover(ui.Look{}.Background(theme.Hover))
					if f.moveSelected == idx {
						row = row.Background(theme.Secondary)
					}
					if row.Clicked() {
						f.moveSelected = idx
					}
					row.Children(func() {
						icon := kit.IconActionFolder
						if f.moveSelected == idx {
							icon = kit.IconActionFolderOpen
						}
						ui.Icon(mc, icon).Size(15, 15).Color(theme.MutedForeground)
						ui.Text(mc, label).FontSize(13).Grow(1).Ellipsis()
						if f.moveSelected == idx {
							ui.Icon(mc, kit.IconActionCheck).Size(14, 14).Color(theme.Primary)
						}
					})
				}
			})
			if f.moveErr != "" {
				ui.Text(c, f.moveErr).FontSize(10).Color(c.Theme().Danger)
			}
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.moveOpen = false
			}
			if ui.Button(c, i18n.T("notes.moveConfirm")).Outline().Clicked() {
				f.applyMoveDialog()
			}
		})
}

// confirmDeleteDialog 是删除确认弹窗：写明会进备份目录。
func (f *Feature) confirmDeleteDialog(c ui.C) {
	if !f.confirmOpen {
		return
	}
	i18n := f.deps.I18n
	title := i18n.T("notes.deleteNoteTitle")
	if !f.confirmIsNote {
		title = i18n.T("notes.deleteGroupTitle")
	}
	ui.Modal(c, &f.confirmOpen, title, ui.ModalSpec{Width: 420},
		func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, f.confirmName).FontSize(13).Bold()
				// 文案要说清「不是回收站」：以前只写「可去备份目录找回」，
				// 用户以为删完就没了，也找不到「恢复」按钮（见 fixdoc 同日条目）。
				hint := i18n.T("notes.deleteHint")
				if f.confirmHard {
					hint = i18n.T("notes.deleteHardHint")
				}
				// 文案变长了（要讲清「不是回收站」），必须是可换行的段落，
				// 否则 420 宽的弹窗里会被截断。
				ui.Wrap(c, hint).FontSize(11).Muted()
				ui.Checkbox(c, &f.confirmHard, i18n.T("notes.deleteHard"))
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.confirmOpen = false
			}
			if ui.Button(c, i18n.T("notes.deleteConfirm")).Outline().Color(c.Theme().Danger).Clicked() {
				f.applyConfirmDelete()
			}
		})
}

// open 打开一篇笔记。每篇笔记有独立会话（编辑器撤销栈 + 未保存草稿）：
// 已有会话直接切过去并保留内容；自动保存开启时沿用旧行为，切走前先把当前草稿落盘。
func (f *Feature) open(rel string) {
	if rel == "" {
		return
	}
	f.tocScrollPending = false
	f.miniScrollPending = false
	f.minimap.dragging = false
	if f.autoSave && f.active != "" && f.active != rel {
		if s := f.cur(); s != nil && s.dirty() {
			f.flush()
		}
	}
	if s, ok := f.sessions[rel]; ok && s != nil {
		if f.active != rel {
			f.active = rel
			f.clearSelection()
		}
		f.err = ""
		// 干净会话若磁盘被外部改过，重新读盘刷新（保留/重置快照基线）。
		if !s.dirty() {
			f.refreshSessionFromDisk(rel, s)
		}
		f.rememberLastOpened(rel)
		return
	}

	content, info, err := f.deps.Store.Read(rel)
	if err != nil {
		f.err = err.Error()
		f.active = rel
		return
	}
	s := newNoteSession(content)
	s.openedAt = info.ModTime()
	s.openedSize = info.Size()
	f.sessions[rel] = s
	f.active = rel
	f.err = ""
	f.clearSelection()
	// 种子快照：让「最近一份快照」立刻等于当前磁盘内容，同时保留历史。
	_ = f.deps.Store.AddSnapshot(rel, content)
	f.rememberLastOpened(rel)
}

// rememberLastOpened 把上次打开的笔记写回配置（有变化才写盘）。
func (f *Feature) rememberLastOpened(rel string) {
	if f.deps.Cfg == nil || f.deps.Cfg.Notes.LastOpened == rel {
		return
	}
	f.deps.Cfg.Notes.LastOpened = rel
	if f.deps.SaveConfig != nil {
		_ = f.deps.SaveConfig()
	}
}

// refreshSessionFromDisk 在重新打开干净会话时比对磁盘状态，外部改过就重读。
func (f *Feature) refreshSessionFromDisk(rel string, s *noteSession) {
	path, err := f.deps.Store.path(rel)
	if err != nil {
		return
	}
	if info, statErr := os.Stat(path); statErr == nil &&
		info.ModTime().Equal(s.openedAt) && info.Size() == s.openedSize {
		return
	}
	content, info, readErr := f.deps.Store.Read(rel)
	if readErr != nil {
		return
	}
	s.replaceEditor(content)
	s.saved = content
	s.openedAt = info.ModTime()
	s.openedSize = info.Size()
	s.conflict = false
	_ = f.deps.Store.AddSnapshot(rel, content)
}

// reloadActiveFromDisk 放弃当前草稿，重新从磁盘载入当前笔记（冲突条「重新载入」）。
func (f *Feature) reloadActiveFromDisk() {
	if f.active == "" {
		return
	}
	content, info, err := f.deps.Store.Read(f.active)
	if err != nil {
		f.err = err.Error()
		return
	}
	s := f.cur()
	if s == nil {
		s = newNoteSession(content)
		f.sessions[f.active] = s
	} else {
		s.replaceEditor(content)
	}
	s.saved = content
	s.openedAt = info.ModTime()
	s.openedSize = info.Size()
	s.conflict = false
	f.err = ""
	f.clearSelection()
	_ = f.deps.Store.AddSnapshot(f.active, content)
	f.validate()
}

// scheduleSave 排一次延后保存（仅自动保存开启时进入）。每次只排一个；
// 期间又有输入则排新的；切走笔记或关掉自动保存就放弃。
func (f *Feature) scheduleSave() {
	s := f.cur()
	if s == nil {
		return
	}
	rel := f.active
	snapshot := s.draft()
	s.saveQueued = true
	if f.application == nil {
		// 无头测试或页面未挂到应用：直接落盘，不依赖定时器。
		f.flush()
		s.saveQueued = false
		return
	}
	f.application.PostAfter(saveDebounce, func() {
		s.saveQueued = false
		if !f.autoSave || f.active != rel || s.conflict {
			return
		}
		if f.saveWarnOpen && f.saveWarnRel == rel {
			return
		}
		if s.draft() != snapshot {
			f.scheduleSave()
			return
		}
		f.flush()
	})
}

// flush 落盘并把「已保存」基准更新为当前内容，同时记录一份历史快照。
func (f *Feature) flush() {
	s := f.cur()
	if s == nil || s.conflict {
		return
	}
	draft := s.draft()
	if draft == s.saved {
		return
	}

	// 外部修改检测：文件被别人改过就别静默覆盖。
	if path, err := f.deps.Store.path(f.active); err == nil {
		if info, statErr := os.Stat(path); statErr == nil {
			if info.ModTime().After(s.openedAt) && info.Size() != s.openedSize {
				s.conflict = true
				f.validate()
				return
			}
		}
	}

	if err := f.deps.Store.Write(f.active, draft); err != nil {
		f.err = fmt.Sprintf("保存失败: %v", err)
		return
	}
	s.saved = draft
	s.saveQueued = false
	f.err = ""
	// 索引里的正文直接用草稿更新，省一次磁盘重读。
	f.index[f.active] = strings.ToLower(draft)
	if info, err := os.Stat(mustPath(f)); err == nil {
		s.openedAt = info.ModTime()
		s.openedSize = info.Size()
	}
	_ = f.deps.Store.AddSnapshot(f.active, draft)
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

// persistViewPrefs 把目录栏显隐、宽度与视图模式写回配置（有变化才写盘）。
// 拖拽分栏的过程中不写宽度，松手后的下一帧再落盘，避免每帧写文件。
func (f *Feature) persistViewPrefs() {
	if f.deps.Cfg == nil {
		return
	}
	view := viewName(f.viewMode)
	width := f.deps.Cfg.Notes.ListWidth
	if !f.split.Dragging() && f.split.Pos > 0 {
		width = f.split.Pos
	}
	if f.deps.Cfg.Notes.View == view && f.deps.Cfg.Notes.HideList == f.listHidden &&
		f.deps.Cfg.Notes.ListWidth == width {
		return
	}
	f.deps.Cfg.Notes.View = view
	f.deps.Cfg.Notes.HideList = f.listHidden
	f.deps.Cfg.Notes.ListWidth = width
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
	if f.active == "" {
		return
	}
	f.exportNote(f.active)
}

// exportContent 取要导出的正文：当前打开用草稿（含未保存改动），
// 其他笔记有会话草稿就用草稿，否则读磁盘。
func (f *Feature) exportContent(rel string) (string, error) {
	if rel == "" {
		return "", os.ErrNotExist
	}
	if rel == f.active {
		return f.draftText(), nil
	}
	if s := f.sessions[rel]; s != nil {
		return s.draft(), nil
	}
	content, _, err := f.deps.Store.Read(rel)
	return content, err
}

// exportNote 把指定笔记导出为 .md；右键菜单与顶部导出按钮共用。
func (f *Feature) exportNote(rel string) {
	i18n := f.deps.I18n
	if rel == "" {
		return
	}
	content, err := f.exportContent(rel)
	if err != nil {
		f.toaster.Show(i18n.T("notes.exportFailed")+": "+kit.Humanize(err), "", ui.ToastError)
		f.validate()
		return
	}
	name := filepath.Base(filepath.FromSlash(rel))
	kit.OpenSavePicker(kit.SaveFilePickerOptions{
		Title:            i18n.T("notes.export"),
		SuggestedName:    name,
		DefaultExtension: "md",
		OnSave: func(path string) {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				f.toaster.Show(i18n.T("notes.exportFailed")+": "+kit.Humanize(err), "", ui.ToastError)
				f.validate()
				return
			}
			f.toaster.Show(i18n.T("notes.exportDone"), "", ui.ToastSuccess)
			f.validate()
		},
	})
}

// exportAll 把全部笔记打成 zip（先落盘当前草稿，保证内容一致）。
func (f *Feature) exportAll() {
	i18n := f.deps.I18n
	if s := f.cur(); s != nil && s.dirty() && !s.conflict {
		f.flush()
	}
	kit.OpenSavePicker(kit.SaveFilePickerOptions{
		Title:            i18n.T("notes.exportAll"),
		SuggestedName:    "notes-" + time.Now().Format("20060102") + ".zip",
		DefaultExtension: "zip",
		OnSave: func(path string) {
			if err := f.deps.Store.ExportZip(path); err != nil {
				f.toaster.Show(i18n.T("notes.exportFailed")+": "+kit.Humanize(err), "", ui.ToastError)
				f.validate()
				return
			}
			f.toaster.Show(i18n.T("notes.exportDone"), "", ui.ToastSuccess)
			f.validate()
		},
	})
}

// statusText 返回保存状态文案。
func (f *Feature) statusText() string {
	i18n := f.deps.I18n
	s := f.cur()
	switch {
	case s != nil && s.conflict:
		return i18n.T("notes.conflictShort")
	case s != nil && s.dirty():
		return i18n.T("notes.unsaved")
	default:
		return i18n.T("notes.saved")
	}
}
