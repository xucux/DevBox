package translate

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// fixtureState 是页面外部的「世界」：假剪贴板 + 后台回投队列。
type fixtureState struct {
	clip  string
	queue *postQueue
}

// newFeature 装配一个「阿里云已配置」的翻译页，并打开无头窗口。
func newFeature(t *testing.T) (*Feature, *app.Driver) {
	t.Helper()
	f, d, _ := newFeatureState(t, 1180, 760)
	return f, d
}

// newFeatureSized 用指定窗口尺寸开页面（检查最小窗口下的排布）。
func newFeatureSized(t *testing.T, width, height int) (*Feature, *app.Driver) {
	t.Helper()
	f, d, _ := newFeatureState(t, width, height)
	return f, d
}

// newFeatureState 额外返回假剪贴板。
func newFeatureState(t *testing.T, width, height int) (*Feature, *app.Driver, *fixtureState) {
	t.Helper()
	cfg := core.Default()
	cfg.Translate.Engine = core.TranslateEngineAliyun
	cfg.Translate.Engines = []core.TranslateEngine{
		{ID: core.TranslateEngineAliyun, Enabled: true, KeyRef: "aliyun"},
		{ID: core.TranslateEngineTencent, Enabled: true, KeyRef: "tencent", Region: core.TranslateRegionGuangzhou},
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	store := newMemStore()
	store.m[accountAliyunKeyID] = "id"
	store.m[accountAliyunKeySecret] = "secret"

	st := &fixtureState{queue: newPostQueue()}
	f := New(Deps{
		I18n:           i18n,
		Cfg:            cfg,
		SaveConfig:     func() error { return nil },
		DataDir:        t.TempDir(),
		Secrets:        store,
		Post:           st.queue.post,
		ReadClipboard:  func() (string, error) { return st.clip, nil },
		WriteClipboard: func(v string) error { st.clip = v; return nil },
	})
	theme := kit.Build(kit.ThemeMono, true)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).Width(float32(width)).FillHeight().Children(func() { f.View(c) })
		},
		Theme: &theme,
	})
	driver, err := app.NewDriver(ui.Configure(page, app.Config{Title: "translate", Width: width, Height: height}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return f, driver, st
}

// click 按可见标签点一个控件（标签是 Hit 的无障碍名，不是行内文字）。
func click(t *testing.T, driver *app.Driver, label string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == label && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			if err := driver.Paint(); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("界面上没有可点击的 %q", label)
}

// hasText 在快照里找一段文字。
func hasText(driver *app.Driver, want string) bool {
	for _, label := range driver.Snapshot().Labels {
		if strings.Contains(label.Value, want) {
			return true
		}
	}
	return false
}

// 页面骨架：标题、两个子页、语向、两块文本区、历史栏都要画出来。
func TestPageRendersSkeleton(t *testing.T) {
	_, driver := newFeature(t)
	for _, want := range []string{"翻译", "文本翻译", "变量取名", "原文", "译文", "历史"} {
		if !hasText(driver, want) {
			var all []string
			for _, l := range driver.Snapshot().Labels {
				all = append(all, l.Value)
			}
			t.Fatalf("页面上看不到 %q；实际标签：%v", want, all)
		}
	}
}

// 变量取名子页：切过去能看到描述、用途与英文短语；切回来还是文本翻译。
func TestNamingTabRenders(t *testing.T) {
	_, driver := newFeature(t)
	click(t, driver, "变量取名")
	for _, want := range []string{"描述", "用途", "英文短语", "命名风格"} {
		if !hasText(driver, want) {
			t.Fatalf("取名页看不到 %q", want)
		}
	}
	click(t, driver, "文本翻译")
	if !hasText(driver, "原文") {
		t.Fatal("切回文本翻译失败")
	}
}

// 纯英文描述不调引擎，直接出候选；点「复制」拿到整行名字。
func TestNamingEnglishGeneratesAndCopies(t *testing.T) {
	f, driver, st := newFeatureState(t, 1180, 760)
	click(t, driver, "变量取名")

	f.namingSrc = "user login failure count"
	f.startNaming()
	if f.namingPhrase != "user login failure count" {
		t.Fatalf("英文描述应直接使用: %q", f.namingPhrase)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !hasText(driver, "userLoginFailureCount") {
		t.Fatal("结果里没有 camelCase 候选")
	}

	// 第一行（camelCase）的复制按钮。
	click(t, driver, "复制")
	if st.clip != "userLoginFailureCount" {
		t.Fatalf("复制到的不是推荐项: %q", st.clip)
	}
}

// 中文描述走引擎（这里用 stub），且不写历史。
func TestNamingChineseUsesEngine(t *testing.T) {
	f, _, st := newFeatureState(t, 1180, 760)
	f.svc.engines[EngineAliyun] = &stubEngine{id: EngineAliyun, fn: func(req Request) (Result, error) {
		return Result{Text: "user login failure count.", Detected: LangZH, Chunks: 1, Elapsed: 38e6}, nil
	}}

	f.namingSrc = "用户登录失败次数"
	f.startNaming()
	st.queue.drainAll(t)

	if f.namingPhrase != "user login failure count" {
		t.Fatalf("引擎返回的短语没清理干净: %q", f.namingPhrase)
	}
	if len(f.svc.History().Entries()) != 0 {
		t.Fatal("取名不该写进翻译历史")
	}
}

// 布尔开关真的会改写候选（Switch 的值要在 Changed 被读取时才写回）。
func TestNamingBooleanSwitchUpdatesNames(t *testing.T) {
	f, driver := newFeature(t)
	click(t, driver, "变量取名")
	f.namingSrc = "login failed"
	f.startNaming()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !hasText(driver, "loginFailed") {
		t.Fatal("没看到普通 camelCase")
	}

	click(t, driver, "布尔字段（自动加 is/has 前缀）")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !f.namingBool {
		t.Fatal("开关没打开")
	}
	if !hasText(driver, "isLoginFailed") {
		t.Fatal("打开布尔后候选没加 is 前缀")
	}
}

// 用途胶囊可切换，推荐项跟着变。
func TestNamingPurposeChip(t *testing.T) {
	f, driver := newFeature(t)
	click(t, driver, "变量取名")
	f.namingSrc = "order item"
	f.startNaming()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}

	click(t, driver, "类")
	if f.namingPurpose != PurposeClass {
		t.Fatalf("用途没切换: %q", f.namingPurpose)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if !hasText(driver, "OrderItem") {
		t.Fatal("结果里没有 PascalCase 候选")
	}
}

// 没配凭证就点翻译：页面给「去配置」，不发请求。
func TestTranslateWithoutCredentialsPointsToSetup(t *testing.T) {
	cfg := core.Default()
	cfg.Translate.Engine = core.TranslateEngineDeepL
	cfg.Translate.Engines = nil
	i18n, _ := kit.NewI18n(kit.LangZH)
	f := New(Deps{I18n: i18n, Cfg: cfg, SaveConfig: func() error { return nil }, DataDir: t.TempDir(), Secrets: newMemStore()})

	// 直接放一段原文再触发翻译（输入框的逐字注入不在本用例范围）。
	f.src = "hello"
	f.startTranslate()
	if !f.errNotConfigured {
		t.Fatalf("应判定为未配置: %q", f.errText)
	}
	if !strings.Contains(f.errText, "凭证") {
		t.Fatalf("错误文案不对: %q", f.errText)
	}
	if f.translating {
		t.Fatal("未配置时不该进入翻译中状态")
	}
}

// 点历史条目回填原文与译文，并把语向跟过去。
func TestHistoryRowFillsSourceAndResult(t *testing.T) {
	f, driver := newFeature(t)
	if err := f.svc.History().Add(Entry{
		At:     mustTime(t),
		Engine: "aliyun",
		Source: "en",
		Target: "zh",
		Text:   "self-invocation bypasses the proxy",
		Out:    "自调用会绕过代理",
		MS:     46,
	}, 200); err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	click(t, driver, "self-invocation bypasses the proxy")
	if f.src != "self-invocation bypasses the proxy" || f.dst != "自调用会绕过代理" {
		t.Fatalf("历史未回填: src=%q dst=%q", f.src, f.dst)
	}
	if f.srcLang != LangEN || f.dstLang != LangZH {
		t.Fatalf("语向未跟着历史回填: %v → %v", f.srcLang, f.dstLang)
	}
}

// 引擎列表：三个服务商都列出来，未配置的也能点进去配（原先只有当前引擎能配）。
func TestEngineDialogListsAllEngines(t *testing.T) {
	f, driver := newFeature(t)
	click(t, driver, "引擎与凭证")
	for _, want := range []string{"翻译引擎", "阿里云翻译", "腾讯云翻译", "DeepL 翻译"} {
		if !hasText(driver, want) {
			t.Fatalf("引擎列表里看不到 %q", want)
		}
	}
	if f.engineConfigured(EngineDeepL) {
		t.Fatal("用例前提是 DeepL 还没配过")
	}
	click(t, driver, "DeepL 翻译")
	if !f.credOpen || f.credEngine != EngineDeepL {
		t.Fatalf("点 DeepL 应打开它的凭证弹窗: open=%v engine=%q", f.credOpen, f.credEngine)
	}
	if f.engineOpen {
		t.Fatal("列表应让位给凭证弹窗，不该两层叠着")
	}
	if !hasText(driver, "DeepL 翻译 · 凭证") {
		t.Fatal("DeepL 凭证弹窗没打开")
	}
}

// 凭证弹窗按引擎切换字段：阿里云是两个 AK 字段。
func TestCredentialDialogOpens(t *testing.T) {
	_, driver := newFeature(t)
	click(t, driver, "引擎与凭证")
	click(t, driver, "阿里云翻译")
	if !hasText(driver, "阿里云翻译 · 凭证") {
		t.Fatal("凭证弹窗没打开")
	}
	// 输入框的 label 不进快照（它是控件的无障碍名），所以这里查弹窗标题、说明与帮助入口。
	for _, want := range []string{"阿里云翻译 · 凭证", "打开服务商帮助页", "密钥保存在系统密钥链"} {
		if !hasText(driver, want) {
			t.Fatalf("弹窗里看不到 %q", want)
		}
	}
}

// 字段没填完时保存只提示，不写密钥链。
func TestSaveCredentialRequiresFields(t *testing.T) {
	f, driver := newFeature(t)
	f.openCredential(EngineAliyun)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	f.credForm.accessKeyID = ""
	f.credForm.accessKeySecret = ""
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	click(t, driver, "保存")
	if !hasText(driver, "请把必需的密钥填完整") {
		t.Fatal("缺字段时没有提示")
	}
	if !f.credOpen {
		t.Fatal("校验失败不该关闭弹窗")
	}
}

// 切换引擎后目标语种要落到新引擎支持的范围（腾讯不支持繁体）。
func TestEngineSwitchFallsBackLanguage(t *testing.T) {
	f, _ := newFeature(t)
	f.deps.Cfg.Translate.Engine = core.TranslateEngineTencent
	f.dstLang = LangZHTW
	f.syncChoices()
	if f.dstLang != LangEN {
		t.Fatalf("腾讯不支持繁体，目标应回落到英语: %v", f.dstLang)
	}
}

// 历史文件与页面共用一个出口：清空后条目为空。
func TestClearHistory(t *testing.T) {
	f, _ := newFeature(t)
	if err := f.svc.History().Add(Entry{At: mustTime(t), Engine: "aliyun", Text: "a", Out: "b"}, 200); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.History().Clear(); err != nil {
		t.Fatal(err)
	}
	if len(f.svc.History().Entries()) != 0 {
		t.Fatal("清空后仍有条目")
	}
}

// mustTime 是一个固定的历史时间，避免用例依赖本机时钟。
func mustTime(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 12, 13, 20, 41, 0, 0, time.Local)
}

// postQueue 收集后台回投，测试里按顺序执行——避免探测结果在别的 goroutine 上改页面状态。
type postQueue struct{ ch chan func() }

func newPostQueue() *postQueue { return &postQueue{ch: make(chan func(), 8)} }

func (q *postQueue) post(fn func()) bool { q.ch <- fn; return true }

func (q *postQueue) drain(t *testing.T) {
	t.Helper()
	select {
	case fn := <-q.ch:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("等不到后台回投")
	}
}

// drainAll 把这一轮所有回投都执行掉（分片会先来一条进度、再来一条结果）。
func (q *postQueue) drainAll(t *testing.T) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case fn := <-q.ch:
			fn()
		case <-time.After(80 * time.Millisecond):
			return
		case <-deadline:
			t.Fatal("等不到后台回投")
		}
	}
}

// 保存凭证 → 写配置 → 探活成功 → 引擎出现在下拉里。全程打本地假服务，不碰真 AK。
func TestSaveCredentialProbesAndEnables(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Code":200,"Data":{"Translated":"嗨","DetectedLanguage":"en"}}`))
	}))
	defer srv.Close()

	cfg := core.Default()
	cfg.Translate.Engine = ""
	cfg.Translate.Engines = []core.TranslateEngine{
		{ID: core.TranslateEngineAliyun, Endpoint: srv.URL},
	}
	i18n, _ := kit.NewI18n(kit.LangZH)
	store := newMemStore()
	queue := newPostQueue()
	f := New(Deps{
		I18n: i18n, Cfg: cfg, SaveConfig: func() error { return nil },
		DataDir: t.TempDir(), Secrets: store, Post: queue.post,
	})

	f.openCredential(EngineAliyun)
	f.credForm.accessKeyID = "id-1"
	f.credForm.accessKeySecret = "secret-1"
	f.saveCredential()
	queue.drain(t)

	if hits != 1 {
		t.Fatalf("探活应请求一次，实际 %d 次", hits)
	}
	if store.m[accountAliyunKeyID] != "id-1" || store.m[accountAliyunKeySecret] != "secret-1" {
		t.Fatalf("密钥没写进密钥链: %v", store.m)
	}
	entry, ok := cfg.Translate.TranslateEngineByID(core.TranslateEngineAliyun)
	if !ok || !entry.Enabled {
		t.Fatalf("保存后引擎应启用: %+v", entry)
	}
	if cfg.Translate.Engine != core.TranslateEngineAliyun {
		t.Fatalf("保存后应选中该引擎: %q", cfg.Translate.Engine)
	}
	if !strings.Contains(f.credInfo, "已就绪") || f.credErr != "" {
		t.Fatalf("探活结果不对: info=%q err=%q", f.credInfo, f.credErr)
	}
	if f.credOpen {
		t.Fatal("探活成功后弹窗应关闭")
	}
}
