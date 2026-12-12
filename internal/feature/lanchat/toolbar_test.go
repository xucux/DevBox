package lanchat

import (
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// TestNarrowToolbarNoSpill 最小窗口宽度下工具栏 7 颗按钮不该把状态文字挤出布局。
func TestNarrowToolbarNoSpill(t *testing.T) {
	i18n := mustI18n(t)
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	feature := New(Deps{
		I18n: i18n, Paths: core.Paths{Root: root}, DB: db,
		Notes: fakeNotes{refs: []NoteRef{{Rel: "a.md", Title: "A"}}, body: map[string]string{"a.md": "x"}},
	})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node", MachineID: "machine"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.cfg.Signature = "🚀 写代码"
	feature.chat = NewChatStore(db, "self-node")
	conv := DirectConvID("self-node", "peer-node")
	if err := feature.chat.EnsureConversation(Conversation{ID: conv, Kind: ConvKindDirect, Title: "小林"}); err != nil {
		t.Fatal(err)
	}
	feature.activeConv = conv
	feature.reloadChat()

	theme := kit.Build(kit.ThemeMono, false)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	session, err := headless.Open(ui.Configure(page, app.Config{Width: 900, Height: 640}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头会话不可用: %v", err)
	}
	defer session.Close()
	for i := 0; i < 3; i++ {
		_ = session.Wait(120e6)
		if err := session.Frame(); err != nil {
			t.Fatalf("窄窗口绘制失败（可能溢出）: %v", err)
		}
	}
}
