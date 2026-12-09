package manual

import (
	"strconv"

	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// Deps 是速查手册页的依赖。
type Deps struct {
	I18n *kit.I18n
	// DataDir 是数据根目录（%APPDATA%\DevBox）；用于读取 manual/ 覆盖文件。
	DataDir string
	// Cfg / SaveConfig 用于持久化收藏。
	Cfg        *core.Config
	SaveConfig func() error
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
}

// row 是列表里的一行：分组标题或一条命令。
type row struct {
	header string
	item   Item
}

// Feature 是速查手册页。字段只在窗口线程读写。
type Feature struct {
	deps   Deps
	loaded bool

	cats    []Category
	active  int
	query   string
	onlyFav bool
	list    ui.ListState

	favorites map[string]bool
	warning   string
	detail    string
	alert     *alert.Alert
	toaster   ui.Toaster
}

// New 构造速查手册页。
func New(d Deps) *Feature {
	return &Feature{deps: d, alert: alert.New(), favorites: map[string]bool{}}
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "manual" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.manual") }

// OnShow / OnHide：数据在首次 View 时一次读入，没有后台轮询。
func (f *Feature) OnShow() {}
func (f *Feature) OnHide() {}

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if !f.loaded {
		f.loaded = true
		f.load()
	}
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().FillHeight().Children(func() {
		ui.Column(c).Width(200).FillHeight().Pad(kit.PagePad).Gap(2).Children(func() {
			for idx := range f.cats {
				f.categoryRow(c, idx)
			}
		})
		ui.Divider(c)
		ui.Column(c).Grow(1).FillHeight().Children(func() {
			ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
				ui.TextField(c, &f.query, "", i18n.T("manual.search")).FillWidth().Grow(1)
				ui.Checkbox(c, &f.onlyFav, i18n.T("manual.onlyFavorites"))
			})
			f.warningBar(c)

			if len(f.cats) == 0 {
				empty.View(c, empty.Spec{
					Icon: kit.IconEmptyInbox, Boxed: true, Title: i18n.T("manual.empty"),
				}, nil).Grow(1).FillWidth().PadX(kit.PagePad)
				return
			}
			cat := f.cats[f.active]
			rows := filterItems(cat, f.query, f.onlyFav, f.favorites)
			if len(rows) == 0 {
				empty.View(c, empty.Spec{
					Icon: kit.IconEmptyInbox, Boxed: true, Title: i18n.T("manual.noMatch"),
				}, nil).Grow(1).FillWidth().PadX(kit.PagePad)
				return
			}
			ui.List(c, &f.list, len(rows), func(listRow ui.ListRow) {
				if listRow.Index < 0 || listRow.Index >= len(rows) {
					return
				}
				f.rowView(listRow, rows[listRow.Index])
			}).Grow(1).FillWidth()
		})
	})

	ui.Toasts(c, &f.toaster)
}

// load 读取四组手册并恢复收藏。
func (f *Feature) load() {
	result := loadAll(f.deps.DataDir)
	f.cats = result.Categories
	f.warning = result.Warning
	f.detail = result.Detail
	f.favorites = map[string]bool{}
	if f.deps.Cfg != nil {
		for _, id := range f.deps.Cfg.Manual.WithDefaults().Favorites {
			f.favorites[id] = true
		}
	}
	if f.active >= len(f.cats) {
		f.active = 0
	}
}

// categoryRow 是左侧分类入口。
func (f *Feature) categoryRow(c ui.C, idx int) {
	cat := f.cats[idx]
	i18n := f.deps.I18n
	cc := c.KeyInt(idx)
	label := categoryName(i18n, cat.ID)
	selected := idx == f.active

	row := ui.Row(cc).FillWidth().PadX(10).PadY(8).Radius(6).Gap(8).Items(ui.Center).
		Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(c.Theme().Hover))
	if selected {
		row = row.Background(c.Theme().Secondary)
	}
	if row.Clicked() {
		f.active = idx
		f.invalidate()
	}
	row.Children(func() {
		text := ui.Text(cc, label).FontSize(13)
		if selected {
			text = text.Bold()
		}
		ui.Spacer(c)
		ui.Text(cc, strconv.Itoa(cat.totalItems())).FontSize(10).Muted()
	})
}

// warningBar 显示数据目录覆盖文件的解析失败提示。
func (f *Feature) warningBar(c ui.C) {
	if f.warning == "" || f.detail == "" {
		return
	}
	i18n := f.deps.I18n
	f.alert.Reopen()
	f.alert.View(c, alert.Spec{
		Status:      ui.StatusWarning,
		Description: f.warning,
		Action:      i18n.T("common.copyDetails"),
		Closable:    true,
	}).FillWidth().PadX(kit.PagePad).PadBottom(6)
	if f.alert.ActionClicked() {
		_ = clip.SetClipboardText(f.detail)
	}
	if f.alert.Closed() {
		f.detail = ""
	}
}

// rowView 声明分组标题或一条命令。
func (f *Feature) rowView(listRow ui.ListRow, data row) {
	i18n := f.deps.I18n
	if data.header != "" {
		listRow.Element.PadX(6).PadY(8).Children(func() {
			ui.Text(listRow.C, data.header).FontSize(11).Muted().Bold()
		})
		return
	}

	item := data.item
	listRow.Element.PadX(10).PadY(8).Gap(10).Items(ui.Center)
	listRow.Element.Children(func() {
		ui.Column(listRow.C).Grow(1).Gap(3).Children(func() {
			ui.Text(listRow.C, item.Title).FontSize(13).Bold().Ellipsis()
			ui.Text(listRow.C, item.Cmd).FontSize(12)
			if item.Desc != "" {
				ui.Text(listRow.C, item.Desc).FontSize(10).Muted().Ellipsis()
			}
		})
		favoriteLabel := i18n.T("manual.favorite")
		if f.favorites[item.ID] {
			favoriteLabel = i18n.T("manual.unfavorite")
		}
		if ui.Button(listRow.C, favoriteLabel).Ghost().Small().Clicked() {
			f.toggleFavorite(item.ID)
		}
		if ui.Button(listRow.C, i18n.T("manual.copy")).Icon(kit.IconActionCopy).
			Ghost().Small().IconOnly().Tooltip(i18n.T("manual.copy")).Clicked() {
			f.copyCommand(item)
		}
	})
}

func (f *Feature) toggleFavorite(id string) {
	if f.favorites[id] {
		delete(f.favorites, id)
	} else {
		f.favorites[id] = true
	}
	if f.deps.Cfg != nil {
		// 按当前分类与条目顺序重建，保证配置文件稳定且丢弃失效 id。
		var ids []string
		for _, cat := range f.cats {
			for _, group := range cat.Groups {
				for _, item := range group.Items {
					if f.favorites[item.ID] {
						ids = append(ids, item.ID)
					}
				}
			}
		}
		f.deps.Cfg.Manual.Favorites = ids
		if f.deps.SaveConfig != nil {
			_ = f.deps.SaveConfig()
		}
	}
	f.invalidate()
}

func (f *Feature) copyCommand(item Item) {
	if err := clip.SetClipboardText(item.Cmd); err != nil {
		f.toaster.Show(f.deps.I18n.T("manual.copyFailed"), "", ui.ToastError)
		return
	}
	f.toaster.Show(f.deps.I18n.T("manual.copied"), "", ui.ToastSuccess)
}

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}
