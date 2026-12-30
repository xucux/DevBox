package shell

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// settingsTab 是设置弹窗左侧的分类。取值顺序即展示顺序。
type settingsTab int

const (
	tabAppearance settingsTab = iota // 外观：配色 + 明暗
	tabGeneral                       // 通用：开机自启等
	tabShortcuts                     // 快捷键：两条系统级全局热键
	tabTitlebar                      // 标题栏：固定到标题栏的工具清单
	tabClipboard                     // 剪贴板：记录开关、保留条数、忽略应用、敏感过滤
	tabLanguage                      // 语言
	tabUpdate                        // 更新：检查、beta 通道与安装
	tabAbout                         // 关于
)

// settingsTabs 是左侧分类列表：与主导航复用行样式。
var settingsTabs = []struct {
	Tab      settingsTab
	TitleKey string
	Icon     gfx.Icon
}{
	{tabAppearance, "settings.tab.appearance", kit.IconToolPalette},
	{tabGeneral, "settings.tab.general", kit.IconNavSettings},
	{tabShortcuts, "settings.tab.shortcuts", kit.IconToolKey},
	{tabTitlebar, "settings.tab.titlebar", kit.IconNavTools},
	{tabClipboard, "settings.tab.clipboard", kit.IconNavClipboard},
	{tabLanguage, "settings.tab.language", kit.IconNavNet},
	{tabUpdate, "settings.tab.update", kit.IconActionUpdate},
	{tabAbout, "settings.tab.about", kit.IconInfo},
}

// 组件 Key 号段：主导航按业务 ID 命名，设置入口 2000、弹窗内 3000 起。
// 各段留足空量，新增导航项不会和弹窗里的控件抢名字。
const (
	keySettingsEntry = 2000
	keySettingsTab   = 3000
	keyPaletteRow    = 3100
	keyLangRow       = 3200
	keyClipPaused    = 3300
	keyClipMinus     = 3301
	keyClipPlus      = 3302
	keyClipIgnore    = 3310
	keyClipSecrets   = 3320
	keyAutoStart     = 3400
	keyVersionRow    = 3500
	keyAboutRepo     = 3600
	keyHistoryMore   = 3610
	keyHistoryPrev   = 3611
	keyHistoryNext   = 3612
	// keyHistoryAllRow 是「全部更新记录」弹窗里的行；与「关于」页的 keyVersionRow
	// 分开，因为两个列表会同时存在（弹窗叠在设置页上）。
	keyHistoryAllRow  = 3620
	keyUpdateBeta     = 3700
	keyUpdateLANShare = 3701
	keyUpdateCheck    = 3710
	keyUpdateInstall  = 3711
	keyUpdateNotes    = 3712
	keyUpdateCopyErr  = 3713
	keyUpdateProxy    = 3720
	keyUpdateProxyOK  = 3721
	// keyUpdateProxyPreset 起是「快捷填入」的几个本机代理地址按钮。
	keyUpdateProxyPreset  = 3722
	keyUpdateSource       = 3730
	keyUpdateMirror       = 3731
	keyUpdateMirrorPreset = 3732
	keyUpdDlgSource       = 3740
	keyUpdDlgChannel      = 3741
	// 快捷键分类的控件：两条热键各自一个输入框与开关，外加应用/恢复默认。
	keyShortcutMiniField   = 3800
	keyShortcutMiniSwitch  = 3801
	keyShortcutTransField  = 3802
	keyShortcutTransSwitch = 3803
	keyShortcutApply       = 3810
	keyShortcutReset       = 3811
)

// clipEntriesStep 是保留条数每次增减的步长；范围限制在 200–20000。
const (
	clipEntriesStep = 100
	clipEntriesMin  = 200
	clipEntriesMax  = 20000
)

// 「关于」页的更新记录只列最近几条，其余收进分页弹窗。
const (
	historyPreviewCount = 3
	historyPageSize     = 8
)

// settings 声明设置弹窗。关闭方式交给 ui.Modal：Esc、点遮罩、右上角关闭、「完成」都把它置 false。
func (s *Shell) settings(c ui.C) {
	if !s.settingsOpen {
		return
	}
	i18n := s.deps.I18n

	// 高度按窗口给，而不是写死 520：分类里内容最多的是「更新」，自定义代理展开后
	// 内容约 483 高，520 的弹窗装不下，会把「代理地址」输入框与快捷填入切到折叠线以下
	// （选了「自定义」却看不到输入框）。上限 640，下限 520；窗口不够时框架会把表面
	// 夹在「窗口高 - 32」以内（ui/dialog_paint.go），滚动区照旧兜底。
	height := float32(520)
	if bounds := c.Bounds(); bounds.Height > 0 {
		height = min(max(bounds.Height-32, 520), 640)
	}
	ui.Modal(c, &s.settingsOpen, i18n.T("settings.title"), ui.ModalSpec{Width: 720, Height: height},
		func() { s.settingsBody(c) },
		func() {
			if ui.Button(c, i18n.T("settings.done")).Clicked() {
				s.CloseSettings()
			}
		},
	)
}

// settingsBody 是弹窗的左右布局：左分类、右参数。
func (s *Shell) settingsBody(c ui.C) {
	ui.Row(c).Fill().Children(func() {
		ui.Column(c).Width(148).Shrink(0).FillHeight().PadRight(10).Gap(3).
			FocusGroup(ui.FocusVertical).Children(func() {
			for idx, tab := range settingsTabs {
				if s.navItem(c.KeyInt(keySettingsTab+idx), tab.Icon, tab.TitleKey, tab.Tab == s.settingsTab, false, 0) {
					s.settingsTab = tab.Tab
					s.invalidate()
				}
			}
		})
		ui.Divider(c)
		// 内容可能比弹窗高（「更新」页展开自定义代理就会超），右侧自己滚动；
		// 给出滚动条，小窗口下用户才知道下面还有控件。
		ui.Scroll(c.KeyInt(int(s.settingsTab))).Grow(1).Basis(0).FillHeight().Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadLeft(20).PadRight(8).PadY(8).Gap(14).Children(func() {
				switch s.settingsTab {
				case tabGeneral:
					s.generalPane(c)
				case tabShortcuts:
					s.shortcutsPane(c)
				case tabTitlebar:
					s.titlebarPane(c)
				case tabClipboard:
					s.clipboardPane(c)
				case tabLanguage:
					s.languagePane(c)
				case tabUpdate:
					s.updatePane(c)
				case tabAbout:
					s.aboutPane(c)
				default:
					s.appearancePane(c)
				}
			})
		})
	})
}

// appearancePane 预览窗口沿用与实际界面相同的色板和明暗模式。
func (s *Shell) appearancePane(c ui.C) {
	i18n := s.deps.I18n
	ui.Text(c, i18n.T("settings.mode")).FontSize(15).Bold()
	choices := make([]string, 0, len(kit.Modes()))
	for _, m := range kit.Modes() {
		choices = append(choices, string(m))
	}
	mode := string(s.mode)
	if ui.Choice(c, &mode, choices, func(v string) string {
		return i18n.T(kit.Mode(v).NameKey())
	}).FillWidth().Changed() {
		s.setMode(kit.NormalizeMode(mode))
	}
	ui.Wrap(c, i18n.T("settings.modeHint")).FontSize(12).Muted()
	ui.Divider(c)
	ui.Text(c, i18n.T("shell.palette")).FontSize(15).Bold()
	ui.Row(c).FillWidth().Gap(8).FocusGroup(ui.FocusHorizontal).Children(func() {
		for idx, id := range kit.ThemeIDs() {
			s.palettePreview(c.KeyInt(keyPaletteRow+idx), id)
		}
	})
	ui.Wrap(c, i18n.T("settings.paletteHint")).FontSize(12).Muted()
}

// palettePreview 展示侧栏、内容、卡片和操作按钮，选中态额外用勾标识。
func (s *Shell) palettePreview(c ui.C, id kit.ThemeID) {
	t := c.Theme()
	dark := s.Dark()
	p := kit.Build(id, dark)
	selected := s.themeID == id
	label := s.deps.I18n.T(kit.ThemeNameKey(id))
	border, bg := t.Border, t.Card
	if selected {
		border, bg = t.Primary, t.Secondary
	}
	tile := ui.Column(c).Grow(1).Basis(0).Radius(9).Border(1, border).Background(bg).
		Pad(6).Gap(8).Items(ui.Center).
		HitWith(ui.ID(c), label, gfx.HitOptions{Role: gfx.RoleRadio, Checked: selected, Cursor: gfx.PointerCursorHand}).
		Hover(ui.Look{}.Border(t.Primary)).Focus(ui.Look{}.Ring(2, t.Ring))
	if tile.Clicked() {
		s.setTheme(id)
	}
	tile.Children(func() {
		ui.Row(c).FillWidth().Height(66).Radius(5).Background(kit.SidebarSurface(id, dark)).
			Border(1, p.Border).Pad(5).Gap(5).Children(func() {
			ui.Column(c).Width(15).Gap(5).PadTop(3).Children(func() {
				ui.Row(c).FillWidth().Height(5).Radius(2).Background(p.Primary)
				ui.Row(c).FillWidth().Height(3).Radius(1.5).Background(p.Border)
				ui.Row(c).Width(10).Height(3).Radius(1.5).Background(p.Border)
			})
			ui.Column(c).Grow(1).FillHeight().Background(kit.PageSurface(id, dark)).Radius(3).
				Pad(4).Gap(4).Children(func() {
				ui.Row(c).Width(20).Height(3).Radius(1.5).Background(p.Foreground)
				ui.Row(c).FillWidth().Grow(1).Radius(3).Background(p.Card).Border(1, p.Border)
				ui.Row(c).Width(16).Height(6).Radius(2).Background(p.Primary)
			})
		})
		ui.Row(c).Gap(3).Items(ui.Center).Children(func() {
			if selected {
				ui.Icon(c, kit.IconActionCheck).Size(13, 13).Color(kit.EnsureContrast(t.Primary, 4.5, t.Secondary))
				ui.Text(c, label).FontSize(12).Bold()
			} else {
				ui.Text(c, label).FontSize(12)
			}
		})
	})
}

// generalPane 是「通用」分类：开机自启等启动行为。
//
// 状态以系统为准（Windows Run 项 / Linux autostart 文件），不在 config.json 里另存一份；
// 写入失败时回滚开关并保留原因，避免界面显示「已开启」但系统里没有。
func (s *Shell) generalPane(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()

	before := s.autoStart
	cc := c.KeyInt(keyAutoStart)
	var autoStartSwitch ui.Box
	ui.Row(cc).FillWidth().Items(ui.Center).Gap(12).Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, i18n.T("settings.autostart")).FontSize(13)
			ui.Text(cc, i18n.T("settings.autostartHint")).FontSize(11).Muted()
		})
		autoStartSwitch = ui.Switch(cc, &s.autoStart, "").Hit(ui.ID(cc), i18n.T("settings.autostart"))
	})
	// 与 Checkbox 相同：值要在 Clicked 第一次读取时才写回，先读 Clicked 再比较。
	if autoStartSwitch.Clicked() && s.autoStart != before {
		s.applyAutoStart(before)
	}
	if s.autoStartErr != "" {
		ui.Text(c, i18n.Tf("settings.autostartFailed", "err", s.autoStartErr)).
			FontSize(11).Color(theme.Danger).PadTop(8)
	}

	s.elevateRow(c)
}

// elevateRow 画「以管理员身份重启」：只有平台支持且当前不是管理员时才出现。
//
// 提权是另一个进程（系统确认框同意后启动副本），所以这里只负责发请求；
// 当前实例由 app.Boot 在副本起来后结束。
func (s *Shell) elevateRow(c ui.C) {
	if !s.deps.Caps.ElevatedLaunch || s.deps.RelaunchElevated == nil {
		return
	}
	i18n := s.deps.I18n
	theme := c.Theme()

	ui.Row(c).FillWidth().Items(ui.Center).Gap(12).PadTop(8).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, i18n.T("settings.elevate")).FontSize(13)
			ui.Wrap(c, i18n.T("settings.elevateHint")).FontSize(11).Muted()
		})
		if s.deps.Elevated {
			ui.Text(c, i18n.T("settings.elevatedAlready")).FontSize(11).Muted()
			return
		}
		if ui.Button(c, i18n.T("settings.elevateAction")).Outline().
			Disabled(s.elevatePending).Clicked() {
			s.elevatePending = true
			s.deps.RelaunchElevated()
		}
	})
	if s.elevateErr != "" {
		ui.Text(c, i18n.Tf("settings.elevateFailed", "err", s.elevateErr)).
			FontSize(11).Color(theme.Danger)
	}
}

// SetElevateError 记录「以管理员身份重启」的结果（由 app.Boot 在窗口线程调用）。
//
// 用户拒绝系统确认框不算失败：viva 把它报成 ErrElevationDeclined，是选择而不是错误。
func (s *Shell) SetElevateError(err error) {
	s.elevatePending = false
	if err == nil || errors.Is(err, vivaapp.ErrElevationDeclined) {
		s.elevateErr = ""
	} else {
		s.elevateErr = kit.Humanize(err)
	}
	s.invalidate()
}

// applyAutoStart 把开关写进系统；失败时回滚到 previous 并记下错误。
func (s *Shell) applyAutoStart(previous bool) {
	if s.deps.SetAutoStart == nil {
		s.autoStart = previous
		s.invalidate()
		return
	}
	if err := s.deps.SetAutoStart(s.autoStart); err != nil {
		s.autoStart = previous
		s.autoStartErr = err.Error()
	} else {
		s.autoStartErr = ""
	}
	s.invalidate()
}

// choiceRow 画一行「单选」：整行可点、悬停有底色、选中是底色 + 行尾主色圆点。
//
// 选中态不用描边：描边看起来像输入框，而黑白方案的主色接近前景色，描边也糊在一起；
// 圆点用主色，任何配色下都读得出「选的是这一项」。
func (s *Shell) choiceRow(cc ui.C, label string, selected bool, onClick func()) {
	theme := cc.Theme()

	row := ui.Row(cc).FillWidth().PadX(10).PadY(7).Radius(7).Gap(10).Items(ui.Center).
		Hit(ui.ID(cc), label).
		Hover(ui.Look{}.Background(theme.Hover))
	if selected {
		row = row.Background(theme.Secondary)
	}
	if row.Clicked() {
		onClick()
	}
	row.Children(func() {
		text := ui.Text(cc, label).FontSize(13)
		if selected {
			text = text.Bold()
		}
		ui.Spacer(cc)
		if selected {
			ui.Row(cc).Size(7, 7).Radius(3.5).Background(theme.Primary)
		}
	})
}

// languagePane 是「语言」分类：语言用母语名呈现，切到英文后仍认得出自己的语言。
func (s *Shell) languagePane(c ui.C) {
	i18n := s.deps.I18n

	ui.Text(c, i18n.T("settings.languageUI")).FontSize(12)
	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for idx, lang := range kit.Langs() {
			cc := c.KeyInt(keyLangRow + idx)
			s.choiceRow(cc, nativeLangName(lang), lang == i18n.Lang(),
				func() { s.setLang(lang) })
		}
	})
	ui.Text(c, i18n.T("settings.languageHint")).FontSize(11).Muted()
}

// aboutPane 是「关于」分类：版本、平台与能力探测结果，出问题时便于让人一眼报给开发者。
// 下方是开源地址与最近几条版本记录：点任意一条记录打开详情弹窗（Markdown 正文），
// 记录多于 historyPreviewCount 条时末尾给「查看更多」，在分页弹窗里看全部。
func (s *Shell) aboutPane(c ui.C) {
	i18n := s.deps.I18n
	caps := s.deps.Caps
	theme := c.Theme()

	ui.Text(c, i18n.T("app.name")).FontSize(18).Bold()
	ui.Text(c, i18n.T("app.tagline")).FontSize(12).Muted()
	ui.Text(c, i18n.T("settings.about.desc")).FontSize(12).PadTop(8)
	ui.Text(c, i18n.Tf("shell.version", "version", s.deps.Version)+" · "+s.deps.OS).FontSize(12).Muted().PadTop(8)
	ui.Text(c, i18n.Tf("shell.caps",
		"multi", s.onOff(caps.MultiWindow),
		"transparent", s.onOff(caps.TransparentWindow),
		"elevated", s.onOff(caps.ElevatedLaunch),
	)).FontSize(11).Muted()

	// 开源地址：整行可点，用系统默认浏览器打开。
	cc := c.KeyInt(keyAboutRepo)
	repo := ui.Row(cc).FillWidth().PadX(10).PadY(7).Radius(7).Gap(8).Items(ui.Center).PadTop(4).
		Hit(ui.ID(cc), i18n.T("settings.about.repo")).
		Hover(ui.Look{}.Background(theme.Hover))
	if repo.Clicked() {
		s.openURL(projectRepoURL)
	}
	repo.Children(func() {
		ui.Text(cc, i18n.T("settings.about.repo")).FontSize(12).Muted()
		ui.Text(cc, projectRepoURL).FontSize(12).Color(theme.Primary).Ellipsis().Grow(1)
	})
	if s.repoErr != "" {
		ui.Text(c, i18n.Tf("settings.about.repoFailed", "err", s.repoErr)).
			FontSize(11).Color(theme.Danger)
	}

	ui.Text(c, i18n.T("settings.about.changelog")).FontSize(12).PadTop(6)
	if len(s.history) == 0 {
		ui.Text(c, i18n.T("settings.about.noHistory")).FontSize(11).Muted()
		return
	}
	shown := s.history
	if len(shown) > historyPreviewCount {
		shown = shown[:historyPreviewCount]
	}
	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for idx, entry := range shown {
			s.historyRow(c, keyVersionRow+idx, idx, entry)
		}
	})
	if len(s.history) > historyPreviewCount {
		ui.Row(c).FillWidth().PadTop(4).Children(func() {
			if ui.Button(c.KeyInt(keyHistoryMore), i18n.Tf("settings.about.more", "total", strconv.Itoa(len(s.history)))).
				Outline().Small().Clicked() {
				s.openHistoryList()
			}
		})
	}
}

// historyRow 是版本记录的一行：版本号 + 标题 + 日期，当前版本带标记。
// key 由调用方给：关于页与「全部更新记录」弹窗的列表同时存在，不能用同一段 key。
func (s *Shell) historyRow(c ui.C, key, idx int, entry core.VersionEntry) {
	theme := c.Theme()
	i18n := s.deps.I18n
	cc := c.KeyInt(key)
	title := s.versionTitle(entry)
	label := title
	if strings.TrimSpace(label) == "" {
		label = "v" + entry.Version
	}

	row := ui.Row(cc).FillWidth().PadX(10).PadY(7).Radius(7).Gap(8).Items(ui.Center).
		Hit(ui.ID(cc), label).
		Hover(ui.Look{}.Background(theme.Hover))
	if row.Clicked() {
		s.openHistory(idx)
	}
	row.Children(func() {
		ui.Text(cc, "v"+entry.Version).FontSize(12).Bold()
		if title != "" {
			ui.Text(cc, title).FontSize(12).Ellipsis().Grow(1)
		} else {
			ui.Spacer(cc)
		}
		if s.isCurrentVersion(entry) {
			ui.Text(cc, i18n.T("settings.about.current")).FontSize(10).Muted()
		}
		if entry.Date != "" {
			ui.Text(cc, entry.Date).FontSize(10).Muted()
		}
	})
}

// historyList 是「全部更新记录」弹窗：每页 historyPageSize 条，底部翻页；
// 点某条仍打开详情弹窗（叠在它之上），关掉详情回到这一页。
func (s *Shell) historyList(c ui.C) {
	if !s.historyAllOpen || len(s.history) <= historyPreviewCount {
		return
	}
	i18n := s.deps.I18n
	pages := (len(s.history) + historyPageSize - 1) / historyPageSize
	page := min(max(s.historyPage, 0), pages-1)
	s.historyPage = page

	ui.Modal(c, &s.historyAllOpen, i18n.T("settings.about.allTitle"), ui.ModalSpec{Width: 560, Height: 430},
		func() { s.historyListBody(c, page, pages) },
		nil,
	)
}

// historyListBody 是分页列表与翻页条。
func (s *Shell) historyListBody(c ui.C, page, pages int) {
	i18n := s.deps.I18n
	start := page * historyPageSize
	end := min(start+historyPageSize, len(s.history))

	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for idx := start; idx < end; idx++ {
			s.historyRow(c, keyHistoryAllRow+idx-start, idx, s.history[idx])
		}
	})
	if pages <= 1 {
		return
	}
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadTop(10).Children(func() {
		if ui.Button(c.KeyInt(keyHistoryPrev), i18n.T("settings.about.prev")).Outline().Small().
			Disabled(page <= 0).Clicked() {
			s.historyPage = page - 1
			s.invalidate()
		}
		ui.Text(c, i18n.Tf("settings.about.page", "page", strconv.Itoa(page+1), "pages", strconv.Itoa(pages))).FontSize(11).Muted()
		if ui.Button(c.KeyInt(keyHistoryNext), i18n.T("settings.about.next")).Outline().Small().
			Disabled(page >= pages-1).Clicked() {
			s.historyPage = page + 1
			s.invalidate()
		}
	})
}

// openHistoryList 打开「全部更新记录」弹窗，每次从第一页开始。
func (s *Shell) openHistoryList() {
	if len(s.history) <= historyPreviewCount {
		return
	}
	s.historyAllOpen = true
	s.historyPage = 0
	s.invalidate()
}

// versionDetail 声明版本详情弹窗；它叠在设置弹窗之上，关闭后回到「关于」。
func (s *Shell) versionDetail(c ui.C) {
	if !s.historyOpen || s.historyIdx < 0 || s.historyIdx >= len(s.history) {
		return
	}
	entry := s.history[s.historyIdx]
	title := s.versionTitle(entry)
	if title != "" {
		title = "v" + entry.Version + " · " + title
	} else {
		title = "v" + entry.Version
	}

	ui.Modal(c, &s.historyOpen, title, ui.ModalSpec{Width: 720, Height: 480},
		func() { s.versionDetailBody(c, entry) },
		nil,
	)
}

// versionDetailBody 用框架的 Markdown 渲染器显示更新正文，自己滚动、点击链接打开浏览器。
func (s *Shell) versionDetailBody(c ui.C, entry core.VersionEntry) {
	i18n := s.deps.I18n
	theme := c.Theme()

	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "v"+entry.Version).FontSize(13).Bold()
		if entry.Date != "" {
			ui.Text(c, entry.Date).FontSize(11).Muted()
		}
		ui.Spacer(c)
		if s.isCurrentVersion(entry) {
			ui.Text(c, i18n.T("settings.about.current")).FontSize(11).Muted()
		}
	})

	s.md.Source = s.versionNotes(entry)
	s.md.Style = mdview.Style{
		Size:       theme.Metrics.FontSizeM,
		LineHeight: 22,
		Highlight:  kit.HighlightCode,
	}
	s.md.Look = kit.MarkdownLook(*theme)
	s.md.Pointer = func(event gfx.PointerEvent) gfx.EventResult {
		if event.Kind != gfx.PointerUp || event.Button != gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		if idx, ok := s.md.LinkIndex(event.Target); ok {
			s.openURL(s.md.Link(idx))
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		return gfx.EventResult{}
	}

	area := ui.Scroll(c).Grow(1).FillWidth().Scrollbars()
	state := area.ScrollState()
	laidOut := s.md.Height()
	state.Content = max(state.Content, laidOut)
	height := max(laidOut, state.Viewport)
	area.Children(func() {
		mdview.View(c, i18n.T("settings.about.changelog"), &s.md).FillWidth().Height(height)
	})
	// 文档高度首帧为 0：排版出真实高度后要再要一帧，滚动区才不会塌成一条缝。
	c.After(func() {
		if s.md.Height() != laidOut || height <= 0 {
			s.invalidate()
		}
	})
}

// openHistory 打开某个版本的详情弹窗。
func (s *Shell) openHistory(idx int) {
	if idx < 0 || idx >= len(s.history) {
		return
	}
	s.historyIdx = idx
	s.historyOpen = true
	s.md.Selection = mdview.Selection{}
	s.md.Offset = 0
	s.invalidate()
}

// OpenProjectRepo 用系统浏览器打开开源地址；托盘菜单的「开源地址」走这里，
// 让 URL 只有 projectRepoURL 一处定义。
func (s *Shell) OpenProjectRepo() {
	s.openURL(projectRepoURL)
}

// openURL 用系统默认程序打开链接；失败时把原因留在「关于」页。
func (s *Shell) openURL(target string) {
	if strings.TrimSpace(target) == "" {
		return
	}
	if err := vivaapp.OpenURL(target); err != nil {
		s.repoErr = kit.Humanize(err)
		s.invalidate()
		return
	}
	if s.repoErr != "" {
		s.repoErr = ""
		s.invalidate()
	}
}

// versionTitle 按当前界面语言取版本标题，英文缺失时回落中文。
func (s *Shell) versionTitle(entry core.VersionEntry) string {
	if s.deps.I18n.Lang() == kit.LangEN && strings.TrimSpace(entry.TitleEN) != "" {
		return entry.TitleEN
	}
	return entry.Title
}

// versionNotes 按当前界面语言取更新正文。
func (s *Shell) versionNotes(entry core.VersionEntry) string {
	if s.deps.I18n.Lang() == kit.LangEN && strings.TrimSpace(entry.NotesEN) != "" {
		return entry.NotesEN
	}
	return entry.Notes
}

// isCurrentVersion 判断条目是否是正在运行的版本（开发版带 -dev 后缀也算）。
func (s *Shell) isCurrentVersion(entry core.VersionEntry) bool {
	return entry.Version == s.deps.Version || strings.HasPrefix(s.deps.Version, entry.Version+"-")
}

// nativeLangName 返回语言的母语名：语言列表不翻译，用户在任何界面语言下都认得出来。
func nativeLangName(lang kit.Lang) string {
	switch lang {
	case kit.LangEN:
		return "English"
	default:
		return "中文（简体）"
	}
}

// clipboardPane 是「剪贴板」分类：暂停记录、保留条数、忽略应用、敏感内容。
//
// 四个控件都是「改完即生效」：开关与步进器没有确认按钮，输入框也没有——
// 这些值都能再改回来，省掉两段式交互更顺。落盘由 OnClipboard 回调完成。
func (s *Shell) clipboardPane(c ui.C) {
	i18n := s.deps.I18n

	// 暂停记录：Switch 没有 Changed，只能比对声明前后的值（点击在本帧内翻好）。
	pausedBefore := s.clip.Paused
	ccPaused := c.KeyInt(keyClipPaused)
	ui.Row(ccPaused).FillWidth().Items(ui.Center).Gap(12).Children(func() {
		ui.Column(ccPaused).Grow(1).Gap(2).Children(func() {
			ui.Text(ccPaused, i18n.T("settings.clipboard.recording")).FontSize(13)
			ui.Text(ccPaused, i18n.T("settings.clipboard.recordingHint")).FontSize(11).Muted()
		})
		ui.Switch(ccPaused, &s.clip.Paused, "").
			Hit(ui.ID(ccPaused), i18n.T("settings.clipboard.recording")).
			Tooltip(i18n.T("settings.clipboard.systemMarkHint"))
	})
	if s.clip.Paused != pausedBefore {
		s.applyClipboard()
	}

	// 保留条数：步进而不是输入框——输入框要处理非法值、粘贴、清空，收益不值。
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadTop(10).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, i18n.T("settings.clipboard.maxEntries")).FontSize(13)
			ui.Text(c, i18n.T("settings.clipboard.maxEntriesHint")).FontSize(11).Muted()
		})
		if ui.Button(c.KeyInt(keyClipMinus), "−").Ghost().Small().Clicked() {
			s.nudgeEntries(-clipEntriesStep)
		}
		ui.Text(c, i18n.Tf("settings.clipboard.entriesValue", "n", fmt.Sprintf("%d", s.clip.MaxEntries))).
			FontSize(12).Width(88).Center()
		if ui.Button(c.KeyInt(keyClipPlus), "+").Ghost().Small().Clicked() {
			s.nudgeEntries(clipEntriesStep)
		}
	})

	// 忽略应用：按 exe 名精确匹配，逗号分隔；输入即生效（写配置只有几百字节）。
	ui.Text(c, i18n.T("settings.clipboard.ignoreApps")).FontSize(13).PadTop(10)
	ui.Text(c, i18n.T("settings.clipboard.ignoreAppsHint")).FontSize(11).Muted()
	ignoreBefore := s.ignoreText
	ui.TextField(c.KeyInt(keyClipIgnore), &s.ignoreText, "", i18n.T("settings.clipboard.ignoreAppsPlaceholder")).
		FillWidth().PadTop(4)
	if s.ignoreText != ignoreBefore {
		s.applyIgnoreText()
	}

	// 跳过疑似敏感：默认关；说明里写清楚「误杀」的可能，让用户自己权衡。
	secretsBefore := s.clip.SkipSecrets
	ccSecrets := c.KeyInt(keyClipSecrets)
	ui.Row(ccSecrets).FillWidth().Items(ui.Center).Gap(12).PadTop(10).Children(func() {
		ui.Column(ccSecrets).Grow(1).Gap(2).Children(func() {
			ui.Text(ccSecrets, i18n.T("settings.clipboard.skipSecrets")).FontSize(13)
			ui.Text(ccSecrets, i18n.T("settings.clipboard.skipSecretsHint")).FontSize(11).Muted()
		})
		ui.Switch(ccSecrets, &s.clip.SkipSecrets, "").Hit(ui.ID(ccSecrets), i18n.T("settings.clipboard.skipSecrets"))
	})
	if s.clip.SkipSecrets != secretsBefore {
		s.applyClipboard()
	}

	// 系统级「不要记录」的保证没放进正文：弹窗高度固定（520，已贴近最小窗口 560 的上限），
	// 再加一行会把最后一项挤出可视区。改为「记录剪贴板」标题上的 Tooltip，内容不丢。
}

// nudgeEntries 按步长调整保留条数并立即裁剪。
func (s *Shell) nudgeEntries(delta int) {
	next := s.clip.MaxEntries + delta
	if next < clipEntriesMin {
		next = clipEntriesMin
	}
	if next > clipEntriesMax {
		next = clipEntriesMax
	}
	if next == s.clip.MaxEntries {
		return
	}
	s.clip.MaxEntries = next
	s.applyClipboard()
}

// applyIgnoreText 把输入框里的进程名解析成列表；只有列表真的变了才落盘。
func (s *Shell) applyIgnoreText() {
	list := core.NormalizeAppNames(strings.FieldsFunc(s.ignoreText, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == ' ' || r == '\t'
	}))
	if sameAppNames(list, s.clip.IgnoreApps) {
		return
	}
	s.clip.IgnoreApps = list
	s.applyClipboard()
}

// sameAppNames 忽略大小写比较两个进程名列表。
func sameAppNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for idx := range a {
		if !strings.EqualFold(a[idx], b[idx]) {
			return false
		}
	}
	return true
}

// applyClipboard 归一化并交给 app 落盘 + 热应用到剪贴板页。
func (s *Shell) applyClipboard() {
	s.clip = s.clip.WithDefaults()
	if s.deps.OnClipboard != nil {
		s.deps.OnClipboard(s.clip)
	}
	s.invalidate()
}

// normalizeShortcutSettings 把装配层给来的热键值归一化；空值/非法值回落默认键。
//
// 旧配置文件可能没有 hotkey 字段（装配层读到的是空串），设置页不该显示空输入框。
func normalizeShortcutSettings(in core.ShortcutSettings) core.ShortcutSettings {
	if key := core.NormalizeHotkey(in.MiniPanel.Keys); key != "" {
		in.MiniPanel.Keys = key
	} else {
		in.MiniPanel.Keys = core.DefaultMiniPanelHotkey
	}
	if key := core.NormalizeHotkey(in.Translate.Keys); key != "" {
		in.Translate.Keys = key
	} else {
		in.Translate.Keys = core.DefaultTranslateHotkey
	}
	return in
}

// applyShortcutDrafts 把已保存值同步到两个输入框。
func (s *Shell) applyShortcutDrafts() {
	s.miniHotkey, s.miniHotkeyOn = s.shortcuts.MiniPanel.Keys, s.shortcuts.MiniPanel.Enabled
	s.transHotkey, s.transHotkeyOn = s.shortcuts.Translate.Keys, s.shortcuts.Translate.Enabled
}

// shortcutsPane 是「快捷键」分类：只放两条系统级全局热键。
//
// 应用内的 Primary 快捷键（命令面板、保存笔记等）固定在代码里，不在这里配置；
// 改完点「应用」或按 Enter 生效，开关切换立即生效（与剪贴板分类一致）。
func (s *Shell) shortcutsPane(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()

	ui.Text(c, i18n.T("settings.shortcuts.title")).FontSize(15).Bold()
	ui.Wrap(c, i18n.T("settings.shortcuts.hint")).FontSize(12).Muted()

	s.hotkeyRow(c, keyShortcutMiniField, keyShortcutMiniSwitch,
		i18n.T("settings.shortcuts.miniPanel"),
		i18n.T("settings.shortcuts.miniPanelHint"),
		&s.miniHotkey, &s.miniHotkeyOn)
	s.hotkeyRow(c, keyShortcutTransField, keyShortcutTransSwitch,
		i18n.T("settings.shortcuts.translate"),
		i18n.T("settings.shortcuts.translateHint"),
		&s.transHotkey, &s.transHotkeyOn)

	ui.Wrap(c, i18n.T("settings.shortcuts.syntax")).FontSize(11).Muted()

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c.KeyInt(keyShortcutApply), i18n.T("settings.shortcuts.apply")).Outline().Clicked() {
			s.applyShortcuts()
		}
		if ui.Button(c.KeyInt(keyShortcutReset), i18n.T("settings.shortcuts.reset")).Ghost().Clicked() {
			s.resetShortcuts()
		}
	})
	if s.shortcutErr != "" {
		ui.Text(c, s.shortcutErr).FontSize(11).Color(theme.Danger)
	} else if s.shortcutNote != "" {
		ui.Text(c, s.shortcutNote).FontSize(11).Muted()
	}
}

// hotkeyRow 画一条热键：标题/说明 + 开关 + 输入框。
//
// 输入框按 Enter 提交；开关与其他 Switch 一样，值在 Clicked 第一次读取时才写回，
// 所以先读 Clicked 再比对，否则比对恒为 false（AGENTS §4 第 14 条）。
func (s *Shell) hotkeyRow(c ui.C, fieldKey, switchKey int, label, hint string, keys *string, on *bool) {
	i18n := s.deps.I18n
	before := *on
	cc := c.KeyInt(switchKey)
	var toggle ui.Box
	ui.Row(cc).FillWidth().Items(ui.Center).Gap(12).PadTop(10).Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, label).FontSize(13)
			ui.Text(cc, hint).FontSize(11).Muted()
		})
		toggle = ui.Switch(cc, on, "").Hit(ui.ID(cc), label)
	})
	if toggle.Clicked() && *on != before {
		s.applyShortcuts()
	}
	field := ui.TextField(c.KeyInt(fieldKey), keys, label,
		i18n.T("settings.shortcuts.placeholder")).FillWidth().PadTop(4).Mono()
	if field.Submitted() {
		s.applyShortcuts()
	}
}

// applyShortcuts 校验草稿后交给装配层落盘并重新注册。
func (s *Shell) applyShortcuts() {
	i18n := s.deps.I18n
	mini := core.NormalizeHotkey(s.miniHotkey)
	trans := core.NormalizeHotkey(s.transHotkey)
	switch {
	case mini == "":
		s.shortcutErr = i18n.Tf("settings.shortcuts.invalid", "keys", strings.TrimSpace(s.miniHotkey))
		s.shortcutNote = ""
		s.invalidate()
		return
	case trans == "":
		s.shortcutErr = i18n.Tf("settings.shortcuts.invalid", "keys", strings.TrimSpace(s.transHotkey))
		s.shortcutNote = ""
		s.invalidate()
		return
	case s.miniHotkeyOn && s.transHotkeyOn && mini == trans:
		s.shortcutErr = i18n.T("settings.shortcuts.conflict")
		s.shortcutNote = ""
		s.invalidate()
		return
	}
	next := core.ShortcutSettings{
		MiniPanel: core.ShortcutBinding{Keys: mini, Enabled: s.miniHotkeyOn},
		Translate: core.ShortcutBinding{Keys: trans, Enabled: s.transHotkeyOn},
	}
	warning := ""
	if s.deps.OnShortcuts != nil {
		warning = s.deps.OnShortcuts(next)
	}
	s.shortcuts = next
	s.miniHotkey, s.transHotkey = mini, trans
	if warning != "" {
		// 已保存但系统注册失败（被占用）：保留配置，提示仍可从托盘打开。
		s.shortcutErr = i18n.Tf("settings.shortcuts.registerFailed", "err", warning)
		s.shortcutNote = ""
	} else {
		s.shortcutErr = ""
		s.shortcutNote = i18n.T("settings.shortcuts.saved")
	}
	s.invalidate()
}

// resetShortcuts 恢复两条热键的出厂组合与启用状态并立即生效。
func (s *Shell) resetShortcuts() {
	s.shortcuts = core.ShortcutSettings{
		MiniPanel: core.ShortcutBinding{Keys: core.DefaultMiniPanelHotkey, Enabled: true},
		Translate: core.ShortcutBinding{Keys: core.DefaultTranslateHotkey, Enabled: true},
	}
	s.applyShortcutDrafts()
	s.applyShortcuts()
}
