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

func TestMessageTimeLabel(t *testing.T) {
	midnight := time.Date(2026, time.December, 13, 0, 0, 0, 0, time.Local)
	now := midnight.Add(12 * time.Hour)
	yesterday := midnight.Add(-time.Minute)
	var zero time.Time
	for _, tc := range []struct {
		previous, current time.Time
		want              string
	}{
		{zero, zero, ""},
		{zero, now, "12:00"},
		{midnight, midnight.Add(5*time.Minute - time.Second), ""},
		{midnight, midnight.Add(5 * time.Minute), "00:05"},
		{yesterday, midnight, "00:00"},
		{zero, yesterday, "12-12  23:59"},
		{zero, midnight.AddDate(-1, 0, 0), "2025-12-13  00:00"},
	} {
		if got := messageTimeLabel(tc.previous, tc.current, now); got != tc.want {
			t.Errorf("messageTimeLabel(%v, %v) = %q, want %q", tc.previous, tc.current, got, tc.want)
		}
	}
}

// 只渲染消息列表，避免会话标题中的昵称干扰对气泡的判断。
func TestMessageBubbleLayout(t *testing.T) {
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
	f.messages = []Message{{
		ID: "msg", ConvID: f.activeConv, From: "peer", FromNick: "小林",
		Kind: MsgKindText, Text: strings.Repeat("A long message. ", 12),
	}}
	const width = 478
	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		Theme: &theme,
		View: func(c ui.C) {
			ui.List(c, &f.msgList, len(f.messages), func(row ui.ListRow) {
				f.messageRow(row, f.messages, nil)
			}).Fill()
		},
	})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: 420}), nil, headless.Options{Strict: true})
	must(err)
	t.Cleanup(s.Close)
	must(s.Frame())
	if s.HasText("小林") {
		t.Fatal("私聊气泡不应重复显示昵称")
	}
	more := i18n.T("lanchat.message.more")
	if hit, ok := s.Hit(more); !ok || hit.Bounds.X < 0 || hit.Bounds.X+hit.Bounds.Width > width {
		t.Fatalf("窄窗长消息的操作按钮不在可见范围内：%v", hit.Bounds)
	}
	must(s.ClickLabel(more))
	if !f.menuOpen || f.menuMsgID != "msg" {
		t.Fatal("消息操作按钮未打开对应的菜单")
	}
	f.activeConv = GroupConvID("group")
	f.messages[0].ConvID = f.activeConv
	must(s.Frame())
	if !s.HasText("小林") {
		t.Fatal("群聊气泡应保留对方昵称")
	}
}
