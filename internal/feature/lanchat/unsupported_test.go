package lanchat

import (
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 本版本认识的消息类型都要登记；没登记的（未来新增）一律走升级提示兜底。
func TestKnownMsgKind(t *testing.T) {
	for _, kind := range []string{
		MsgKindText, MsgKindFile, MsgKindImage, MsgKindDice, MsgKindSystem, MsgKindNote, MsgKindRevoked,
	} {
		if !knownMsgKind(kind) {
			t.Fatalf("%q 应被视为已知消息类型", kind)
		}
	}
	for _, kind := range []string{"", "poll", "video", "future-kind"} {
		if knownMsgKind(kind) {
			t.Fatalf("%q 不应被视为已知消息类型", kind)
		}
	}
}

// 未知类型的会话预览不能是空白，也不能把未来载荷当预览文案。
func TestPreviewTextUnsupported(t *testing.T) {
	msg := Message{Kind: "poll", Text: "未来载荷-不应出现在预览里"}
	preview := previewText(msg)
	if preview != previewUnsupported {
		t.Fatalf("未知类型预览 = %q，应为 %q", preview, previewUnsupported)
	}
	if strings.Contains(preview, msg.Text) {
		t.Fatalf("预览泄露了未知类型的载荷：%q", preview)
	}
	if strings.TrimSpace(previewUnsupported) == "" {
		t.Fatal("升级提示预览文案不能为空")
	}
}

// 未知类型气泡只显示升级提示，不渲染载荷文本。
func TestUnsupportedMessageBubble(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	must(err)
	f := New(Deps{I18n: i18n})
	f.ident = Identity{NodeID: "self"}
	f.activeConv = DirectConvID("self", "peer")
	f.messages = []Message{
		{ID: "u1", ConvID: f.activeConv, From: "peer", FromNick: "小林",
			Kind: "poll", Text: "未来载荷-不应渲染", TS: time.Now(), State: MsgStateReceive},
	}
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		Theme: &theme,
		View: func(c ui.C) {
			ui.List(c, &f.msgList, len(f.messages), func(row ui.ListRow) {
				f.messageRow(row, f.messages, nil)
			}).Fill()
		},
	})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 478, Height: 260}), nil, headless.Options{Strict: true})
	must(err)
	t.Cleanup(s.Close)
	must(s.Frame())
	want := i18n.T("lanchat.message.upgradeRequired")
	if want == "" || want == "lanchat.message.upgradeRequired" {
		t.Fatalf("缺少 i18n 文案 lanchat.message.upgradeRequired")
	}
	if !s.HasText(want) {
		t.Fatalf("未知类型气泡应显示升级提示 %q", want)
	}
	if s.HasText("未来载荷-不应渲染") {
		t.Fatal("未知类型气泡不应渲染载荷文本")
	}
}
