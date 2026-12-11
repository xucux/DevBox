//go:build visual

// @ 提及的目检：群聊里「@我 / @所有人」两种高亮，以及输入框候选浮层。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderMentions -v
package lanchat

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderMentions(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	feature := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node", MachineID: "machine"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.chat = NewChatStore(db, "self-node")

	const groupID = "g1"
	if err := feature.chat.SaveGroup(Group{
		ID: groupID, Name: "项目群", Owner: "self-node",
		Members: []string{"self-node", "peer-a", "peer-b"},
	}); err != nil {
		t.Fatal(err)
	}
	convID := GroupConvID(groupID)
	now := time.Now()
	seed := []Message{
		{ID: "g1m1", ConvID: convID, From: "peer-a", FromNick: "小林",
			Kind: MsgKindText, Text: "@本机 这个报错你那边能复现吗", TS: now.Add(-3 * time.Minute), State: MsgStateReceive,
			Mentions: []string{"self-node"}},
		{ID: "g1m2", ConvID: convID, From: "self-node", FromNick: "本机",
			Kind: MsgKindText, Text: "能，@所有人 下午三点一起看下", TS: now.Add(-2 * time.Minute), State: MsgStateSent,
			MentionAll: true},
		{ID: "g1m3", ConvID: convID, From: "peer-b", FromNick: "阿豪",
			Kind: MsgKindText, Text: "收到 @小林 我带上日志", TS: now.Add(-time.Minute), State: MsgStateReceive,
			Mentions: []string{"peer-a"}},
	}
	for i, msg := range seed {
		if _, err := feature.chat.SaveMessage(msg, i != 1); err != nil {
			t.Fatal(err)
		}
	}
	feature.activeConv = convID
	feature.tab = tabChat
	feature.reloadChat()
	feature.msgList.ScrollToEnd()
	// 光标停在「@」后面：下一帧候选浮层就会开。
	feature.setInputText("@")
	if ed := feature.input.GetEditor(); ed != nil {
		ed.MoveTo(1, false)
	}

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat-mention", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头渲染器不可用: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}

	if !session.HasText("@本机") {
		t.Error("气泡里没有渲染出 @本机")
	}
	if !session.HasText("@所有人") {
		t.Error("气泡里没有渲染出 @所有人")
	}
	if !session.HasText("提醒群里所有人") {
		t.Error("输入 @ 后没有弹出候选浮层")
	}
	shot(t, session, "lanchat-mention.png")

	// 点候选：输入框里那段「@」要被替换成「@所有人 」，光标落在空格后。
	if err := session.ClickLabel("@所有人"); err != nil {
		t.Fatalf("点击候选: %v", err)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if got := feature.inputText(); got != "@所有人 " {
		t.Fatalf("输入框 = %q, want %q", got, "@所有人 ")
	}
	if runeCaret := feature.input.GetEditor().Caret(); runeCaret != len([]rune("@所有人 ")) {
		t.Fatalf("光标 = %d, want %d", runeCaret, len([]rune("@所有人 ")))
	}
	// @所有人 不记节点：面板记录只用于具体成员。
	if _, ok := feature.mentionPicked["所有人"]; ok {
		t.Error("@所有人 不该记录节点 ID")
	}
	shot(t, session, "lanchat-mention-picked.png")

}
