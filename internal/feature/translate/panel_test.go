package translate

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 预填六条规则：任一条命中都不该动输入框。
func TestShouldPrefill(t *testing.T) {
	state := prefillState{autoFilled: "上次自动填的", lastResult: "上次译文"}
	cases := []struct {
		name  string
		state prefillState
		clip  string
		want  bool
	}{
		{"正常文本", state, "hello world", true},
		{"空内容", state, "   ", false},
		{"只有零宽字符", state, "\u200b\ufeff", false},
		{"太长", state, strings.Repeat("a", panelPrefillMaxRunes+1), false},
		{"与上次自动填的相同", state, "上次自动填的", false},
		{"正好是上次译文", state, "上次译文", false},
		{"用户改过输入框", prefillState{userEdited: true}, "hello", false},
	}
	for _, tc := range cases {
		if got := shouldPrefill(tc.state, tc.clip); got != tc.want {
			t.Fatalf("%s: shouldPrefill = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}

// panelFixture 造一个带假引擎与假剪贴板的面板。
type panelFixture struct {
	panel  *Panel
	svc    *Service
	queue  *postQueue
	clip   string
	closed int
	opened int
}

func newPanelFixture(t *testing.T) *panelFixture {
	t.Helper()
	cfg := core.Default()
	cfg.Translate.Engine = core.TranslateEngineAliyun
	cfg.Translate.Engines = []core.TranslateEngine{
		{ID: core.TranslateEngineAliyun, Enabled: true, KeyRef: "aliyun"},
		{ID: core.TranslateEngineTencent, Enabled: true, KeyRef: "tencent"},
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	hist, _ := OpenHistory("")
	svc := NewService(cfg, func() error { return nil }, i18n, newMemStore(), hist)
	svc.engines[EngineAliyun] = &stubEngine{id: EngineAliyun, fn: func(req Request) (Result, error) {
		return Result{Text: "【" + req.Text + "】", Detected: LangEN, Chunks: 1}, nil
	}}

	f := &panelFixture{svc: svc, queue: newPostQueue()}
	f.panel = NewPanel(PanelDeps{
		I18n: i18n, Svc: svc, Cfg: cfg, Opacity: 0.96,
		SaveConfig:     func() error { return nil },
		OnClose:        func() { f.closed++ },
		OnOpenMain:     func() { f.opened++ },
		OnSaved:        func() {},
		Invalidate:     func() {},
		Post:           f.queue.post,
		ReadClipboard:  func() (string, error) { return f.clip, nil },
		WriteClipboard: func(s string) error { f.clip = s; return nil },
	})
	return f
}

// Enter 两段式：第一次翻译，译文就绪后再按一次复制并收起。
func TestPanelEnterTwoStage(t *testing.T) {
	f := newPanelFixture(t)
	p := f.panel

	p.src = "hello"
	p.onEnter() // 第一次：发起翻译
	f.queue.drainAll(t)

	if p.dst != "【hello】" || p.resultFor != "hello" {
		t.Fatalf("译文没写回: dst=%q resultFor=%q", p.dst, p.resultFor)
	}
	if f.clip != "" {
		t.Fatal("第一次 Enter 不该复制")
	}

	p.onEnter() // 第二次：复制并收起
	if f.clip != "【hello】" {
		t.Fatalf("剪贴板应是译文，得到 %q", f.clip)
	}
	if f.closed != 1 {
		t.Fatalf("应收起面板一次，实际 %d", f.closed)
	}
}

// 原文改过之后再按 Enter 应该重译，而不是把旧译文复制走。
func TestPanelEnterRetranslatesAfterEdit(t *testing.T) {
	f := newPanelFixture(t)
	p := f.panel

	p.src = "first"
	p.onEnter()
	f.queue.drainAll(t)
	if p.dst != "【first】" {
		t.Fatalf("第一次译文不对: %q", p.dst)
	}

	p.src = "second"
	p.onEnter()
	f.queue.drainAll(t)
	if p.dst != "【second】" {
		t.Fatalf("改原文后应按新原文重译: %q", p.dst)
	}
	if f.clip != "" {
		t.Fatal("重译阶段不该复制旧译文")
	}
}

// 唤出时用剪贴板预填；同一份剪贴板再唤出不重复填。
func TestPanelPreparePrefillsOnce(t *testing.T) {
	f := newPanelFixture(t)
	p := f.panel

	f.clip = "clipboard text"
	p.Prepare()
	if p.src != "clipboard text" || p.autoFilled != "clipboard text" {
		t.Fatalf("没有用剪贴板预填: src=%q autoFilled=%q", p.src, p.autoFilled)
	}

	// 用户清空后再次唤出：同一份剪贴板不该又填回来（否则清不干净）。
	p.src = ""
	p.Prepare()
	if p.src != "" {
		t.Fatalf("同一份剪贴板不该重复预填: %q", p.src)
	}
}

// 复制译文后再次唤出：剪贴板里就是译文，不能被当作原文再翻回去。
func TestPanelPrepareSkipsLastResult(t *testing.T) {
	f := newPanelFixture(t)
	p := f.panel

	p.dst = "译文"
	_ = p.setClipboard("译文")
	p.lastResult = "译文"
	p.src = ""
	p.Prepare()
	if p.src != "" {
		t.Fatalf("译文被当成了原文: %q", p.src)
	}
}

// 面板与主页共用历史：面板翻译成功后历史里也有一条。
func TestPanelWritesSharedHistory(t *testing.T) {
	f := newPanelFixture(t)
	p := f.panel
	p.src = "hello"
	p.onEnter()
	f.queue.drainAll(t)

	entries := f.svc.History().Entries()
	if len(entries) != 1 || entries[0].Out != "【hello】" || entries[0].Engine != "aliyun" {
		t.Fatalf("历史没写对: %+v", entries)
	}
}

// 面板界面：输入框、译文区、引擎/语种下拉、提示都要画出来。
func TestPanelRenders(t *testing.T) {
	f := newPanelFixture(t)
	theme := kit.Build(kit.ThemeMono, true)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).Width(420).FillHeight().Children(func() { f.panel.View(c) })
		},
		Theme: &theme,
	})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "panel", Width: 420, Height: 250}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}

	want := []string{"翻译", "Enter 翻译"}
	for _, text := range want {
		found := false
		for _, label := range driver.Snapshot().Labels {
			if strings.Contains(label.Value, text) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("面板上看不到 %q", text)
		}
	}
}

// openPanelDriver 用 420×250 无头窗口画一次面板。
func openPanelDriver(t *testing.T, p *Panel) *app.Driver {
	t.Helper()
	theme := kit.Build(kit.ThemeMono, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(420).FillHeight().Children(func() { p.View(c) }) },
		Theme: &theme,
	})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "panel", Width: 420, Height: 250}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	return driver
}

// 标题行：展开与关闭是挨在一起的两颗图标按钮，底部动作行里不再有「展开」。
func TestPanelHeaderIcons(t *testing.T) {
	f := newPanelFixture(t)
	driver := openPanelDriver(t, f.panel)

	var expand, closeHit *struct{ X, Y float32 }
	for _, hit := range driver.Snapshot().Hits {
		b := hit.Bounds
		switch hit.Label {
		case "展开":
			expand = &struct{ X, Y float32 }{b.X, b.Y}
		case "关闭":
			closeHit = &struct{ X, Y float32 }{b.X, b.Y}
		}
	}
	if expand == nil || closeHit == nil {
		t.Fatalf("标题行缺少图标按钮: 展开=%v 关闭=%v", expand != nil, closeHit != nil)
	}
	if expand.Y != closeHit.Y || expand.X >= closeHit.X {
		t.Fatalf("展开与关闭应在同一行、展开在左: 展开=(%.0f,%.0f) 关闭=(%.0f,%.0f)",
			expand.X, expand.Y, closeHit.X, closeHit.Y)
	}

	click(t, driver, "展开")
	if f.opened != 1 {
		t.Fatalf("点展开应回到主页面，实际 %d 次", f.opened)
	}
	click(t, driver, "关闭")
	if f.closed != 1 {
		t.Fatalf("点关闭应收起面板，实际 %d 次", f.closed)
	}
}

// 输入框右端的翻译图标：点一下直接翻一次，并且不收起面板。
func TestPanelTranslateIconFiresRequest(t *testing.T) {
	f := newPanelFixture(t)
	p := f.panel
	p.src = "hello"
	driver := openPanelDriver(t, p)

	click(t, driver, "翻译")
	f.queue.drainAll(t)
	if p.dst != "【hello】" {
		t.Fatalf("点图标没有翻译: %q", p.dst)
	}
	if f.closed != 0 {
		t.Fatal("图标只负责翻译，不该复制并收起")
	}
}

// 快捷键提示在标题行（输入框之上），底部不再单独占一行。
func TestPanelHintSitsInHeader(t *testing.T) {
	f := newPanelFixture(t)
	driver := openPanelDriver(t, f.panel)

	hintY, inputY, hits := float32(-1), float32(-1), 0
	for _, label := range driver.Snapshot().Labels {
		if strings.Contains(label.Value, "Enter 翻译") {
			hintY = label.Bounds.Y
			hits++
		}
	}
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "原文" {
			inputY = hit.Bounds.Y
		}
	}
	if hits != 1 || hintY < 0 {
		t.Fatalf("提示文案应只出现一次: 次数=%d", hits)
	}
	if inputY < 0 || hintY >= inputY {
		t.Fatalf("提示应在输入框上方: hint=%.0f input=%.0f", hintY, inputY)
	}
}

// 面板的分片进度也要写进标题栏（长文本时用户要知道卡在哪）。
func TestPanelShowsChunkProgress(t *testing.T) {
	f := newPanelFixture(t)
	p := f.panel
	p.progress = "第 2/3 片"

	theme := kit.Build(kit.ThemeMono, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(420).FillHeight().Children(func() { p.View(c) }) },
		Theme: &theme,
	})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Width: 420, Height: 250}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, label := range driver.Snapshot().Labels {
		if strings.Contains(label.Value, "第 2/3 片") {
			found = true
		}
	}
	if !found {
		t.Fatal("面板上没有分片进度")
	}
}
