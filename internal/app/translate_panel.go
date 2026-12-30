package app

import (
	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/feature/translate"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/shell"
)

// openTranslatePanel 创建快速翻译面板；全局快捷键（默认 Ctrl+Alt+T）由调用方
// 在窗口就绪后统一注册，设置页改键走同一条通路。
//
// 窗口配方与迷你便签一致：自定义标题栏（能拖动）+ 1px 标题栏 + 全透明窗口按钮
// + 逐像素透明。两条踩过的坑见 fixdoc/2026-12-06-迷你面板透明度无法到100 与
// fixdoc/2026-12-06-面板右上角出现窗口按钮。
func openTranslatePanel(
	application *vivaapp.Application,
	panel *translate.Panel,
	sh *shell.Shell,
	i18n *kit.I18n,
	cfg core.TranslatePanelCfg,
	target **vivaapp.Window,
	o Options,
) {
	transparent := gfx.Color{}
	panelCfg := translatePanelWindowConfig(cfg)
	panelCfg.OnTransparentChange = func(active bool) {
		if !active && o.Logger != nil {
			o.Logger.Warn("翻译面板透明度不被系统接受，已按不透明渲染")
		}
	}
	panelCfg.OnCloseRequest = func(func()) {
		if *target != nil {
			saveTranslatePanelFrame(o, *target)
			(*target).Hide()
		}
	}
	if cfg.HasPos {
		panelCfg.Origin = &gfx.Point{X: float32(cfg.X), Y: float32(cfg.Y)}
	}

	win, err := ui.OpenWindow(application, panelCfg, ui.PageConfig{
		View:       panel.View,
		Theme:      sh.Theme(),
		Background: &transparent,
		EditMenu:   editMenuLabels(i18n),
	})
	if err != nil {
		if o.Logger != nil {
			o.Logger.Warn("翻译面板创建失败", "err", err)
		}
		return
	}
	*target = win
	_ = win.SetAlwaysOnTop(cfg.AlwaysOnTop)
	win.Hide()
}

// translatePanelWindowConfig 是翻译面板的窗口配置。
func translatePanelWindowConfig(cfg core.TranslatePanelCfg) vivaapp.Config {
	p := cfg.WithDefaults()
	out := vivaapp.Config{
		Title:       "DevBox · 翻译",
		Width:       p.Width,
		Height:      p.Height,
		WindowMode:  vivaapp.WindowCustomTitlebar,
		Transparent: true,
		// app.ClearColor 是线性浮点色，零值即全透明。
		ClearColor: vivaapp.Color{},
		// 1px：三颗窗口按钮的字形与悬停底色都被裁在这一条里。
		TitlebarHeight: 1,
	}
	out.WindowControls = func() vivaapp.WindowControlsStyle {
		ghost := gfx.RGBA(0, 0, 0, 0.001)
		return vivaapp.WindowControlsStyle{
			Foreground: ghost, Hover: ghost, Pressed: ghost, Close: ghost, CloseForeground: ghost,
		}
	}
	return out
}

// saveTranslatePanelFrame 把面板位置与尺寸写回配置。
func saveTranslatePanelFrame(o Options, w *vivaapp.Window) {
	rect, ok := w.Frame()
	if !ok {
		return
	}
	o.Config.Translate.Panel.X = int(rect.X)
	o.Config.Translate.Panel.Y = int(rect.Y)
	o.Config.Translate.Panel.Width = int(rect.Width)
	o.Config.Translate.Panel.Height = int(rect.Height)
	o.Config.Translate.Panel.HasPos = true
	if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
		o.Logger.Warn("保存翻译面板位置失败", "err", err)
	}
}
