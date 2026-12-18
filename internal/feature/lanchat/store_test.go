package lanchat

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	corestore "github.com/xucux/devbox/internal/core/store"
)

func openTestStore(t *testing.T, self string) *ChatStore {
	t.Helper()
	db, err := corestore.Open(filepath.Join(t.TempDir(), "lanchat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewChatStore(db, self)
}

func TestChatStoreMessageAndConversation(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	msg := Message{
		ID: "m1", ConvID: convID,
		From: "peer", FromNick: "peer-nick",
		To: "self", Kind: MsgKindText, Text: "hello",
		TS: time.Now(), State: MsgStateReceive,
	}
	inserted, err := store.SaveMessage(msg, true)
	if err != nil || !inserted {
		t.Fatalf("save = %v/%v", inserted, err)
	}
	inserted, err = store.SaveMessage(msg, true)
	if err != nil || inserted {
		t.Fatalf("duplicate save = %v/%v", inserted, err)
	}

	messages, err := store.Messages(convID, 10)
	if err != nil || len(messages) != 1 || messages[0].Text != "hello" {
		t.Fatalf("messages = %+v, %v", messages, err)
	}
	conversations, err := store.Conversations()
	if err != nil || len(conversations) != 1 {
		t.Fatalf("conversations = %+v, %v", conversations, err)
	}
	if conversations[0].Title != "peer-nick" || conversations[0].Unread != 1 {
		t.Fatalf("conversation = %+v", conversations[0])
	}
	if err := store.MarkRead(convID); err != nil {
		t.Fatal(err)
	}
	conversations, _ = store.Conversations()
	if conversations[0].Unread != 0 {
		t.Fatalf("unread = %d", conversations[0].Unread)
	}
}

// MarkReadChanged 只在真的清掉未读时返回 true：H5 拉消息靠它避免无变化刷新，
// 否则 reloadChat 会再广播 changed，手机端反复重拉形成死循环。
func TestMarkReadChangedOnlyFirstTime(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	msg := Message{
		ID: "m1", ConvID: convID,
		From: "peer", To: "self", Kind: MsgKindText, Text: "hi",
		TS: time.Now(), State: MsgStateReceive,
	}
	if _, err := store.SaveMessage(msg, true); err != nil {
		t.Fatal(err)
	}
	if changed, err := store.MarkReadChanged(convID); err != nil || !changed {
		t.Fatalf("first MarkReadChanged = %v/%v, want true", changed, err)
	}
	if changed, err := store.MarkReadChanged(convID); err != nil || changed {
		t.Fatalf("second MarkReadChanged = %v/%v, want false", changed, err)
	}
	if changed, err := store.MarkReadChanged("missing"); err != nil || changed {
		t.Fatalf("missing conversation = %v/%v, want false", changed, err)
	}
}

// TestChatStoreSetConversationTitle 守住「对方改昵称后会话标题能被校正」：
// 只改标题，不碰 UpdatedAt（否则仅改名就把会话顶到列表最前），也不新建会话。
func TestChatStoreSetConversationTitle(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	if err := store.EnsureConversation(Conversation{ID: convID, Kind: ConvKindDirect, Title: "DESKTOP-OLD"}); err != nil {
		t.Fatal(err)
	}
	before, err := store.Conversations()
	if err != nil || len(before) != 1 {
		t.Fatalf("conversations = %+v, %v", before, err)
	}
	if err := store.SetConversationTitle(convID, "我是沙袋"); err != nil {
		t.Fatal(err)
	}
	after, err := store.Conversations()
	if err != nil || len(after) != 1 {
		t.Fatalf("conversations = %+v, %v", after, err)
	}
	if after[0].Title != "我是沙袋" {
		t.Fatalf("title = %q", after[0].Title)
	}
	if !after[0].UpdatedAt.Equal(before[0].UpdatedAt) {
		t.Fatalf("UpdatedAt changed: %v -> %v", before[0].UpdatedAt, after[0].UpdatedAt)
	}
	// 不存在的会话不创建新记录。
	if err := store.SetConversationTitle(DirectConvID("self", "ghost"), "x"); err != nil {
		t.Fatal(err)
	}
	if convs, _ := store.Conversations(); len(convs) != 1 {
		t.Fatalf("conversations grew to %d", len(convs))
	}
}

func TestChatStoreFiles(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	now := time.Now()
	seed := []Message{
		{ID: "t1", ConvID: convID, From: "peer", Kind: MsgKindText, Text: "hi", TS: now.Add(-4 * time.Minute), State: MsgStateReceive},
		{ID: "f1", ConvID: convID, From: "peer", Kind: MsgKindFile, TS: now.Add(-3 * time.Minute), State: MsgStateReceive,
			File: &FileMeta{Name: "a.txt", Size: 10, State: FileStateDone}},
		{ID: "f2", ConvID: convID, From: "self", Kind: MsgKindImage, TS: now.Add(-2 * time.Minute), State: MsgStateSent,
			File: &FileMeta{Name: "b.png", Size: 20, State: FileStateDone}},
		{ID: "f3", ConvID: "d:self:other", From: "other", Kind: MsgKindFile, TS: now.Add(-time.Minute), State: MsgStateReceive,
			File: &FileMeta{Name: "other.bin", Size: 30, State: FileStateOffered}},
	}
	for _, msg := range seed {
		if _, err := store.SaveMessage(msg, false); err != nil {
			t.Fatal(err)
		}
	}

	files, err := store.Files(convID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].ID != "f2" || files[1].ID != "f1" {
		t.Fatalf("files = %+v", files)
	}
	limited, err := store.Files(convID, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != "f2" {
		t.Fatalf("limited = %+v, %v", limited, err)
	}
}

func TestSyncRecordPrivacy(t *testing.T) {
	leader := openTestStore(t, "leader")
	convID := DirectConvID("leader", "b")
	msg := Message{
		ID: "m1", ConvID: convID,
		From: "leader", FromNick: "leader",
		To: "b", ToNick: "b",
		Kind: MsgKindText, Text: "secret",
		TS: time.Now(), State: MsgStateSent,
	}
	seq, err := leader.AppendSyncRecord(msg)
	if err != nil || seq == 0 {
		t.Fatalf("append = %d, %v", seq, err)
	}
	again, err := leader.AppendSyncRecord(msg)
	if err != nil || again != seq {
		t.Fatalf("duplicate append = %d, %v (want %d)", again, err, seq)
	}

	records, upto, err := leader.RecordsSince(0, 10)
	if err != nil || len(records) != 1 || upto != seq {
		t.Fatalf("records = %d upto=%d, %v", len(records), upto, err)
	}

	recipient := openTestStore(t, "b")
	cursor, err := recipient.ApplySync(records, upto, "b")
	if err != nil || cursor != seq {
		t.Fatalf("cursor = %d, %v", cursor, err)
	}
	messages, _ := recipient.Messages(convID, 10)
	if len(messages) != 1 || messages[0].Text != "secret" {
		t.Fatalf("recipient messages = %+v", messages)
	}

	other := openTestStore(t, "c")
	if _, err := other.ApplySync(records, upto, "c"); err != nil {
		t.Fatal(err)
	}
	messages, _ = other.Messages(convID, 10)
	if len(messages) != 0 {
		t.Fatalf("other node must not see private messages: %+v", messages)
	}
}

type testHandler struct {
	store  *ChatStore
	engine *Engine
	self   string
}

func (h *testHandler) HandleMessage(msg Message) {
	_, _ = h.store.SaveMessage(msg, true)
}

func (h *testHandler) HandleSubmit(msg Message) {
	var seq uint64
	var err error
	if GroupIDFromConv(msg.ConvID) != "" {
		seq, err = h.store.AppendGroupMessage(msg)
	} else {
		seq, err = h.store.AppendSyncRecord(msg)
	}
	if err == nil && h.engine != nil {
		h.engine.SetSyncCursor(seq)
	}
	if GroupIDFromConv(msg.ConvID) == "" && msg.To == h.self {
		_, _ = h.store.SaveMessage(msg, true)
	}
}

func (h *testHandler) HandleSyncReq(since uint64) ([]SyncRecord, uint64) {
	records, upto, _ := h.store.RecordsSince(since, 200)
	return records, upto
}

func (h *testHandler) HandleSyncResp(records []SyncRecord, upto uint64) {
	cursor, err := h.store.ApplySync(records, upto, h.self)
	if err == nil && h.engine != nil {
		h.engine.SetSyncCursor(cursor)
	}
}

func (h *testHandler) SyncCursor() uint64 {
	cursor, _ := h.store.SyncCursor()
	return cursor
}

func (h *testHandler) HandleGroupOp(op groupOpMsg) Group {
	if op.Group.ID == "" || op.Actor == "" {
		return Group{}
	}
	group, exists, _ := h.store.Group(op.Group.ID)
	switch op.Op {
	case GroupOpCreate:
		if exists {
			if group.Owner != op.Actor {
				return Group{}
			}
		} else {
			group = op.Group
			group.Owner = op.Actor
			if !group.HasMember(op.Actor) {
				group.Members = append(group.Members, op.Actor)
			}
		}
	case GroupOpInvite:
		if !exists || !group.HasMember(op.Actor) {
			return Group{}
		}
		for _, member := range op.Group.Members {
			if !group.HasMember(member) {
				group.Members = append(group.Members, member)
			}
		}
	case GroupOpLeave:
		if !exists {
			return Group{}
		}
		group.Members = removeMember(group.Members, op.Actor)
	default:
		return Group{}
	}
	group = normalizeGroup(group)
	group.Rev = time.Now().UnixMilli()
	group.UpdatedAt = time.Now()
	_ = h.store.SaveGroup(group)
	seq, _ := h.store.AppendGroupRecord(group)
	if h.engine != nil {
		h.engine.SetSyncCursor(seq)
	}
	return group
}

func (h *testHandler) HandleGroupState(group Group) {
	_ = h.store.SaveGroup(group)
}

// TestOfflineMessageDelivery 验证：收件人离线时消息进主节点同步日志，
// 收件人上线后自动拉取并落库，且重复同步不会产生重复消息。
func TestOfflineMessageDelivery(t *testing.T) {
	skipInCI(t, "双引擎离线同步依赖真实 TCP 收敛时序")
	identityA, err := ensureIdentity(t.TempDir(), "machine-a")
	if err != nil {
		t.Fatal(err)
	}
	identityB, err := ensureIdentity(t.TempDir(), "machine-b")
	if err != nil {
		t.Fatal(err)
	}
	storeA := openTestStore(t, identityA.NodeID)
	storeB := openTestStore(t, identityB.NodeID)
	handlerA := &testHandler{store: storeA, self: identityA.NodeID}
	handlerB := &testHandler{store: storeB, self: identityB.NodeID}

	tcpA := freeTCPPort(t)
	tcpB := freeTCPPort(t)

	cfgA := DefaultConfig()
	cfgA.Enabled = true
	cfgA.Nickname = "node-a"
	cfgA.TCPPort = tcpA
	// 关掉 UDP 发现：本机可能开着真实 DevBox，广播会拉进无关节点干扰同步断言。
	cfgA.UDPPort = -1

	cfgB := DefaultConfig()
	cfgB.Enabled = true
	cfgB.Nickname = "node-b"
	cfgB.TCPPort = tcpB
	cfgB.UDPPort = -1
	cfgB.ManualPeers = []string{fmt.Sprintf("127.0.0.1:%d", tcpA)}

	engineA := NewEngine(EngineDeps{Identity: identityA, Config: cfgA, Handler: handlerA})
	engineB := NewEngine(EngineDeps{Identity: identityB, Config: cfgB, Handler: handlerB})
	handlerA.engine = engineA
	handlerB.engine = engineB
	defer engineA.Stop()
	defer engineB.Stop()

	if err := engineA.Start(); err != nil {
		t.Fatal(err)
	}

	// A 先落本地副本，再发送；此时 B 未启动，只能进同步日志。
	convID := DirectConvID(identityA.NodeID, identityB.NodeID)
	msg := Message{
		ID: "offline-1", ConvID: convID,
		From: identityA.NodeID, FromNick: "node-a",
		To: identityB.NodeID, ToNick: "node-b",
		Kind: MsgKindText, Text: "offline hello",
		TS: time.Now(), State: MsgStateSent,
	}
	if _, err := storeA.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	engineA.SendMessage(msg)

	if err := engineB.Start(); err != nil {
		t.Fatal(err)
	}

	ok := waitFor(t, 10*time.Second, func() bool {
		messages, _ := storeB.Messages(convID, 10)
		return len(messages) == 1 && messages[0].Text == "offline hello"
	})
	if !ok {
		t.Fatalf("offline message was not synced; cursorB=%d", handlerB.SyncCursor())
	}

	// 再次应用同一批记录不应重复。
	records, upto, err := storeA.RecordsSince(0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storeB.ApplySync(records, upto, identityB.NodeID); err != nil {
		t.Fatal(err)
	}
	messages, _ := storeB.Messages(convID, 10)
	if len(messages) != 1 {
		t.Fatalf("duplicate messages after resync: %d", len(messages))
	}
}

func TestDirectPeerID(t *testing.T) {
	conv := DirectConvID("aaa", "bbb")
	if peer := DirectPeerID(conv, "aaa"); peer != "bbb" {
		t.Fatalf("peer = %q", peer)
	}
	if peer := DirectPeerID(conv, "bbb"); peer != "aaa" {
		t.Fatalf("peer = %q", peer)
	}
	if peer := DirectPeerID(conv, "ccc"); peer != "" {
		t.Fatalf("peer = %q", peer)
	}
}

func TestGroupRecordPrivacy(t *testing.T) {
	leader := openTestStore(t, "a")
	now := time.Now()
	group := normalizeGroup(Group{
		ID: "g1", Name: "team", Owner: "a",
		Members: []string{"a", "b"}, CreatedAt: now, UpdatedAt: now,
	})
	if err := leader.SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	seq, err := leader.AppendGroupRecord(group)
	if err != nil || seq == 0 {
		t.Fatalf("append group = %d, %v", seq, err)
	}
	msg := Message{
		ID: "gm1", ConvID: GroupConvID(group.ID),
		From: "a", FromNick: "a", Kind: MsgKindText, Text: "group hello",
		TS: now, State: MsgStateSent,
	}
	if _, err := leader.AppendGroupMessage(msg); err != nil {
		t.Fatal(err)
	}
	records, upto, err := leader.RecordsSince(0, 10)
	if err != nil || len(records) != 2 {
		t.Fatalf("records = %d, %v", len(records), err)
	}

	member := openTestStore(t, "b")
	if _, err := member.ApplySync(records, upto, "b"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := member.Group(group.ID); !ok {
		t.Fatal("member should have group metadata")
	}
	messages, _ := member.Messages(GroupConvID(group.ID), 10)
	if len(messages) != 1 || messages[0].Text != "group hello" {
		t.Fatalf("member messages = %+v", messages)
	}

	outsider := openTestStore(t, "c")
	if _, err := outsider.ApplySync(records, upto, "c"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := outsider.Group(group.ID); !ok {
		t.Fatal("all nodes keep a replica of group metadata")
	}
	conversations, _ := outsider.Conversations()
	if len(conversations) != 0 {
		t.Fatalf("outsider must not see group conversation: %+v", conversations)
	}
	messages, _ = outsider.Messages(GroupConvID(group.ID), 10)
	if len(messages) != 0 {
		t.Fatalf("outsider must not see group messages: %+v", messages)
	}
}

// TestGroupChatAcrossNodes 验证三节点建群、群消息一致与主节点退出后的接管。
func TestGroupChatAcrossNodes(t *testing.T) {
	skipInCI(t, "3 节点群聊同步依赖真实 TCP 收敛时序")
	const nodes = 3
	tcpPorts := make([]int, nodes)
	for i := 0; i < nodes; i++ {
		tcpPorts[i] = freeTCPPort(t)
	}

	engines := make([]*Engine, nodes)
	stores := make([]*ChatStore, nodes)
	handlers := make([]*testHandler, nodes)
	ids := make([]string, nodes)
	for i := 0; i < nodes; i++ {
		identity, err := ensureIdentity(t.TempDir(), fmt.Sprintf("group-machine-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = identity.NodeID
		stores[i] = openTestStore(t, identity.NodeID)
		handlers[i] = &testHandler{store: stores[i], self: identity.NodeID}

		peers := make([]string, 0, nodes-1)
		for j := 0; j < nodes; j++ {
			if i == j {
				continue
			}
			peers = append(peers, fmt.Sprintf("127.0.0.1:%d", tcpPorts[j]))
		}
		cfg := DefaultConfig()
		cfg.Enabled = true
		cfg.Nickname = fmt.Sprintf("group-node-%d", i)
		cfg.TCPPort = tcpPorts[i]
		// 关掉 UDP 发现：本机可能开着真实 DevBox，广播会拉进无关节点干扰集群断言。
		cfg.UDPPort = -1
		cfg.ManualPeers = peers
		engines[i] = NewEngine(EngineDeps{Identity: identity, Config: cfg, Handler: handlers[i]})
		handlers[i].engine = engines[i]
	}
	defer func() {
		for _, engine := range engines {
			engine.Stop()
		}
	}()
	for i, engine := range engines {
		if err := engine.Start(); err != nil {
			t.Fatalf("engine %d start: %v", i, err)
		}
	}

	if ok := waitFor(t, 10*time.Second, func() bool {
		for _, engine := range engines {
			if connectedPeers(engine.Snapshot()) != nodes-1 {
				return false
			}
		}
		leaders, _, _ := roleCounts(engines)
		return leaders == 1
	}); !ok {
		t.Fatalf("cluster did not converge: %s", describe(engines))
	}

	now := time.Now()
	group := normalizeGroup(Group{
		ID: "group-1", Name: "team", Owner: ids[0],
		Members: ids, CreatedAt: now, UpdatedAt: now,
	})
	if err := stores[0].SaveGroup(group); err != nil {
		t.Fatal(err)
	}
	engines[0].SendGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: ids[0], Group: group}, nil)

	if ok := waitFor(t, 10*time.Second, func() bool {
		for i := 0; i < nodes; i++ {
			if _, ok, _ := stores[i].Group(group.ID); !ok {
				return false
			}
			if !hasConversation(t, stores[i], GroupConvID(group.ID)) {
				return false
			}
		}
		return true
	}); !ok {
		for i := 0; i < nodes; i++ {
			_, okGroup, _ := stores[i].Group(group.ID)
			t.Logf("node %d (%s) role=%s group=%v conv=%v", i, ids[i], engines[i].Snapshot().Role, okGroup, hasConversation(t, stores[i], GroupConvID(group.ID)))
		}
		t.Fatal("group metadata did not reach all members")
	}

	convID := GroupConvID(group.ID)
	msg := Message{
		ID: "group-msg-1", ConvID: convID,
		From: ids[0], FromNick: "group-node-0",
		Kind: MsgKindText, Text: "hello group", TS: time.Now(), State: MsgStateSent,
	}
	if _, err := stores[0].SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	engines[0].SendGroupMessage(msg, group.Members)

	if ok := waitFor(t, 10*time.Second, func() bool {
		for i := 0; i < nodes; i++ {
			messages, _ := stores[i].Messages(convID, 10)
			if len(messages) != 1 {
				return false
			}
		}
		return true
	}); !ok {
		t.Fatal("group message did not reach all members")
	}

	leaderIndex := -1
	for i, engine := range engines {
		if engine.Snapshot().Role == RoleLeader {
			leaderIndex = i
			break
		}
	}
	if leaderIndex < 0 {
		t.Fatal("no leader")
	}
	engines[leaderIndex].Stop()
	survivors := make([]*Engine, 0, nodes-1)
	for i, engine := range engines {
		if i != leaderIndex {
			survivors = append(survivors, engine)
		}
	}
	if ok := waitFor(t, 8*time.Second, func() bool {
		leaders, _, _ := roleCounts(survivors)
		return leaders == 1
	}); !ok {
		t.Fatalf("no takeover: %s", describe(survivors))
	}

	// 失败后群资料仍在，剩下两个节点继续聊天。
	senderIndex := -1
	for i := 0; i < nodes; i++ {
		if i != leaderIndex {
			senderIndex = i
			break
		}
	}
	if senderIndex < 0 {
		t.Fatal("no survivor")
	}
	msg2 := Message{
		ID: "group-msg-2", ConvID: convID,
		From: ids[senderIndex], FromNick: "group-node",
		Kind: MsgKindText, Text: "after failover", TS: time.Now(), State: MsgStateSent,
	}
	if _, err := stores[senderIndex].SaveMessage(msg2, false); err != nil {
		t.Fatal(err)
	}
	engines[senderIndex].SendGroupMessage(msg2, group.Members)
	if ok := waitFor(t, 10*time.Second, func() bool {
		for i := 0; i < nodes; i++ {
			if i == leaderIndex {
				continue
			}
			messages, _ := stores[i].Messages(convID, 10)
			if len(messages) != 2 {
				return false
			}
		}
		return true
	}); !ok {
		t.Fatal("group chat did not continue after leader left")
	}
}

func hasConversation(t *testing.T, store *ChatStore, convID string) bool {
	t.Helper()
	conversations, err := store.Conversations()
	if err != nil {
		return false
	}
	for _, conv := range conversations {
		if conv.ID == convID {
			return true
		}
	}
	return false
}

func TestChatStoreSearchMessages(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	now := time.Now()
	msgs := []Message{
		{ID: "m1", ConvID: convID, From: "peer", Kind: MsgKindText, Text: "Hello World", TS: now.Add(-48 * time.Hour), State: MsgStateReceive},
		{ID: "m2", ConvID: convID, From: "self", Kind: MsgKindText, Text: "你好，世界", TS: now.Add(-2 * time.Hour), State: MsgStateSent},
		{ID: "m3", ConvID: convID, From: "peer", Kind: MsgKindFile, Text: "", File: &FileMeta{Name: "报表-Q4.xlsx"}, TS: now.Add(-1 * time.Hour), State: MsgStateReceive},
		{ID: "m4", ConvID: convID, From: "peer", Kind: MsgKindText, Text: "不匹配的一条", TS: now, State: MsgStateReceive},
	}
	for _, msg := range msgs {
		if inserted, err := store.SaveMessage(msg, false); err != nil || !inserted {
			t.Fatalf("save %s = %v/%v", msg.ID, inserted, err)
		}
	}

	// 关键字命中正文与文件名，大小写不敏感；按时间倒序。
	got, err := store.SearchMessages(convID, "WORLD", time.Time{}, time.Time{}, 0)
	if err != nil || len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("search world = %+v, %v", got, err)
	}
	got, err = store.SearchMessages(convID, "报表", time.Time{}, time.Time{}, 0)
	if err != nil || len(got) != 1 || got[0].ID != "m3" {
		t.Fatalf("search filename = %+v, %v", got, err)
	}
	got, err = store.SearchMessages(convID, "世界", time.Time{}, time.Time{}, 0)
	if err != nil || len(got) != 1 || got[0].ID != "m2" {
		t.Fatalf("search cjk = %+v, %v", got, err)
	}

	// 空关键字只按时间过滤：近 3 小时 3 条，倒序。
	got, err = store.SearchMessages(convID, "", now.Add(-3*time.Hour), time.Time{}, 0)
	if err != nil || len(got) != 3 || got[0].ID != "m4" || got[2].ID != "m2" {
		t.Fatalf("search time range = %+v, %v", got, err)
	}

	// limit 截断。
	got, err = store.SearchMessages(convID, "", time.Time{}, time.Time{}, 2)
	if err != nil || len(got) != 2 || got[0].ID != "m4" {
		t.Fatalf("search limit = %+v, %v", got, err)
	}

	// 其他会话不受影响。
	if got, _ = store.SearchMessages(DirectConvID("self", "other"), "", time.Time{}, time.Time{}, 0); len(got) != 0 {
		t.Fatalf("other conv should be empty, got %+v", got)
	}
}

func TestChatStoreDeleteMessages(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	msgs := []Message{
		{ID: "m1", ConvID: convID, From: "peer", Kind: MsgKindText, Text: "old", TS: old, State: MsgStateReceive},
		{ID: "m2", ConvID: convID, From: "self", Kind: MsgKindText, Text: "recent", TS: now, State: MsgStateSent},
	}
	for _, msg := range msgs {
		if _, err := store.SaveMessage(msg, msg.From == "peer"); err != nil {
			t.Fatal(err)
		}
	}

	// 范围删除：只删 24 小时前的那条（上界 now-24h，下界无界）。
	deleted, err := store.DeleteMessages(convID, time.Time{}, now.Add(-24*time.Hour))
	if err != nil || deleted != 1 {
		t.Fatalf("delete range = %d, %v", deleted, err)
	}
	if _, ok, _ := store.MessageByID("m1"); ok {
		t.Fatal("m1 should be deleted")
	}
	if _, ok, _ := store.MessageByID("m2"); !ok {
		t.Fatal("m2 should survive")
	}

	// 全清：剩余消息删除，未读归零（m2 曾带未读）。
	deleted, err = store.DeleteMessages(convID, time.Time{}, time.Time{})
	if err != nil || deleted != 1 {
		t.Fatalf("delete all = %d, %v", deleted, err)
	}
	if got, _ := store.Messages(convID, 10); len(got) != 0 {
		t.Fatalf("conv should be empty, got %+v", got)
	}
	conversations, err := store.Conversations()
	if err != nil || len(conversations) != 1 || conversations[0].Unread != 0 {
		t.Fatalf("conv unread should be 0: %+v, %v", conversations, err)
	}

	// 空会话再删：0 条、无副作用。
	deleted, err = store.DeleteMessages(convID, time.Time{}, time.Time{})
	if err != nil || deleted != 0 {
		t.Fatalf("delete empty = %d, %v", deleted, err)
	}
}

// TestMessagesCursorLimit 守住倒序游标扫描的两个语义：只取最近 limit 条、返回仍是升序。
func TestMessagesCursorLimit(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 1000; i++ {
		msg := Message{
			ID: fmt.Sprintf("m%04d", i), ConvID: convID,
			From: "peer", Kind: MsgKindText, Text: fmt.Sprintf("t%04d", i),
			TS: base.Add(time.Duration(i) * time.Second), State: MsgStateReceive,
		}
		if _, err := store.SaveMessage(msg, false); err != nil {
			t.Fatal(err)
		}
	}
	// 别的会话插一条，验证前缀不串。
	if _, err := store.SaveMessage(Message{
		ID: "other", ConvID: DirectConvID("self", "third"),
		From: "third", Kind: MsgKindText, Text: "other",
		TS: base.Add(2000 * time.Second), State: MsgStateReceive,
	}, false); err != nil {
		t.Fatal(err)
	}

	got, err := store.Messages(convID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 {
		t.Fatalf("len = %d, want 10", len(got))
	}
	if got[0].ID != "m0990" || got[9].ID != "m0999" {
		t.Fatalf("first/last = %s/%s, want m0990/m0999", got[0].ID, got[9].ID)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].TS.After(got[i].TS) {
			t.Fatalf("结果不是升序: %v > %v", got[i-1].TS, got[i].TS)
		}
	}

	// limit 大于总数：返回全部，仍是升序。
	all, err := store.Messages(convID, 5000)
	if err != nil || len(all) != 1000 || all[0].ID != "m0000" {
		t.Fatalf("all = %d, %v", len(all), err)
	}
}

// TestMessagesCursorSameTimestamp 守住同一时间戳下的稳定顺序（key 由 msgID 定序）。
func TestMessagesCursorSameTimestamp(t *testing.T) {
	store := openTestStore(t, "self")
	convID := DirectConvID("self", "peer")
	ts := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		if _, err := store.SaveMessage(Message{
			ID: id, ConvID: convID, From: "peer", Kind: MsgKindText, Text: id,
			TS: ts, State: MsgStateReceive,
		}, false); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Messages(convID, 3)
	if err != nil || len(got) != 3 {
		t.Fatalf("got = %d, %v", len(got), err)
	}
	if got[0].ID != "c" || got[1].ID != "d" || got[2].ID != "e" {
		t.Fatalf("got = %v", []string{got[0].ID, got[1].ID, got[2].ID})
	}
}
