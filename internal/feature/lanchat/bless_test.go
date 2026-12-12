package lanchat

import (
	"testing"
	"time"
)

func TestBlessingEmojisCountsEachOccurrence(t *testing.T) {
	// 一条消息里几个祝福 emoji 就排几次动画：三连发要播三次。
	text := "[庆祝][礼物] 恭喜 [烟花] 发财"
	got := blessingEmojis(text)
	if len(got) != 3 {
		t.Fatalf("祝福 emoji 数 = %d，想要 3：%v", len(got), got)
	}
	want := []string{"庆祝", "礼物", "烟花"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个 = %q，想要 %q", i, got[i], want[i])
		}
	}
}

func TestBlessingEmojisIgnoresOtherCategories(t *testing.T) {
	if got := blessingEmojis("[微笑][大哭] 你好"); len(got) != 0 {
		t.Fatalf("非祝福分类不该触发动画: %v", got)
	}
	if got := blessingEmojis("纯文本没有表情"); len(got) != 0 {
		t.Fatalf("纯文本不该触发动画: %v", got)
	}
	// 表情包（贴图）尺寸太大，不参与动画。
	if got := blessingEmojis("[贴图:p01-01]"); len(got) != 0 {
		t.Fatalf("表情包不该触发祝福动画: %v", got)
	}
	// 不认识的方括号内容原样留着，也不该当表情。
	if got := blessingEmojis("[并不存在的表情]"); len(got) != 0 {
		t.Fatalf("未知表情不该触发动画: %v", got)
	}
}

func TestPushBlessingsCapsQueue(t *testing.T) {
	f := testFeature()
	f.pushBlessings("[庆祝][礼物]")
	if len(f.blessPending) != 2 {
		t.Fatalf("入队 = %d，想要 2", len(f.blessPending))
	}
	// 刷屏时不能攒出一屏的动画慢慢播。
	for i := 0; i < 20; i++ {
		f.pushBlessings("[烟花]")
	}
	if len(f.blessPending) != blessMaxQueue {
		t.Fatalf("队列上限 = %d，想要 %d", len(f.blessPending), blessMaxQueue)
	}
	// 留的是最新的那些（滑窗丢弃旧的）。
	if f.blessPending[len(f.blessPending)-1] != "烟花" {
		t.Fatalf("队尾应是刚入队的: %v", f.blessPending)
	}
}

func TestBlessPhaseGrowsThenFades(t *testing.T) {
	scale0, fade0 := blessPhase(0)
	if fade0 != 1 {
		t.Fatalf("刚起播应完全不透明: %v", fade0)
	}
	midScale, midFade := blessPhase(blessDuration / 2)
	if midScale <= scale0 {
		t.Fatalf("中点应比起点更大: %v → %v", scale0, midScale)
	}
	if midFade >= 1 || midFade <= 0 {
		t.Fatalf("中点应在淡出过程中: %v", midFade)
	}
	if scale, fade := blessPhase(blessDuration); scale != 0 || fade != 0 {
		t.Fatalf("播完应为零值: %v %v", scale, fade)
	}
	if scale, fade := blessPhase(-time.Second); scale != 0 || fade != 0 {
		t.Fatalf("未到点不该画: %v %v", scale, fade)
	}
}
