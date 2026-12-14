package translate

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 凭证弹窗的密钥字段默认打码，切到「显示明文」后画出来的是原文。
//
// 守的是 secretField「每帧按 credVisible 重设 Secure」这条路径：
// 写成声明期一次性的 .Secure() 时，打码不会跟着按钮切换。
func TestCredentialSecretVisibility(t *testing.T) {
	cfg := core.Default()
	cfg.Translate.Engine = core.TranslateEngineAliyun
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{
		I18n:       i18n,
		Cfg:        cfg,
		SaveConfig: func() error { return nil },
		DataDir:    t.TempDir(),
		Secrets:    newMemStore(),
	})
	theme := kit.Build(kit.ThemeMono, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1180).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "translate-cred", Width: 1180, Height: 760}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}

	f.credEngine = EngineTencent
	f.credForm = credentialForm{
		secretID:  "AKIDexample",
		secretKey: "sk-plain-123",
		region:    core.TranslateRegionGuangzhou,
	}
	f.credOpen = true
	// 弹窗有进场动画：不推几帧会拍到起始帧。
	frames := func() {
		for i := 0; i < 3; i++ {
			if err := session.Frame(); err != nil {
				t.Fatal(err)
			}
			if err := session.Wait(80 * time.Millisecond); err != nil {
				t.Fatal(err)
			}
		}
	}
	frames()
	if !session.HasText(i18n.T("translate.cred.title.tencent")) {
		t.Fatal("凭证弹窗没画出来")
	}
	if session.HasText("sk-plain-123") {
		t.Fatal("默认应打码，不该画出明文")
	}

	f.credVisible = true
	frames()
	if !session.HasText("sk-plain-123") {
		t.Fatal("切到显示明文后应画出原文")
	}
}
