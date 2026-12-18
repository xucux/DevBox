package lanchat

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
)

// gatingRunner 让 Generate 挂起直到测试放行：用来观察「思考中」占位的中间态。
type gatingRunner struct {
	fakeBotRunner
	release chan struct{}
	once    sync.Once
}

func (g *gatingRunner) Generate(ctx context.Context, req aiagent.BotGenerateRequest) (aiagent.BotGenerateResult, error) {
	select {
	case <-g.release:
	case <-ctx.Done():
		return aiagent.BotGenerateResult{}, ctx.Err()
	}
	return g.fakeBotRunner.Generate(ctx, req)
}

// firstFailsThenHangsRunner 第一次 Generate 立即失败，第二次挂起直到 release。
//
// 用于「失败气泡被再次触发覆盖」的用例：第二次必须停在思考态且不再失败，
// 这样断言才是在观测稳定的中间态，而不是和 5ms 轮询赛跑（CI 上失败态会在
// 轮询看到之前就被二次失败覆盖，导致用例假红）。
type firstFailsThenHangsRunner struct {
	failingRunner
	calls atomic.Int32
	hold  chan struct{}
	once  sync.Once
}

func (f *firstFailsThenHangsRunner) Generate(ctx context.Context, req aiagent.BotGenerateRequest) (aiagent.BotGenerateResult, error) {
	if f.calls.Add(1) == 1 {
		return f.failingRunner.Generate(ctx, req)
	}
	select {
	case <-f.hold:
	case <-ctx.Done():
		return aiagent.BotGenerateResult{}, ctx.Err()
	}
	return aiagent.BotGenerateResult{Text: "恢复正常", Rounds: 1}, nil
}

func (f *firstFailsThenHangsRunner) release() { f.once.Do(func() { close(f.hold) }) }

// 触发后立刻出现占位、真实回复落库后占位消失。
//
// 占位不是消息：不落库（Messages 查不到）、不随同步走；两端表现：
// 挂起时 f.botPendingFor 有条目，放行后条目清空。
func TestBotPendingAppearsAndClears(t *testing.T) {
	runner := &gatingRunner{fakeBotRunner: fakeBotRunner{replies: []string{"回复到了"}}, release: make(chan struct{})}
	bot := triggerBot(core.BotTriggerMention)
	feature := botE2EFeature(t, runner, bot)
	convID := GroupConvID("g1")

	msg := botMsg("@小盒 在吗")
	msg.Mentions = []string{bot.ID}
	// 真实流程里主人发言先落库再进触发判定；这里照抄，断言「挂起期间
	// 只有触发消息本身、没有机器人回复」。
	if _, err := feature.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	feature.maybeReplyAsBots(msg)

	// 挂起期间：占位存在，且没有新消息落库。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(feature.botPendingFor(convID)) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := feature.botPendingFor(convID); len(got) != 1 {
		t.Fatalf("触发后应有且只有一个思考占位，实际 %d", len(got))
	}
	pending := feature.botPendingFor(convID)[0]
	if pending.BotID != bot.ID || pending.Name != bot.Name || pending.ConvID != convID {
		t.Fatalf("占位信息不完整: %+v", pending)
	}
	messages, err := feature.chat.Messages(convID, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 {
		t.Fatalf("占位不是消息，不该落库；实际 %d 条", len(messages))
	}

	// 放行：回复落库后占位必须消失。
	close(runner.release)
	waitForBots(t, func() bool {
		ms, err := feature.chat.Messages(convID, 50)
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
	if got := feature.botPendingFor(convID); len(got) != 0 {
		t.Fatalf("回复落库后占位应消失，实际 %d", len(got))
	}
}

// 生成失败：占位转成本地失败气泡（不落库、不同步），原因是截断后的原文；
// 用户点叉后消失。
func TestBotPendingMarksFailure(t *testing.T) {
	runner := &failingRunner{}
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)
	convID := GroupConvID("g1")

	feature.maybeReplyAsBots(botMsg("随便聊聊"))
	waitForBots(t, func() bool {
		got := feature.botPendingFor(convID)
		return len(got) == 1 && got[0].Failed && strings.Contains(got[0].Err, "密钥")
	})

	pending := feature.botPendingFor(convID)
	if len(pending) != 1 {
		t.Fatalf("失败后应保留一条失败气泡，实际 %d", len(pending))
	}
	if !pending[0].Failed {
		t.Fatal("气泡应处于失败态")
	}
	if !strings.Contains(pending[0].Err, "密钥") {
		t.Fatalf("失败气泡应带原因，实际 %q", pending[0].Err)
	}
	messages, err := feature.chat.Messages(convID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range messages {
		if m.Bot != nil {
			t.Fatal("失败气泡不是消息，不该落库")
		}
	}

	// 点叉：失败气泡摘掉。
	feature.dismissBotPending(pending[0].Key)
	if got := feature.botPendingFor(convID); len(got) != 0 {
		t.Fatalf("手动关闭后失败气泡应消失，实际 %d", len(got))
	}
}

// 失败气泡被新一次触发覆盖：同一个机器人再次被触发时重新回到思考态。
//
// 第二次生成特意挂住不返回：思考态是稳定的中间态，断言才不会和 5ms 轮询赛跑
// （早期版本第二次立刻失败，CI 上还没轮询到就被重新覆盖成失败态，用例假红）。
func TestBotFailureReplacedByNewPending(t *testing.T) {
	runner := &firstFailsThenHangsRunner{hold: make(chan struct{})}
	t.Cleanup(runner.release)
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)
	convID := GroupConvID("g1")

	feature.maybeReplyAsBots(botMsg("第一次"))
	waitForBots(t, func() bool {
		got := feature.botPendingFor(convID)
		return len(got) == 1 && got[0].Failed
	})
	if got := feature.botPendingFor(convID); len(got) != 1 || !got[0].Failed {
		t.Fatalf("第一次失败后应有失败气泡，实际 %+v", feature.botPendingFor(convID))
	}

	// 第二次触发：refresh 占位把失败气泡覆盖回思考态。
	feature.maybeReplyAsBots(botMsg("第二次再试"))
	waitForBots(t, func() bool {
		got := feature.botPendingFor(convID)
		return len(got) == 1 && !got[0].Failed
	})
	if got := feature.botPendingFor(convID); len(got) != 1 || got[0].Failed {
		t.Fatalf("再次触发后应回到思考态，实际 %+v", feature.botPendingFor(convID))
	}

	// 放行第二次生成，等回复落库后再结束：避免 goroutine 在 t.TempDir 数据库关闭后写库。
	runner.release()
	waitForBots(t, func() bool {
		ms, err := feature.chat.Messages(convID, 50)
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

// 空回复也算「结果到了」：占位摘掉，且不发消息。
func TestBotPendingClearsOnEmptyReply(t *testing.T) {
	runner := &fakeBotRunner{} // replies 为空 → 返回空文本
	bot := triggerBot(core.BotTriggerAll)
	feature := botE2EFeature(t, runner, bot)
	convID := GroupConvID("g1")

	feature.maybeReplyAsBots(botMsg("随便聊聊"))
	waitForBots(t, func() bool {
		if len(feature.botPendingFor(convID)) == 0 {
			return true
		}
		takes, dones := runner.snapshot()
		return takes > 0 && dones > 0
	})
	if got := feature.botPendingFor(convID); len(got) != 0 {
		t.Fatalf("空回复后占位应消失，实际 %d", len(got))
	}
}

// 停止生成（关页面/退群）时清空全部占位。
func TestBotPendingClearedOnStop(t *testing.T) {
	runner := &gatingRunner{fakeBotRunner: fakeBotRunner{replies: []string{"晚到的回复"}}, release: make(chan struct{})}
	bot := triggerBot(core.BotTriggerMention)
	feature := botE2EFeature(t, runner, bot)

	feature.maybeReplyAsBots(func() Message {
		m := botMsg("@小盒 在吗")
		m.Mentions = []string{bot.ID}
		return m
	}())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(feature.botPendingFor(GroupConvID("g1"))) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	feature.StopBotReplies()
	if got := feature.botPendingFor(GroupConvID("g1")); len(got) != 0 {
		t.Fatalf("停止生成后占位应清空，实际 %d", len(got))
	}
}
