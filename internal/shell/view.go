package shell

import (
	"strconv"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// sidebar 声明左侧导航。新增功能只改 sections 表，不动这里。
//
// 主题/明暗/语言这类「界面怎么显示」的偏好不在这里，统一进底部「设置」弹窗（settings.go）。
// 顶部不再画应用名/副标题：窗口标题栏已有一次，主色高亮与设置入口足以说明这是哪个应用。
func (s *Shell) sidebar(c ui.C) {
	theme := c.Theme()

	ui.Column(c).Width(208).FillHeight().Pad(12).PadTop(16).Gap(2).Background(kit.SidebarSurface(s.themeID, s.Dark())).Children(func() {
		// 导航放进滚动区：窗口高度调到最小（560）时 12 个入口放不下，没有滚动就会被裁掉。
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			s.nav(c, theme)
		})

		// 设置固定在最底部、在滚动区之外：它是一级入口，不该被导航长度挤走。
		ui.Divider(c).PadTop(8)
		s.settingsEntry(c, theme)
	})
}

// nav 声明导航项。
//
// 用「可点击的行」而不是 Button：Button 的文字居中，侧栏要左对齐。
// 行加 KeyInt 是为了让选中态、悬停态跟着条目走（过滤/增删时不串位）。
// 图标跟着选中态换色：选中用主色，其余用次要文字色，扫读时一眼找到当前页。
func (s *Shell) nav(c ui.C, theme *gfx.Theme) {
	i18n := s.deps.I18n
	flat := 0
	for _, sec := range sections {
		ui.Text(c, i18n.T(sec.TitleKey)).FontSize(10).Muted().PadTop(10)
		for _, it := range sec.Items {
			cc := c.KeyInt(flat)
			flat++
			label := i18n.T(it.TitleKey)
			selected := it.ID == s.active

			row := ui.Row(cc).FillWidth().PadX(10).PadY(7).Radius(6).Gap(8).Items(ui.Center).
				Hit(ui.ID(cc), label).
				Hover(ui.Look{}.Background(theme.Hover))
			if selected {
				row = row.Background(theme.Secondary)
			}
			if row.Clicked() {
				s.active = it.ID
			}
			row.Children(func() {
				if it.Icon.ViewBox > 0 {
					icon := ui.Icon(cc, it.Icon).Size(16, 16)
					if selected {
						icon = icon.Color(theme.Primary)
					} else {
						icon = icon.Color(theme.MutedForeground)
					}
				}
				text := ui.Text(cc, label).FontSize(13)
				if selected {
					text = text.Bold()
				}
				if s.deps.Unread != nil {
					if count := s.deps.Unread(it.ID); count > 0 {
						ui.Spacer(cc)
						badge := strconv.Itoa(count)
						if count > 99 {
							badge = "99+"
						}
						ui.Badge(cc, badge).Destructive()
					}
				}
			})
		}
	}
}

// settingsEntry 是侧栏底部的「设置」一级入口：点开弹窗，不切换内容区页面。
//
// 与导航行同一套做法（Row + Hit，见 AGENTS 铁律 10），Key 走 2000 号段避开导航的 0..n。
func (s *Shell) settingsEntry(c ui.C, theme *gfx.Theme) {
	i18n := s.deps.I18n
	cc := c.KeyInt(keySettingsEntry)
	label := i18n.T("nav.settings")

	row := ui.Row(cc).FillWidth().PadX(10).PadY(8).Radius(6).Gap(8).Items(ui.Center).
		Hit(ui.ID(cc), label).
		Hover(ui.Look{}.Background(theme.Hover))
	if row.Clicked() {
		s.OpenSettings()
	}
	row.Children(func() {
		ui.Icon(cc, kit.IconNavSettings).Size(16, 16).Color(theme.MutedForeground)
		ui.Text(cc, label).FontSize(13)
	})
}

// titlebar 画自绘窗口栏：主题底色 + 左侧拖动区 + 右侧两个设置入口。
//
// 主窗口是 WindowCustomTitlebar：内容从窗口顶部开始，窗口按钮由框架画在
// 右侧 trailing 区内，所以标题栏要按 TitlebarInsets 让位。
func (s *Shell) titlebar(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()
	leading, trailing := c.TitlebarInsets()
	ui.Row(c).FillWidth().Height(TitlebarHeight).Items(ui.Center).Background(kit.SidebarSurface(s.themeID, s.Dark())).
		PadLeft(max(leading, 12)).PadRight(trailing).Children(func() {
		ui.Row(c).Grow(1).FillHeight().Items(ui.Center).MovesWindow().Children(func() {
			ui.Text(c, i18n.T("app.name")).FontSize(12).Bold()
		})
		// 有可用更新时，顶栏出现更新按钮（带绿点），点开更新弹窗。
		s.updateTitlebarButton(c)
		// 迷你便签：与托盘菜单「迷你便签」、全局快捷键 Ctrl+Alt+N 是同一条通路
		// （Deps.ToggleMiniPanel 由 boot 注入，收/发都走它）。面板建不出来时不画。
		if s.deps.ToggleMiniPanel != nil {
			miniLabel := i18n.T("titlebar.miniPanel")
			if ui.Button(c, miniLabel).Icon(kit.IconNavSticky).Color(theme.MutedForeground).
				Ghost().IconOnly().Tooltip(miniLabel).Clicked() {
				s.deps.ToggleMiniPanel()
			}
		}
		chatLabel := i18n.T("titlebar.lanchatSettings")
		if ui.Button(c, chatLabel).Icon(kit.IconNavLanChat).Color(theme.MutedForeground).
			Ghost().IconOnly().Tooltip(chatLabel).Clicked() {
			s.Navigate("lanchat")
			if view, ok := s.deps.Views["lanchat"]; ok {
				if opener, ok := view.(ChatSettingsOpener); ok {
					opener.OpenChatSettings()
				}
			}
		}
		appLabel := i18n.T("titlebar.appSettings")
		if ui.Button(c, appLabel).Icon(kit.IconNavSettings).Color(theme.MutedForeground).
			Ghost().IconOnly().Tooltip(appLabel).Clicked() {
			s.OpenSettings()
		}
	})
}

// header 是内容区顶栏：只有功能页实现了 kit.TopBarProvider 才画，且内容全部由它决定。
//
// 默认不再画「模块名 + 计划迭代 + 主题标识」：模块名与侧栏高亮重复，计划迭代是开发期信息，
// 主题属于设置项。需要展示运行状态的功能页（如局域网聊天的服务器与在线人数）自己给文案。
func (s *Shell) header(c ui.C) bool {
	provider, ok := s.deps.Views[s.active].(kit.TopBarProvider)
	if !ok {
		return false
	}
	top := provider.TopBar()
	if top.Hidden || (top.Title == "" && top.Meta == "" && top.Right == "") {
		return false
	}

	ui.Row(c).FillWidth().PadX(16).PadY(12).Gap(10).Items(ui.Center).Children(func() {
		if top.Title != "" {
			ui.Text(c, top.Title).FontSize(15).Bold()
		}
		if top.Meta != "" {
			ui.Text(c, top.Meta).FontSize(11).Muted()
		}
		ui.Spacer(c)
		if top.Right != "" {
			ui.Text(c, top.Right).FontSize(11).Muted()
		}
	})
	return true
}

// content 分发到已注册的 feature；未注册的显示占位。
//
// 切页时通知前后两个页面：OnShow 里启动轮询/做首次刷新，OnHide 里停掉，
// 避免后台空转（路线图 §7.7「空闲 CPU≈0」）。只在 ID 真的变化时通知，
// 每帧重声明不重复触发。
func (s *Shell) content(c ui.C) {
	prev := s.shown
	s.shown = s.active
	if prev != s.shown {
		if old, ok := s.deps.Views[prev]; ok {
			if hook, ok := old.(Lifetime); ok {
				hook.OnHide()
			}
		}
	}

	if view, ok := s.deps.Views[s.active]; ok {
		if prev != s.shown {
			if hook, ok := view.(Lifetime); ok {
				hook.OnShow()
			}
		}
		view.View(c)
		return
	}

	s.placeholder(c)
}

// placeholder 是未实现模块的占位内容。
func (s *Shell) placeholder(c ui.C) {
	it := s.current()
	i18n := s.deps.I18n

	ui.Column(c).Grow(1).FillWidth().Pad(24).Gap(6).Children(func() {
		ui.Text(c, i18n.T(it.TitleKey)).FontSize(20).Bold()
		ui.Text(c, i18n.T("shell.underConstruction")).FontSize(12).Muted()
		ui.Text(c, i18n.Tf("shell.planned", "stage", it.Stage)).FontSize(12).Muted()
	})
}
