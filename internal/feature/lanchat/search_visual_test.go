//go:build visual

// 聊天记录检索弹窗目检：密集单行结果、范围 chips、清除区两段确认。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderSearchDialog -v
package lanchat

import (
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

func TestRenderSearchDialog(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.activeConv = DirectConvID("self-node", "peer-node")
	// 测试没接库，openChatSearch 会因 chat == nil 早退：直接置弹窗状态。
	feature.searchConv = feature.activeConv
	feature.searchOpen = true
	// 不接库，直接灌结果：验证布局本身（行密度、单行省略、时间列、清除区）。
	feature.searchResults = []Message{
		{ID: "s1", ConvID: feature.activeConv, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "这个报错我看了下，是端口被占用了，改成 38471 就行，改完记得重启一下聊天开关。",
			TS: now.Add(-90 * time.Minute), State: MsgStateReceive},
		{ID: "s2", ConvID: feature.activeConv, From: "self-node", FromNick: "本机",
			Kind: MsgKindText, Text: "好的，我试一下", TS: now.Add(-80 * time.Minute), State: MsgStateSent},
		{ID: "s3", ConvID: feature.activeConv, From: "peer-node", FromNick: "小林",
			Kind: MsgKindFile, TS: now.Add(-70 * time.Minute), State: MsgStateReceive,
			File: &FileMeta{Name: "报表-Q4-final-最终版-真的最终版.xlsx", Size: 880 << 10, State: FileStateDone}},
		{ID: "s4", ConvID: feature.activeConv, From: "peer-node", FromNick: "小林",
			Kind: MsgKindImage, TS: now.Add(-60 * time.Minute), State: MsgStateReceive,
			File: &FileMeta{Name: "family.jpg", Size: 880 << 10, MIME: "image/jpeg", State: FileStateOffered}},
		{ID: "s5", ConvID: feature.activeConv, From: "peer-node", FromNick: "小林",
			Kind: MsgKindDice, Text: "5", TS: now.Add(-50 * time.Minute), State: MsgStateReceive},
		{ID: "s6", ConvID: feature.activeConv, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "去年的一条老消息，时间列应该带年份",
			TS: now.AddDate(-1, 0, 0), State: MsgStateReceive},
	}

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().FillHeight().Pad(16).Background(c.Theme().Background).
				Children(func() {})
			feature.searchDialog(c)
		},
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "search", Width: 760, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	defer session.Close()
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// 弹窗有入场动画：多推几帧让它画完再截。
	for i := 0; i < 20; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	shot(t, session, "lanchat-search-dialog.png")
}
