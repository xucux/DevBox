package shell_test

import (
	"context"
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
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/caps"
	"github.com/xucux/devbox/internal/shell"
)

// prefs 记录 OnPrefs 回调，用来断言「界面改动确实回传给了装配层」。
type prefs struct {
	calls  int
	theme  kit.ThemeID
	mode   kit.Mode
	lang   kit.Lang
	beta   bool
	source string
	mirror string
}

func open(t *testing.T) (*shell.Shell, *app.Driver, *prefs) {
	t.Helper()
	return openWith(t, nil)
}

// openWith 允许测试改装配层依赖（例如注入假的更新后端）。
func openWith(t *testing.T, setup func(*shell.Deps)) (*shell.Shell, *app.Driver, *prefs) {
	t.Helper()

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	p := &prefs{}
	deps := shell.Deps{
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
		OnBetaUpdates:  func(beta bool) { p.beta = beta },
		OnUpdateSource: func(source string) { p.source = source },
		OnUpdateMirror: func(mirror string) { p.mirror = mirror },
	}
	if setup != nil {
		setup(&deps)
	}
	// 和真实窗口一样接上 Invalidator：后台检查/下载的结果要能请求重绘。
	var invalidator app.Invalidator
	if deps.Invalidate == nil {
		deps.Invalidate = invalidator.Invalidate
	}
	if deps.Post == nil {
		deps.Post = func(fn func()) bool { return invalidator.Post(fn) }
	}
	sh := shell.New(deps)

	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{
		Title: "DevBox", Width: 1180, Height: 760, Invalidator: &invalidator,
	}), nil)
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

// fakeUpdater 是更新后端的假实现：检查固定返回一个版本，下载不会被这些用例走到。
type fakeUpdater struct{ release *updatecore.Release }

func (f fakeUpdater) Check(context.Context) (*updatecore.Release, error) { return f.release, nil }

func (f fakeUpdater) Download(context.Context, *updatecore.Release, string, func(float32)) (string, error) {
	return "", nil
}

// waitShows 反复推帧直到出现目标文案：后台检查回到窗口线程需要下一帧才生效。
func waitShows(t *testing.T, driver *app.Driver, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		if shows(driver, want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("界面上没有等到 %q", want)
}

// hasHit 判断界面上是否有这个无障碍名称的控件（图标按钮没有可见文字）。
func hasHit(driver *app.Driver, label string) bool {
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == label {
			return true
		}
	}
	return false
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

	// 弹窗底部不再放「关闭」按钮：Esc 与右上角 ✕ 走同一条关闭路径。
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if shows(driver, "版本历史详情") {
		t.Fatal("按 Esc 后版本详情弹窗仍然可见")
	}
}

// 「关于」只列最近 3 条更新记录，更多记录进「查看更多」分页弹窗；从弹窗里仍可打开详情。
func TestAboutHistoryPreviewAndPagination(t *testing.T) {
	entries := make([]core.VersionEntry, 0, 10)
	for i := 0; i < 10; i++ {
		entries = append(entries, core.VersionEntry{
			Version: fmt.Sprintf("0.2.%d", i),
			Date:    "2026-12-10",
			Title:   fmt.Sprintf("版本条目%02d", i),
			Notes:   fmt.Sprintf("第 %d 条的完整说明", i),
		})
	}
	_, driver, _ := openWith(t, func(deps *shell.Deps) { deps.VersionHistory = entries })
	click(t, driver, "设置")
	click(t, driver, "关于")

	for _, want := range []string{"版本条目00", "版本条目01", "版本条目02"} {
		if !shows(driver, want) {
			t.Fatalf("「关于」应展示最近 3 条中的 %q", want)
		}
	}
	for _, gone := range []string{"版本条目03", "版本条目09"} {
		if shows(driver, gone) {
			t.Fatalf("「关于」不应直接列出第 4 条之后的记录 %q", gone)
		}
	}

	click(t, driver, "查看更多（共 10 条）")
	for _, want := range []string{"全部更新记录", "第 1 / 2 页"} {
		if !shows(driver, want) {
			t.Fatalf("分页弹窗缺少 %q", want)
		}
	}

	click(t, driver, "下一页")
	if !shows(driver, "第 2 / 2 页") {
		t.Fatal("翻页后没有到第 2 页")
	}
	click(t, driver, "版本条目08")
	if !shows(driver, "第 8 条的完整说明") {
		t.Fatal("分页弹窗里点记录没有打开详情弹窗")
	}

	// Esc 只关最上层的详情弹窗，分页弹窗仍停在原页。
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if shows(driver, "第 8 条的完整说明") {
		t.Fatal("按 Esc 后详情弹窗仍然可见")
	}
	if !shows(driver, "第 2 / 2 页") {
		t.Fatal("关掉详情弹窗后分页弹窗没有停在原页")
	}
}

// 「更新」分类展示当前版本与通道；打开 beta 开关会回调落盘并切换通道文案。
func TestUpdateTabAndBetaSwitch(t *testing.T) {
	_, driver, p := open(t)
	click(t, driver, "设置")
	click(t, driver, "更新")
	for _, want := range []string{"软件更新", "版本 test", "正式版通道", "接收测试版（Beta）", "检查更新"} {
		if !shows(driver, want) {
			t.Fatalf("设置的「更新」缺少 %q", want)
		}
	}

	click(t, driver, "接收测试版（Beta）")
	if !p.beta {
		t.Fatal("打开 beta 开关后没有回调落盘")
	}
	if !shows(driver, "测试版通道") {
		t.Fatal("打开 beta 开关后通道文案没有切换")
	}
}

// 自动检查命中后弹通知 Toast、点亮顶栏更新入口；点「查看」打开更新弹窗。
func TestAutoUpdateShowsToastAndDialog(t *testing.T) {
	release := &updatecore.Release{
		Version:     "9.9.9",
		Date:        time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
		Description: "### 新功能\n\n- 一条说明",
	}
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) {
			return fakeUpdater{release: release}, nil
		}
	})
	sh.CheckUpdate(true)
	waitShows(t, driver, "DevBox 9.9.9 可更新。")
	if !hasHit(driver, "有新版本可更新") {
		t.Fatal("发现更新后顶栏没有更新入口")
	}

	click(t, driver, "查看")
	waitShows(t, driver, "一条说明")
	for _, want := range []string{"当前版本 test", "更新源", "正式版", "Beta版", "跳过此版本", "稍后", "安装并重启"} {
		if !shows(driver, want) {
			t.Fatalf("更新弹窗缺少 %q", want)
		}
	}

	click(t, driver, "稍后")
	if shows(driver, "一条说明") {
		t.Fatal("点「稍后」后弹窗仍然可见")
	}
	if !hasHit(driver, "有新版本可更新") {
		t.Fatal("关闭弹窗后顶栏入口不该消失")
	}

	// 顶栏图标同样能打开弹窗。
	click(t, driver, "有新版本可更新")
	waitShows(t, driver, "一条说明")
	click(t, driver, "稍后")
}

// 「跳过此版本」会记住版本，之后自动检查不再提示，顶栏入口也消失。
func TestSkipUpdateVersion(t *testing.T) {
	release := &updatecore.Release{Version: "9.9.9", Date: time.Now(), Description: "### 新功能\n\n- 一条说明"}
	skipped := ""
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) {
			return fakeUpdater{release: release}, nil
		}
		deps.OnSkipVersion = func(version string) { skipped = version }
	})
	sh.CheckUpdate(true)
	waitShows(t, driver, "DevBox 9.9.9 可更新。")
	click(t, driver, "查看")
	waitShows(t, driver, "跳过此版本")
	click(t, driver, "跳过此版本")

	if skipped != "9.9.9" {
		t.Fatalf("跳过版本回调 = %q", skipped)
	}
	if hasHit(driver, "有新版本可更新") {
		t.Fatal("跳过版本后顶栏入口应消失")
	}

	// 下一次自动检查拿到同一版本时保持安静。
	sh.CheckUpdate(true)
	time.Sleep(50 * time.Millisecond)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if shows(driver, "DevBox 9.9.9 可更新。") {
		t.Fatal("已跳过的版本不应再弹通知")
	}
}

// 「更新源」支持 GitHub / 镜像；切到镜像后显示镜像地址与「不使用网络代理」说明。
func TestUpdateSourceMirrorSettings(t *testing.T) {
	_, driver, p := open(t)
	click(t, driver, "设置")
	click(t, driver, "更新")
	for _, want := range []string{"更新源", "GitHub 源", "镜像源", "网络代理"} {
		if !shows(driver, want) {
			t.Fatalf("更新的「更新源」缺少 %q", want)
		}
	}

	click(t, driver, "镜像源")
	if p.source != "mirror" {
		t.Fatalf("切换镜像源没有落盘，得到 %q", p.source)
	}
	for _, want := range []string{"镜像加速地址", "gh-proxy.org", "镜像通道直连"} {
		if !shows(driver, want) {
			t.Fatalf("镜像源界面缺少 %q", want)
		}
	}
	if shows(driver, "跟随系统") {
		t.Fatal("镜像通道不应再显示网络代理控件")
	}
}

// 镜像加速地址：下拉可选预设，选「自定义」才出现输入框并可输入；ghfast.top 已剔除。
func TestUpdateMirrorDropdownAndCustomInput(t *testing.T) {
	var applied []string
	_, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.OnUpdateMirror = func(value string) { applied = append(applied, value) }
	})
	click(t, driver, "设置")
	click(t, driver, "更新")
	click(t, driver, "镜像源")

	// 打开下拉：预设里有 gh-proxy.org / ghproxy.net / 自定义，但没有已失效的 ghfast.top。
	clickMirrorSelect := func() {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Role == gfx.RoleCombobox {
				b := hit.Bounds
				if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("界面上找不到镜像地址下拉控件")
	}
	clickMirrorSelect()
	for _, want := range []string{"gh-proxy.org", "ghproxy.net", "自定义"} {
		if !shows(driver, want) {
			t.Fatalf("镜像地址下拉缺少 %q", want)
		}
	}
	if shows(driver, "ghfast.top") {
		t.Fatal("ghfast.top 已无法访问，不应再出现在镜像地址下拉里")
	}

	click(t, driver, "ghproxy.net")
	if len(applied) != 1 || applied[0] != "https://ghproxy.net/" {
		t.Fatalf("选择预设没有落盘，得到 %v", applied)
	}
	findInput := func() (gfx.Hit, bool) {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Role == gfx.RoleTextField {
				return hit, true
			}
		}
		return gfx.Hit{}, false
	}
	if _, ok := findInput(); ok {
		t.Fatal("选预设时不该显示自定义输入框")
	}

	clickMirrorSelect()
	click(t, driver, "自定义")
	input, foundInput := findInput()
	if !foundInput {
		t.Fatal("自定义模式缺少镜像地址输入框")
	}

	// 自定义模式下输入框可见且可编辑：全选替换成新的合法地址后应落盘。
	b := input.Bounds
	if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.ShortcutChord(ui.Primary, 'a'); err != nil {
		t.Fatal(err)
	}
	if err := driver.Type("https://mirror.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 2 || applied[1] != "https://mirror.example.com/" {
		t.Fatalf("自定义镜像地址没有落盘，得到 %v", applied)
	}
}

// 「自定义代理」下的快捷填入按钮：点一下就把常见的本机地址写进配置。
//
// 三个地址都是国内代理客户端的默认监听（Clash 系 7897/7890、SOCKS5 7897）；
// 校验/落盘复用 applyProxyText，所以这里只断言回调拿到的归一化值。
func TestUpdateProxyQuickFill(t *testing.T) {
	var applied []string
	_, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.OnUpdateProxy = func(value string) { applied = append(applied, value) }
	})
	click(t, driver, "设置")
	click(t, driver, "更新")
	// 默认「跟随系统」：没有输入框，也就不该有快捷按钮。
	if shows(driver, "快速填入") {
		t.Fatal("跟随系统时不该出现快捷填入")
	}
	click(t, driver, "自定义")
	// 切到自定义后地址输入框与快捷按钮必须**直接可见**：弹窗高度按窗口算，
	// 520 时它们会被折叠到滚动区以下（用户点了自定义却看不到输入框）。
	if !shows(driver, "快速填入") {
		t.Fatal("自定义模式缺少「快速填入」")
	}
	if !shows(driver, "127.0.0.1:7890 或 socks5") {
		t.Fatal("自定义模式缺少代理地址输入框")
	}
	for _, want := range []string{"HTTP :7897", "HTTP :7890", "SOCKS5 :7897"} {
		if !hasHit(driver, want) {
			t.Fatalf("缺少快捷填入按钮 %q", want)
		}
	}

	click(t, driver, "HTTP :7897")
	click(t, driver, "SOCKS5 :7897")
	want := []string{"http://127.0.0.1:7897", "socks5://127.0.0.1:7897"}
	if len(applied) != len(want) {
		t.Fatalf("OnUpdateProxy 调用 %d 次，期望 %d 次: %v", len(applied), len(want), applied)
	}
	for idx := range want {
		if applied[idx] != want[idx] {
			t.Fatalf("第 %d 次填入落盘 %q，期望 %q", idx+1, applied[idx], want[idx])
		}
	}
}

// 设置页手动检查更新应直接打开更新弹窗，而不是只点亮顶栏图标。
func TestManualCheckOpensDialog(t *testing.T) {
	release := &updatecore.Release{
		Version:     "9.9.9",
		Date:        time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
		Description: "### 新功能\n\n- 手动检查说明",
	}
	_, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) {
			return fakeUpdater{release: release}, nil
		}
	})
	click(t, driver, "设置")
	click(t, driver, "更新")
	click(t, driver, "检查更新")
	waitShows(t, driver, "手动检查说明")
	for _, want := range []string{"更新源", "通道", "跳过此版本", "安装并重启"} {
		if !shows(driver, want) {
			t.Fatalf("手动检查后更新弹窗缺少 %q", want)
		}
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

// TestTitlebarMiniPanelButton 顶栏的「迷你便签」按钮要把点击交给装配层注入的开关
// （与托盘「迷你便签」、全局快捷键 Ctrl+Alt+N 同一条通路）。
func TestTitlebarMiniPanelButton(t *testing.T) {
	opens := 0
	_, driver, _ := openWith(t, func(d *shell.Deps) {
		d.ToggleMiniPanel = func() { opens++ }
	})
	click(t, driver, "迷你便签 (Ctrl+Alt+N)")
	if opens != 1 {
		t.Fatalf("点一次迷你便签按钮应当打开面板一次，实际 %d 次", opens)
	}
	// 再点一次是同一条通路（面板自己决定显示还是收起）。
	click(t, driver, "迷你便签 (Ctrl+Alt+N)")
	if opens != 2 {
		t.Fatalf("第二次点击也应当回调，实际 %d 次", opens)
	}
}

// TestTitlebarMiniPanelHiddenWhenNoPanel 装配层没注入开关时（面板建不出来），
// 顶栏不画这颗按钮——点了没反应比没有按钮更糟。
func TestTitlebarMiniPanelHiddenWhenNoPanel(t *testing.T) {
	_, driver, _ := openWith(t, nil)
	if hasHit(driver, "迷你便签 (Ctrl+Alt+N)") {
		t.Fatal("没有注入 ToggleMiniPanel 时不应出现迷你便签按钮")
	}
}

// 设置「快捷键」分类：两条系统级热键可开关、可恢复默认，改动回传装配层。
// 应用内 Primary 快捷键不在这一页，避免用户以为能改 Ctrl+K。
func TestShortcutSettingsApply(t *testing.T) {
	var applied []core.ShortcutSettings
	_, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.Shortcuts = core.ShortcutSettings{
			MiniPanel: core.ShortcutBinding{Keys: "ctrl+alt+n", Enabled: true},
			Translate: core.ShortcutBinding{Keys: "ctrl+alt+t", Enabled: true},
		}
		deps.OnShortcuts = func(s core.ShortcutSettings) string {
			applied = append(applied, s)
			return ""
		}
	})

	click(t, driver, "设置")
	click(t, driver, "快捷键")
	for _, want := range []string{"全局快捷键", "迷你便签面板", "快速翻译面板", "ctrl+alt+n", "ctrl+alt+t"} {
		if !shows(driver, want) {
			t.Fatalf("快捷键设置缺少 %q", want)
		}
	}

	// 关掉翻译热键：开关立即回传，键位文本保留。
	click(t, driver, "快速翻译面板")
	if len(applied) != 1 {
		t.Fatalf("切换开关应回调一次，得到 %d 次", len(applied))
	}
	if got := applied[0].Translate; got.Enabled || got.Keys != "ctrl+alt+t" {
		t.Fatalf("关闭翻译热键后 = %+v，期望键位保留且 Enabled=false", got)
	}
	if !shows(driver, "已保存并生效") {
		t.Fatal("保存后没有成功提示")
	}

	// 恢复默认：两条都回到默认组合并启用。
	click(t, driver, "恢复默认")
	last := applied[len(applied)-1]
	if last.MiniPanel.Keys != core.DefaultMiniPanelHotkey || !last.MiniPanel.Enabled {
		t.Fatalf("恢复默认后迷你便签 = %+v", last.MiniPanel)
	}
	if last.Translate.Keys != core.DefaultTranslateHotkey || !last.Translate.Enabled {
		t.Fatalf("恢复默认后翻译 = %+v", last.Translate)
	}
}
