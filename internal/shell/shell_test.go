package shell_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/caps"
	"github.com/xucux/devbox/internal/shell"
)

// prefs 记录 OnPrefs 回调，用来断言「界面改动确实回传给了装配层」。
type prefs struct {
	calls int
	theme kit.ThemeID
	mode  kit.Mode
	lang  kit.Lang
}

func open(t *testing.T) (*shell.Shell, *app.Driver, *prefs) {
	t.Helper()

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	p := &prefs{}
	sh := shell.New(shell.Deps{
		I18n:    i18n,
		ThemeID: kit.ThemeMono,
		Mode:    kit.ModeDark,
		Caps:    caps.Caps{MultiWindow: true, TransparentWindow: true},
		Version: "test",
		OS:      "windows",
		VersionHistory: []core.VersionEntry{
			{Version: "test", Date: "2026-12-10", Title: "测试更新", Notes: "### 新增\n\n- 版本历史详情"},
		},
		OnPrefs: func(themeID kit.ThemeID, mode kit.Mode, lang kit.Lang) {
			p.calls++
			p.theme, p.mode, p.lang = themeID, mode, lang
		},
	})

	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return sh, driver, p
}

// click 按下名为 name 的控件中心，与用户点击一致。
func click(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == name && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("界面上没有名为 %q 的控件", name)
}

func shows(driver *app.Driver, want string) bool {
	for _, l := range driver.Snapshot().Labels {
		if strings.Contains(l.Value, want) {
			return true
		}
	}
	return false
}

// TestSidebarListsModules 导航与「设置」入口都在侧栏，且偏好控件已经搬进弹窗。
func TestSidebarListsModules(t *testing.T) {
	_, driver, _ := open(t)
	for _, want := range []string{"笔记", "剪贴板", "Git 与 SSH", "计划迭代：P1", "设置"} {
		if !shows(driver, want) {
			t.Fatalf("界面缺少 %q", want)
		}
	}
	// 配色色块与「EN」「深色」按钮不该再占侧栏：设置弹窗关着时它们一个都不在。
	for _, gone := range []string{"EN", "跟随系统", "Claude", "开发盒子"} {
		if shows(driver, gone) {
			t.Fatalf("侧栏不该再出现偏好控件或品牌副标题 %q", gone)
		}
	}
}

// 底部状态栏已剔除：版本/平台/能力只在设置的「关于」里出现，主界面不再有那条横条。
func TestStatusBarRemoved(t *testing.T) {
	_, driver, _ := open(t)
	for _, gone := range []string{"多窗口", "版本 test"} {
		if shows(driver, gone) {
			t.Fatalf("主界面不该再有状态栏文案 %q", gone)
		}
	}

	click(t, driver, "设置")
	click(t, driver, "关于")
	for _, want := range []string{"版本 test", "windows", "多窗口"} {
		if !shows(driver, want) {
			t.Fatalf("设置的「关于」缺少 %q", want)
		}
	}
}

// 「关于」展示开源地址与版本记录；点某条记录会打开 Markdown 详情弹窗。
func TestAboutShowsVersionHistory(t *testing.T) {
	_, driver, _ := open(t)
	click(t, driver, "设置")
	click(t, driver, "关于")
	for _, want := range []string{"https://github.com/xucux/DevBox", "更新记录", "测试更新", "当前版本"} {
		if !shows(driver, want) {
			t.Fatalf("设置的「关于」缺少 %q", want)
		}
	}

	click(t, driver, "测试更新")
	if !shows(driver, "版本历史详情") {
		t.Fatal("版本详情弹窗没有渲染 Markdown 正文")
	}

	click(t, driver, "关闭")
	if shows(driver, "版本历史详情") {
		t.Fatal("点「关闭」后版本详情弹窗仍然可见")
	}
}

func TestNavigateChangesActiveItem(t *testing.T) {
	sh, driver, _ := open(t)
	click(t, driver, "剪贴板")
	if sh.Active() != "clipboard" {
		t.Fatalf("点击后 active = %q，期望 clipboard", sh.Active())
	}
}

// 一级「设置」入口点开的是弹窗，不是内容页：选中项不变，弹窗出现且左右三分类齐全。
func TestSettingsOpensModal(t *testing.T) {
	sh, driver, _ := open(t)
	click(t, driver, "设置")
	if !sh.SettingsOpen() {
		t.Fatal("点「设置」后弹窗未打开")
	}
	if got := sh.Active(); got != "notes" {
		t.Fatalf("打开设置不应切换功能页，得到 %q", got)
	}
	for _, want := range []string{"外观", "通用", "剪贴板", "语言", "关于", "配色", "明暗模式", "完成"} {
		if !shows(driver, want) {
			t.Fatalf("设置弹窗缺少 %q", want)
		}
	}
}

// 「完成」「Esc」两条关闭路径：都是把 settingsOpen 置 false。
func TestSettingsCloses(t *testing.T) {
	sh, driver, _ := open(t)
	click(t, driver, "设置")
	click(t, driver, "完成")
	if sh.SettingsOpen() {
		t.Fatal("点「完成」后弹窗未关闭")
	}

	click(t, driver, "设置")
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if sh.SettingsOpen() {
		t.Fatal("Esc 未关闭设置弹窗")
	}
}

func TestLanguageSwitchInSettings(t *testing.T) {
	sh, driver, p := open(t)
	click(t, driver, "设置")
	click(t, driver, "语言")
	click(t, driver, "English")
	if got := sh.Active(); got != "notes" {
		t.Fatalf("切语言不应改变选中项，得到 %q", got)
	}
	if !shows(driver, "Notes") {
		t.Fatal("切到英文后导航仍显示中文")
	}
	if p.calls != 1 || p.lang != kit.LangEN {
		t.Fatalf("OnPrefs 未收到英文语言：calls=%d lang=%q", p.calls, p.lang)
	}
}

func TestThemeModeInSettings(t *testing.T) {
	sh, driver, p := open(t)
	if !sh.Dark() {
		t.Fatal("初始应为深色")
	}
	click(t, driver, "设置")
	// 明暗是分段控件：点「跟随系统」直接选中该档，不再循环。
	click(t, driver, "跟随系统")
	if sh.Mode() != kit.ModeSystem {
		t.Fatalf("应切到跟随系统，得到 %q", sh.Mode())
	}
	if p.calls != 1 || p.mode != kit.ModeSystem {
		t.Fatalf("OnPrefs 未收到跟随系统：calls=%d mode=%q", p.calls, p.mode)
	}
}

// clickLast 与 click 相同，但从最后一个命中开始找：用于界面里有同名标签时
// 点「后画上去的那一个」（弹窗里的控件盖在页面同名条目上）。
func clickLast(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	hits := driver.Snapshot().Hits
	for idx := len(hits) - 1; idx >= 0; idx-- {
		hit := hits[idx]
		if hit.Label != name || hit.IsLabel {
			continue
		}
		b := hit.Bounds
		if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("界面上找不到可点击的 %q", name)
}

// fakeView 用于验证外壳的分发逻辑。
type fakeView struct{}

func (fakeView) View(c ui.C) { ui.Text(c, "笔记页已接入") }

// 配置里的配色/明暗要真的生效：这是「重启后恢复」链路的后半段。
func TestThemeFromConfig(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	sh := shell.New(shell.Deps{I18n: i18n, ThemeID: kit.ThemeClaude, Mode: kit.ModeLight})

	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	// 顶栏不再展示主题标识：配色只在设置里选，主界面不重复提示。
	if shows(driver, "Claude · 浅色") {
		t.Fatal("顶栏不该再显示主题标识")
	}
	if sh.Dark() {
		t.Fatal("浅色配置下不应是深色")
	}
}

func TestRegisteredViewReplacesPlaceholder(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	sh := shell.New(shell.Deps{
		I18n:    i18n,
		ThemeID: kit.ThemeMono,
		Mode:    kit.ModeDark,
		Views:   map[string]shell.View{"notes": fakeView{}},
	})

	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	if !shows(driver, "笔记页已接入") {
		t.Fatal("注册的页面没有渲染")
	}
	if shows(driver, "该模块尚未实现") {
		t.Fatal("已注册页面不应再显示占位文案")
	}
}

// 跟随系统：系统外观变了就跟着变；固定模式时不受影响。
func TestSystemModeFollowsAppearance(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	sh := shell.New(shell.Deps{I18n: i18n, ThemeID: kit.ThemeMono, Mode: kit.ModeSystem, SystemDark: true})
	if !sh.Dark() {
		t.Fatal("系统为深色时应是深色")
	}
	sh.SetSystemDark(false)
	if sh.Dark() {
		t.Fatal("系统切浅色后应跟着变浅")
	}

	fixed := shell.New(shell.Deps{I18n: i18n, ThemeID: kit.ThemeMono, Mode: kit.ModeDark, SystemDark: false})
	fixed.SetSystemDark(false)
	if !fixed.Dark() {
		t.Fatal("固定深色时不应跟随系统")
	}
}

func TestPaletteSwitchKeepsMode(t *testing.T) {
	sh, driver, p := open(t)
	click(t, driver, "设置")
	click(t, driver, "Claude")
	if sh.ThemeID() != kit.ThemeClaude {
		t.Fatalf("主题未切到 claude，得到 %q", sh.ThemeID())
	}
	if !sh.Dark() {
		t.Fatal("换配色不应改变明暗")
	}
	if p.calls != 1 || p.theme != kit.ThemeClaude {
		t.Fatalf("OnPrefs 未收到配色：calls=%d theme=%q", p.calls, p.theme)
	}
}

// 设置里的通用分类：开机自启开关要真的回传给装配层，失败时回滚。
func TestAutoStartToggle(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	var applied []bool
	sh := shell.New(shell.Deps{
		I18n:      i18n,
		ThemeID:   kit.ThemeMono,
		Mode:      kit.ModeLight,
		AutoStart: false,
		SetAutoStart: func(enabled bool) error {
			applied = append(applied, enabled)
			return nil
		},
	})
	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	click(t, driver, "设置")
	click(t, driver, "通用")
	for _, want := range []string{"开机自启", "登录系统后自动启动", "最小化到托盘"} {
		if !shows(driver, want) {
			t.Fatalf("通用设置缺少 %q", want)
		}
	}

	click(t, driver, "开机自启")
	if len(applied) != 1 || !applied[0] {
		t.Fatalf("点开关应回调一次 true，得到 %v", applied)
	}
	// 再点一次应切回关闭，证明开关状态确实被界面接受并回传。
	click(t, driver, "开机自启")
	if len(applied) != 2 || applied[1] {
		t.Fatalf("再次点击应回调 false，得到 %v", applied)
	}
}

// 写入失败时开关要回滚：否则界面显示已开启、系统里其实没有。
func TestAutoStartFailureRollsBack(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	var applied []bool
	sh := shell.New(shell.Deps{
		I18n:    i18n,
		ThemeID: kit.ThemeMono,
		Mode:    kit.ModeLight,
		SetAutoStart: func(enabled bool) error {
			applied = append(applied, enabled)
			return errors.New("拒绝访问")
		},
	})
	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	click(t, driver, "设置")
	click(t, driver, "通用")
	click(t, driver, "开机自启")
	// 失败后应回滚为关闭，所以再点一次仍是「开启」，而不是关闭。
	click(t, driver, "开机自启")
	if len(applied) != 2 || !applied[0] || !applied[1] {
		t.Fatalf("失败回滚后再次点击仍应为 true，得到 %v", applied)
	}
}

// 设置里的剪贴板分类：控件齐全，步进器改动要真的回传给装配层（落盘 + 热应用）。
func TestClipboardSettingsApply(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	var applied []core.ClipboardConfig
	sh := shell.New(shell.Deps{
		I18n:      i18n,
		ThemeID:   kit.ThemeMono,
		Mode:      kit.ModeDark,
		Clipboard: core.ClipboardConfig{MaxEntries: 2000},
		OnClipboard: func(cfg core.ClipboardConfig) {
			applied = append(applied, cfg)
		},
	})
	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)

	click(t, driver, "设置")
	// 侧栏也有「剪贴板」导航，同名标签要从后往前找：先命中的是侧栏，
	// 点它会落在弹窗遮罩上把设置关掉。设置里的分类标签在弹窗层，位置更靠后。
	clickLast(t, driver, "剪贴板")
	for _, want := range []string{"记录剪贴板", "保留条数", "忽略应用", "跳过疑似密钥/令牌", "2000 条"} {
		if !shows(driver, want) {
			t.Fatalf("剪贴板设置缺少 %q", want)
		}
	}

	click(t, driver, "+")
	if len(applied) != 1 {
		t.Fatalf("点 + 应回调一次，得到 %d 次", len(applied))
	}
	if got := applied[0].MaxEntries; got != 2100 {
		t.Fatalf("点 + 后 MaxEntries = %d，期望 2100", got)
	}
	if !shows(driver, "2100 条") {
		t.Fatal("界面未显示新的保留条数")
	}

	click(t, driver, "−")
	click(t, driver, "−")
	last := applied[len(applied)-1]
	if got := last.MaxEntries; got != 1900 {
		t.Fatalf("连点两次 − 后 MaxEntries = %d，期望 1900", got)
	}
}

// tallView 是一页超出窗口的滚动内容，用来验证外壳内容区的高度约束。
type tallView struct {
	offset float32
}

func (v *tallView) View(c ui.C) {
	area := ui.Scroll(c).FillWidth().FillHeight().Scrollbars()
	area.Children(func() {
		ui.Column(c).FillWidth().Children(func() {
			for i := 0; i < 200; i++ {
				ui.Text(c, fmt.Sprintf("scroll-row-%03d", i)).FontSize(12).Height(20)
			}
		})
	})
	v.offset = area.ScrollState().Offset
}

// TestContentScrollsUnderCustomTitlebar 自绘标题栏后，内容区必须仍然拿到有界高度。
func TestContentScrollsUnderCustomTitlebar(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	view := &tallView{}
	sh := shell.New(shell.Deps{
		I18n:    i18n,
		ThemeID: kit.ThemeMono,
		Mode:    kit.ModeDark,
		Caps:    caps.Caps{},
		Views:   map[string]shell.View{"notes": view},
	})
	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	cfg := ui.Configure(page, app.Config{
		Title: "DevBox", Width: 1180, Height: 760,
		WindowMode: app.WindowCustomTitlebar, TitlebarHeight: shell.TitlebarHeight,
	})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Scroll(gfx.ScrollEvent{X: 600, Y: 400, DeltaY: 240}); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if view.offset <= 0 {
		t.Fatalf("内容区没有滚动，offset = %g", view.offset)
	}
}
