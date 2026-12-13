//go:build visual

// 便签页的目检截图：卡片描边、置顶区分、图标按钮、时间与空态的排布靠肉眼确认。
//
//	go test -tags visual -count=1 ./internal/feature/sticky -run TestRender -v
package sticky

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// TestRenderStickyPage 把便签页渲染成截图。
func TestRenderStickyPage(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(filepath.Join(t.TempDir(), "sticky.json"))
	if err != nil {
		t.Fatal(err)
	}

	pinned := store.Add()
	pinned.Text = "置顶：周五前把发布清单走一遍\n\n- 回归测试\n- 更新手册"
	pinned.Pinned = true
	pinned.Color = string(kit.StickyRose)

	plain := store.Add()
	plain.Text = "1111111111"
	plain.Color = string(kit.StickyBlue)

	empty := store.Add()
	_ = empty

	feature := New(Deps{Store: store, I18n: i18n})

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(940).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "sticky", Width: 940, Height: 560})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("置顶") && !session.HasText("取消置顶") {
		t.Error("卡片上看不到置顶动作")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sticky.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("截图已写入 %s", path)
}

// TestRenderStickyPanel 渲染 340×460 的迷你便签面板（多点几条不同颜色）。
func TestRenderStickyPanel(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(filepath.Join(t.TempDir(), "sticky-panel.json"))
	if err != nil {
		t.Fatal(err)
	}

	notes := []struct{ text, color string }{
		{"git config --local user.name \"xucux\"", string(kit.StickyBlue)},
		{"周五前把发布清单走一遍：回归测试、更新手册", string(kit.StickyRose)},
		{"1111111111", string(kit.StickyAmber)},
		{"", string(kit.StickyGreen)},
		{"记得回邮件\n附上 build/sticky-panel.png", string(kit.StickySlate)},
		{"端口占用先看 SERVER__PORT", string(kit.StickyBlue)},
		{"u1 的昵称改成\"老徐\"", string(kit.StickyAmber)},
		{"周五 19:00 团建，地点待定", string(kit.StickyRose)},
	}
	for _, n := range notes {
		note := store.Add()
		note.Text = n.text
		note.Color = n.color
	}

	panel := NewPanel(PanelDeps{
		Store: store, I18n: i18n, Opacity: 0.92,
		OnClose: func() {}, OnOpenMain: func() {},
	})
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(340).FillHeight().Children(func() { panel.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "panel", Width: 340, Height: 460}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// 指到滚动区上：滚动条是「悬浮出现」的，静止时截不到。
	if err := session.Move(170, 320); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(150 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	savePanelShot(t, session, "sticky-panel.png")
}

// savePanelShot 把当前帧写成 build/<name>。
func savePanelShot(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatalf("取帧失败: %v", err)
	}
	path := filepath.Join(dir, name)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("截图已写入 %s", path)
}
