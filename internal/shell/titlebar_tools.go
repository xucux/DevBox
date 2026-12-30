package shell

import (
	"slices"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// maxTitlebarTools 是标题栏最多固定的工具数：32px 高的标题栏里每个按钮占 32px，
// 6 个加上工具箱菜单与右侧原有按钮，在 900px 最小窗口下仍有余量。
const maxTitlebarTools = 6

// 标题栏与设置页里用到的组件 Key 段（避开 settings.go 已占用的号段）。
const (
	keyTitlebarTool = 3900
)

// loadToolEntries 从工具箱页面读取目录；未实现 kit.Toolbox 时返回 nil。
func (s *Shell) loadToolEntries() []kit.ToolEntry {
	view, ok := s.deps.Views["tools"]
	if !ok {
		return nil
	}
	tb, ok := view.(kit.Toolbox)
	if !ok {
		return nil
	}
	return tb.ToolEntries()
}

// toolsCatalog 返回已按当前语言解析的工具目录（语言切换后由 refreshToolCatalog 刷新）。
func (s *Shell) toolsCatalog() []kit.ToolEntry { return s.toolEntries }

// refreshToolCatalog 在切换语言后重建目录（标题/说明/分组名需要重新取词）。
func (s *Shell) refreshToolCatalog() {
	s.toolEntries = s.loadToolEntries()
}

// normalizePinned 过滤未知 ID、去重并按上限截断，保持原顺序。
func (s *Shell) normalizePinned(ids []string) []string {
	cat := s.toolsCatalog()
	if len(cat) == 0 {
		return nil
	}
	known := make(map[string]bool, len(cat))
	for _, e := range cat {
		known[e.ID] = true
	}
	out := make([]string, 0, min(len(ids), maxTitlebarTools))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || !known[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) == maxTitlebarTools {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Shell) knownTool(id string) (kit.ToolEntry, bool) {
	for _, e := range s.toolsCatalog() {
		if e.ID == id {
			return e, true
		}
	}
	return kit.ToolEntry{}, false
}

// TitlebarTools 返回当前固定到标题栏的工具 ID 快照。
func (s *Shell) TitlebarTools() []string { return slices.Clone(s.titlebarTools) }

// IsTitlebarToolPinned 报告某工具是否固定在标题栏（供工具箱卡片右键菜单判断）。
func (s *Shell) IsTitlebarToolPinned(id string) bool {
	return slices.Contains(s.titlebarTools, id)
}

// ToggleTitlebarTool 切换某工具的固定状态（供工具箱卡片右键菜单调用）。
func (s *Shell) ToggleTitlebarTool(id string) {
	if slices.Contains(s.titlebarTools, id) {
		s.removeTitlebarTool(id)
		return
	}
	s.addTitlebarTool(id)
}

func (s *Shell) addTitlebarTool(id string) bool {
	if _, ok := s.knownTool(id); !ok || slices.Contains(s.titlebarTools, id) || len(s.titlebarTools) >= maxTitlebarTools {
		return false
	}
	s.titlebarTools = append(s.titlebarTools, id)
	s.persistTitlebarTools()
	return true
}

func (s *Shell) removeTitlebarTool(id string) bool {
	idx := slices.Index(s.titlebarTools, id)
	if idx < 0 {
		return false
	}
	s.titlebarTools = slices.Delete(s.titlebarTools, idx, idx+1)
	s.persistTitlebarTools()
	return true
}

// moveTitlebarTool 把工具在固定清单里上移（delta=-1）或下移（delta=+1）。
func (s *Shell) moveTitlebarTool(id string, delta int) bool {
	idx := slices.Index(s.titlebarTools, id)
	to := idx + delta
	if idx < 0 || to < 0 || to >= len(s.titlebarTools) {
		return false
	}
	s.titlebarTools[idx], s.titlebarTools[to] = s.titlebarTools[to], s.titlebarTools[idx]
	s.persistTitlebarTools()
	return true
}

// persistTitlebarTools 回写配置并重绘；落盘失败由装配层记日志，界面不阻塞。
func (s *Shell) persistTitlebarTools() {
	if s.deps.OnTitlebarTools != nil {
		s.deps.OnTitlebarTools(slices.Clone(s.titlebarTools))
	}
	s.invalidate()
}

// openTool 切到工具箱并直达指定工具；当前不在工具箱页也能用。
func (s *Shell) openTool(id string) {
	view, ok := s.deps.Views["tools"]
	if !ok {
		return
	}
	tb, ok := view.(kit.Toolbox)
	if !ok {
		return
	}
	s.Navigate("tools")
	tb.OpenTool(id)
	s.invalidate()
}

// titlebarToolButtons 画固定工具图标与「工具箱」菜单按钮，返回菜单按钮的 Box 作锚点。
// 没有工具箱（未实现 kit.Toolbox）时第二个返回值是 false，调用方不声明菜单。
func (s *Shell) titlebarToolButtons(c ui.C) (ui.Box, bool) {
	cat := s.toolsCatalog()
	if len(cat) == 0 {
		return ui.Box{}, false
	}
	i18n := s.deps.I18n
	theme := c.Theme()
	for _, id := range s.titlebarTools {
		entry, ok := s.knownTool(id)
		if !ok {
			continue
		}
		btn := ui.Button(c.Key("titlebar.tool."+id), entry.Title).Icon(entry.Icon).
			Color(theme.MutedForeground).Ghost().IconOnly().Tooltip(entry.Title)
		if btn.Clicked() {
			s.openTool(id)
		}
		unpin := i18n.T("titlebar.tools.unpin")
		ui.ContextMenu(c, btn, func(menu *ui.MenuItems) {
			if menu.Item(unpin).Icon(kit.IconActionPin).Clicked() {
				c.After(func() { s.removeTitlebarTool(id) })
			}
		})
	}
	label := i18n.T("titlebar.tools.menu")
	trigger := ui.Button(c.KeyInt(keyTitlebarTool), label).Icon(kit.IconNavTools).
		Color(theme.MutedForeground).Ghost().IconOnly().Tooltip(label)
	if trigger.Clicked() {
		s.toolsMenuOpen = !s.toolsMenuOpen
		s.invalidate()
	}
	return trigger, true
}

// toolsMenu 声明「工具箱」下拉：分组列出全部工具、固定到标题栏子菜单、管理与搜索入口。
func (s *Shell) toolsMenu(c ui.C, anchor ui.Box) {
	i18n := s.deps.I18n
	cat := s.toolsCatalog()
	ui.Menu(c, anchor, &s.toolsMenuOpen, func(menu *ui.MenuItems) {
		lastGroup := ""
		for _, e := range cat {
			if e.Group != lastGroup {
				if lastGroup != "" {
					menu.Separator()
				}
				menu.Label(e.Group)
				lastGroup = e.Group
			}
			if menu.Item(e.Title).Icon(e.Icon).Clicked() {
				s.openTool(e.ID)
			}
		}
		menu.Separator()
		menu.Sub(i18n.T("titlebar.tools.pin"), func(sub *ui.MenuItems) {
			for _, e := range cat {
				pinned := slices.Contains(s.titlebarTools, e.ID)
				full := len(s.titlebarTools) >= maxTitlebarTools
				item := sub.Item(e.Title).Icon(e.Icon).Checked(pinned).Disabled(full && !pinned)
				if item.Toggled() {
					c.After(func() { s.ToggleTitlebarTool(e.ID) })
				}
			}
		})
		menu.Separator()
		if menu.Item(i18n.T("titlebar.tools.manage")).Clicked() {
			s.settingsTab = tabTitlebar
			s.OpenSettings()
		}
		if menu.Item(i18n.T("titlebar.tools.search")).Keys(ui.Primary, "k").Clicked() {
			s.openPalette()
		}
	})
}

// titlebarPane 是设置弹窗的「标题栏」分类：固定清单排序/移除 + 全部工具添加。
func (s *Shell) titlebarPane(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()
	cat := s.toolsCatalog()
	byID := make(map[string]kit.ToolEntry, len(cat))
	for _, e := range cat {
		byID[e.ID] = e
	}
	// 本帧按快照声明：固定/移除/重排在绘制后由 c.After 生效，避免边遍历边改切片。
	pinned := slices.Clone(s.titlebarTools)
	full := len(pinned) >= maxTitlebarTools

	ui.Text(c, i18n.T("settings.titlebar.pinned")).FontSize(15).Bold()
	ui.Wrap(c, i18n.T("settings.titlebar.hint")).FontSize(12).Muted()
	if len(pinned) == 0 {
		ui.Text(c, i18n.T("settings.titlebar.empty")).FontSize(12).Muted()
	} else {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for i, id := range pinned {
				entry, ok := byID[id]
				if !ok {
					continue
				}
				ui.Row(c.Key("settings.tb.row." + id)).FillWidth().Height(34).Items(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, entry.Icon).Size(16, 16).Color(theme.MutedForeground)
					ui.Text(c, entry.Title).FontSize(13).Grow(1)
					ui.Text(c, strconv.Itoa(i+1)).FontSize(11).Muted().Width(18)
					upLabel := i18n.T("settings.titlebar.up")
					if ui.Button(c.Key("settings.tb.up."+id), upLabel).Icon(kit.IconActionUp).
						Ghost().Small().IconOnly().Tooltip(upLabel).Disabled(i == 0).Clicked() {
						c.After(func() { s.moveTitlebarTool(id, -1) })
					}
					downLabel := i18n.T("settings.titlebar.down")
					if ui.Button(c.Key("settings.tb.down."+id), downLabel).Icon(kit.IconActionDown).
						Ghost().Small().IconOnly().Tooltip(downLabel).Disabled(i == len(pinned)-1).Clicked() {
						c.After(func() { s.moveTitlebarTool(id, 1) })
					}
					removeLabel := i18n.T("settings.titlebar.remove")
					if ui.Button(c.Key("settings.tb.remove."+id), removeLabel).Icon(kit.IconActionDelete).
						Ghost().Small().IconOnly().Tooltip(removeLabel).Clicked() {
						c.After(func() { s.removeTitlebarTool(id) })
					}
				})
			}
		})
	}

	ui.Divider(c)
	ui.Text(c, i18n.T("settings.titlebar.all")).FontSize(15).Bold()
	if full {
		ui.Text(c, i18n.T("settings.titlebar.full")).FontSize(11).Color(theme.Danger)
	}
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		for _, e := range cat {
			entryPinned := slices.Contains(pinned, e.ID)
			ui.Row(c.Key("settings.tb.all." + e.ID)).FillWidth().Height(32).Items(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, e.Icon).Size(16, 16).Color(theme.MutedForeground)
				ui.Text(c, e.Title).FontSize(13)
				ui.Text(c, e.Group).FontSize(11).Muted()
				ui.Spacer(c)
				switch {
				case entryPinned:
					ui.Text(c, i18n.T("settings.titlebar.pinnedTag")).FontSize(11).Muted()
				case full:
					addLabel := i18n.T("settings.titlebar.add")
					ui.Button(c.Key("settings.tb.add."+e.ID), addLabel).Ghost().Small().Disabled(true)
				default:
					addLabel := i18n.T("settings.titlebar.add")
					if ui.Button(c.Key("settings.tb.add."+e.ID), addLabel).Ghost().Small().Clicked() {
						c.After(func() { s.addTitlebarTool(e.ID) })
					}
				}
			})
		}
	})
}

// paletteKind 是命令面板条目的类型：工具直达、功能页切换、操作。
type paletteKind uint8

const (
	paletteTool paletteKind = iota
	palettePage
	paletteAction
)

// 命令面板里的操作 ID（与功能页 ID 不在同一命名空间，但也不用撞名）。
const (
	paletteActionSettings = "action.settings"
	paletteActionMini     = "action.miniPanel"
)

// paletteItem 是命令面板的一行：功能页、工具箱工具或操作。
type paletteItem struct {
	ID    string
	Title string
	Desc  string
	Group string
	Icon  gfx.Icon
	Kind  paletteKind
}

// toolPalette 是 Ctrl/⌘+K / Ctrl/⌘+Shift+P 命令面板的模型：查询、过滤结果与列表选中态。
//
// 不用 ui/command：Viva v0.6.12 的命令组件输入命中不带文本几何，窗口文本服务
// 不会把它当成可输入目标（无头驱动下 Type 报 no focused text field），
// 改用 TextField + List 组合，输入与键盘行为与工具箱搜索一致且可测。
type toolPalette struct {
	open  bool
	focus bool
	query string
	items []paletteItem
	list  ui.ListState
}

// paletteCatalog 汇集三类条目：功能页（与侧栏同一张表）、工具箱工具、常用操作。
//
// 顺序即默认展示顺序：先导航，再工具，最后操作；过滤只在各自组内保持原序。
func (s *Shell) paletteCatalog() []paletteItem {
	i18n := s.deps.I18n
	out := make([]paletteItem, 0, len(items())+len(s.toolsCatalog())+2)

	pageGroup := i18n.T("palette.group.pages")
	for _, sec := range sections {
		groupTitle := i18n.T(sec.TitleKey)
		for _, it := range sec.Items {
			out = append(out, paletteItem{
				ID:    it.ID,
				Title: i18n.T(it.TitleKey),
				Desc:  groupTitle,
				Group: pageGroup,
				Icon:  it.Icon,
				Kind:  palettePage,
			})
		}
	}

	for _, e := range s.toolsCatalog() {
		out = append(out, paletteItem{
			ID: e.ID, Title: e.Title, Desc: e.Desc, Group: e.Group, Icon: e.Icon, Kind: paletteTool,
		})
	}

	actionGroup := i18n.T("palette.group.actions")
	out = append(out, paletteItem{
		ID:    paletteActionSettings,
		Title: i18n.T("nav.settings"),
		Desc:  i18n.T("palette.action.settingsHint"),
		Group: actionGroup,
		Icon:  kit.IconNavSettings,
		Kind:  paletteAction,
	})
	if s.deps.ToggleMiniPanel != nil {
		out = append(out, paletteItem{
			ID:    paletteActionMini,
			Title: i18n.T("palette.action.miniPanel"),
			Desc:  i18n.T("palette.action.miniPanelHint"),
			Group: actionGroup,
			Icon:  kit.IconNavSticky,
			Kind:  paletteAction,
		})
	}
	return out
}

// refreshPalette 按查询词过滤条目：标题、说明、分组与 ID 都参与匹配。
func (s *Shell) refreshPalette() {
	p := &s.palette
	q := strings.ToLower(strings.TrimSpace(p.query))
	p.items = p.items[:0]
	for _, e := range s.paletteCatalog() {
		if q != "" &&
			!strings.Contains(strings.ToLower(e.Title), q) &&
			!strings.Contains(strings.ToLower(e.Desc), q) &&
			!strings.Contains(strings.ToLower(e.Group), q) &&
			!strings.Contains(strings.ToLower(e.ID), q) {
			continue
		}
		p.items = append(p.items, e)
	}
}

// openPalette 打开命令面板并请求查询框焦点（下一帧在 modal body 里做）。
func (s *Shell) openPalette() {
	if s.palette.open {
		return
	}
	p := &s.palette
	p.open = true
	p.focus = true
	p.query = ""
	s.refreshPalette()
	p.list.Select(0)
	s.toolsMenuOpen = false
	s.invalidate()
}

// choosePalette 关闭面板并执行第 index 个过滤结果。
func (s *Shell) choosePalette(index int) {
	p := &s.palette
	if index < 0 || index >= len(p.items) {
		return
	}
	item := p.items[index]
	p.open = false
	switch item.Kind {
	case palettePage:
		s.Navigate(item.ID)
	case paletteAction:
		s.runPaletteAction(item.ID)
	default:
		s.openTool(item.ID)
	}
	s.invalidate()
}

// runPaletteAction 执行命令面板里的操作。
func (s *Shell) runPaletteAction(id string) {
	switch id {
	case paletteActionSettings:
		s.OpenSettings()
	case paletteActionMini:
		if s.deps.ToggleMiniPanel != nil {
			s.deps.ToggleMiniPanel()
		}
	}
}

// paletteModal 把命令面板放在 Modal 里：自带遮罩、Esc 关闭与焦点作用域。
func (s *Shell) paletteModal(c ui.C) {
	p := &s.palette
	if !p.open {
		return
	}
	i18n := s.deps.I18n
	theme := c.Theme()
	ui.Modal(c, &p.open, i18n.T("palette.title"), ui.ModalSpec{Width: 560, Height: 440, NoClose: true},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				search := ui.TextField(c, &p.query, i18n.T("palette.label"), i18n.T("palette.placeholder")).
					FillWidth().Icon(kit.IconActionSearch)
				if p.focus {
					p.focus = false
					search.RequestFocus()
				}
				submitted := search.Submitted()
				if search.Changed() {
					s.refreshPalette()
					p.list.Select(0)
				}
				if submitted {
					idx := p.list.Selected()
					if idx < 0 {
						idx = 0
					}
					s.choosePalette(idx)
					return
				}
				if len(p.items) == 0 {
					ui.Text(c, i18n.T("palette.empty")).FontSize(12).Muted().PadTop(16).TextCenter()
					return
				}
				p.list.Label = func(i int) string {
					if i >= 0 && i < len(p.items) {
						return p.items[i].Title
					}
					return ""
				}
				p.list.NoTypeahead = true
				ui.List(c, &p.list, len(p.items), func(row ui.ListRow) {
					item := p.items[row.Index]
					row.Element.PadX(8).PadY(6).Gap(10).Items(ui.Center).Radius(6)
					if row.Current() {
						row.Element.Background(theme.Muted)
					}
					row.Element.Children(func() {
						ui.Icon(row.C, item.Icon).Size(16, 16).Color(theme.MutedForeground)
						ui.Column(row.C).Grow(1).Basis(0).Gap(1).Children(func() {
							ui.Text(row.C, item.Title).FontSize(13).Ellipsis()
							ui.Text(row.C, item.Desc).FontSize(11).Muted().Ellipsis()
						})
						ui.Text(row.C, item.Group).FontSize(11).Muted()
					})
					if row.Element.Clicked() {
						c.After(func() { s.choosePalette(row.Index) })
					}
				}).Grow(1).FillWidth()
				if idx, ok := p.list.Submitted(); ok {
					c.After(func() { s.choosePalette(idx) })
				}
			})
		}, nil)
}

// paletteShortcut 声明命令面板快捷键：Primary+K 或 Primary+Shift+P
// （mac 为 ⌘K / ⌘⇧P，其余为 Ctrl+K / Ctrl+Shift+P；后者贴合 VS Code 习惯）。
func (s *Shell) paletteShortcut(c ui.C) {
	if s.palette.open || s.settingsOpen {
		return
	}
	if ui.Shortcut(c, ui.Primary, "k") || ui.Shortcut(c, ui.Primary|ui.Shift, "p") {
		s.openPalette()
	}
}
