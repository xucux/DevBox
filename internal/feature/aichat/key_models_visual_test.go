//go:build visual

// 密钥明文切换与「从服务器拉取模型」选择框的目检。
//
//	go test -tags visual -count=1 ./internal/feature/aichat -run TestRenderKeyAndModels -v
package aichat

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

func TestRenderKeyAndModels(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.AIChat.Providers = []core.AIProvider{{
		ID: "p1", Slug: "deepseek", Name: "DeepSeek", Type: core.AIProtocolOpenAI,
		BaseURL: "https://api.deepseek.com", KeyRef: "deepseek", Enabled: true,
		Models: []core.AIModel{{ID: "deepseek-chat", Name: "DeepSeek Chat", Stream: true, ContextMax: 65536}},
	}}
	feature := New(Deps{
		I18n: i18n, Cfg: cfg,
		SaveConfig:   func() error { return nil },
		LoadSecret:   func(string, string) ([]byte, error) { return nil, nil },
		StoreSecret:  func(string, string, []byte) error { return nil },
		DeleteSecret: func(string, string) error { return nil },
	})
	feature.loaded = true
	feature.load()
	feature.selID = "p1"
	feature.syncForm()
	feature.tab = tabProviders
	// 明文状态：输入框里放一段密钥，可见 = true，目检能否看清。
	feature.setKeyText("sk-1234567890abcdef")
	feature.keyVisible = true

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfgUI := ui.Configure(page, app.Config{Title: "key-models", Width: 1180, Height: 760})
	session, err := headless.Open(cfgUI, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	defer session.Close()
	if err := session.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-provider-key-visible.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}

	// 远端模型选择框：勾选两个、已存在一个。
	feature.remoteModels = []core.AIModel{
		{ID: "deepseek-chat", Name: "DeepSeek Chat"},
		{ID: "deepseek-reasoner", Name: "DeepSeek Reasoner"},
		{ID: "deepseek-coder", Name: "DeepSeek Coder"},
	}
	feature.remotePick = map[string]bool{"deepseek-reasoner": true, "deepseek-coder": true}
	feature.remoteOpen = true
	feature.invalidate()
	// 弹窗有开启动画：先画一帧让动画开始计时，再推时间，否则只停在起始帧（看起来像没弹出）。
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("DeepSeek Reasoner") || !session.HasText("已在列表") {
		t.Fatal("远端模型弹窗未渲染（或缺「已在列表」标记）")
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-fetch-models.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}

	// 添加模型弹窗：每个字段都要有看得见的标题（TextField 的 label 只是无障碍名）。
	feature.remoteOpen = false
	feature.openModelDialog(-1)
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("上下文上限") || !session.HasText("显示名称") {
		t.Fatal("添加模型弹窗缺少字段标题")
	}
	if img, err := session.Image(); err == nil {
		if file, err := os.Create(filepath.Join(dir, "aichat-model-dialog.png")); err == nil {
			_ = png.Encode(file, img)
			_ = file.Close()
		}
	}
}
