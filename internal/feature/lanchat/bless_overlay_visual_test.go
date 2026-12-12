//go:build visual

// 祝福动画的落点目检：动画必须只画在消息列表里（不再整窗居中，也不压到左侧会话列表），
// 且由列表的 DrawOver 画出来——这一条正是 viva vet kept-context 修复的现场。
//
//	go test -tags visual -count=1 ./internal/feature/lanchat -run TestRenderBlessingOverlay -v
package lanchat

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderBlessingOverlay(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	db, err := corestore.Open(root + "/lanchat.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	feature := New(Deps{I18n: i18n, Paths: core.Paths{Root: root}, DB: db})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.chat = NewChatStore(db, "self-node")

	convID := DirectConvID("self-node", "peer-node")
	if err := feature.chat.EnsureConversation(Conversation{ID: convID, Kind: ConvKindDirect, Title: "小林"}); err != nil {
		t.Fatal(err)
	}
	if _, err := feature.chat.SaveMessage(Message{
		ID: "m1", ConvID: convID, From: "peer-node", FromNick: "小林", To: "self-node",
		Kind: MsgKindText, Text: "新年快乐 [庆祝]", TS: time.Now().Add(-time.Minute), State: MsgStateReceive,
	}, false); err != nil {
		t.Fatal(err)
	}
	feature.tab = tabChat
	feature.activeConv = convID
	feature.reloadChat()
	feature.msgList.ScrollToEnd()

	// pin 为真时每帧把动画钉在「已播一半」：无头会话的时钟按帧推进，
	// 不钉住就只能靠运气截到还在播的那一帧。
	pin := false
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		if canvas := c.Canvas(); canvas != nil && pin {
			feature.blessBursts = []blessBurst{{Name: "庆祝", Start: canvas.Now() - blessDuration/2}}
			feature.blessPending = nil
		}
		feature.View(c)
	}, Theme: &theme})
	width, height := 900, 620
	cfg := ui.Configure(page, app.Config{Title: "blessing", Width: width, Height: height})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	before, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}

	pin = true
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	after, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	shot(t, session, "lanchat-blessing-overlay.png")

	changed, box := pixelDiff(before, after)
	if changed == 0 {
		t.Fatal("动画没画出来：DrawOver 没有生效（或 emoji 位图缺失）")
	}
	// 会话列表占左侧 240：动画只要越过这条线，就说明它又整窗居中了。
	if box.Min.X < 240 {
		t.Fatalf("动画画到了左侧会话列表上：变化区域 %v", box)
	}
	// 消息列表 x 从 241 到 900，中心约 570；整窗居中是 450，一眼能分出。
	if mid := (box.Min.X + box.Max.X) / 2; mid < 520 || mid > 620 {
		t.Fatalf("动画没有以消息区居中：变化区域 %v 的中点 %d", box, mid)
	}
	// 动画是个图标（基准 34、最大 1.7 倍 + 光环），不该铺开成一片。
	if box.Dx() > 160 || box.Dy() > 160 {
		t.Fatalf("变化区域过大，不像一个图标 %v", box)
	}
}

// pixelDiff 返回两张图差异像素数与差异的外接矩形。
func pixelDiff(a, b image.Image) (int, image.Rectangle) {
	if a.Bounds() != b.Bounds() {
		panic("pixelDiff: 两张图尺寸不同")
	}
	count := 0
	box := image.Rectangle{}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			if samePixel(a.At(x, y), b.At(x, y)) {
				continue
			}
			count++
			box = box.Union(image.Rect(x, y, x+1, y+1))
		}
	}
	return count, box
}

func samePixel(a, b color.Color) bool {
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}
