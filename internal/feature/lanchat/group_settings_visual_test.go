//go:build visual

// 群设置弹窗目检：内容超高时上半部分滚动、解散区固定在弹窗底部可见。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderGroupSettings -v
package lanchat

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderGroupSettings(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"

	group := Group{
		ID:           "g1",
		Name:         "测试群",
		Owner:        "self-node",
		Members:      []string{"self-node", "peer-node", "third-node"},
		Announcement: "等等等等等等的公告，公告栏在群头部的红框位置。",
		Avatar:       avatarPresets[0].ID,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	// groupForConv 走库：Visual 测试也接一个真 store，群落库后弹窗才能取到。
	db, err := corestore.Open(filepath.Join(t.TempDir(), "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	feature.chat = NewChatStore(db, "self-node")
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	feature.groupDialogConv = GroupConvID(group.ID)
	feature.settingsOpen = true
	feature.groupDraftName = group.Name
	feature.groupDraftAnn = group.Announcement

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View: func(c ui.C) {
			ui.Column(c).FillWidth().FillHeight().Pad(16).Background(c.Theme().Background).
				Children(func() {})
			feature.groupSettingsDialog(c)
		},
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "group-settings", Width: 900, Height: 560})
	// 用窗口最小高度渲染：弹窗 560 高刚好顶满，内容必须靠滚动才放得下。
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 2})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	defer session.Close()
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	shot(t, session, "lanchat-group-settings.png")
}
