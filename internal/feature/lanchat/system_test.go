package lanchat

import (
	"strings"
	"testing"
)

// 新成员进群要落一条居中系统消息；建群本身、重复应用同一版本都不该刷屏。
func TestApplyGroupAnnouncesNewMembers(t *testing.T) {
	feature := newBurnFeature(t)
	convID := GroupConvID("g1")

	// 建群：本地没有旧资料，不该有任何「加入群聊」提示。
	base := Group{ID: "g1", Name: "测试群", Owner: "self", Members: []string{"self"}, Rev: 1}
	if err := feature.applyGroup(base, true); err != nil {
		t.Fatal(err)
	}
	if got := messagesIn(t, feature, convID); len(got) != 0 {
		t.Fatalf("建群不该产生系统消息: %+v", got)
	}

	// 邀请一人：一条系统消息。
	invited := groupWith(base, []string{"self", "peer-a"}, 2)
	if err := feature.applyGroup(invited, true); err != nil {
		t.Fatal(err)
	}
	got := messagesIn(t, feature, convID)
	if len(got) != 1 {
		t.Fatalf("应有 1 条系统消息，得到 %d: %+v", len(got), got)
	}
	if got[0].Kind != MsgKindSystem || got[0].From != systemSender {
		t.Fatalf("系统消息字段不对: %+v", got[0])
	}
	if !strings.Contains(got[0].Text, "加入了群聊") || !strings.Contains(got[0].Text, "peer-a") {
		t.Fatalf("系统消息文案 = %q", got[0].Text)
	}

	// 同一个版本重复应用（主节点可能重复广播）：消息 ID 去重，仍是 1 条。
	if err := feature.applyGroup(invited, true); err != nil {
		t.Fatal(err)
	}
	if got := messagesIn(t, feature, convID); len(got) != 1 {
		t.Fatalf("重复应用不该新增消息，得到 %d", len(got))
	}

	// 再来一人：追加一条。
	third := groupWith(invited, []string{"self", "peer-a", "peer-b"}, 3)
	if err := feature.applyGroup(third, true); err != nil {
		t.Fatal(err)
	}
	if got := messagesIn(t, feature, convID); len(got) != 2 {
		t.Fatalf("应有 2 条系统消息，得到 %d", len(got))
	}

	// 系统消息不制造未读：进群提示不该把会话顶出红点。
	convs, err := feature.chat.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	for _, conv := range convs {
		if conv.ID == convID && conv.Unread != 0 {
			t.Fatalf("系统消息产生了未读: %+v", conv)
		}
	}
}

// announce=false 的写入（退群、回滚）即使成员变多也不该播报。
func TestApplyGroupHonorsAnnounceFlag(t *testing.T) {
	feature := newBurnFeature(t)
	convID := GroupConvID("g2")
	base := Group{ID: "g2", Name: "群", Owner: "self", Members: []string{"self"}, Rev: 1}
	if err := feature.applyGroup(base, false); err != nil {
		t.Fatal(err)
	}
	next := groupWith(base, []string{"self", "peer-a"}, 2)
	if err := feature.applyGroup(next, false); err != nil {
		t.Fatal(err)
	}
	if got := messagesIn(t, feature, convID); len(got) != 0 {
		t.Fatalf("announce=false 仍写了系统消息: %+v", got)
	}
}

func TestPreviewTextSystem(t *testing.T) {
	msg := Message{Kind: MsgKindSystem, Text: " 小林 加入了群聊 "}
	if got := previewText(msg); got != "小林 加入了群聊" {
		t.Fatalf("previewText = %q", got)
	}
}

func groupWith(base Group, members []string, rev int64) Group {
	group := base
	group.Members = append([]string(nil), members...)
	group.Rev = rev
	return group
}

func messagesIn(t *testing.T, feature *Feature, convID string) []Message {
	t.Helper()
	messages, err := feature.chat.Messages(convID, 50)
	if err != nil {
		t.Fatal(err)
	}
	return messages
}
