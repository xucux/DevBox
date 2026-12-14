//go:build visual

// 骰子拟物渲染目检：1–6 点各一枚，浅色与深色主题各一张。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderDice -v
package lanchat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

func TestRenderDice(t *testing.T) {
	cases := []struct {
		name  string
		theme kit.ThemeID
		dark  bool
	}{
		{"lanchat-dice-light.png", kit.ThemeDeepSeek, false},
		{"lanchat-dice-dark.png", kit.ThemeDeepSeek, true},
	}
	for _, tc := range cases {
		theme := kit.Build(tc.theme, tc.dark)
		page := ui.NewPage(ui.PageConfig{
			View: func(c ui.C) {
				ui.Column(c).Pad(24).Gap(16).Background(c.Theme().Background).Children(func() {
					ui.Text(c, "骰子 1–6").FontSize(13)
					ui.Row(c).Gap(16).Items(ui.Center).Children(func() {
						for value := diceMin; value <= diceMax; value++ {
							cc := c.KeyInt(value)
							ui.Column(cc).Gap(6).Items(ui.Center).Children(func() {
								diceView(cc, value, diceSize, 1)
								ui.Text(cc, diceValueText(value)).FontSize(10)
							})
						}
					})
				})
			},
			Theme: &theme,
		})
		cfg := ui.Configure(page, app.Config{Title: "dice", Width: 520, Height: 200})
		session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
		if err != nil {
			t.Fatalf("无头会话打开失败: %v", err)
		}
		if err := session.Wait(300 * time.Millisecond); err != nil {
			session.Close()
			t.Fatal(err)
		}
		if err := session.Frame(); err != nil {
			session.Close()
			t.Fatal(err)
		}
		shot(t, session, tc.name)
		session.Close()
	}
}

func diceValueText(value int) string {
	if value <= 0 {
		return "1"
	}
	return string(rune('0' + value))
}
