package shell

import (
	"strconv"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

const (
	navWidth  = 192
	railWidth = 56
)

// sidebar 保留固定的设置入口。只滚动分组，最小高度下也能访问末尾的模块。
func (s *Shell) sidebar(c ui.C) {
	width, pad := float32(navWidth), float32(10)
	if s.navCollapsed {
		width, pad = railWidth, 8
	}
	bg := kit.SidebarSurface(s.themeID, s.Dark())
	ui.Column(c).Width(width).Shrink(0).FillHeight().PadX(pad).PadY(8).Gap(6).Background(bg).Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().FocusGroup(ui.FocusVertical).Children(func() {
				for idx, sec := range sections {
					if s.navCollapsed {
						if idx > 0 {
							ui.Column(c.Key(sec.TitleKey)).FillWidth().PadX(8).PadY(7).Children(func() { ui.Divider(c) })
						}
					} else {
						ui.Text(c, s.deps.I18n.T(sec.TitleKey)).FontSize(11).Bold().Muted().
							PadLeft(12).PadTop(8).PadBottom(5)
					}
					for _, it := range sec.Items {
						if it.Hidden {
							continue
						}
						count := 0
						if s.deps.Unread != nil {
							count = s.deps.Unread(it.ID)
						}
						if s.navItem(c.Key(it.ID), it.Icon, it.TitleKey, s.active == it.ID, s.navCollapsed, count) {
							s.active = it.ID
							s.invalidate()
						}
					}
				}
			})
		})
		ui.Divider(c)
		if s.navItem(c.KeyInt(keySettingsEntry), kit.IconNavSettings, "nav.settings", s.settingsOpen, s.navCollapsed, 0) {
			s.OpenSettings()
		}
	})
}

// navItem 让主导航与设置分类共用一套选中、悬停和键盘焦点样式。
// 图标栏仍以完整名称命中；未读数放进提示，红点不占图标位置。
func (s *Shell) navItem(c ui.C, icon gfx.Icon, key string, selected, compact bool, unread int) bool {
	t := c.Theme()
	label := s.deps.I18n.T(key)
	row := ui.Row(c).FillWidth().Height(35).Radius(8).Gap(10).Items(ui.Center).
		HitWith(ui.ID(c), label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand, Selected: selected}).
		Focus(ui.Look{}.Ring(1, t.Ring))
	if compact {
		tip := label
		if unread > 0 {
			tip += " (" + strconv.Itoa(unread) + ")"
		}
		row = row.Justify(ui.Center).Tooltip(tip).TooltipOn(ui.TooltipRight)
	} else {
		row = row.PadX(12)
	}
	ink, glyph := t.Foreground, t.MutedForeground
	if selected {
		ink = kit.EnsureContrast(t.Primary, 4.5, t.Secondary)
		glyph = ink
		row = row.Background(t.Secondary)
	} else {
		row = row.Hover(ui.Look{}.Background(t.Hover)).Pressed(ui.Look{}.Background(t.Secondary)).Transition()
	}
	clicked := row.Clicked()
	row.Children(func() {
		if selected {
			ui.Row(c).Absolute().Left(3).Top(9).Size(3, 17).Radius(1.5).Background(ink)
		}
		if icon.ViewBox > 0 {
			ui.Icon(c, icon).Size(18, 18).Color(glyph)
		}
		if compact {
			if unread > 0 {
				ui.Row(c).Absolute().Top(4).Right(4).Size(7, 7).Radius(3.5).Background(t.Danger)
			}
			return
		}
		text := ui.Text(c, label).FontSize(13).Color(ink)
		if selected {
			text.Bold()
		}
		if unread > 0 {
			ui.Spacer(c)
			badge := strconv.Itoa(unread)
			if unread > 99 {
				badge = "99+"
			}
			ui.Badge(c, badge).Destructive()
		}
	})
	return clicked
}

// titlebar 只在收起导航后补上当前模块名。两侧为系统窗口控件留出空间。
func (s *Shell) titlebar(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()
	leading, trailing := c.TitlebarInsets()
	var toolAnchor ui.Box
	var hasToolMenu bool
	ui.Row(c).FillWidth().Height(TitlebarHeight).Items(ui.Center).Background(kit.SidebarSurface(s.themeID, s.Dark())).
		PadRight(trailing + 6).Children(func() {
		ui.Row(c).Width(max(navWidth, leading+146)).FillHeight().PadLeft(max(leading+4, 16)).PadRight(8).
			Gap(7).Items(ui.Center).MovesWindow().Children(func() {
			ui.Image(c, kit.AppLogo()).Size(22, 22)
			ui.Text(c, i18n.T("app.name")).FontSize(14).Bold()
			ui.Spacer(c)
			key, icon := "nav.collapse", kit.IconNavCollapse
			if s.navCollapsed {
				key, icon = "nav.expand", kit.IconNavExpand
			}
			label := i18n.T(key)
			if ui.Button(c.Key("nav.toggle"), label).Icon(icon).Color(theme.MutedForeground).
				Ghost().IconOnly().Tooltip(label).Clicked() {
				s.navCollapsed = !s.navCollapsed
				s.invalidate()
			}
		})
		ui.Row(c).Grow(1).FillHeight().Items(ui.Center).PadLeft(4).MovesWindow().Children(func() {
			if s.navCollapsed {
				ui.Text(c, i18n.T(s.current().TitleKey)).FontSize(13).Bold()
			}
		})
		// 固定到标题栏的工具图标 + 「工具箱」下拉菜单（锚点 Box 在同一帧声明菜单）。
		toolAnchor, hasToolMenu = s.titlebarToolButtons(c)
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
	// 菜单声明在标题栏 Row 之外、同一帧内：下拉浮层压在标题栏与内容之上。
	if hasToolMenu {
		s.toolsMenu(c, toolAnchor)
	}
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
