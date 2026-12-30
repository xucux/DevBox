package shell_test

import (
	"slices"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/shell"
)

// fakeToolbox 是外壳测试用的假工具箱：实现 kit.Toolbox + shell.View。
type fakeToolbox struct {
	entries []kit.ToolEntry
	opened  []string
}

func newFakeToolbox() *fakeToolbox {
	return &fakeToolbox{entries: []kit.ToolEntry{
		{ID: "a", Title: "Tool A", Desc: "alpha desc", Group: "Group One", Icon: kit.IconToolJSON},
		{ID: "b", Title: "Tool B", Desc: "beta desc", Group: "Group One", Icon: kit.IconToolCalc},
		{ID: "c", Title: "Tool C", Desc: "gamma desc", Group: "Group One", Icon: kit.IconToolCron},
		{ID: "d", Title: "Tool D", Desc: "delta desc", Group: "Group Two", Icon: kit.IconToolHex},
		{ID: "e", Title: "Tool E", Desc: "epsilon desc", Group: "Group Two", Icon: kit.IconToolUUID},
		{ID: "f", Title: "Tool F", Desc: "zeta desc", Group: "Group Two", Icon: kit.IconToolQR},
		{ID: "g", Title: "Tool G", Desc: "eta desc", Group: "Group Two", Icon: kit.IconToolLock},
	}}
}

func (f *fakeToolbox) View(c ui.C) {
	ui.Text(c, "fake-toolbox-page")
}

func (f *fakeToolbox) ToolEntries() []kit.ToolEntry { return f.entries }

func (f *fakeToolbox) OpenTool(id string) bool {
	for _, e := range f.entries {
		if e.ID == id {
			f.opened = append(f.opened, id)
			return true
		}
	}
	return false
}

// clickButton 在名为 name 的控件中心按指定鼠标键（右键用来打开 ContextMenu）。
func clickButton(t *testing.T, driver *app.Driver, name string, button gfx.PointerButton) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == name && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.ClickButton(b.X+b.Width/2, b.Y+b.Height/2, button); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("界面上没有名为 %q 的控件", name)
}

func openWithTools(t *testing.T, setup func(*shell.Deps), box *fakeToolbox) (*shell.Shell, *app.Driver, *[]string) {
	t.Helper()
	var saved []string
	sh, d, _ := openWith(t, func(deps *shell.Deps) {
		if deps.Views == nil {
			deps.Views = map[string]shell.View{}
		}
		deps.Views["tools"] = box
		deps.OnTitlebarTools = func(ids []string) { saved = slices.Clone(ids) }
		if setup != nil {
			setup(deps)
		}
	})
	return sh, d, &saved
}

func TestTitlebarToolsPinnedIconsAndContextUnpin(t *testing.T) {
	box := newFakeToolbox()
	var saved []string
	sh, d, _ := openWith(t, func(deps *shell.Deps) {
		deps.Views = map[string]shell.View{"tools": box}
		deps.TitlebarTools = []string{"a", "ghost", "a", "b", "c", "d", "e", "f", "g"}
		deps.OnTitlebarTools = func(ids []string) { saved = slices.Clone(ids) }
	})
	// 未知 ID 被丢弃、重复去重、超 6 截断，顺序保留。
	want := []string{"a", "b", "c", "d", "e", "f"}
	if got := sh.TitlebarTools(); !slices.Equal(got, want) {
		t.Fatalf("初始固定清单 = %v，想要 %v", got, want)
	}
	if !hasHit(d, "Tool A") || !hasHit(d, "Tool F") || hasHit(d, "Tool G") {
		t.Fatal("标题栏应只显示归一化后的固定工具图标")
	}

	click(t, d, "Tool B")
	if sh.Active() != "tools" || !slices.Equal(box.opened, []string{"b"}) {
		t.Fatalf("点固定图标后 active=%q opened=%v", sh.Active(), box.opened)
	}
	if !shows(d, "fake-toolbox-page") {
		t.Fatal("点固定图标没有切到工具箱页面")
	}

	// 满额时再固定被拒绝，且不触发落盘。
	sh.ToggleTitlebarTool("g")
	if slices.Contains(sh.TitlebarTools(), "g") || len(saved) != 0 {
		t.Fatalf("满额时不应追加：清单=%v saved=%v", sh.TitlebarTools(), saved)
	}

	// 右键固定图标取消固定：清单缩短、回调收到新顺序、图标消失。
	clickButton(t, d, "Tool A", gfx.PointerButtonSecondary)
	click(t, d, "取消固定")
	if slices.Contains(sh.TitlebarTools(), "a") || !slices.Equal(saved, []string{"b", "c", "d", "e", "f"}) {
		t.Fatalf("取消固定后清单=%v saved=%v", sh.TitlebarTools(), saved)
	}
	if hasHit(d, "Tool A") {
		t.Fatal("取消固定后标题栏仍有 Tool A 图标")
	}

	// 空出位置后可以再固定 g，按追加顺序排在末尾。
	sh.ToggleTitlebarTool("g")
	want2 := []string{"b", "c", "d", "e", "f", "g"}
	if got := sh.TitlebarTools(); !slices.Equal(got, want2) {
		t.Fatalf("空出位置后追加 g 的清单=%v，想要 %v", got, want2)
	}
}

func TestTitlebarToolsMenuOpensAndPins(t *testing.T) {
	box := newFakeToolbox()
	sh, d, saved := openWithTools(t, func(deps *shell.Deps) {
		deps.TitlebarTools = []string{"a"}
	}, box)

	click(t, d, "工具箱工具")
	for _, want := range []string{"Group One", "Group Two", "Tool C", "管理固定工具…"} {
		if !shows(d, want) {
			t.Fatalf("工具箱下拉缺少 %q", want)
		}
	}
	// 直接点菜单项直达工具。
	click(t, d, "Tool C")
	if sh.Active() != "tools" || !slices.Equal(box.opened, []string{"c"}) {
		t.Fatalf("点菜单工具后 active=%q opened=%v", sh.Active(), box.opened)
	}
	if shows(d, "Group Two") {
		t.Fatal("选择菜单项后菜单应收起")
	}

	// 重新打开菜单，进「固定到标题栏」子菜单勾选 Tool G：菜单保持打开、工具被固定并落盘。
	click(t, d, "工具箱工具")
	click(t, d, "固定到标题栏")
	var subHit *gfx.Hit
	for _, hit := range d.Snapshot().Hits {
		if hit.Label == "Tool G" && hit.Role == gfx.RoleMenuItem {
			h := hit
			subHit = &h
		}
	}
	if subHit == nil {
		t.Fatal("固定子菜单里没有 Tool G 的勾选行")
	}
	openedBefore := len(box.opened)
	if err := d.Click(subHit.Bounds.X+subHit.Bounds.Width/2, subHit.Bounds.Y+subHit.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	if !sh.IsTitlebarToolPinned("g") {
		t.Fatalf("勾选子菜单后未固定 Tool G：%v", sh.TitlebarTools())
	}
	if !slices.Equal(*saved, []string{"a", "g"}) {
		t.Fatalf("勾选固定后回调 = %v，想要 [a g]", *saved)
	}
	if len(box.opened) != openedBefore {
		t.Fatalf("勾选固定不应打开工具：opened=%v", box.opened)
	}
	if err := d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if !hasHit(d, "Tool G") {
		t.Fatal("固定后标题栏应出现 Tool G 图标")
	}
}

func TestTitlebarSettingsPaneManagesPinned(t *testing.T) {
	box := newFakeToolbox()
	sh, d, saved := openWithTools(t, func(deps *shell.Deps) {
		deps.TitlebarTools = []string{"a", "b"}
	}, box)
	click(t, d, "设置")
	click(t, d, "标题栏")
	for _, want := range []string{"固定到标题栏的工具", "Tool A", "Tool B", "全部工具", "已固定"} {
		if !shows(d, want) {
			t.Fatalf("设置「标题栏」页缺少 %q", want)
		}
	}

	// 第一行的「下移」把 a 移到 b 后面。
	click(t, d, "下移")
	if got := sh.TitlebarTools(); !slices.Equal(got, []string{"b", "a"}) {
		t.Fatalf("下移后顺序=%v，想要 [b a]", got)
	}
	if !slices.Equal(*saved, []string{"b", "a"}) {
		t.Fatalf("下移未回写配置：%v", *saved)
	}

	// 第一行的「移除」去掉 b。
	click(t, d, "移除")
	if got := sh.TitlebarTools(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("移除后顺序=%v，想要 [a]", got)
	}

	// 第一个「添加」是目录里第一个未固定工具 b。
	click(t, d, "添加")
	if got := sh.TitlebarTools(); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("添加后顺序=%v，想要 [a b]", got)
	}
}

func TestCommandPaletteOpensTool(t *testing.T) {
	box := newFakeToolbox()
	sh, d, _ := openWithTools(t, nil, box)

	if handled, err := d.ShortcutChord(ui.Primary, 'k'); err != nil || !handled {
		t.Fatalf("Ctrl+K 未被处理：handled=%v err=%v", handled, err)
	}
	if !shows(d, "命令面板") {
		t.Fatal("Ctrl+K 没有打开命令面板")
	}
	if err := d.Type("beta"); err != nil {
		t.Fatalf("向命令面板输入失败：%v", err)
	}
	if !shows(d, "Tool B") || shows(d, "Tool A") {
		t.Fatal("输入 beta 后筛选结果不对（应只剩 Tool B）")
	}
	if err := d.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatalf("回车失败：%v", err)
	}
	if sh.Active() != "tools" || !slices.Equal(box.opened, []string{"b"}) {
		t.Fatalf("命令面板选工具后 active=%q opened=%v", sh.Active(), box.opened)
	}
	if shows(d, "命令面板") {
		t.Fatal("选中后命令面板应关闭")
	}

	// 再次打开：先用关键字收窄，再用鼠标点结果行也能直达（单击即可）。
	if handled, err := d.ShortcutChord(ui.Primary, 'k'); err != nil || !handled {
		t.Fatalf("第二次 Ctrl+K 未被处理：handled=%v err=%v", handled, err)
	}
	if err := d.Type("delta"); err != nil {
		t.Fatalf("向命令面板输入失败：%v", err)
	}
	click(t, d, "Tool D")
	if !slices.Equal(box.opened, []string{"b", "d"}) {
		t.Fatalf("点击结果行后 opened=%v，想要 [b d]", box.opened)
	}
	if shows(d, "命令面板") {
		t.Fatal("点击结果行后命令面板应关闭")
	}
}

// 命令面板除 Ctrl/⌘+K 外还支持 Ctrl/⌘+Shift+P（VS Code 习惯）。
func TestCommandPaletteOpensWithCtrlShiftP(t *testing.T) {
	box := newFakeToolbox()
	sh, d, _ := openWithTools(t, nil, box)

	if handled, err := d.ShortcutChord(ui.Primary|ui.Shift, 'p'); err != nil || !handled {
		t.Fatalf("Ctrl+Shift+P 未被处理：handled=%v err=%v", handled, err)
	}
	if !shows(d, "命令面板") {
		t.Fatal("Ctrl+Shift+P 没有打开命令面板")
	}
	if err := d.Type("gamma"); err != nil {
		t.Fatalf("向命令面板输入失败：%v", err)
	}
	if err := d.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatalf("回车失败：%v", err)
	}
	if sh.Active() != "tools" || !slices.Equal(box.opened, []string{"c"}) {
		t.Fatalf("Ctrl+Shift+P 选工具后 active=%q opened=%v", sh.Active(), box.opened)
	}
}

// 命令面板除工具箱外还要能切功能页与执行常用操作。
func TestCommandPalettePagesAndActions(t *testing.T) {
	box := newFakeToolbox()
	toggled := 0
	sh, d, _ := openWithTools(t, func(deps *shell.Deps) {
		deps.ToggleMiniPanel = func() { toggled++ }
	}, box)

	// 功能页：输入「剪贴板」回车切页（不经过工具箱）。
	if _, err := d.ShortcutChord(ui.Primary, 'k'); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("剪贴板"); err != nil {
		t.Fatalf("输入失败：%v", err)
	}
	if !shows(d, "功能页") {
		t.Fatal("命令面板没有标记功能页分组")
	}
	if err := d.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if sh.Active() != "clipboard" {
		t.Fatalf("选功能页后 active=%q，想要 clipboard", sh.Active())
	}
	if len(box.opened) != 0 {
		t.Fatalf("选功能页不应打开工具箱工具：%v", box.opened)
	}

	// 操作：设置。
	if _, err := d.ShortcutChord(ui.Primary, 'k'); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("设置"); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if !sh.SettingsOpen() {
		t.Fatal("选「设置」操作后设置弹窗未打开")
	}
	sh.CloseSettings()

	// 操作：迷你便签面板。
	if _, err := d.ShortcutChord(ui.Primary, 'k'); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("迷你便签"); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if toggled != 1 {
		t.Fatalf("选「迷你便签面板」后切换次数=%d，想要 1", toggled)
	}
}
