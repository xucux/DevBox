package lanchat

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
)

// fakeBotRunner 是 BotRunner 的替身：不联网，只记下被问了什么。
type fakeBotRunner struct {
	mu       sync.Mutex
	replies  []string
	takes    int
	dones    int
	errors   map[string]string
	lastMsgs []aiagent.ChatMessage
}

func (f *fakeBotRunner) Take(string, int, int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.takes++
	return true
}

func (f *fakeBotRunner) Done(string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dones++
}

func (f *fakeBotRunner) Generate(_ context.Context, req aiagent.BotGenerateRequest) (aiagent.BotGenerateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastMsgs = req.Messages
	if len(f.replies) == 0 {
		return aiagent.BotGenerateResult{Text: "", Rounds: 1}, nil
	}
	text := f.replies[0]
	f.replies = f.replies[1:]
	return aiagent.BotGenerateResult{Text: text, Rounds: 1}, nil
}

func (f *fakeBotRunner) RecordError(botID, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errors == nil {
		f.errors = map[string]string{}
	}
	if text == "" {
		delete(f.errors, botID)
		return
	}
	f.errors[botID] = text
}

func (f *fakeBotRunner) snapshot() (takes, dones int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.takes, f.dones
}

// serializedPost 给无头测试模拟「窗口线程」：后台 goroutine 只投递回调，
// 由测试 goroutine 在 drain 时串行执行，避免 botPending 等界面状态被并发读写。
// 用 deps.Post 内联执行会让回调跑在生成 goroutine 上，-race 直接报数据竞争。
type serializedPost struct {
	q    chan func()
	done chan struct{}
}

func newSerializedPost(t *testing.T) *serializedPost {
	t.Helper()
	h := &serializedPost{q: make(chan func(), 256), done: make(chan struct{})}
	t.Cleanup(func() { close(h.done) })
	return h
}

func (h *serializedPost) post(fn func()) bool {
	select {
	case h.q <- fn:
		return true
	case <-h.done:
		return false
	}
}

// drain 把已投递的回调全部执行完（在调用者 goroutine 上），返回执行条数。
func (h *serializedPost) drain() (n int) {
	for {
		select {
		case fn := <-h.q:
			fn()
			n++
		default:
			return n
		}
	}
}

// botE2EFeature 造一个「群里已邀请机器人 + 有 BotRunner」的 feature。
//
// 不用 newGroupTestFeature：它为了避开并发问题把 Post 全部丢弃，
// 而机器人回复正是在 Post 回调里发出的（会永远等不到）。这里也不起引擎：
// 回复只需要落库，sendBotMessage 对 nil 引擎是安全的。
func botE2EFeature(t *testing.T, runner BotRunner, bot core.AIBot) *Feature {
	t.Helper()
	sp := newSerializedPost(t)
	botPosts.Store(t, sp)
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	db, err := corestore.Open(filepath.Join(t.TempDir(), "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	feature := New(Deps{
		I18n:      i18n,
		Bots:      func() []core.AIBot { return []core.AIBot{bot} },
		BotRunner: runner,
		Post:      sp.post,
	})
	feature.loaded = true
	feature.ident = Identity{NodeID: "self-node"}
	feature.cfg = DefaultConfig()
	feature.cfg.Nickname = "本机"
	feature.chat = NewChatStore(db, "self-node")

	owner := feature.ident.NodeID
	group := normalizeGroup(Group{
		ID: "g1", Name: "项目群", Owner: owner, Members: []string{owner, "peer-a"},
	})
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	// 机器人进群（走真实的 op，权限校验一起过）。Owner 必须填发起人，
	// 否则 HandleGroupOp 会按「不是自己创建的」直接拒绝。
	invited := feature.HandleGroupOp(groupOpMsg{Op: GroupOpInviteBot, Actor: owner,
		Group: Group{ID: "g1", Bots: []BotRef{{ID: bot.ID, Name: bot.Name, Avatar: bot.Avatar, Owner: owner}}}})
	if invited.ID == "" || !invited.HasBot(bot.ID) {
		t.Fatalf("机器人进群失败: %+v", invited.Bots)
	}
	feature.activeConv = GroupConvID("g1")
	feature.groupDialogConv = GroupConvID("g1")
	return feature
}

// 端到端：@ 机器人 → 触发 → 生成 → 落库一条带 Bot 标记的回复。
//
// 这条用例把「触发、限频占位、生成、发送、Bot 元信息」串起来验证，
// 任何一环漏了都会表现成「@ 了它但不说话」。
func TestBotRepliesWhenMentioned(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"是端口被占用了"}}
	bot := triggerBot(core.BotTriggerMention)
	feature := botE2EFeature(t, runner, bot)

	msg := botMsg("@小盒 帮我看下")
	msg.Mentions = []string{bot.ID}
	feature.maybeReplyAsBots(msg)

	// 生成在 goroutine 里，Post 在测试下同步执行（deps.Post 为 nil），但要等它跑完。
	waitForBots(t, func() bool {
		messages, err := feature.chat.Messages(GroupConvID("g1"), 50)
		if err != nil {
			return false
		}
		for _, m := range messages {
			if m.Bot != nil && m.Bot.ID == bot.ID {
				return true
			}
		}
		return false
	})

	messages, err := feature.chat.Messages(GroupConvID("g1"), 50)
	if err != nil {
		t.Fatal(err)
	}
	var reply *Message
	for i := range messages {
		if messages[i].Bot != nil {
			reply = &messages[i]
		}
	}
	if reply == nil {
		t.Fatal("应落库一条机器人回复")
	}
	if reply.Text != "是端口被占用了" {
		t.Fatalf("回复正文 = %q", reply.Text)
	}
	if reply.From != feature.ident.NodeID {
		t.Fatalf("From 应是主人节点，实际 %q", reply.From)
	}
	if reply.FromNick != bot.Name {
		t.Fatalf("FromNick 应是机器人名（旧客户端降级显示），实际 %q", reply.FromNick)
	}
	// 限频占位与释放必须成对，否则这个机器人以后永远不说话。
	takes, dones := runner.snapshot()
	if takes != 1 || dones != 1 {
		t.Fatalf("限频占位/释放不配对: take=%d done=%d", takes, dones)
	}
}

// 主人自己在群里 @ 机器人也要回：群里只有主人一个人时，这是机器人唯一的入口。
//
// 回归背景：主人发的消息原先被「主人说话不触发」一刀切挡掉，表现为
// 「群里 @ 它没反应，试聊面板却一切正常」（fixdoc/2026-12-14）。
func TestBotRepliesWhenMasterMentions(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"我在"}}
	bot := triggerBot(core.BotTriggerMention)
	feature := botE2EFeature(t, runner, bot)

	msg := botMsg("@小盒 在吗")
	msg.From = feature.ident.NodeID
	msg.Mentions = []string{bot.ID}
	feature.maybeReplyAsBots(msg)

	waitForBots(t, func() bool {
		messages, err := feature.chat.Messages(GroupConvID("g1"), 50)
		if err != nil {
			return false
		}
		for _, m := range messages {
			if m.Bot != nil && m.Bot.ID == bot.ID {
				return true
			}
		}
		return false
	})
}

// 主人自己的普通闲聊在「每条消息都回」下同样触发（三种入口对主人不豁免）。
func TestBotRepliesToMasterChatter(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"好的"}}
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)

	msg := botMsg("随便记一句")
	msg.From = feature.ident.NodeID
	feature.maybeReplyAsBots(msg)

	waitForBots(t, func() bool {
		messages, err := feature.chat.Messages(GroupConvID("g1"), 50)
		if err != nil {
			return false
		}
		for _, m := range messages {
			if m.Bot != nil && m.Bot.ID == bot.ID {
				return true
			}
		}
		return false
	})
}

// 主人提到关键词同样触发（keyword 入口）。
func TestBotRepliesToMasterKeyword(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"看日志"}}
	bot := triggerBot(core.BotTriggerKeyword)
	feature := botE2EFeature(t, runner, bot)

	msg := botMsg("我这边报错了")
	msg.From = feature.ident.NodeID
	feature.maybeReplyAsBots(msg)

	waitForBots(t, func() bool {
		messages, err := feature.chat.Messages(GroupConvID("g1"), 50)
		if err != nil {
			return false
		}
		for _, m := range messages {
			if m.Bot != nil && m.Bot.ID == bot.ID {
				return true
			}
		}
		return false
	})
}

// H5（手机代发）的群消息同样要触发：主人在手机上 @ 机器人是一个意思。
//
// h5SendText 的群聊分支要求 engine 非空，这里给一个**未 Start** 的引擎：
// sendTo / leaderConnLocked 在没有任何连接时安静失败，正好是
// 「不联网也能走完落库 → mentionsFor → 触发判定」的最小环境。
func TestBotRepliesWhenH5Mentions(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"收到"}}
	bot := triggerBot(core.BotTriggerMention)
	feature := botE2EFeature(t, runner, bot)
	feature.setEngine(NewEngine(EngineDeps{Identity: feature.ident, Config: feature.cfg, Handler: feature}))

	session := &h5Session{Name: "测试手机", MobileID: "mobile-1"}
	if err := feature.h5SendText(session, GroupConvID("g1"), "@小盒 在吗"); err != nil {
		t.Fatalf("手机代发失败: %v", err)
	}

	// 手机手打的「@昵称」必须被反查成结构化 Mentions，机器人靠它精确命中。
	messages, err := feature.chat.Messages(GroupConvID("g1"), 50)
	if err != nil {
		t.Fatal(err)
	}
	var sent *Message
	for i := range messages {
		if messages[i].From == feature.ident.NodeID && messages[i].Bot == nil {
			sent = &messages[i]
		}
	}
	if sent == nil {
		t.Fatal("手机代发的消息应落库")
	}
	if len(sent.Mentions) != 1 || sent.Mentions[0] != bot.ID {
		t.Fatalf("手机手打的 @ 应反查成结构化 Mentions，实际 %v", sent.Mentions)
	}

	waitForBots(t, func() bool {
		ms, err := feature.chat.Messages(GroupConvID("g1"), 50)
		if err != nil {
			return false
		}
		for _, m := range ms {
			if m.Bot != nil && m.Bot.ID == bot.ID {
				return true
			}
		}
		return false
	})
}

// 手机上的普通消息同样按判定走：「每条消息都回」时也要触发。
func TestBotRepliesToH5Chatter(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"好的"}}
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)
	feature.setEngine(NewEngine(EngineDeps{Identity: feature.ident, Config: feature.cfg, Handler: feature}))

	session := &h5Session{Name: "测试手机", MobileID: "mobile-1"}
	if err := feature.h5SendText(session, GroupConvID("g1"), "随便记一句"); err != nil {
		t.Fatalf("手机代发失败: %v", err)
	}

	waitForBots(t, func() bool {
		ms, err := feature.chat.Messages(GroupConvID("g1"), 50)
		if err != nil {
			return false
		}
		for _, m := range ms {
			if m.Bot != nil && m.Bot.ID == bot.ID {
				return true
			}
		}
		return false
	})
}

// 机器人自己发的消息不能再次触发（防环）：否则会无限自问自答。
func TestBotDoesNotReplyToItself(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"不该出现"}}
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)

	msg := botMsg("我是机器人说的话")
	msg.Bot = &BotMeta{ID: bot.ID, Name: bot.Name, Owner: feature.ident.NodeID}
	feature.maybeReplyAsBots(msg)

	time.Sleep(50 * time.Millisecond)
	if takes, _ := runner.snapshot(); takes != 0 {
		t.Fatalf("机器人自己的消息不该触发生成，实际 take=%d", takes)
	}
}

// 群级覆盖优先：本群改成「只被 @」后，说关键词不该回。
func TestBotRespectsGroupOverride(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"不该出现"}}
	bot := triggerBot(core.BotTriggerKeyword)
	feature := botE2EFeature(t, runner, bot)

	// 把本群规则覆盖成「只被 @」。
	feature.setBotTriggers(bot.ID, []string{core.BotTriggerMention})

	feature.maybeReplyAsBots(botMsg("这里报错了"))
	time.Sleep(50 * time.Millisecond)
	if takes, _ := runner.snapshot(); takes != 0 {
		t.Fatalf("覆盖为只被 @ 后关键词不该触发，实际 take=%d", takes)
	}
}

// 别人创建的机器人由别人跑，本机不代劳。
func TestBotSkipsOthersBots(t *testing.T) {
	runner := &fakeBotRunner{replies: []string{"不该出现"}}
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)

	// 把群资料里的机器人主人改成别人。
	group, ok := feature.groupForConv(GroupConvID("g1"))
	if !ok {
		t.Fatal("群资料应已存在")
	}
	group.Bots[0].Owner = "nodeB"
	if err := feature.chat.SaveGroup(group); err != nil {
		t.Fatal(err)
	}

	feature.maybeReplyAsBots(botMsg("随便聊聊"))
	time.Sleep(50 * time.Millisecond)
	if takes, _ := runner.snapshot(); takes != 0 {
		t.Fatalf("别人的机器人不该由本机运行，实际 take=%d", takes)
	}
}

// 生成失败不发群消息，但要把原因记进运行时（界面显示「为什么它不说话」）。
func TestBotGenerateFailureRecorded(t *testing.T) {
	runner := &failingRunner{}
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)

	feature.maybeReplyAsBots(botMsg("随便聊聊"))
	waitForBots(t, func() bool {
		runner.mu.Lock()
		defer runner.mu.Unlock()
		return runner.errs[bot.ID] != ""
	})

	messages, _ := feature.chat.Messages(GroupConvID("g1"), 50)
	for _, m := range messages {
		if m.Bot != nil {
			t.Fatal("生成失败时不该往群里发消息")
		}
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if !strings.Contains(runner.errs[bot.ID], "密钥") {
		t.Fatalf("应记录失败原因，实际 %q", runner.errs[bot.ID])
	}
}

// failingRunner 模拟「生成直接报错」。
type failingRunner struct {
	mu   sync.Mutex
	errs map[string]string
}

func (f *failingRunner) Take(string, int, int) bool { return true }
func (f *failingRunner) Done(string)                {}
func (f *failingRunner) Generate(context.Context, aiagent.BotGenerateRequest) (aiagent.BotGenerateResult, error) {
	return aiagent.BotGenerateResult{}, errNoKeyForTest{}
}

func (f *failingRunner) RecordError(botID, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errs == nil {
		f.errs = map[string]string{}
	}
	if text == "" {
		delete(f.errs, botID)
		return
	}
	f.errs[botID] = text
}

type errNoKeyForTest struct{}

func (errNoKeyForTest) Error() string { return "供应商没有配置密钥" }

// botPosts 按测试登记序列化 Post 队列，供 waitForBots 在检查条件前先跑完回调。
var botPosts sync.Map // map[*testing.T]*serializedPost

// waitForBots 等一个异步条件成立；超时则失败。
//
// 每轮先 drain 已投递的回调（模拟窗口线程处理消息），再判断条件；
// 这样回调里的落库/占位写入与断言在同一 goroutine，-race 干净且结果确定。
func waitForBots(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sp, ok := botPosts.Load(t); ok {
			sp.(*serializedPost).drain()
		}
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待机器人回复超时")
}
