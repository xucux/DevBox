package lanchat

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// openChatPage 起一个只含一条会话的无头窗口，用来验消息区上的交互（链接、文本选择）。
func openChatPage(t *testing.T, texts ...string) (*Feature, *headless.Session) {
	t.Helper()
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

	convID := DirectConvID("self-node", "peer-node")
	now := time.Now()
	for i, text := range texts {
		msg := Message{
			ID: "m" + string(rune('a'+i)), ConvID: convID, From: "peer-node", FromNick: "小林",
			To: "self-node", Kind: MsgKindText, Text: text,
			TS: now.Add(time.Duration(i-len(texts)) * time.Minute), State: MsgStateReceive,
		}
		if _, err := feature.chat.SaveMessage(msg, true); err != nil {
			t.Fatal(err)
		}
	}
	feature.activeConv = convID
	feature.tab = tabChat
	feature.reloadChat()
	feature.msgList.ScrollToEnd()

	theme := kit.Build(kit.ThemeDeepSeek, false)
	// EditMenu 与 app/boot.go 里的 editMenuLabels 一致：不配就是框架的英文默认词。
	page := ui.NewPage(ui.PageConfig{
		View:  feature.View,
		Theme: &theme,
		EditMenu: &ui.EditMenuLabels{
			Cut: "剪切", Copy: "复制", Paste: "粘贴", SelectAll: "全选",
		},
	})
	cfg := ui.Configure(page, app.Config{Title: "lanchat-select", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头会话不可用: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// 列表行高依赖上一帧的测量，多画两帧让布局落定。
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	return feature, session
}

func TestChatTextSelectionCollectsMessages(t *testing.T) {
	feature, session := openChatPage(t, "第一行文字", "第二行 https://vivaui.dev/x")
	if !session.HasText("第一行文字") {
		t.Skip("无头渲染没有产出文字，选择区无从验证")
	}
	// 每个气泡一个选择区：全选后应能拿到该条消息的正文。
	second := feature.selectArea("mb")
	second.SelectAll()
	got := second.Text()
	if got == "" {
		t.Fatal("气泡里没有可选文本：TextSelectionArea 没有包住正文")
	}
	// 链接是可点击控件，按框架约定不参与选择区（否则一次点击既选中又跳转）。
	// 想单拿链接，用链接确认框里的「复制链接」或消息菜单的「复制」。
	if !contains(got, "第二行") {
		t.Fatalf("全选内容 = %q", got)
	}
	// 重绘后选区仍在（状态在 model 里，不随帧丢失）。
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !second.Has() {
		t.Fatal("重绘后选区丢了")
	}
	// 第一条消息是独立的选择区：两条消息的选区互不干扰。
	first := feature.selectArea("ma")
	first.SelectAll()
	if first.Text() == second.Text() {
		t.Fatalf("两条消息的选区串了：%q", first.Text())
	}
}

func TestChatLinkClickAsksBeforeOpening(t *testing.T) {
	feature, session := openChatPage(t, "文档在 https://vivaui.dev/x 这里")
	if !session.HasText("文档在") {
		t.Skip("无头渲染没有产出文字，链接点击无从验证")
	}
	label := feature.deps.I18n.Tf("lanchat.link.hint", "url", "https://vivaui.dev/x")
	if err := session.ClickLabel(label); err != nil {
		t.Fatalf("点击链接: %v", err)
	}
	if !feature.linkOpen {
		t.Fatal("点链接应先弹确认框，而不是直接开浏览器")
	}
	if feature.linkURL != "https://vivaui.dev/x" {
		t.Fatalf("确认框里的 URL = %q", feature.linkURL)
	}
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || strings.Contains(haystack, needle)
}

// openGroupChatPage 起一个群聊页面：一条他人的消息，用来验「点头像开私聊」。
func openGroupChatPage(t *testing.T) (*Feature, *headless.Session) {
	t.Helper()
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

	group := Group{ID: "g1", Name: "临时群", Owner: "self-node", Members: []string{"self-node", "peer-node"}}
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	convID := GroupConvID("g1")
	msg := Message{
		ID: "gm1", ConvID: convID, From: "peer-node", FromNick: "小林",
		Kind: MsgKindText, Text: "群里说一句", TS: time.Now(), State: MsgStateReceive,
	}
	if _, err := feature.chat.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}
	feature.activeConv = convID
	feature.tab = tabChat
	feature.reloadChat()
	feature.msgList.ScrollToEnd()

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat-group", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头会话不可用: %v", err)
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
	return feature, session
}

func TestGroupAvatarOpensDirectChat(t *testing.T) {
	feature, session := openGroupChatPage(t)
	label := feature.deps.I18n.Tf("lanchat.chat.directTo", "name", "小林")
	if err := session.ClickLabel(label); err != nil {
		t.Skipf("找不到头像热点: %v", err)
	}
	want := DirectConvID("self-node", "peer-node")
	if feature.activeConv != want {
		t.Fatalf("点头像后 activeConv = %q，想要 %q", feature.activeConv, want)
	}
}

func TestBlessAnimationRunsAfterQueue(t *testing.T) {
	feature, session := openChatPage(t, "恭喜 [庆祝] 发财")
	feature.pushBlessings("[庆祝]")
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if len(feature.blessBursts) == 0 {
		t.Fatal("祝福动画没有起播")
	}
	// 动画在播时每帧都请求重绘：再画两帧不该 panic，也不该把动画清空。
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if len(feature.blessBursts) == 0 {
		t.Fatal("动画应在 900ms 内持续")
	}
}

func TestChatSelectionMenuIsLocalized(t *testing.T) {
	feature, session := openChatPage(t, "右键菜单文字")
	if !session.HasText("右键菜单文字") {
		t.Skip("无头渲染没有产出文字，右键菜单无从验证")
	}
	// Locate 只认控件；正文是纯文本，坐标要从绘制快照里取。
	// 同一条文字会在会话列表的摘要里再出现一次：取最靠右的那份（气泡在右侧）。
	var target gfx.Text
	found := false
	for _, text := range session.Snapshot().Texts {
		if text.Value != "右键菜单文字" {
			continue
		}
		if !found || text.Bounds.X > target.Bounds.X {
			target, found = text, true
		}
	}
	if !found {
		t.Skip("快照里找不到正文，右键菜单无从验证")
	}
	if err := session.RightClick(target.Bounds.X+target.Bounds.Width/2, target.Bounds.Y+target.Bounds.Height/2); err != nil {
		t.Fatalf("右键正文: %v", err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	// 词表由 ui.PageConfig.EditMenu 提供（app/boot.go 的 editMenuLabels）；
	// 不配就是框架的英文默认词 Copy / Select All。
	for _, label := range []string{"复制", "全选"} {
		if !session.HasText(label) {
			t.Fatalf("右键菜单里没有「%s」：文案没走 i18n", label)
		}
	}
	_ = feature
}

// TestNoteBubbleOpensFullView 点气泡里的「查看全文」应打开全文弹窗。
func TestNoteBubbleOpensFullView(t *testing.T) {
	feature, session := openChatPage(t, "占位消息")
	msg := Message{
		ID: "note-1", ConvID: feature.activeConv, From: "peer-node", FromNick: "小林",
		Kind: MsgKindNote, Text: "周会",
		Note: &NoteMeta{Title: "周会", Body: "# 周会\n\n- 讨论登录改造\n"},
		TS:   time.Now(), State: MsgStateReceive,
	}
	if _, err := feature.chat.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}
	feature.reloadChat()
	for i := 0; i < 3; i++ {
		_ = session.Wait(120 * time.Millisecond)
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	label := feature.deps.I18n.T("lanchat.note.view")
	if err := session.ClickLabel(label); err != nil {
		t.Fatalf("点不到「%s」: %v", label, err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !feature.note.viewOpen || feature.note.viewID != "note-1" {
		t.Fatalf("全文弹窗没打开: open=%v id=%q", feature.note.viewOpen, feature.note.viewID)
	}
}

// groupAvatarPage 起一个群聊页：对方连发多条消息（列表虚拟化只声明可见几行），
// 每行头像都是「点击开私聊」热点。hiddenDirect 为真时先把同一位好友的直聊会话
// 标成已删除（隐藏），用来验证从头像重新进入时能恢复。
func groupAvatarPage(t *testing.T, hiddenDirect bool) (*Feature, *headless.Session) {
	t.Helper()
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

	directID := DirectConvID("self-node", "peer-node")
	if hiddenDirect {
		if err := feature.chat.EnsureConversation(Conversation{ID: directID, Kind: ConvKindDirect, Title: "小林"}); err != nil {
			t.Fatal(err)
		}
		if _, err := feature.chat.SaveMessage(Message{
			ID: "dm1", ConvID: directID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: "私聊旧消息", TS: time.Now().Add(-time.Hour), State: MsgStateReceive,
		}, true); err != nil {
			t.Fatal(err)
		}
		if err := feature.chat.HideConversation(directID); err != nil {
			t.Fatal(err)
		}
	}

	group := Group{ID: "g1", Name: "临时群", Owner: "self-node", Members: []string{"self-node", "peer-node"}}
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	convID := GroupConvID("g1")
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 20; i++ {
		if _, err := feature.chat.SaveMessage(Message{
			ID: fmt.Sprintf("gm%d", i), ConvID: convID, From: "peer-node", FromNick: "小林",
			Kind: MsgKindText, Text: fmt.Sprintf("群里说一句 %d", i),
			TS: base.Add(time.Duration(i) * time.Minute), State: MsgStateReceive,
		}, true); err != nil {
			t.Fatal(err)
		}
	}
	feature.activeConv = convID
	feature.tab = tabChat
	feature.reloadChat()
	feature.msgList.ScrollToEnd()

	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "lanchat-group-avatar", Width: 1120, Height: 720})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头会话不可用: %v", err)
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
	return feature, session
}

// clickTopAvatar 点击屏幕内最靠上的一个头像热点（它后面还有若干行同遍声明）。
func clickTopAvatar(t *testing.T, feature *Feature, session *headless.Session) {
	t.Helper()
	label := feature.deps.I18n.Tf("lanchat.chat.directTo", "name", "小林")
	var (
		found      bool
		bestX      float32
		bestY      float32
		avatarHits int
	)
	for _, hit := range session.Snapshot().Hits {
		if hit.Role != gfx.RoleButton || hit.Label != label {
			continue
		}
		avatarHits++
		cx, cy := hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2
		if !found || cy < bestY {
			bestX, bestY, found = cx, cy, true
		}
	}
	if !found || avatarHits < 3 {
		t.Skipf("可见头像热点不足（找到 %d 个），无从验证同遍多行声明", avatarHits)
	}
	if err := session.Click(bestX, bestY); err != nil {
		t.Fatal(err)
	}
	// 点击在下一帧开头切换会话。
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
}

// TestGroupAvatarClickManyRowsOpensDirect 复现并回归「群聊点头像闪退」：
// 修复前点击屏幕内非末行的头像会在同一遍列表声明里 reloadChat 换掉 f.messages，
// 后续行按旧下标取 pending 越界 panic。这里群里有 20 条消息，点击最上面的头像，
// 应正常进入与好友的私聊。
func TestGroupAvatarClickManyRowsOpensDirect(t *testing.T) {
	feature, session := groupAvatarPage(t, false)
	clickTopAvatar(t, feature, session)
	want := DirectConvID("self-node", "peer-node")
	if feature.activeConv != want {
		t.Fatalf("点头像后 activeConv = %q，想要 %q", feature.activeConv, want)
	}
}

// TestGroupAvatarClickReopensHiddenDirect 验证「会话已删除」的好友也能从头像进入：
// 直聊会话隐藏后点头像应恢复可见并重新出现在最近会话列表。
func TestGroupAvatarClickReopensHiddenDirect(t *testing.T) {
	feature, session := groupAvatarPage(t, true)
	clickTopAvatar(t, feature, session)
	want := DirectConvID("self-node", "peer-node")
	if feature.activeConv != want {
		t.Fatalf("点头像后 activeConv = %q，想要 %q", feature.activeConv, want)
	}
	found := false
	for _, conv := range feature.conversations {
		if conv.ID == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("重新进入后隐藏的直聊会话没有回到最近会话列表")
	}
}

// 点「打开浏览器」后，OpenURL 应在后台线程被调用，不能卡在窗口线程同步跑。
func TestChatLinkOpenBrowserRunsAsync(t *testing.T) {
	feature, session := openChatPage(t, "文档在 https://vivaui.dev/x 这里")
	if !session.HasText("文档在") {
		t.Skip("无头渲染没有产出文字，链接点击无从验证")
	}
	linkLabel := feature.deps.I18n.Tf("lanchat.link.hint", "url", "https://vivaui.dev/x")
	if err := session.ClickLabel(linkLabel); err != nil {
		t.Fatalf("点击链接: %v", err)
	}
	if !feature.linkOpen {
		t.Fatal("点链接应先弹确认框")
	}

	prev := openExternalURL
	t.Cleanup(func() { openExternalURL = prev })
	opened := make(chan string, 1)
	openExternalURL = func(target string) error {
		opened <- target
		return nil
	}
	if err := session.ClickLabel(feature.deps.I18n.T("lanchat.link.open")); err != nil {
		t.Fatalf("点击打开浏览器: %v", err)
	}
	select {
	case got := <-opened:
		if got != "https://vivaui.dev/x" {
			t.Fatalf("打开地址 = %q，want https://vivaui.dev/x", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("点击打开浏览器后没有调用 OpenURL")
	}
	if feature.linkOpen {
		t.Fatal("点击后确认框应关闭")
	}
}
