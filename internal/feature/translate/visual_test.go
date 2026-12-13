//go:build visual

// 翻译页的目检截图：卡片、语向行、历史栏与最小窗口下的排布靠肉眼确认。
//
//	go test -tags visual -count=1 ./internal/feature/translate -run TestRenderTranslate -v
package translate

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// seedFeature 造一个「三个引擎都已配置 + 有历史」的页面，便于看真实密度。
func seedFeature(t *testing.T, width, height int) (*Feature, *headless.Session) {
	t.Helper()
	return seedFeaturePrepared(t, width, height, nil)
}

// seedFeaturePrepared 允许在打开窗口前调整页面状态（比如切到取名页）。
func seedFeaturePrepared(t *testing.T, width, height int, prepare func(*Feature)) (*Feature, *headless.Session) {
	t.Helper()
	cfg := core.Default()
	cfg.Translate.Engine = core.TranslateEngineAliyun
	cfg.Translate.Engines = []core.TranslateEngine{
		{ID: core.TranslateEngineAliyun, Enabled: true, KeyRef: "aliyun"},
		{ID: core.TranslateEngineTencent, Enabled: true, KeyRef: "tencent", Region: core.TranslateRegionGuangzhou},
		{ID: core.TranslateEngineDeepL, Enabled: true, KeyRef: "deepl"},
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	store := newMemStore()
	store.m[accountAliyunKeyID] = "id"
	store.m[accountAliyunKeySecret] = "secret"

	f := New(Deps{I18n: i18n, Cfg: cfg, SaveConfig: func() error { return nil }, DataDir: t.TempDir(), Secrets: store})
	f.src = "The @Transactional annotation only takes effect when the method is invoked through\n" +
		"the Spring proxy. A self-invocation inside the same bean bypasses the proxy,\n" +
		"so the annotation is ignored and the transaction is never started."
	f.dst = "只有在通过 Spring 代理调用时，@Transactional 注解才会生效；同一个 Bean 内部的自调用会绕过代理，" +
		"注解因此被忽略，事务也就从未开启。"
	f.meta = "阿里云翻译 · 46ms · 231 字符 · 识别为英语"
	f.detected = LangEN

	base := time.Date(2026, 12, 13, 20, 41, 0, 0, time.Local)
	entries := []Entry{
		{At: base.Add(-15 * time.Minute), Engine: "aliyun", Source: "zh", Target: "en",
			Text: "用户登录失败次数", Out: "user login failure count", MS: 38},
		{At: base.Add(-8 * time.Minute), Engine: "tencent", Source: "en", Target: "zh",
			Text: "idempotency key", Out: "幂等键", MS: 52},
		{At: base.Add(-3 * time.Minute), Engine: "deepl", Source: "zh", Target: "en",
			Text: "乐观锁重试三次", Out: "optimistic lock retry 3 times", MS: 71},
		{At: base, Engine: "aliyun", Source: "en", Target: "zh",
			Text: "self-invocation bypasses the proxy", Out: "自调用绕过代理", MS: 46},
	}
	for _, e := range entries {
		if err := f.svc.History().Add(e, 200); err != nil {
			t.Fatal(err)
		}
	}

	if prepare != nil {
		prepare(f)
	}

	theme := kit.Build(kit.ThemeMono, true)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).Width(float32(width)).FillHeight().Children(func() { f.View(c) })
		},
		Theme: &theme,
	})
	cfgApp := ui.Configure(page, app.Config{Title: "translate", Width: width, Height: height})
	session, err := headless.Open(cfgApp, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	return f, session
}

// TestRenderTranslatePage 渲染 1180×760 的主页面。
func TestRenderTranslatePage(t *testing.T) {
	_, session := seedFeature(t, 1180, 760)
	if !session.HasText("翻译") {
		t.Fatal("页面上看不到标题")
	}
	saveShot(t, session, "translate.png")
}

// TestRenderTranslatePageMin 渲染最小窗口（900×560），检查是否溢出。
func TestRenderTranslatePageMin(t *testing.T) {
	_, session := seedFeature(t, 900, 560)
	saveShot(t, session, "translate-min.png")
}

// TestRenderCredentialDialog 渲染腾讯云的凭证弹窗（三个字段 + 地域下拉）。
func TestRenderCredentialDialog(t *testing.T) {
	f, session := seedFeature(t, 1180, 760)
	_ = session
	f.credForm = credentialForm{secretID: "AKIDexample", secretKey: "hidden", region: core.TranslateRegionGuangzhou}
	f.credOpen = true
	f.credEngine = EngineTencent
	// 状态是直接从外部改的，必须显式再画几帧：弹窗有进场动画。
	for i := 0; i < 4; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if err := session.Wait(80 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("腾讯云翻译 · 凭证") {
		t.Fatal("凭证弹窗没画出来")
	}
	saveShot(t, session, "translate-cred.png")
}

// TestRenderEngineDialog 渲染「引擎与凭证」列表：已配置 / 未配置 / 使用中一眼可分。
func TestRenderEngineDialog(t *testing.T) {
	f, session := seedFeaturePrepared(t, 1180, 760, func(f *Feature) {
		// 只留阿里云已配置：腾讯与 DeepL 的「未配置」状态才有信息量。
		f.deps.Cfg.Translate.Engines = []core.TranslateEngine{
			{ID: core.TranslateEngineAliyun, Enabled: true, KeyRef: "aliyun"},
		}
		f.engineOpen = true
	})
	_ = f
	for i := 0; i < 4; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
		if err := session.Wait(80 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("翻译引擎") {
		t.Fatal("引擎列表没画出来")
	}
	saveShot(t, session, "translate-engines.png")
}

// TestRenderTranslatePanel 渲染 420×250 的迷你面板（有译文的状态）。
func TestRenderTranslatePanel(t *testing.T) {
	f, _ := seedFeature(t, 1180, 760)
	cfg := f.deps.Cfg
	hist, _ := OpenHistory("")
	svc := NewService(cfg, func() error { return nil }, f.deps.I18n, newMemStore(), hist)
	panel := NewPanel(PanelDeps{
		I18n: f.deps.I18n, Svc: svc, Cfg: cfg, Opacity: 0.96,
		SaveConfig: func() error { return nil },
		OnOpenMain: func() {},
		OnClose:    func() {},
	})
	panel.src = "self-invocation bypasses the proxy"
	panel.dst = "自调用会绕过代理"
	panel.resultFor = panel.src
	panel.meta = "46ms"
	panel.focusValue = "panel.input#1"

	theme := kit.Build(kit.ThemeMono, true)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).Width(420).FillHeight().Background(theme.Background).Children(func() { panel.View(c) })
		},
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "panel", Width: 420, Height: 250}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	saveShot(t, session, "translate-panel.png")
}

// TestRenderNamingPage 渲染变量取名子页（含推荐项与校验行）。
func TestRenderNamingPage(t *testing.T) {
	_, session := seedFeaturePrepared(t, 1180, 760, func(f *Feature) {
		f.page = pageNaming
		f.namingSrc = "用户登录失败次数"
		f.namingPhrase = "user login failure count"
		f.namingMeta = "阿里云翻译 · 38ms"
	})
	if !session.HasText("userLoginFailureCount") {
		t.Fatal("取名页没有候选")
	}
	saveShot(t, session, "translate-naming.png")
}

// saveShot 把当前帧写成 build/<name>。
func saveShot(t *testing.T, session *headless.Session, name string) {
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
