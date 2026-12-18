//go:build visual

// 三维骰子目检：1–6 点静止各一枚，以及一枚骰子在滚动各阶段的姿态。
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
	phases := []time.Duration{
		0, 350 * time.Millisecond, 800 * time.Millisecond, 1400 * time.Millisecond, 2200 * time.Millisecond,
	}
	for _, tc := range cases {
		theme := kit.Build(tc.theme, tc.dark)
		page := ui.NewPage(ui.PageConfig{
			View: func(c ui.C) {
				ui.Column(c).Pad(24).Gap(16).Background(c.Theme().Background).Children(func() {
					ui.Text(c, "三维骰子 1–6").FontSize(13)
					ui.Row(c).Gap(16).Items(ui.Center).Children(func() {
						for value := diceMin; value <= diceMax; value++ {
							cc := c.KeyInt(value)
							ui.Column(cc).Gap(6).Items(ui.Center).Children(func() {
								diceView(cc, diceSize, dicePose{rot: diceFixedRotation(value)})
								ui.Text(cc, diceValueText(value)).FontSize(10)
							})
						}
					})
					ui.Text(c, "翻滚阶段（结果 4 点）").FontSize(13)
					ui.Row(c).Gap(12).Items(ui.Center).Children(func() {
						for i, elapsed := range phases {
							cc := c.KeyInt(100 + i)
							pose, settled := diceRollPose("demo-dice", elapsed, 4)
							ui.Column(cc).Gap(6).Items(ui.Center).Children(func() {
								diceView(cc, diceSize, pose)
								label := elapsed.String()
								if settled {
									label = "settled"
								}
								ui.Text(cc, label).FontSize(10)
							})
						}
					})
				})
			},
			Theme: &theme,
		})
		cfg := ui.Configure(page, app.Config{Title: "dice", Width: 760, Height: 400})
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
