package sticky

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

func newPanel(t *testing.T) (*Panel, *Store, *app.Driver) {
	t.Helper()
	store, _ := openStore(t)
	n := store.Add()
	n.Text = "面板里也要能看到这条"

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	panel := NewPanel(PanelDeps{Store: store, I18n: i18n, Opacity: 0.92})

	theme := gfx.DarkTheme()
	page := ui.NewPage(ui.PageConfig{View: panel.View, Theme: &theme})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "panel", Width: 340, Height: 460}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return panel, store, driver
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
	found := false
	for _, label := range driver.Snapshot().Labels {
		if strings.Contains(label.Value, "面板里也要能看到这条") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("面板没有渲染便签正文")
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
