package lanchat

import (
	"encoding/json"
	"net"
	"testing"
	"time"
)

// 主节点处理完群操作后要按 ReqID 回执：成功与失败都要回，
// 否则发起方永远停在「点了没反应」。
func TestApplyGroupOpSendsResult(t *testing.T) {
	engine := NewEngine(EngineDeps{
		Identity: Identity{NodeID: "leader"},
		Config:   DefaultConfig(),
		Handler:  &testHandler{self: "leader"},
	})
	engine.mu.Lock()
	engine.running = true
	engine.role = RoleLeader
	engine.mu.Unlock()

	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	pc := &peerConn{conn: server, nodeID: "follower"}

	// 没有群 → HandleGroupOp 返回零值 → 回执 OK=false。
	go func() {
		engine.applyGroupOp(groupOpMsg{
			Op: GroupOpInviteBot, Actor: "follower",
			Group: Group{ID: "missing"}, ReqID: "req-1",
		}, pc)
	}()

	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	typ, payload, err := readFrame(client)
	if err != nil {
		t.Fatalf("读取回执失败: %v", err)
	}
	if typ != frameGroupOpResult {
		t.Fatalf("帧类型 = %d, want frameGroupOpResult", typ)
	}
	var result groupOpResultMsg
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	if result.ReqID != "req-1" || result.OK {
		t.Fatalf("回执不对: %+v", result)
	}
	if result.Op != GroupOpInviteBot || result.GroupID != "missing" {
		t.Fatalf("回执应带 op 与群 ID: %+v", result)
	}
}

// 没有 ReqID 的旧客户端：不回执（旧版本不认识这个帧）。
func TestApplyGroupOpSkipsResultWithoutReqID(t *testing.T) {
	engine := NewEngine(EngineDeps{
		Identity: Identity{NodeID: "leader"},
		Config:   DefaultConfig(),
		Handler:  &testHandler{self: "leader"},
	})
	engine.mu.Lock()
	engine.running = true
	engine.role = RoleLeader
	engine.mu.Unlock()

	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	pc := &peerConn{conn: server, nodeID: "old-client"}

	done := make(chan struct{})
	go func() {
		engine.applyGroupOp(groupOpMsg{
			Op: GroupOpInviteBot, Actor: "old-client", Group: Group{ID: "missing"},
		}, pc)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("applyGroupOp 卡住了")
	}
	_ = client.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, _, err := readFrame(client); err == nil {
		t.Fatal("没有 ReqID 时不该回执")
	}
}

// 收到回执后回调只触发一次：超时兜底不能再补一次失败。
func TestResolveGroupOpCallsOnce(t *testing.T) {
	engine := NewEngine(EngineDeps{
		Identity: Identity{NodeID: "solo"},
		Config:   DefaultConfig(),
	})
	calls := 0
	engine.groupOpWait = map[string]func(ok bool, reason string){}
	engine.rememberGroupOp("req-x", func(ok bool, reason string) {
		calls++
		if ok {
			t.Fatal("这条回执是失败，不该报成功")
		}
	})
	engine.resolveGroupOp(groupOpResultMsg{ReqID: "req-x", OK: false, Reason: "不是创建者"})
	// 再来一次同样的回执：回调已经从表里摘掉，不该再触发。
	engine.resolveGroupOp(groupOpResultMsg{ReqID: "req-x", OK: false})
	if calls != 1 {
		t.Fatalf("回调次数 = %d, want 1", calls)
	}
}
