package shell_test

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/shell"
)

func TestNavigationCollapse(t *testing.T) {
	sh, d, prefs := openWith(t, func(deps *shell.Deps) {
		deps.Unread = func(id string) int {
			if id == "lanchat" {
				return 108
			}
			return 0
		}
	})
	if !shows(d, "99+") {
		t.Fatal("展开时应显示未读计数")
	}
	click(t, d, "收起导航")
	if sh.Active() != "notes" || shows(d, "99+") || shows(d, "剪贴板") {
		t.Fatal("收起时应保留当前页并移除图标旁的文字和计数")
	}
	for _, label := range []string{"局域网聊天", "工具箱", "备份", "设置", "展开导航"} {
		if !hasHit(d, label) {
			t.Errorf("收起后无法访问 %s", label)
		}
	}
	click(t, d, "工具箱")
	if sh.Active() != "tools" || !shows(d, "工具箱") {
		t.Fatal("图标导航应切换模块并显示当前名称")
	}
	click(t, d, "设置")
	if !sh.SettingsOpen() {
		t.Fatal("图标模式下无法打开设置")
	}
	click(t, d, "完成")
	click(t, d, "展开导航")
	if sh.Active() != "tools" || !shows(d, "99+") || !shows(d, "剪贴板") || prefs.calls != 0 {
		t.Fatal("展开应恢复标签及未读计数，不切换页面或改动偏好")
	}
}

func TestSmallWindowNavigation(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangEN)
	if err != nil {
		t.Fatal(err)
	}
	sh := shell.New(shell.Deps{I18n: i18n, Mode: kit.ModeLight, ThemeID: kit.ThemeDeepSeek})
	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	cfg := ui.Configure(page, app.Config{
		Title: "DevBox", Width: 900, Height: 560,
		WindowMode: app.WindowCustomTitlebar, TitlebarHeight: shell.TitlebarHeight,
	})
	s, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, toggle := range []string{"Collapse navigation", "Expand navigation"} {
		must(s.Rest())
		for _, p := range headless.CheckLayout(s.Snapshot()) {
			if p.Text == "DevBox" {
				t.Errorf("标题异常 %s", p.Detail)
			}
		}
		must(s.Scroll(gfx.ScrollEvent{X: 25, Y: 250, DeltaY: 1000, Precise: true}))
		must(s.Rest())
		must(s.ClickLabel("Backup"))
		if sh.Active() != "backup" {
			t.Fatalf("最小窗口 %s 无法选中末尾导航项", toggle)
		}
		if _, ok := s.Hit("Settings"); !ok {
			t.Fatal("设置入口应固定在导航底部")
		}
		must(s.ClickLabel(toggle))
	}
}

// 一级导航换位：抓包代理占原速查手册位置；速查手册不再出现在侧栏，
// 但作为隐藏路由仍可 Navigate（由工具箱卡片进入）。
func TestProxyReplacesManualInSidebar(t *testing.T) {
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.Views = map[string]shell.View{"proxy": fakeView{}, "manual": fakeView{}}
	})
	if hasHit(driver, "速查手册") {
		t.Fatal("速查手册不应再出现在侧栏")
	}
	if !hasHit(driver, "抓包代理") {
		t.Fatal("侧栏缺少抓包代理入口")
	}
	click(t, driver, "抓包代理")
	if sh.Active() != "proxy" {
		t.Fatalf("点击抓包代理后 active = %q", sh.Active())
	}
	sh.Navigate("manual")
	if sh.Active() != "manual" {
		t.Fatalf("manual 作为隐藏路由仍应可导航，active = %q", sh.Active())
	}
}
