//go:build visual

// 气泡样式目检：圆角、阴影、气泡外元信息、连续消息间距、骰子与阅后即焚三态。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderBubbles -v
package lanchat

import (
	"image"
	"image/color"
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

func TestRenderBubbles(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	convID := DirectConvID("self-node", "peer-node")
	// 自己发的阅后即焚图：本机有原图，气泡应直接显示图片而不是遮罩。
	sentPath := filepath.Join(t.TempDir(), "sent.png")
	sent := image.NewRGBA(image.Rect(0, 0, 120, 90))
	for y := 0; y < 90; y++ {
		for x := 0; x < 120; x++ {
			sent.Set(x, y, color.RGBA{R: uint8(120 + x), G: uint8(80 + y), B: 160, A: 255})
		}
	}
	file, err := os.Create(sentPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, sent); err != nil {
		file.Close()
		t.Fatal(err)
	}
	_ = file.Close()

	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.activeConv = convID
	feature.messages = []Message{
		// 群系统提示：居中、小字、圆角胶囊，不带头像与元信息。
		{ID: "b0", ConvID: convID, From: systemSender, Kind: MsgKindSystem,
			Text: "小林 加入了群聊", TS: now.Add(-4 * time.Minute), State: MsgStateReceive},
		{ID: "b1", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "这个报错我看了下，是端口被占用了，改成 38471 就行。", TS: now.Add(-3 * time.Minute), State: MsgStateReceive},
		// 连续两条同一个人：间距应比换人时明显更紧。
		{ID: "b2", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "改完记得重启一下聊天开关。", TS: now.Add(-2*time.Minute - 50*time.Second), State: MsgStateReceive},
		{ID: "b3", ConvID: convID, From: "self-node", FromNick: "本机",
			Kind: MsgKindText, Text: "好的，我试一下", TS: now.Add(-2 * time.Minute), State: MsgStateSent,
			ReplyToID: "b1", ReplyToNick: "小林", ReplyToText: "这个报错我看了下，是端口被占用了，改成 38471 就行。"},
		{ID: "b4", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindDice, Text: "5", TS: now.Add(-90 * time.Second), State: MsgStateReceive},
		{ID: "b5", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindImage, TS: now.Add(-60 * time.Second), State: MsgStateReceive,
			File: &FileMeta{Name: "family.jpg", Size: 880 << 10, MIME: "image/jpeg", State: FileStateOffered, Burn: true, BurnSecs: 5}},
		{ID: "b6", ConvID: convID, From: "self-node", FromNick: "本机",
			Kind: MsgKindImage, TS: now.Add(-40 * time.Second), State: MsgStateSent,
			File: &FileMeta{Name: "secret.png", Size: 640 << 10, MIME: "image/png", State: FileStateDone, Burn: true, BurnSecs: 3, Burnt: true}},
		{ID: "b7", ConvID: convID, From: "self-node", FromNick: "本机",
			Kind: MsgKindImage, TS: now.Add(-20 * time.Second), State: MsgStateSent,
			File: &FileMeta{Name: "sent.png", Size: 4 << 10, MIME: "image/png", State: FileStateDone,
				LocalPath: sentPath, Burn: true, BurnSecs: 5}},
	}

	for _, dark := range []bool{false, true} {
		theme := kit.Build(kit.ThemeDeepSeek, dark)
		// 浅色那张先截「翻滚中」：无头会话的时钟按帧推进，只有每帧把起点重新钉在
		// 「开滚后 1260ms」才能保证截到的确实是翻滚到一半的三维姿态（非正面朝前）。
		// 这是纯截图手段，不改变产品里的动画逻辑（单测覆盖 diceRollPose）。
		rolling := !dark
		if dark {
			// 深色那张要求已定格：给一个远古起点，elapsed 早就超过 3 秒。
			feature.diceRoll["b4"] = -time.Hour
		}
		page := ui.NewPage(ui.PageConfig{
			View: func(c ui.C) {
				if rolling {
					feature.diceRoll["b4"] = c.Canvas().Now() - 1260*time.Millisecond
				}
				ui.Column(c).FillWidth().FillHeight().Pad(16).Background(c.Theme().Background).
					Children(func() {
						ui.List(c, &feature.msgList, len(feature.messages), func(row ui.ListRow) {
							feature.messageRow(row, feature.messages, nil)
						}).Grow(1).FillWidth()
					})
			},
			Theme: &theme,
		})
		width := 720
		cfg := ui.Configure(page, app.Config{Title: "bubbles", Width: width, Height: 1040})
		session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
		if err != nil {
			t.Fatalf("无头会话打开失败: %v", err)
		}
		if err := session.Wait(200 * time.Millisecond); err != nil {
			session.Close()
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := session.Frame(); err != nil {
				session.Close()
				t.Fatal(err)
			}
		}
		if rolling {
			shot(t, session, "lanchat-dice-rolling.png")
			// 关掉「钉住起点」，改为远古起点，截一张定格图确认显示真实点数。
			rolling = false
			feature.diceRoll["b4"] = -time.Hour
			for i := 0; i < 2; i++ {
				if err := session.Frame(); err != nil {
					session.Close()
					t.Fatal(err)
				}
			}
		}
		name := "lanchat-bubbles-light.png"
		if dark {
			name = "lanchat-bubbles-dark.png"
		}
		shot(t, session, name)
		session.Close()
	}
}

// 未知消息类型目检：旧版本收到未来新增类型时只显示升级提示，载荷不得出现。
func TestRenderUnsupportedBubble(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	convID := DirectConvID("self-node", "peer-node")
	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.activeConv = convID
	feature.messages = []Message{
		{ID: "u1", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "下一条是新版功能发来的消息：", TS: now.Add(-time.Minute), State: MsgStateReceive},
		{ID: "u2", ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: "poll", Text: "未来载荷-不应渲染", TS: now.Add(-30 * time.Second), State: MsgStateReceive},
		{ID: "u3", ConvID: convID, From: "self-node", FromNick: "本机",
			Kind: "future-kind", Text: "旧版本自己不可能发出这种类型", TS: now.Add(-10 * time.Second), State: MsgStateSent},
	}
	for _, dark := range []bool{false, true} {
		theme := kit.Build(kit.ThemeDeepSeek, dark)
		page := ui.NewPage(ui.PageConfig{
			View: func(c ui.C) {
				ui.Column(c).FillWidth().FillHeight().Pad(16).Background(c.Theme().Background).
					Children(func() {
						ui.List(c, &feature.msgList, len(feature.messages), func(row ui.ListRow) {
							feature.messageRow(row, feature.messages, nil)
						}).Grow(1).FillWidth()
					})
			},
			Theme: &theme,
		})
		cfg := ui.Configure(page, app.Config{Title: "unsupported", Width: 640, Height: 300})
		session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
		if err != nil {
			t.Fatalf("无头会话打开失败: %v", err)
		}
		if err := session.Wait(200 * time.Millisecond); err != nil {
			session.Close()
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := session.Frame(); err != nil {
				session.Close()
				t.Fatal(err)
			}
		}
		name := "lanchat-unsupported-light.png"
		if dark {
			name = "lanchat-unsupported-dark.png"
		}
		shot(t, session, name)
		session.Close()
	}
}
