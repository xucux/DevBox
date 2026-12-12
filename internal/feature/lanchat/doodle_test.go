package lanchat

import (
	"image"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// newTestChatFeature 是只带聊天库的最小 Feature（无网络、无窗口）。
func newTestChatFeature(t *testing.T, i18n *kit.I18n) (*Feature, *ChatStore) {
	t.Helper()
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
	feature.cfg.H5.Enabled = true
	feature.chat = NewChatStore(db, "self-node")
	feature.ensureDeviceConversation()
	return feature, feature.chat
}

func mustI18n(t *testing.T) *kit.I18n {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return i18n
}

// testFeature 是不带依赖的最小 Feature：纯逻辑（指针换算、队列、解析）够用了。
func testFeature() *Feature { return &Feature{} }

func TestDoodlePointerDrawsStroke(t *testing.T) {
	f := testFeature()
	f.doodleRect = gfx.Rect{X: 100, Y: 50, Width: 400, Height: 200}
	f.doodleColor = doodlePalette()[1]
	f.doodleWidth = 5

	down := f.doodlePointer(gfx.PointerEvent{Kind: gfx.PointerDown, Button: gfx.PointerButtonPrimary, X: 300, Y: 150})
	if !down.Handled {
		t.Fatal("按下应被画板处理")
	}
	if f.doodleActive == nil {
		t.Fatal("按下后应有一笔在画")
	}
	// 归一化：(300-100)/400 = 0.5，(150-50)/200 = 0.5
	first := f.doodleActive.Points[0]
	if first.X < 0.49 || first.X > 0.51 || first.Y < 0.49 || first.Y > 0.51 {
		t.Fatalf("首点归一化错误: %+v", first)
	}
	// 没按住（Captured=false）的移动不该续笔。
	f.doodlePointer(gfx.PointerEvent{Kind: gfx.PointerMove, X: 350, Y: 160})
	if len(f.doodleActive.Points) != 1 {
		t.Fatalf("未捕获的移动不该追加点: %d", len(f.doodleActive.Points))
	}
	f.doodlePointer(gfx.PointerEvent{Kind: gfx.PointerMove, Captured: true, X: 500, Y: 250})
	if len(f.doodleActive.Points) != 2 {
		t.Fatalf("按住拖动应追加点: %d", len(f.doodleActive.Points))
	}
	f.doodlePointer(gfx.PointerEvent{Kind: gfx.PointerUp, X: 500, Y: 250})
	if f.doodleActive != nil {
		t.Fatal("抬起后不该还有正在画的笔")
	}
	if len(f.doodleStrokes) != 1 {
		t.Fatalf("抬起后应收进一笔: %d", len(f.doodleStrokes))
	}
	// 画笔宽度按画板短边归一化：5 / min(400,200) = 0.025
	if got := f.doodleStrokes[0].Width; got < 0.024 || got > 0.026 {
		t.Fatalf("归一化线宽 = %v", got)
	}
}

func TestDoodlePointerClampsOutside(t *testing.T) {
	f := testFeature()
	f.doodleRect = gfx.Rect{X: 0, Y: 0, Width: 100, Height: 100}
	f.doodleWidth = 4
	f.doodlePointer(gfx.PointerEvent{Kind: gfx.PointerDown, Button: gfx.PointerButtonPrimary, X: 40, Y: 40})
	f.doodlePointer(gfx.PointerEvent{Kind: gfx.PointerMove, Captured: true, X: 400, Y: -50})
	last := f.doodleActive.Points[len(f.doodleActive.Points)-1]
	if last.X != 1 || last.Y != 0 {
		t.Fatalf("越界点应收口到边界: %+v", last)
	}
}

func TestRenderDoodleBlankIsWhitePaper(t *testing.T) {
	img := renderDoodle(nil, 32, 24)
	if img == nil {
		t.Fatal("空白画板也要出图")
	}
	if got := img.Bounds(); got.Dx() != 32 || got.Dy() != 24 {
		t.Fatalf("尺寸 = %v", got)
	}
	if !isWhite(img, 0, 0) || !isWhite(img, 31, 23) {
		t.Fatal("空白画板应为白底")
	}
}

func TestRenderDoodleDrawsInk(t *testing.T) {
	ink := gfx.RGB24(0xD93B2B)
	stroke := doodleStroke{
		Color:  ink,
		Width:  0.2,
		Points: []gfx.Point{{X: 0.2, Y: 0.5}, {X: 0.8, Y: 0.5}},
	}
	img := renderDoodle([]doodleStroke{stroke}, 100, 60)
	if img == nil {
		t.Fatal("应出图")
	}
	// 线段中点应是墨色（允许抗锯齿带来的偏差）。
	r, g, b, _ := img.At(50, 30).RGBA()
	if r>>8 > 0xF0 && g>>8 > 0xF0 && b>>8 > 0xF0 {
		t.Fatalf("线段中点仍是白纸: #%02X%02X%02X", r>>8, g>>8, b>>8)
	}
	if g>>8 > 0x80 || b>>8 > 0x80 {
		t.Fatalf("线段颜色应偏红: #%02X%02X%02X", r>>8, g>>8, b>>8)
	}
	// 远离线段的两角保持白底。
	if !isWhite(img, 2, 2) || !isWhite(img, 97, 57) {
		t.Fatal("线段之外应保持白底")
	}
}

func TestRenderDoodleSinglePointIsDisc(t *testing.T) {
	stroke := doodleStroke{
		Color:  gfx.RGB24(0x1F2328),
		Width:  0.25,
		Points: []gfx.Point{{X: 0.5, Y: 0.5}},
	}
	img := renderDoodle([]doodleStroke{stroke}, 40, 40)
	if isWhite(img, 20, 20) {
		t.Fatal("单点应画成一颗圆点")
	}
}

func TestDoodleExportSizeKeepsAspect(t *testing.T) {
	f := testFeature()
	f.doodleRect = gfx.Rect{Width: 300, Height: 150}
	width, height := f.doodleExportSize()
	if width < doodleMinExport || height <= 0 {
		t.Fatalf("导出尺寸过小: %dx%d", width, height)
	}
	if width*2 != height*4 { // 2:1 → width/height 仍是 2:1
		t.Fatalf("宽高比没保持: %dx%d", width, height)
	}
}

func isWhite(img *image.RGBA, x, y int) bool {
	r, g, b, a := img.At(x, y).RGBA()
	return r>>8 >= 0xFE && g>>8 >= 0xFE && b>>8 >= 0xFE && a>>8 >= 0xFE
}

func TestSendDoodleSavesImageMessage(t *testing.T) {
	i18n := mustI18n(t)
	feature, _ := newTestChatFeature(t, i18n)
	// 设备会话（文件传输助手）不过网络，发送链路能在本机闭环。
	feature.activeConv = feature.assistantConvID()
	feature.doodleRect = gfx.Rect{Width: 300, Height: 200}
	feature.doodleStrokes = []doodleStroke{{
		Color:  doodlePalette()[0],
		Width:  0.02,
		Points: []gfx.Point{{X: 0.2, Y: 0.3}, {X: 0.7, Y: 0.6}},
	}}

	feature.sendDoodle()
	// 编码与压缩在后台 goroutine 里做：轮询等它落库（最多 5 秒）。
	var messages []Message
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list, err := feature.chat.Messages(feature.activeConv, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) > 0 {
			messages = list
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(messages) != 1 {
		t.Fatalf("涂鸦应落成一条消息，实际 %d 条", len(messages))
	}
	msg := messages[0]
	if msg.Kind != MsgKindImage || msg.File == nil {
		t.Fatalf("涂鸦应作为图片消息发送: kind=%q file=%v", msg.Kind, msg.File)
	}
	if msg.File.Width <= 0 || msg.File.Height <= 0 {
		t.Fatalf("图片尺寸缺失: %+v", msg.File)
	}
	// 发完收笔：弹窗关闭、画板清空。
	if feature.doodleOpen || len(feature.doodleStrokes) != 0 {
		t.Fatal("发送后画板应清空并关闭弹窗")
	}
}
