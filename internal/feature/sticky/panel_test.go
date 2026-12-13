package sticky

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// panelHooks 收集面板回调次数。
type panelHooks struct {
	closed, opened, saved int
}

func newPanel(t *testing.T) (*Panel, *Store, *app.Driver) {
	panel, store, driver, _ := newPanelHooked(t)
	return panel, store, driver
}

func newPanelHooked(t *testing.T) (*Panel, *Store, *app.Driver, *panelHooks) {
	t.Helper()
	store, _ := openStore(t)
	n := store.Add()
	n.Text = "面板里也要能看到这条"

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	hooks := &panelHooks{}
	panel := NewPanel(PanelDeps{
		Store: store, I18n: i18n, Opacity: 0.92,
		OnClose:    func() { hooks.closed++ },
		OnOpenMain: func() { hooks.opened++ },
		OnSaved:    func() { hooks.saved++ },
	})

	theme := gfx.DarkTheme()
	page := ui.NewPage(ui.PageConfig{View: panel.View, Theme: &theme})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "panel", Width: 340, Height: 460}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return panel, store, driver, hooks
}

// 透明度在配置里是 0.5~1.0，滑杆是 50~100；单位混了会把配置写成 0.0092。
func TestPanelOpacityUnits(t *testing.T) {
	p := NewPanel(PanelDeps{Opacity: 0.92})
	if p.opacity.Value != 92 {
		t.Fatalf("滑杆应是百分数 92，得到 %v", p.opacity.Value)
	}
	low := NewPanel(PanelDeps{Opacity: 0.1})
	if low.opacity.Value != 50 {
		t.Fatalf("低于下限应夹到 50，得到 %v", low.opacity.Value)
	}
}

func TestPanelShowsStickies(t *testing.T) {
	_, _, driver := newPanel(t)
	// 格子只有 11px 字、一百来像素宽，正文必然折行；把各行拼起来再看。
	var all strings.Builder
	for _, label := range driver.Snapshot().Labels {
		all.WriteString(label.Value)
	}
	if !strings.Contains(all.String(), "面板里也要能看到这条") {
		t.Fatalf("面板没有渲染便签正文: %q", all.String())
	}
}

// 新建、主窗口、收起都在标题行，并且是图标（文字只做 tooltip / 无障碍名）。
func TestPanelToolsInTitleRow(t *testing.T) {
	_, _, driver, hooks := newPanelHooked(t)
	// 正文（第一个可编辑格）的顶边 = 标题行之下。
	contentY := float32(-1)
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "" && hit.Bounds.Width > 100 {
			contentY = hit.Bounds.Y
		}
	}
	if contentY < 0 {
		t.Fatal("没找到正文格子")
	}

	xs := map[string]float32{}
	for _, hit := range driver.Snapshot().Hits {
		switch hit.Label {
		case "新建", "主窗口", "收起":
			xs[hit.Label] = hit.Bounds.X
			if hit.Bounds.Y >= contentY {
				t.Fatalf("%s 不在标题行: y=%.0f 正文 y=%.0f", hit.Label, hit.Bounds.Y, contentY)
			}
		}
	}
	for _, name := range []string{"新建", "主窗口", "收起"} {
		if _, ok := xs[name]; !ok {
			t.Fatalf("标题行缺少 %s", name)
		}
	}
	if !(xs["新建"] < xs["主窗口"] && xs["主窗口"] < xs["收起"]) {
		t.Fatalf("三颗图标顺序应为 新建 → 主窗口 → 收起: %v", xs)
	}

	clickLabel(t, driver, "主窗口")
	if hooks.opened != 1 {
		t.Fatalf("点主窗口应回调一次，实际 %d", hooks.opened)
	}
	clickLabel(t, driver, "收起")
	if hooks.closed != 1 {
		t.Fatalf("点收起应回调一次，实际 %d", hooks.closed)
	}
}

// 面板宽 340 时便签是两列：三条 → 一行两条 + 一行一条，列左右对齐。
func TestPanelTwoColumns(t *testing.T) {
	_, store, driver, _ := newPanelHooked(t)
	store.Add().Text = "AAA"
	store.Add().Text = "BBB"
	store.Add().Text = "CCC"
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}

	pos := map[string]gfx.Rect{}
	for _, label := range driver.Snapshot().Labels {
		switch label.Value {
		case "AAA", "BBB", "CCC":
			pos[label.Value] = label.Bounds
		}
	}
	if len(pos) != 3 {
		t.Fatalf("三条便签都要渲染出来，实际 %d", len(pos))
	}

	rows := map[float32][]gfx.Rect{}
	for _, r := range pos {
		rows[r.Y] = append(rows[r.Y], r)
	}
	if len(rows) != 2 {
		t.Fatalf("三条应排成两行（两列），实际 %d 行: %v", len(rows), pos)
	}
	var columns []float32
	for _, row := range rows {
		if len(row) == 2 {
			if row[0].X == row[1].X {
				t.Fatalf("同一行的两条应在不同列: %v", row)
			}
			columns = append(columns, row[0].X, row[1].X)
			continue
		}
		if len(row) != 1 {
			t.Fatalf("两列布局下每行最多两条，实际 %d 条", len(row))
		}
	}
	if len(columns) != 2 {
		t.Fatalf("应有一行放两条，实际列 x: %v", columns)
	}
	// 单条那行必须对齐到某一列。
	var single gfx.Rect
	for _, row := range rows {
		if len(row) == 1 {
			single = row[0]
		}
	}
	if single.X != columns[0] && single.X != columns[1] {
		t.Fatalf("落单的那条应对齐到列上: x=%.0f 列=%v", single.X, columns)
	}
}

func TestPanelNewAddsAndSaves(t *testing.T) {
	_, store, driver := newPanel(t)
	before := store.Count()
	clickLabel(t, driver, "新建")
	if store.Count() != before+1 {
		t.Fatalf("点新建后应 +1，得到 %d", store.Count())
	}

	// 重新打开文件，确认真的落盘了。
	again, err := Open(storePath(store, t))
	if err != nil {
		t.Fatal(err)
	}
	if again.Count() != before+1 {
		t.Fatalf("落盘后应有 %d 条，得到 %d", before+1, again.Count())
	}
}

func TestPanelCopyEmptyNoteShowsToast(t *testing.T) {
	_, store, driver := newPanel(t)
	// 空正文不碰剪贴板，只给提示：这条路径在无剪贴板的 CI 上也能验。
	store.Items()[0].Text = ""
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "复制")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, label := range driver.Snapshot().Labels {
		if strings.Contains(label.Value, "便签是空的") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("空便签复制后没有给出提示")
	}
}

func clickLabel(t *testing.T, driver *app.Driver, label string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == label && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("界面上没有名为 %q 的控件", label)
}
