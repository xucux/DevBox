package handoff

import "testing"

// 独立进程里跑，注册表是干净的。

type recorder struct{ got []Payload }

func (r *recorder) Receive(p Payload) error {
	r.got = append(r.got, p)
	return nil
}

func TestTargetsKeepRegistrationOrder(t *testing.T) {
	rec := &recorder{}
	RegisterNamed("a", rec, "tools.a")
	RegisterNamed("b", rec, "tools.b")
	Register("c", rec) // 无名目标也要出现，标题键为空

	targets := Targets()
	if len(targets) != 3 {
		t.Fatalf("目标数 = %d，想要 3", len(targets))
	}
	want := []string{"a", "b", "c"}
	for idx, target := range targets {
		if target.ID != want[idx] {
			t.Fatalf("第 %d 个目标 = %q，想要 %q", idx, target.ID, want[idx])
		}
	}
	if targets[0].TitleKey != "tools.a" || targets[1].TitleKey != "tools.b" {
		t.Fatalf("标题键丢失: %+v", targets)
	}
	if targets[2].TitleKey != "" {
		t.Fatalf("无名目标的标题键应为空: %+v", targets[2])
	}
	if !HasTargets() {
		t.Fatalf("HasTargets 应为 true")
	}
}

func TestRegisterTwiceKeepsOneEntry(t *testing.T) {
	rec := &recorder{}
	RegisterNamed("dup", rec, "tools.old")
	RegisterNamed("dup", rec, "tools.new")

	count := 0
	for _, target := range Targets() {
		if target.ID == "dup" {
			count++
			if target.TitleKey != "tools.new" {
				t.Fatalf("重复注册应以最后一次为准，得到 %q", target.TitleKey)
			}
		}
	}
	if count != 1 {
		t.Fatalf("重复注册出现 %d 条目", count)
	}
}

func TestSendReachesReceiver(t *testing.T) {
	rec := &recorder{}
	RegisterNamed("send", rec, "tools.send")
	if err := Send("send", Payload{Kind: "text", Text: "hello"}); err != nil {
		t.Fatalf("投递失败: %v", err)
	}
	if len(rec.got) != 1 || rec.got[0].Text != "hello" {
		t.Fatalf("接收方没收到: %+v", rec.got)
	}
	if err := Send("missing", Payload{}); err == nil {
		t.Fatalf("未注册目标应返回错误")
	}
}
