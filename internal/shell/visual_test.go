//go:build visual

// 本文件只在 -tags visual 时编译，用于把外壳渲染成 PNG 做人工目检：
//
//	go test -tags visual -count=1 ./internal/shell -run 'TestRender' -v
//
// 输出到 build/：shell.png（编辑态）、shell-preview.png（预览态）、
// palette-<配色>-<明暗>.png（配色巡检）。可用 SHOT_OUT 指定主截图路径。
package shell_test

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/feature/notes"
	"github.com/xucux/devbox/internal/feature/recommend"
	"github.com/xucux/devbox/internal/feature/sticky"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/caps"
	"github.com/xucux/devbox/internal/shell"
)

// writeShot 把当前帧写成 PNG。
func writeShot(t *testing.T, session *headless.Session, path string) {
	t.Helper()
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("截图已写入 %s（%v）", path, img.Bounds())
}

func modeOf(dark bool) kit.Mode {
	if dark {
		return kit.ModeDark
	}
	return kit.ModeLight
}

// openShell 起一个带示例笔记的外壳会话。
func openShell(t *testing.T, themeID kit.ThemeID, dark bool) *headless.Session {
	t.Helper()

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	store, err := notes.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write("work/api-约定.md", "# API 约定\n\n- 参数用 camelCase\n- 错误码统一 `{code, message}`\n\n```go\nfunc Hello() {}\n```\n"); err != nil {
		t.Fatal(err)
	}
	if err := store.Write("随手记.md", "今天先把笔记页做出来\n"); err != nil {
		t.Fatal(err)
	}

	devCfg := core.Default()
	notesFeature := notes.New(notes.Deps{Store: store, I18n: i18n, Cfg: devCfg})

	// 便签示例：三条不同颜色，其中一条置顶。
	stickyStore, err := sticky.Open(filepath.Join(root, "stickies.json"))
	if err != nil {
		t.Fatal(err)
	}
	for idx, sample := range []struct {
		text  string
		color string
		pin   bool
	}{
		{"周三前把剪贴板监控的轮询间隔定下来", "amber", true},
		{"记得给 mini 面板加透明度滑杆", "blue", false},
		{"跟老王确认路由表增删要不要提权", "green", false},
	} {
		note := stickyStore.Add()
		note.Text = sample.text
		note.Color = sample.color
		note.Pinned = sample.pin
		stickyStore.Touch(note)
		_ = idx
	}
	if err := stickyStore.Save(); err != nil {
		t.Fatal(err)
	}
	stickyFeature := sticky.New(sticky.Deps{Store: stickyStore, I18n: i18n})
	handoff.Register("notes", notesFeature) // 让「转笔记」入口按真实装配出现

	sh := shell.New(shell.Deps{
		Views:      map[string]shell.View{"notes": notesFeature, "sticky": stickyFeature},
		I18n:       i18n,
		ThemeID:    themeID,
		Mode:       modeOf(dark),
		SystemDark: dark,
		Caps:       caps.Caps{MultiWindow: true, TransparentWindow: true, ElevatedLaunch: true},
		// 提权入口与真实装配一致：截图要能看到「以管理员身份重启」，否则目检会漏。
		RelaunchElevated: func() {},
		Version:          "0.1.4",
		OS:               "windows",
		// 真实装配里由 app.Boot 注入；截图里也要在，否则顶栏少一颗按钮，目检会漏。
		ToggleMiniPanel: func() {},
		VersionHistory: []core.VersionEntry{
			{
				Version: "0.1.4",
				Date:    "2026-12-10",
				Title:   "版本历史与开源地址",
				Notes:   "## 本次更新\n\n### 新增\n\n- 「关于」页展示当前版本与全部更新记录。\n- 点击任意一条记录可查看完整说明（支持 Markdown）。\n\n### 修复\n\n- 群公告收起后右侧按钮跟随左移。",
			},
			{
				Version: "0.1.3",
				Date:    "2026-12-09",
				Title:   "消息撤回与通知定位",
				Notes:   "### 调整\n\n- 消息撤回窗口调整为 3 分钟。\n- 点击通知直接定位到对应会话。",
			},
		},
	})

	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	// 与 app.Boot 的真实窗口一致：自绘标题栏。否则 TitlebarInsets 为 0，
	// 顶栏右侧三颗图标会被框架的窗口按钮盖住，截图里看不见（不是真的没画）。
	cfg := ui.Configure(page, app.Config{
		Title: "DevBox", Width: 1180, Height: 760,
		WindowMode: app.WindowCustomTitlebar, TitlebarHeight: shell.TitlebarHeight,
	})

	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	return session
}

func buildDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRenderShell(t *testing.T) {
	session := openShell(t, kit.ThemeDeepSeek, true)

	out := os.Getenv("SHOT_OUT")
	if out == "" {
		out = filepath.Join(buildDir(t), "shell.png")
	}
	writeShot(t, session, out)

	// 再截一张预览态：Markdown 块级渲染是这一期最容易出问题的地方。
	if _, ok := session.Hit("API 约定"); !ok {
		if err := session.ClickLabel("work"); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"API 约定", "预览"} {
		if err := session.ClickLabel(name); err != nil {
			t.Fatal(err)
		}
	}
	writeShot(t, session, strings.TrimSuffix(out, ".png")+"-preview.png")

	// 便签页单独出一张：卡片底色、色块、置顶态都靠肉眼确认。
	if err := session.ClickLabel("便签"); err != nil {
		t.Logf("没点到「便签」导航: %v", err)
		return
	}
	writeShot(t, session, filepath.Join(buildDir(t), "sticky.png"))
}

// TestRenderSettings 单独渲染设置弹窗：左右布局、配色预览与分段控件的间距靠截图确认。
func TestRenderSettings(t *testing.T) {
	dir := buildDir(t)
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"dark", true},
		{"light", false},
	} {
		session := openShell(t, kit.ThemeDeepSeek, tc.dark)
		if err := session.ClickLabel("设置"); err != nil {
			t.Fatalf("没点到「设置」入口: %v", err)
		}
		// 弹窗是新叠上来的一层，带淡入动画：把虚拟时钟推过动画时长再截，否则截到的是透明的一帧。
		if err := session.Wait(400 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		writeShot(t, session, filepath.Join(dir, "settings-"+tc.name+".png"))
	}
}

// TestRenderPalettes 把 5 套配色 × 明暗各出一张图，用于确认「换配色」真的换了观感，
// 而不是只有按钮颜色动了一下。
func TestRenderPalettes(t *testing.T) {
	dir := buildDir(t)
	for _, dark := range []bool{true, false} {
		for _, id := range kit.ThemeIDs() {
			session := openShell(t, id, dark)
			mode := "light"
			if dark {
				mode = "dark"
			}
			writeShot(t, session, filepath.Join(dir, "palette-"+string(id)+"-"+mode+".png"))
		}
	}
}

// TestRenderPanel 单独渲染迷你面板：尺寸小、元素密，靠截图确认不溢出。
//
// 页面底色用洋红模拟「桌面」：面板是逐像素透明窗口，纸面若没盖住整个窗口，
// 100% 不透明度下仍会看到洋红漏出来（G5 反馈过的问题）。
func TestRenderPanel(t *testing.T) {
	for _, opacity := range []float32{1.0, 0.5} {
		renderPanel(t, opacity, filepath.Join(buildDir(t), fmt.Sprintf("panel-%d.png", int(opacity*100))))
	}
}

func renderPanel(t *testing.T, opacity float32, out string) {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sticky.Open(filepath.Join(t.TempDir(), "stickies.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct{ text, color string }{
		{"周三前把剪贴板轮询间隔定下来", "amber"},
		{"mini 面板要能拖动、要记住位置", "blue"},
	} {
		n := store.Add()
		n.Text = sample.text
		n.Color = sample.color
		store.Touch(n)
	}
	if err := store.Save(); err != nil {
		t.Fatal(err)
	}

	panel := sticky.NewPanel(sticky.PanelDeps{
		Store:      store,
		I18n:       i18n,
		Opacity:    opacity,
		OnOpenMain: func() {},
	})
	theme := kit.Build(kit.ThemeDeepSeek, true)
	magenta := gfx.RGB(255, 0, 255)
	page := ui.NewPage(ui.PageConfig{View: panel.View, Theme: &theme, Background: &magenta})
	cfg := ui.Configure(page, app.Config{Title: "panel", Width: 340, Height: 460})

	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	writeShot(t, session, out)
}

// TestRenderSettingsGeneral 渲染设置里的「通用」分类：开机自启开关的排版与说明文字。
func TestRenderSettingsGeneral(t *testing.T) {
	session := openShell(t, kit.ThemeDeepSeek, false)
	if err := session.ClickLabel("设置"); err != nil {
		t.Fatalf("没点到「设置」入口: %v", err)
	}
	if err := session.ClickLabel("通用"); err != nil {
		t.Fatalf("没点到「通用」分类: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(buildDir(t), "settings-general.png"))
}

// TestRenderSettingsAbout 渲染「关于」分类与版本详情弹窗：开源地址行、版本记录列表
// 与 Markdown 正文的排版都靠截图确认。
func TestRenderSettingsAbout(t *testing.T) {
	dir := buildDir(t)
	session := openShell(t, kit.ThemeDeepSeek, false)
	if err := session.ClickLabel("设置"); err != nil {
		t.Fatalf("没点到「设置」入口: %v", err)
	}
	if err := session.ClickLabel("关于"); err != nil {
		t.Fatalf("没点到「关于」分类: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(dir, "settings-about.png"))

	if err := session.ClickLabel("版本历史与开源地址"); err != nil {
		t.Fatalf("没点到版本记录: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(dir, "settings-about-history.png"))
}

// TestRenderUpdateToastAndDialog 渲染自动检查命中的通知 Toast 与更新弹窗：
// 顶栏图标、标题/正文/操作、更新日志边框与底部三个按钮都靠截图确认。
func TestRenderUpdateToastAndDialog(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	release := &updatecore.Release{
		Version: "0.1.5",
		Date:    time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
		Description: "## 本次更新\n\n### 新增\n\n- 「关于」页展示版本历史与开源地址。\n" +
			"- 设置新增更新菜单，支持手动检查与 beta 通道。\n" +
			"- 启动后自动检查更新，命中时弹出通知。\n\n### 修复\n\n- 群公告收起后右侧按钮跟随左移。",
	}
	var invalidator app.Invalidator
	sh := shell.New(shell.Deps{
		I18n:       i18n,
		ThemeID:    kit.ThemeDeepSeek,
		Mode:       kit.ModeLight,
		Version:    "0.1.4",
		OS:         "windows",
		Invalidate: invalidator.Invalidate,
		Post:       func(fn func()) bool { return invalidator.Post(fn) },
		NewUpdateBackend: func(updatecore.Settings) (shell.UpdateBackend, error) {
			return fakeUpdater{release: release}, nil
		},
	})
	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	cfg := ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760, Invalidator: &invalidator})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	sh.CheckUpdate(true)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !session.HasText("DevBox 0.1.5 可更新。") {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(buildDir(t), "update-toast.png"))

	if err := session.ClickLabel("查看"); err != nil {
		t.Fatalf("没点到通知的「查看」: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(buildDir(t), "update-dialog.png"))
}

// TestRenderSettingsUpdate 渲染「更新」分类：通道开关、检查按钮与状态行的排版。
func TestRenderSettingsUpdate(t *testing.T) {
	session := openShell(t, kit.ThemeDeepSeek, false)
	if err := session.ClickLabel("设置"); err != nil {
		t.Fatalf("没点到「设置」入口: %v", err)
	}
	if err := session.ClickLabel("更新"); err != nil {
		t.Fatalf("没点到「更新」分类: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(buildDir(t), "settings-update.png"))
}

// TestRenderSettingsClipboard 单独渲染设置里的「剪贴板」分类：控件排布、步进器与
// 开关的观感都要肉眼确认。侧栏也有同名「剪贴板」，这里靠 ClickLabel 的遮挡过滤
// 选弹窗里那一个（页面在遮罩下算 covered）。
func TestRenderSettingsClipboard(t *testing.T) {
	session := openShell(t, kit.ThemeDeepSeek, true)
	if err := session.ClickLabel("设置"); err != nil {
		t.Fatalf("没点到「设置」入口: %v", err)
	}
	if err := session.ClickLabel("剪贴板"); err != nil {
		t.Fatalf("没点到「剪贴板」分类: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(buildDir(t), "settings-clipboard.png"))
}

// TestRenderRecommendChrome 目检「推荐软件」页的外壳装饰：侧栏品牌块、
// 页面标题行（模块名 + 计划迭代）与主题标识都已移除，内容直接从窗口顶部开始。
func TestRenderRecommendChrome(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	page := recommend.New(recommend.Deps{I18n: i18n, CacheDir: root, Cfg: &core.Config{}})
	sh := shell.New(shell.Deps{
		I18n: i18n, ThemeID: kit.ThemeDeepSeek, Mode: kit.ModeDark,
		Views: map[string]shell.View{"recommend": page},
	})
	sh.Navigate("recommend")

	uiPage := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	cfg := ui.Configure(uiPage, app.Config{
		Title: "DevBox", Width: 1180, Height: 760,
		WindowMode: app.WindowCustomTitlebar, TitlebarHeight: shell.TitlebarHeight,
	})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	for _, gone := range []string{"开发盒子", "计划迭代", "NVIDIA"} {
		if session.HasText(gone) {
			t.Errorf("推荐软件页不该再出现 %q", gone)
		}
	}
	if !session.HasText("开源项目") {
		t.Error("推荐软件正文没有渲染")
	}
	writeShot(t, session, filepath.Join(buildDir(t), "recommend-clean.png"))
}

// TestRenderSettingsShortcuts 渲染「快捷键」分类：两条全局热键的输入框、开关、
// 写法说明与保存提示行都靠截图确认（行距与宽度不足会把说明挤出弹窗）。
func TestRenderSettingsShortcuts(t *testing.T) {
	session := openShell(t, kit.ThemeDeepSeek, true)
	if err := session.ClickLabel("设置"); err != nil {
		t.Fatalf("没点到「设置」入口: %v", err)
	}
	if err := session.ClickLabel("快捷键"); err != nil {
		t.Fatalf("没点到「快捷键」分类: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(buildDir(t), "settings-shortcuts.png"))
}

// TestRenderPalette 渲染命令面板：功能页 / 工具 / 操作三组的图标、标题与说明
// 在同一个列表里的密度与分组文案靠截图确认。
func TestRenderPalette(t *testing.T) {
	session := openShell(t, kit.ThemeDeepSeek, true)
	if err := session.Keys("ctrl+k"); err != nil {
		t.Fatalf("打开命令面板失败: %v", err)
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	writeShot(t, session, filepath.Join(buildDir(t), "palette.png"))
}
