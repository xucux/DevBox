package lanchat

import (
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/platform/clip"
)

// HandleMessage 收到发给本机的消息：落库、去重、刷新界面。
func (f *Feature) HandleMessage(msg Message) {
	if f.chat == nil {
		return
	}
	// 撤销是控制消息，不落消息表、不提醒，只改目标消息的标记。
	if msg.Kind == MsgKindRevoked {
		f.applyRevoke(msg)
		return
	}
	// 匿名节点只暴露 IP：会话标题与气泡都用 IP 代替昵称。
	if peer, ok := f.peerByID(msg.From); ok && peer.Anonymous && peer.IP != "" {
		msg.FromNick = peer.IP
	}
	inserted, err := f.chat.SaveMessage(msg, true)
	if err != nil {
		f.logWarn("保存消息", err)
		return
	}
	if inserted {
		f.noteLegacyMention(msg)
	}
	f.notifyIncoming(msg)
	if msg.File != nil {
		f.autoAcceptFile(msg)
	}
	// 机器人只在「确实插入了新消息」时考虑回复：重复投递不该触发两次。
	if inserted {
		f.maybeReplyAsBots(msg)
	}
	f.post(func() {
		if f.viewingConversation(msg.ConvID) {
			_ = f.chat.MarkRead(msg.ConvID)
		}
		// 祝福类 emoji 给一条消息一次窗口动画：几个就播几次，错峰排队。
		if inserted && msg.ConvID == f.activeConv && f.tab == tabChat {
			f.pushBlessings(msg.Text)
		}
		f.reloadChat()
		// 不再强制滚到底：消息列表声明了 Follow(true)，本来就贴底时自动跟随；
		// 用户正在翻历史时他的位置优先（fixdoc/2026-12-11-聊天新消息拽回底部.md）。
	})
}

// noteLegacyMention 给旧版本客户端发来的消息补记「@我」。
//
// 新版本消息带结构化 Mentions/MentionAll，存储层落库时已经数过了；
// 旧版本只有正文，只能在这里按昵称匹配一次，然后回填未读里的 @ 计数。
func (f *Feature) noteLegacyMention(msg Message) {
	if f.chat == nil || GroupIDFromConv(msg.ConvID) == "" {
		return
	}
	// 结构化字段已经表态：它说没 @ 我，就不要再用文本猜（否则备注名会误判）。
	if msg.MentionAll || len(msg.Mentions) > 0 {
		return
	}
	if hit, _ := textMentionsAny(msg.Text, f.myMentionNames(), mentionAllNames); hit {
		if err := f.chat.MarkMention(msg.ConvID); err != nil {
			f.logWarn("记录 @ 提及", err)
		}
	}
}

// msgMentionsMe 报告一条收到的消息是否点了本机。
func (f *Feature) msgMentionsMe(msg Message) bool {
	return messageMentionsMe(msg, f.ident.NodeID, f.myMentionNames(), mentionAllNames)
}

// HandleSubmit 主节点收到待落同步日志的消息。
func (f *Feature) HandleSubmit(msg Message) {
	if f.chat == nil {
		return
	}
	groupID := GroupIDFromConv(msg.ConvID)
	var seq uint64
	var err error
	if groupID != "" {
		seq, err = f.chat.AppendGroupMessage(msg)
	} else {
		seq, err = f.chat.AppendSyncRecord(msg)
	}
	if err != nil {
		f.logWarn("写入同步日志", err)
		return
	}
	if engine := f.currentEngine(); engine != nil && seq > 0 {
		engine.SetSyncCursor(seq)
	}
	if groupID != "" || msg.To != f.ident.NodeID {
		return
	}
	// 控制消息只写同步日志，绝不能当成一条空消息插进会话。
	if msg.Kind == MsgKindRevoked {
		f.applyRevoke(msg)
		return
	}
	// 主节点自己就是收件人：提交与直连可能同时到达，靠消息 ID 去重。
	inserted, err := f.chat.SaveMessage(msg, true)
	if err != nil {
		f.logWarn("保存消息", err)
		return
	}
	if inserted {
		if msg.File != nil {
			f.autoAcceptFile(msg)
		}
		// 主节点也是「本机收到了一条新群消息」：机器人同样要在这里有机会回复。
		f.maybeReplyAsBots(msg)
		f.post(func() {
			if f.viewingConversation(msg.ConvID) {
				_ = f.chat.MarkRead(msg.ConvID)
			}
			f.reloadChat()
		})
	}
}

// HandleGroupOp 由主节点处理群操作并返回盖章后的群资料。
func (f *Feature) HandleGroupOp(op groupOpMsg) Group {
	if f.chat == nil || op.Group.ID == "" || op.Actor == "" {
		return Group{}
	}
	group, exists, err := f.chat.Group(op.Group.ID)
	if err != nil {
		f.logWarn("读取群资料", err)
		return Group{}
	}
	switch op.Op {
	case GroupOpCreate:
		if exists {
			// 发起方会先乐观落库；同 owner 的重复创建按幂等处理，仍要盖章广播。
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
	case GroupOpJoin:
		// 公开群可自助加入；隐藏群只能在邀请链路里进人。
		if !exists {
			return Group{}
		}
		if group.Disbanded || group.Hidden {
			// 回传权威资料：发起方会用它覆盖本机乐观加入的副本。
			return group
		}
		if !group.HasMember(op.Actor) {
			group.Members = append(group.Members, op.Actor)
		}
	case GroupOpLeave:
		if !exists || !group.HasMember(op.Actor) {
			return Group{}
		}
		group.Members = removeMember(group.Members, op.Actor)
		// 群主退群时把群主交给最早加入的成员；没人了就解散。
		if group.IsOwner(op.Actor) {
			if len(group.Members) == 0 {
				group.Disbanded = true
			} else {
				group.Owner = group.Members[0]
			}
		}
	case GroupOpTransfer:
		// 群主把群主转让给指定成员：目标写在 Group.Owner 里（与其它 op 复用
		// payload 的同一套路）。机器人不在 Members 里，天然不在可转让范围内。
		if !exists || group.Disbanded {
			return Group{}
		}
		target := strings.TrimSpace(op.Group.Owner)
		if target == "" || target == op.Actor || !group.HasMember(target) {
			return Group{}
		}
		// 本机同时是主节点时，发起方会先把本机副本乐观改成新群主再进这里，
		// 此时 op.Actor（原群主）看起来已不是群主。允许「群主已经是目标」这一态
		// 继续：它幂等且不构成越权（普通成员最多把群主写成当前群主，等于没改）。
		if !group.IsOwner(op.Actor) && !(group.Owner == target && group.HasMember(op.Actor)) {
			return Group{}
		}
		group.Owner = target
	case GroupOpRename:
		if !exists || !group.IsOwner(op.Actor) {
			return Group{}
		}
		name := strings.TrimSpace(op.Group.Name)
		if name == "" {
			return Group{}
		}
		group.Name = name
	case GroupOpAnnounce:
		if !exists || !group.IsOwner(op.Actor) {
			return Group{}
		}
		group.Announcement = strings.TrimSpace(op.Group.Announcement)
	case GroupOpVisibility:
		if !exists || !group.IsOwner(op.Actor) {
			return Group{}
		}
		group.Hidden = op.Group.Hidden
	case GroupOpAvatar:
		if !exists || !group.IsOwner(op.Actor) {
			return Group{}
		}
		avatar, valid := normalizeGroupAvatar(op.Group.Avatar)
		if !valid {
			return Group{}
		}
		group.Avatar = avatar
	case GroupOpKick:
		if !exists || !group.IsOwner(op.Actor) {
			return Group{}
		}
		for _, target := range op.Group.Members {
			if target != group.Owner {
				group.Members = removeMember(group.Members, target)
			}
		}
	case GroupOpDisband:
		if !exists || !group.IsOwner(op.Actor) {
			return Group{}
		}
		group.Disbanded = true
		group.Members = nil
	case GroupOpInviteBot:
		// 只能邀请自己创建的机器人（需求原文），且邀请人必须是群成员。
		if !exists || !group.HasMember(op.Actor) {
			return Group{}
		}
		added := 0
		for _, bot := range op.Group.Bots {
			bot.Owner = strings.TrimSpace(bot.Owner)
			if bot.ID == "" {
				continue
			}
			// 幂等：发起方会先把机器人乐观写进本机库再发这条 op，主节点读到的
			// 资料里它就已经在了。这种情况按成功算——否则「自己就是群主」的邀请
			// 永远会被判成「已经在群里」，界面还会回滚掉刚加进去的机器人。
			if group.HasBot(bot.ID) {
				added++
				continue
			}
			if bot.Owner != op.Actor {
				continue
			}
			bot.Triggers = cleanTriggerList(bot.Triggers)
			group.Bots = append(group.Bots, bot)
			added++
		}
		// 一条都没加进来 = 权限不满足或已经邀请过：返回空群让调用方知道没生效。
		if added == 0 {
			return Group{}
		}
	case GroupOpUpdateBot:
		// 改名/换头像/改本群触发方式：只有机器人主人能改，且机器人必须已在群里。
		if !exists {
			return Group{}
		}
		updated := 0
		for _, patch := range op.Group.Bots {
			index := -1
			for i, bot := range group.Bots {
				if bot.ID == patch.ID {
					index = i
					break
				}
			}
			if index < 0 || group.Bots[index].Owner != op.Actor {
				continue
			}
			if name := strings.TrimSpace(patch.Name); name != "" {
				group.Bots[index].Name = name
			}
			if avatar := strings.TrimSpace(patch.Avatar); avatar != "" {
				group.Bots[index].Avatar = avatar
			}
			group.Bots[index].Triggers = cleanTriggerList(patch.Triggers)
			updated++
		}
		if updated == 0 {
			return Group{}
		}
	case GroupOpKickBot:
		// 群主可以移除任何机器人；主人可以撤回自己的机器人。
		if !exists {
			return Group{}
		}
		removed := 0
		for _, target := range op.Group.Bots {
			index := -1
			for i, bot := range group.Bots {
				if bot.ID == target.ID {
					index = i
					break
				}
			}
			if index < 0 {
				// 幂等：本机乐观删除已经先落库，主节点看到的就是「已经不在群里」。
				removed++
				continue
			}
			if !group.IsOwner(op.Actor) && group.Bots[index].Owner != op.Actor {
				continue
			}
			group.Bots = append(group.Bots[:index], group.Bots[index+1:]...)
			removed++
		}
		if removed == 0 {
			return Group{}
		}
	default:
		return Group{}
	}
	group = normalizeGroup(group)
	group.Rev = time.Now().UnixMilli()
	group.UpdatedAt = time.Now()
	if err := f.applyGroup(group, true); err != nil {
		f.logWarn("保存群资料", err)
		return Group{}
	}
	if seq, err := f.chat.AppendGroupRecord(group); err != nil {
		f.logWarn("写入群同步记录", err)
	} else if engine := f.currentEngine(); engine != nil {
		engine.SetSyncCursor(seq)
	}
	f.post(f.reloadChat)
	return group
}

// HandleGroupState 应用主节点推送的权威群资料。
func (f *Feature) HandleGroupState(group Group) {
	if f.chat == nil || group.ID == "" {
		return
	}
	previous, hadPrevious, _ := f.chat.Group(group.ID)
	if err := f.applyGroup(group, true); err != nil {
		f.logWarn("应用群资料", err)
		return
	}
	// 群主变更（转让）：给其他在线成员也补一条系统提示。发起方本机的乐观
	// 副本已经是新群主，不会在这里命中，由操作成功回执里播报一次。
	if hadPrevious && previous.Owner != group.Owner && !group.Disbanded {
		f.announceOwnerTransfer(group.ID, previous.Owner, group.Owner)
	}
	f.post(f.reloadChat)
}

// applyGroup 落库群资料；成员真的变多时补一条居中的系统消息。
//
// announce=false 用于「不该播报」的写入（退群、回滚），建群时因为本地没有旧资料，
// 新增成员列表天然为空，所以也不会有刷屏的系统消息。
func (f *Feature) applyGroup(group Group, announce bool) error {
	if f.chat == nil {
		return nil
	}
	var added []string
	if announce && !group.Disbanded {
		if old, ok, err := f.chat.Group(group.ID); err == nil && ok {
			for _, member := range group.Members {
				if !old.HasMember(member) {
					added = append(added, member)
				}
			}
		}
	}
	if err := f.chat.SaveGroup(group); err != nil {
		return err
	}
	for _, member := range added {
		f.announceJoin(group.ID, member)
	}
	return nil
}

// announceJoin 写一条「某某加入了群聊」的系统消息。
//
// 名字要读本地备注与昵称，只能在窗口线程算，所以整段落进 post；
// 消息 ID 不带版本号：同一成员在同一个群里只播一次，重复的 groupState 自然去重。
func (f *Feature) announceJoin(groupID, nodeID string) {
	f.post(func() {
		if f.chat == nil {
			return
		}
		text := f.deps.I18n.Tf("lanchat.system.join", "name", f.memberLabel(nodeID))
		if nodeID == f.ident.NodeID {
			text = f.deps.I18n.T("lanchat.system.joinSelf")
		}
		msg := Message{
			ID:     "sys-join-" + groupID + "-" + nodeID,
			ConvID: GroupConvID(groupID),
			From:   systemSender,
			Kind:   MsgKindSystem,
			Text:   text,
			TS:     time.Now(),
			State:  MsgStateReceive,
		}
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			f.logWarn("写入群系统消息", err)
			return
		}
		f.reloadChat()
		f.invalidate()
	})
}

// announceOwnerTransfer 写一条「群主已转让」的居中系统消息。
//
// 发起方在操作成功回执里播报一次，其他在线成员在收到权威群资料时按群主
// 变化播报；离线成员后续只同步群资料，不补发这条提示。
//
// ID 不复用「群 ID + 新群主」的确定式：群主可以反复在两人之间转来转去，
// 确定式 ID 会让第二次转让的提示被消息去重吞掉；本消息只落本机、不进
// 同步日志，各节点各自生成不同的 ID 不会互相影响。
func (f *Feature) announceOwnerTransfer(groupID, oldOwner, newOwner string) {
	if newOwner == "" || oldOwner == newOwner {
		return
	}
	f.post(func() {
		if f.chat == nil {
			return
		}
		text := f.deps.I18n.Tf("lanchat.system.transferOwner", "name", f.memberLabel(newOwner))
		msg := Message{
			ID:     "sys-transfer-" + groupID + "-" + strconv.FormatInt(time.Now().UnixNano(), 36),
			ConvID: GroupConvID(groupID),
			From:   systemSender,
			Kind:   MsgKindSystem,
			Text:   text,
			TS:     time.Now(),
			State:  MsgStateReceive,
		}
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			f.logWarn("写入群系统消息", err)
			return
		}
		f.reloadChat()
		f.invalidate()
	})
}

func removeMember(members []string, target string) []string {
	out := make([]string, 0, len(members))
	for _, member := range members {
		if member != target {
			out = append(out, member)
		}
	}
	return out
}

// HandleSyncReq 任意节点都能从本地副本回答增量同步（主节点故障后靠这份副本续号）。
func (f *Feature) HandleSyncReq(since uint64) ([]SyncRecord, uint64) {
	if f.chat == nil {
		return nil, since
	}
	records, upto, err := f.chat.RecordsSince(since, 20)
	if err != nil {
		f.logWarn("读取同步记录", err)
		return nil, since
	}
	return records, upto
}

// HandleSyncResp 应用对端下发的记录。
func (f *Feature) HandleSyncResp(records []SyncRecord, upto uint64) {
	if f.chat == nil {
		return
	}
	cursor, err := f.chat.ApplySync(records, upto, f.ident.NodeID)
	if err != nil {
		f.logWarn("应用同步记录", err)
		return
	}
	if engine := f.currentEngine(); engine != nil {
		engine.SetSyncCursor(cursor)
	}
	f.post(func() {
		if f.viewingConversation(f.activeConv) {
			_ = f.chat.MarkRead(f.activeConv)
		}
		f.reloadChat()
		// 同步应用的历史消息交给 Follow(true) 决定是否跟随，不强制跳底。
	})
}

// SyncCursor 返回本机同步游标，启动时喂给引擎。
func (f *Feature) SyncCursor() uint64 {
	if f.chat == nil {
		return 0
	}
	cursor, err := f.chat.SyncCursor()
	if err != nil {
		return 0
	}
	return cursor
}

// reloadChat 从数据库刷新会话列表与当前会话消息；只在窗口线程调用。
func (f *Feature) reloadChat() {
	if f.chat == nil {
		return
	}
	conversations, err := f.chat.Conversations()
	if err != nil {
		f.toastError(err.Error())
		return
	}
	// 设备互联关闭时不展示文件传输助手会话；联系人里的固定入口会提示先开启。
	if !f.cfg.H5.Enabled {
		kept := conversations[:0]
		for _, conv := range conversations {
			if !strings.HasPrefix(conv.ID, "m:") {
				kept = append(kept, conv)
			}
		}
		conversations = kept
	}
	f.allConversations = conversations
	// 左侧「最近会话」不显示已隐藏（删除会话）的会话，但聊天记录仍保留；
	// 群聊联系人入口改用 allConversations，避免隐藏的群找不到入口。
	visible := make([]Conversation, 0, len(conversations))
	for _, conv := range conversations {
		if !conv.Hidden {
			visible = append(visible, conv)
		}
	}
	f.conversations = visible
	f.convAvatars = nil
	f.groupAvatarCache = nil
	// 机器人头像快照跟着群资料一起刷：消息行、成员行、@ 候选每帧都读它。
	f.refreshBotAvatars()
	// 成员/备注可能变了：@ 渲染用的昵称表跟着失效。
	f.mentionCache = nil
	totalUnread := 0
	for _, conv := range visible {
		totalUnread += conv.Unread
	}
	if old := f.unread.Swap(int64(totalUnread)); old != int64(totalUnread) {
		f.fireUnreadChanged(totalUnread)
	}
	if f.activeConv == "" {
		f.messages = nil
		return
	}
	found := false
	for _, conv := range visible {
		if conv.ID == f.activeConv {
			found = true
			break
		}
	}
	if !found {
		f.activeConv = ""
		f.messages = nil
		f.clearPending()
		return
	}
	messages, err := f.chat.Messages(f.activeConv, 300)
	if err != nil {
		f.toastError(err.Error())
		return
	}
	f.messages = messages
	if f.filesOpen {
		f.loadConvFiles()
	}
	if server := f.currentH5(); server != nil {
		go server.broadcastChanged()
	}
}

// syncDirectTitles 把直聊会话标题校正为对方最新的昵称/备注。
//
// 会话标题只在消息落库时写入（convTitle），对方改昵称后若没有新消息到来，
// 列表与聊天头部会一直显示旧名字（典型是建会话时的 DESKTOP-XXX）。这里在渲染
// 消息页前用实时资料校正，只在真的变化时写库。
func (f *Feature) syncDirectTitles() {
	if f.chat == nil || f.ident.NodeID == "" || len(f.conversations) == 0 {
		return
	}
	peers := make(map[string]PeerView)
	for _, peer := range f.snapshot().Peers {
		peers[peer.NodeID] = peer
	}
	for i := range f.conversations {
		conv := &f.conversations[i]
		if conv.Kind != ConvKindDirect {
			continue
		}
		peerID := DirectPeerID(conv.ID, f.ident.NodeID)
		if peerID == "" {
			continue
		}
		peer, ok := peers[peerID]
		if !ok {
			continue // 对方不在线，保留最后一次已知标题
		}
		title := f.peerLabel(peer)
		if title == "" || title == conv.Title {
			continue
		}
		if err := f.chat.SetConversationTitle(conv.ID, title); err != nil {
			continue
		}
		conv.Title = title
	}
}

func (f *Feature) selectConversation(convID string) {
	f.activeConv = convID
	f.replyTo = nil
	f.resetMention()
	// 进入群会话时顺手对齐一次机器人快照（改名/换头像后其他成员看到的才是新的）。
	if group, ok := f.groupForConv(convID); ok {
		f.alignBotRefs(group)
	}
	// 选区偏移只对当时的正文有意义：换会话就丢掉，下一次 Ctrl+C 别复制到别人的话。
	f.msgSelects = nil
	// 上一条会话没播完的祝福动画也一起清掉，别在新会话里飘。
	f.blessPending, f.blessBursts = nil, nil
	// 检索结果行的选区同理：消息换了，旧偏移没意义。
	f.searchSelects = nil
	// 待发送附件不能跨会话：否则会把上一个会话的图发错人。
	f.clearPending()
	if f.chat != nil {
		// 重新打开隐藏的会话（联系人/通知/群聊入口）：恢复它在最近会话列表里。
		_ = f.chat.UnhideConversation(convID)
		_ = f.chat.MarkRead(convID)
	}
	f.reloadChat()
	f.msgList.ScrollToEnd()
	f.invalidate()
}

// OpenConversation 由系统通知/托盘「打开聊天」调用：切到消息页、选中会话并滚到最新。
//
// convID 为空时只把当前会话滚到底部。必须在窗口线程执行。
func (f *Feature) OpenConversation(convID string) {
	f.tab = tabChat
	if convID != "" && f.chat != nil {
		f.selectConversation(convID)
		return
	}
	f.reloadChat()
	f.msgList.ScrollToEnd()
	f.invalidate()
}

func (f *Feature) startConversation(peerID string) {
	if f.chat == nil || peerID == "" || peerID == f.ident.NodeID {
		return
	}
	f.tab = tabChat
	f.replyTo = nil
	f.msgSelects = nil
	f.clearPending()
	f.activeConv = DirectConvID(f.ident.NodeID, peerID)
	// 会话列表只从数据库读：不先落一条空会话，reloadChat 找不到这个 ID 就会把
	// activeConv 清空，表现成「点了联系人跳到消息页，却什么都没有」。
	known := false
	for _, conv := range f.conversations {
		if conv.ID == f.activeConv {
			known = true
			break
		}
	}
	if !known {
		title := shortNode(peerID)
		if peer, ok := f.peerByID(peerID); ok {
			title = f.peerLabel(peer)
		}
		if err := f.chat.EnsureConversation(Conversation{
			ID:    f.activeConv,
			Kind:  ConvKindDirect,
			Title: title,
		}); err != nil {
			f.toastError(err.Error())
		}
	}
	_ = f.chat.UnhideConversation(f.activeConv)
	_ = f.chat.MarkRead(f.activeConv)
	f.reloadChat()
	f.msgList.ScrollToEnd()
	f.invalidate()
}

// enterSendAt 识别输入框里刚按下的 Enter，返回换行被插入的字节下标。
//
// Viva 的 TextArea 没有 Submitted：Enter 会被平台编辑成换行写进绑定值。
// 对比上一帧文本（绑 ui.Field 时要靠模型缓存的 f.inputSeen，编辑器在帧一开始
// 就含新换行了），若只多出一个换行（删掉它正好等于上一帧），就当作 Enter；
// 下标同时是「按 Enter 那一刻的光标位置」，@ 候选要用它定位替换区间。
// 粘贴多行文本不会命中（换行数变化不止一个）。
func enterSendAt(before, now string) (int, bool) {
	if now == before || strings.Count(now, "\n") != strings.Count(before, "\n")+1 {
		return 0, false
	}
	for i := 0; i < len(now); i++ {
		if now[i] != '\n' {
			continue
		}
		if now[:i]+now[i+1:] == before {
			return i, true
		}
	}
	return 0, false
}

// sendChat 发送输入框内容：先文本、后待发送附件；只有一项时不互相牵连。
func (f *Feature) sendChat() {
	if f.chat == nil || f.activeConv == "" {
		return
	}
	text := strings.TrimSpace(f.inputText())
	if text == "" && len(f.pending) == 0 {
		return
	}
	if len([]rune(text)) > 8000 {
		f.toastError(f.deps.I18n.T("lanchat.chat.tooLong"))
		f.invalidate()
		return
	}
	// 文本先发：引用回复挂它。文本失败就保留附件，避免只发出去一半。
	if text != "" && !f.sendChatText(text) {
		return
	}
	if len(f.pending) == 0 {
		return
	}
	// 没有文本时待回复的引用改挂到第一个附件上。
	f.sendPendingAttachments(text == "")
}

// sendChatText 发送一条文本消息，成功返回 true。
func (f *Feature) sendChatText(text string) bool {
	return f.sendMessageKind(MsgKindText, text, true)
}

// sendMessageKind 发送一条只有正文的消息（文本或骰子），成功返回 true。
//
// clearInput 区分「输入框发送」与「工具栏一键发送」：骰子不该把用户正打到一半的文字清掉。
func (f *Feature) sendMessageKind(kind, text string, clearInput bool) bool {
	self := f.ident.NodeID
	replyID, replyNick, replyText := f.replyMeta()
	msg := Message{
		ID:          newMessageID(self),
		ConvID:      f.activeConv,
		From:        self,
		FromNick:    f.displayNick(),
		Kind:        kind,
		Text:        text,
		ReplyToID:   replyID,
		ReplyToNick: replyNick,
		ReplyToText: replyText,
		TS:          time.Now(),
		State:       MsgStateSent,
	}
	// 结构化 @ 信息：正文仍带 "@昵称"，这两项只是给接收方精确判定用（私聊恒为空）。
	msg.Mentions, msg.MentionAll = f.mentionsFor(f.activeConv, text)
	if !f.deliverMessage(msg) {
		return false
	}
	f.afterSend(kind, text, clearInput)
	return true
}

// deliverMessage 把构造好的消息落库并发出去：设备会话不过网络，群聊发成员，私聊发对端。
//
// 抽出来是为了让「笔记」这类新消息类型复用同一条投递链路（三种会话、错误提示、
// 落库顺序都一致），而不是再抄一份分支。
func (f *Feature) deliverMessage(msg Message) bool {
	if f.chat == nil {
		f.toastError(f.deps.I18n.T("lanchat.chat.dbUnavailable"))
		f.invalidate()
		return false
	}
	// 设备会话（文件传输助手）不过网络，只在本机落库并推给已配对手机。
	if strings.HasPrefix(msg.ConvID, "m:") {
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			f.toastError(err.Error())
			f.invalidate()
			return false
		}
		return true
	}
	engine := f.currentEngine()
	if engine == nil {
		f.toastError(f.deps.I18n.T("lanchat.chat.disabled"))
		f.invalidate()
		return false
	}
	if groupID := GroupIDFromConv(msg.ConvID); groupID != "" {
		group, ok, err := f.chat.Group(groupID)
		if err != nil || !ok {
			f.toastError(f.deps.I18n.T("lanchat.chat.badConversation"))
			f.invalidate()
			return false
		}
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			f.toastError(err.Error())
			f.invalidate()
			return false
		}
		engine.SendGroupMessage(msg, group.Members)
		// 主人自己在群里说的话也走一遍机器人判定：显式 @ 了就该回。
		// 判定内部会挡掉普通闲聊（主人非 @ 的消息不触发，避免自问自答），
		// 这里只负责把消息递进判定入口（botTriggers 的主人豁免只对 @ 放行）。
		f.maybeReplyAsBots(msg)
		return true
	}
	peerID := DirectPeerID(msg.ConvID, f.ident.NodeID)
	if peerID == "" {
		f.toastError(f.deps.I18n.T("lanchat.chat.badConversation"))
		f.invalidate()
		return false
	}
	msg.To = peerID
	msg.ToNick = f.peerNick(peerID)
	if _, err := f.chat.SaveMessage(msg, false); err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return false
	}
	engine.SendMessage(msg)
	return true
}

// afterSend 收尾：清引用/输入、记 @ 候选、放祝福动画、刷新列表并滚到底。
func (f *Feature) afterSend(kind, text string, clearInput bool) {
	f.replyTo = nil
	if clearInput {
		f.setInputText("")
	}
	f.resetMention()
	// 自己发的祝福 emoji 也要有个反馈：接收方看得到动画，发送方不该一片安静。
	if kind == MsgKindText {
		f.pushBlessings(text)
	}
	f.reloadChat()
	f.msgList.ScrollToEnd()
	f.invalidate()
}

// canRevoke 报告这条消息现在还能不能撤销：只有自己发的、未撤销、且在 3 分钟内。
func (f *Feature) canRevoke(msg Message) bool {
	if msg.Revoked || msg.Kind == MsgKindRevoked || msg.From != f.ident.NodeID {
		return false
	}
	return time.Since(msg.TS) <= revokeWindow
}

// revokeMessage 撤销一条自己发出的消息：先落本地标记，再把控制消息发给对端。
func (f *Feature) revokeMessage(msg Message) {
	if f.chat == nil || !f.canRevoke(msg) {
		return
	}
	revoked, changed, err := f.chat.RevokeMessage(msg.ID)
	if err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	if !changed {
		return
	}
	// 撤销不影响未读；只把控制消息送出去，收件方各自动标记。
	f.broadcastRevoke(revoked)
	if f.replyTo != nil && f.replyTo.ID == revoked.ID {
		f.replyTo = nil
	}
	f.toaster.Show(f.deps.I18n.T("lanchat.message.revokedDone"), "", ui.ToastSuccess)
	f.reloadChat()
	f.invalidate()
}

// broadcastRevoke 把撤销作为一条控制消息发给对端；设备会话只在本机生效。
func (f *Feature) broadcastRevoke(target Message) {
	if strings.HasPrefix(target.ConvID, "m:") {
		return
	}
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	ctrl := Message{
		ID:       newMessageID(f.ident.NodeID),
		ConvID:   target.ConvID,
		From:     f.ident.NodeID,
		FromNick: f.displayNick(),
		Kind:     MsgKindRevoked,
		Text:     target.ID,
		TS:       time.Now(),
		State:    MsgStateSent,
	}
	if GroupIDFromConv(target.ConvID) != "" {
		group, ok, err := f.chat.Group(GroupIDFromConv(target.ConvID))
		if err != nil || !ok {
			return
		}
		engine.SendGroupMessage(ctrl, group.Members)
		return
	}
	peerID := DirectPeerID(target.ConvID, f.ident.NodeID)
	if peerID == "" {
		return
	}
	ctrl.To = peerID
	ctrl.ToNick = f.peerNick(peerID)
	engine.SendMessage(ctrl)
}

// applyRevoke 应用对端的撤销控制消息：只改标记，不新增消息、不弹提醒。
func (f *Feature) applyRevoke(ctrl Message) {
	if f.chat == nil {
		return
	}
	// 按控制消息声明的发送方校验：只能撤掉对方自己发的消息。
	if _, changed, err := f.chat.RevokeMessageBy(ctrl.Text, ctrl.From); err != nil {
		f.logWarn("撤销消息", err)
		return
	} else if !changed {
		return
	}
	f.post(func() {
		f.reloadChat()
		f.invalidate()
	})
}

func (f *Feature) peerByID(nodeID string) (PeerView, bool) {
	for _, peer := range f.snapshot().Peers {
		if peer.NodeID == nodeID {
			return peer, true
		}
	}
	return PeerView{}, false
}

func (f *Feature) peerNick(nodeID string) string {
	peer, ok := f.peerByID(nodeID)
	if !ok || peer.Anonymous {
		return ""
	}
	return peer.Nick
}

// displayNick 返回本机对外昵称；匿名模式下留空。
func (f *Feature) displayNick() string {
	if f.cfg.Visibility == VisibilityAnonymous {
		return ""
	}
	return f.cfg.Nickname
}

func newMessageID(self string) string {
	suffix, _ := randomHex()
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return self + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + suffix
}

func newGroupID(self string) string {
	suffix, _ := randomHex()
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return self + "-" + suffix
}

func (f *Feature) groupForConv(convID string) (Group, bool) {
	if f.chat == nil {
		return Group{}, false
	}
	groupID := GroupIDFromConv(convID)
	if groupID == "" {
		return Group{}, false
	}
	group, ok, err := f.chat.Group(groupID)
	if err != nil {
		return Group{}, false
	}
	return group, ok
}

// convDisplayTitle 返回会话标题；匿名节点强制只显示 IP。
func (f *Feature) convDisplayTitle(conv Conversation) string {
	if GroupIDFromConv(conv.ID) != "" {
		return conv.Title
	}
	if strings.HasPrefix(conv.ID, "m:") {
		if strings.TrimSpace(conv.Title) != "" {
			return conv.Title
		}
		return f.deps.I18n.T("lanchat.h5.assistant")
	}
	peerID := DirectPeerID(conv.ID, f.ident.NodeID)
	if alias := f.aliasFor(peerID); alias != "" {
		return alias
	}
	if peer, ok := f.peerByID(peerID); ok && peer.Anonymous && peer.IP != "" {
		return peer.IP
	}
	if strings.TrimSpace(conv.Title) != "" {
		return conv.Title
	}
	return shortNode(peerID)
}

func (f *Feature) createGroup() {
	if f.chat == nil {
		return
	}
	name := strings.TrimSpace(f.groupName)
	if name == "" {
		f.toastError(f.deps.I18n.T("lanchat.group.nameRequired"))
		f.invalidate()
		return
	}
	members := []string{f.ident.NodeID}
	for member := range f.groupPicks {
		if member != f.ident.NodeID {
			members = append(members, member)
		}
	}
	now := time.Now()
	group := Group{
		ID:        newGroupID(f.ident.NodeID),
		Name:      name,
		Owner:     f.ident.NodeID,
		Members:   members,
		Hidden:    f.groupHidden,
		Avatar:    f.groupAvatar,
		CreatedAt: now,
		UpdatedAt: now,
		Rev:       now.UnixMilli(),
	}
	if err := f.applyGroup(group, true); err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	if engine := f.currentEngine(); engine != nil {
		engine.SendGroupOp(groupOpMsg{Op: GroupOpCreate, Actor: f.ident.NodeID, Group: group}, nil)
	}
	f.groupCreating = false
	f.groupName = ""
	f.groupPicks = nil
	f.groupHidden = false
	f.groupAvatar = ""
	f.tab = tabChat
	// 新建群后目标会话变了：先前的待发送附件不再适用。
	f.clearPending()
	f.activeConv = GroupConvID(group.ID)
	f.reloadChat()
	f.invalidate()
}

func (f *Feature) inviteMembers() {
	convID := f.activeConv
	if f.groupDialogConv != "" {
		convID = f.groupDialogConv
	}
	group, ok := f.groupForConv(convID)
	if !ok {
		return
	}
	added := make([]string, 0, len(f.invitePicks))
	for member := range f.invitePicks {
		if !group.HasMember(member) {
			group.Members = append(group.Members, member)
			added = append(added, member)
		}
	}
	if len(added) == 0 {
		f.invitePicks = nil
		f.invalidate()
		return
	}
	group.Rev = time.Now().UnixMilli()
	group.UpdatedAt = time.Now()
	if err := f.applyGroup(group, true); err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	if engine := f.currentEngine(); engine != nil {
		engine.SendGroupOp(groupOpMsg{
			Op:    GroupOpInvite,
			Actor: f.ident.NodeID,
			Group: Group{ID: group.ID, Members: added},
		}, nil)
	}
	f.invitePicks = nil
	f.reloadChat()
	f.invalidate()
}

func (f *Feature) leaveGroup() {
	group, ok := f.groupForConv(f.activeConv)
	if !ok {
		return
	}
	group.Members = removeMember(group.Members, f.ident.NodeID)
	group.Rev = time.Now().UnixMilli()
	group.UpdatedAt = time.Now()
	if err := f.applyGroup(group, true); err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	if engine := f.currentEngine(); engine != nil {
		engine.SendGroupOp(groupOpMsg{Op: GroupOpLeave, Actor: f.ident.NodeID, Group: Group{ID: group.ID}}, nil)
	}
	f.activeConv = ""
	f.messages = nil
	f.leaveConfirm = false
	f.settingsOpen = false
	f.membersOpen = false
	f.groupDialogConv = ""
	f.clearPending()
	f.reloadChat()
	f.invalidate()
}

func (f *Feature) logWarn(op string, err error) {
	if f.deps.Log != nil {
		f.deps.Log.Warn("局域网聊天", "op", op, "err", err)
	}
}

// submitGroupOp 乐观落库一条群管理操作，再交给主节点盖章广播。
//
// 与建群/邀请同一套路：本机先改本地副本让界面立刻响应，主节点返回的
// 权威版本随后覆盖；失败时 error 写进群设置弹窗。
//
// 主节点的处理结果会异步回来（见 Engine.SendGroupOp）：失败时把原因写进
// groupErr 并回滚本机的乐观改动，让「点了没反应」变成一条看得见的错误。
func (f *Feature) submitGroupOp(group Group, op string, payload Group) bool {
	group.Rev = time.Now().UnixMilli()
	group.UpdatedAt = time.Now()
	// 乐观改动前的旧资料：主节点拒绝时用它回滚，否则界面上会留下一个
	// 「看起来加进去了、实际主节点没认」的假状态。
	before, hadBefore := f.groupForConv(GroupConvID(group.ID))
	if err := f.applyGroup(group, true); err != nil {
		f.groupErr = err.Error()
		f.invalidate()
		return false
	}
	if engine := f.currentEngine(); engine != nil {
		payload.ID = group.ID
		engine.SendGroupOp(groupOpMsg{Op: op, Actor: f.ident.NodeID, Group: payload},
			func(ok bool, reason string) {
				f.post(func() { f.onGroupOpResult(group.ID, op, before, hadBefore, ok, reason) })
			})
	}
	f.groupErr = ""
	f.reloadChat()
	f.invalidate()
	return true
}

// onGroupOpResult 处理主节点的群操作回执（在窗口线程执行）。
func (f *Feature) onGroupOpResult(groupID, op string, before Group, hadBefore, ok bool, reason string) {
	if ok {
		if op == GroupOpTransfer {
			oldOwner := ""
			if hadBefore {
				oldOwner = before.Owner
			}
			// 发起方的乐观副本已经是新群主，HandleGroupState 不会再播报，
			// 所以这条系统提示由成功回执补上（每个节点只播一次）。
			if f.chat != nil {
				if current, exists, err := f.chat.Group(groupID); err == nil && exists && current.Owner != oldOwner {
					f.announceOwnerTransfer(groupID, oldOwner, current.Owner)
				}
			}
			f.toaster.Show(f.deps.I18n.T("lanchat.group.transferDone"), "", ui.ToastSuccess)
			f.reloadChat()
			f.invalidate()
		}
		return
	}
	// 回滚本机的乐观改动：主节点没认，本机就不该保留这份资料。
	if hadBefore {
		if err := f.applyGroup(before, false); err != nil {
			f.logWarn("回滚群资料", err)
		}
	}
	text := f.deps.I18n.T("lanchat.group.opNoResponse")
	if reason != "" {
		text = reason
	}
	if f.groupDialogConv == GroupConvID(groupID) {
		f.groupErr = text
	}
	// 机器人相关的失败也要能在页面上看到（成员弹窗之外的入口同样适用）。
	f.toaster.Show(text, "", ui.ToastError)
	f.reloadChat()
	f.invalidate()
}

// alignBotRefs 让群资料里的机器人快照跟本机的机器人配置对齐。
//
// 机器人的名字/头像在 AI 助手页改掉后，群资料里还是旧快照（其他成员看到旧名字）。
// 由主人本机在「打开该群」时比对一次，不一致就发一条 updateBot 对齐——不需要
// aichat 反过来调 lanchat，也就不会踩 feature 互 import 的禁区（计划 §4.5）。
//
// 只对齐自己创建的机器人；同一个群每次会话只尝试一次（botAlignTried），
// 避免主节点一直拒绝时每帧都发一遍。
func (f *Feature) alignBotRefs(group Group) {
	if len(group.Bots) == 0 || f.deps.Bots == nil {
		return
	}
	owned := make(map[string]core.AIBot, len(group.Bots))
	for _, bot := range f.myBots() {
		owned[bot.ID] = bot
	}
	if len(owned) == 0 {
		return
	}
	if f.botAlignTried == nil {
		f.botAlignTried = map[string]bool{}
	}
	for _, ref := range group.Bots {
		if ref.Owner != f.ident.NodeID {
			continue
		}
		bot, ok := owned[ref.ID]
		if !ok {
			continue
		}
		name := strings.TrimSpace(bot.Name)
		avatar := strings.TrimSpace(bot.Avatar)
		if (name == "" || name == ref.Name) && avatar == ref.Avatar {
			continue
		}
		key := group.ID + "/" + ref.ID
		if f.botAlignTried[key] {
			continue
		}
		f.botAlignTried[key] = true
		patch := BotRef{ID: ref.ID, Name: name, Avatar: avatar, Triggers: ref.Triggers}
		payload := Group{ID: group.ID, Bots: []BotRef{patch}}
		if engine := f.currentEngine(); engine != nil {
			engine.SendGroupOp(groupOpMsg{Op: GroupOpUpdateBot, Actor: f.ident.NodeID, Group: payload}, nil)
		}
	}
}

// GroupOpRejectReason 给出群操作被拒的原因（主节点调用，随回执发给发起方）。
//
// 只在 HandleGroupOp 返回空群时被问：这里不重复整套权限校验，只挑出用户
// 最容易撞上的几种情况说清楚，剩下的给一句通用提示。
func (f *Feature) GroupOpRejectReason(op groupOpMsg) string {
	i18n := f.deps.I18n
	group, ok, err := f.chat.Group(op.Group.ID)
	if err != nil || !ok {
		return i18n.T("lanchat.group.opNoGroup")
	}
	switch op.Op {
	case GroupOpTransfer:
		if !group.HasMember(op.Actor) {
			return i18n.T("lanchat.group.opNotMember")
		}
		if group.Disbanded {
			return i18n.T("lanchat.group.transferDisbanded")
		}
		target := strings.TrimSpace(op.Group.Owner)
		// 与 HandleGroupOp 同一判定：本机乐观副本已把群主改成目标时，原群主
		// 看起来已不是群主，不能因此误报「只有群主可以转让」。
		if !group.IsOwner(op.Actor) && group.Owner != target {
			return i18n.T("lanchat.group.transferNotOwner")
		}
		if target == "" || !group.HasMember(target) {
			return i18n.T("lanchat.group.transferTargetNotMember")
		}
		if target == op.Actor {
			return i18n.T("lanchat.group.transferToSelf")
		}
	case GroupOpInviteBot:
		if !group.HasMember(op.Actor) {
			return i18n.T("lanchat.group.opNotMember")
		}
		for _, bot := range op.Group.Bots {
			if bot.ID == "" {
				continue
			}
			if bot.Owner != op.Actor {
				return i18n.T("lanchat.bot.notOwner")
			}
			if group.HasBot(bot.ID) {
				return i18n.T("lanchat.bot.alreadyInGroup")
			}
		}
	case GroupOpUpdateBot:
		if !group.HasMember(op.Actor) {
			return i18n.T("lanchat.group.opNotMember")
		}
		for _, patch := range op.Group.Bots {
			ref, exists := group.Bot(patch.ID)
			if !exists {
				return i18n.T("lanchat.bot.notInGroup")
			}
			if ref.Owner != op.Actor {
				return i18n.T("lanchat.bot.notOwner")
			}
		}
	case GroupOpKickBot:
		if !group.HasMember(op.Actor) {
			return i18n.T("lanchat.group.opNotMember")
		}
		for _, target := range op.Group.Bots {
			ref, exists := group.Bot(target.ID)
			if !exists {
				return i18n.T("lanchat.bot.notInGroup")
			}
			if !group.IsOwner(op.Actor) && ref.Owner != op.Actor {
				return i18n.T("lanchat.bot.notOwner")
			}
		}
	}
	return i18n.T("lanchat.group.opRejected")
}

// transferGroupOwner 群主把群主转让给另一名成员。
//
// 权限在两头都查：这里只允许群主本人发起，主节点 HandleGroupOp 再校验一次；
// 先乐观把本机副本的 Owner 改成目标（界面立刻换徽标），失败时由
// onGroupOpResult 用旧资料回滚并提示原因。
func (f *Feature) transferGroupOwner(nodeID string) {
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || group.Disbanded || !group.IsOwner(f.ident.NodeID) ||
		nodeID == "" || nodeID == f.ident.NodeID || !group.HasMember(nodeID) {
		return
	}
	// 主节点必须认识 transfer op：旧主节点会直接拒绝，提前拦住并说明原因。
	if gate := f.transferGroupGate(); !gate.ok {
		f.groupErr = f.transferGateMessage(gate)
		f.transferConfirm = ""
		f.invalidate()
		return
	}
	group.Owner = nodeID
	f.transferConfirm = ""
	f.submitGroupOp(group, GroupOpTransfer, Group{Owner: nodeID})
}

// renameGroup 群主修改群名称。
func (f *Feature) renameGroup(name string) {
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || !group.IsOwner(f.ident.NodeID) {
		return
	}
	name = strings.TrimSpace(name)
	if name == "" {
		f.groupErr = f.deps.I18n.T("lanchat.group.nameRequired")
		f.invalidate()
		return
	}
	if name == group.Name {
		f.groupErr = ""
		return
	}
	group.Name = name
	f.submitGroupOp(group, GroupOpRename, Group{Name: name})
}

// setGroupAnnouncement 群主修改群公告。
func (f *Feature) setGroupAnnouncement(text string) {
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || !group.IsOwner(f.ident.NodeID) {
		return
	}
	text = strings.TrimSpace(text)
	if text == group.Announcement {
		f.groupErr = ""
		return
	}
	group.Announcement = text
	f.submitGroupOp(group, GroupOpAnnounce, Group{Announcement: text})
}

// kickGroupMember 群主移除一名成员。
func (f *Feature) kickGroupMember(nodeID string) {
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || !group.IsOwner(f.ident.NodeID) || nodeID == "" || nodeID == group.Owner {
		return
	}
	group.Members = removeMember(group.Members, nodeID)
	f.kickConfirm = ""
	f.submitGroupOp(group, GroupOpKick, Group{Members: []string{nodeID}})
}

// disbandGroup 群主解散群：清空成员，所有节点上的会话随之隐藏。
func (f *Feature) disbandGroup() {
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || !group.IsOwner(f.ident.NodeID) {
		return
	}
	group.Disbanded = true
	group.Members = nil
	if !f.submitGroupOp(group, GroupOpDisband, Group{}) {
		return
	}
	f.settingsOpen = false
	f.membersOpen = false
	f.disbandConfirm = false
	if GroupIDFromConv(f.activeConv) == group.ID {
		f.activeConv = ""
		f.messages = nil
		f.clearPending()
	}
	f.reloadChat()
	f.invalidate()
}

// joinPublicGroup 自助加入一个公开群：本机乐观落库，主节点校验后广播权威资料。
func (f *Feature) joinPublicGroup(group Group) {
	if f.chat == nil || group.ID == "" || group.Hidden || group.Disbanded || group.HasMember(f.ident.NodeID) {
		return
	}
	if f.currentEngine() == nil {
		f.toastError(f.deps.I18n.T("lanchat.chat.disabled"))
		f.invalidate()
		return
	}
	group.Members = append(group.Members, f.ident.NodeID)
	if !f.submitGroupOp(group, GroupOpJoin, Group{}) {
		f.toastError(f.groupErr)
		f.groupErr = ""
		return
	}
	f.tab = tabChat
	f.activeConv = GroupConvID(group.ID)
	// 重新加入此前删除过的群：清掉隐藏标记，会话回到最近列表。
	_ = f.chat.UnhideConversation(f.activeConv)
	f.clearPending()
	f.reloadChat()
	f.msgList.ScrollToEnd()
	f.invalidate()
}

// publicGroups 返回可自助加入的公开群（未加入、未解散、非隐藏）。
func (f *Feature) publicGroups() []Group {
	if f.chat == nil {
		return nil
	}
	groups, err := f.chat.Groups()
	if err != nil {
		return nil
	}
	out := make([]Group, 0, len(groups))
	for _, group := range groups {
		if group.Disbanded || group.Hidden || group.HasMember(f.ident.NodeID) {
			continue
		}
		out = append(out, group)
	}
	return out
}

// setGroupVisibility 群主切换公开/隐藏。
func (f *Feature) setGroupVisibility(hidden bool) {
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || !group.IsOwner(f.ident.NodeID) || group.Hidden == hidden {
		return
	}
	group.Hidden = hidden
	f.submitGroupOp(group, GroupOpVisibility, Group{Hidden: hidden})
}

// setGroupAvatar 群主选择预设群头像。
func (f *Feature) setGroupAvatar(preset string) {
	group, ok := f.groupForConv(f.groupDialogConv)
	if !ok || !group.IsOwner(f.ident.NodeID) || !isPresetAvatar(preset) || group.Avatar == preset {
		return
	}
	group.Avatar = preset
	f.submitGroupOp(group, GroupOpAvatar, Group{Avatar: preset})
}

// setGroupAvatarImage 群主设置自定义群头像（裁剪后的 256×256 PNG）。
// 返回是否真正提交了变更（非群主/群不存在/图片非法时为 false）。
func (f *Feature) setGroupAvatarImage(groupConv string, data []byte) bool {
	group, ok := f.groupForConv(groupConv)
	if !ok || !group.IsOwner(f.ident.NodeID) {
		return false
	}
	if _, valid := decodeGroupAvatarImage(groupAvatarImageValue(data)); !valid {
		return false
	}
	value := groupAvatarImageValue(data)
	if group.Avatar == value {
		return true
	}
	group.Avatar = value
	return f.submitGroupOp(group, GroupOpAvatar, Group{Avatar: value})
}

// startReply 记录待引用的消息快照，并把焦点交回输入框。
func (f *Feature) startReply(msg Message) {
	snapshot := msg
	f.replyTo = &snapshot
	f.focusComposer = true
	f.invalidate()
}

// replyMeta 返回待引用消息的 ID/显示名/摘要。
//
// 显示名必须是能过网络的公开昵称：本机备注（Aliases）只属于本机，
// 写进 ReplyToNick 会随消息发给对方或群成员，等于把自己的通讯录泄出去。
func (f *Feature) replyMeta() (id, nick, text string) {
	if f.replyTo == nil {
		return "", "", ""
	}
	msg := *f.replyTo
	return msg.ID, f.replyWireName(msg), f.replyPreview(msg)
}

// replyWireName 返回可以写进网络消息的发送人显示名。
//
// 与 senderName 的唯一区别是**绝不使用本机备注**：备注是「我给对方起的名字」，
// 不是对方公开的身份。机器人名、昵称与匿名节点的 IP 都是公开/对端自知的信息。
func (f *Feature) replyWireName(msg Message) string {
	if msg.Bot != nil {
		if name := strings.TrimSpace(msg.Bot.Name); name != "" {
			return name
		}
	}
	if msg.From == f.ident.NodeID {
		return f.displayNick()
	}
	if peer, ok := f.peerByID(msg.From); ok {
		if peer.Anonymous {
			// 群聊里连 IP 也不能写进引用块：那是所有成员都能看到的隐私。
			if GroupIDFromConv(f.activeConv) != "" {
				return ""
			}
			if peer.IP != "" {
				return peer.IP
			}
			return ""
		}
		if name := strings.TrimSpace(peer.Nick); name != "" {
			return name
		}
	}
	if name := strings.TrimSpace(msg.FromNick); name != "" {
		return name
	}
	return shortNode(msg.From)
}

// replyPreview 生成引用块的单行摘要，最多 120 个字符。
func (f *Feature) replyPreview(msg Message) string {
	text := strings.TrimSpace(msg.Text)
	if text == "" && msg.File != nil {
		if msg.Kind == MsgKindImage {
			text = f.deps.I18n.T("lanchat.message.image")
		} else {
			text = msg.File.Name
		}
	}
	if text == "" {
		text = f.deps.I18n.T("lanchat.message.empty")
	}
	runes := []rune(text)
	if len(runes) > 120 {
		text = string(runes[:120]) + "…"
	}
	return text
}

// copyMessage 复制消息正文；文件消息优先复制本机路径。
func (f *Feature) copyMessage(msg Message) {
	text := strings.TrimSpace(msg.Text)
	if msg.File != nil {
		if strings.TrimSpace(msg.File.LocalPath) != "" {
			text = msg.File.LocalPath
		} else {
			text = msg.File.Name
		}
	}
	if text == "" {
		return
	}
	if err := clip.SetClipboardText(text); err != nil {
		f.toastError(f.deps.I18n.Tf("lanchat.copyFailed", "err", err.Error()))
	} else {
		f.toaster.Show(f.deps.I18n.T("lanchat.message.copied"), "", ui.ToastSuccess)
	}
	f.invalidate()
}

// favoriteMessage 把一条消息整理成 Markdown 投递给笔记。
func (f *Feature) favoriteMessage(msg Message) {
	if f.chat == nil {
		return
	}
	convTitle := "聊天"
	for _, conv := range f.conversations {
		if conv.ID == msg.ConvID {
			convTitle = f.convDisplayTitle(conv)
			break
		}
	}
	title := "聊天记录 " + convTitle + " " + msg.TS.Local().Format("2006-01-02 15:04")
	sender := msg.FromNick
	if msg.From == f.ident.NodeID {
		sender = f.displayNick()
	}
	if strings.TrimSpace(sender) == "" {
		sender = shortNode(msg.From)
	}
	var body string
	if msg.File != nil {
		body = "- 文件：" + msg.File.Name + "（" + humanFileSize(msg.File.Size) + "）"
		if msg.File.LocalPath != "" {
			body += "\n- 本机路径：" + msg.File.LocalPath
		}
	} else {
		body = msg.Text
	}
	content := "## " + title + "\n\n- 发送人：" + sender + "\n- 时间：" + msg.TS.Local().Format("2006-01-02 15:04:05") + "\n\n" + body + "\n"
	if err := handoff.Send("notes", handoff.Payload{Kind: "markdown", Title: title, Text: content}); err != nil {
		f.toastError(f.deps.I18n.T("lanchat.favoriteFailed") + ": " + err.Error())
		f.invalidate()
		return
	}
	f.noticeText = f.deps.I18n.T("lanchat.favoriteDone")
	f.invalidate()
}

// ---------- 机器人成员 ----------

// inviteBot 把「我创建的」机器人拉进群：本机先落库让界面立刻响应，再交主节点盖章。
//
// 权限在两头都查：这里只允许自己创建的（需求原文），主节点 HandleGroupOp 再校验一次
// bot.Owner == op.Actor——否则改个客户端就能把别人的机器人塞进群。
func (f *Feature) inviteBot(bot core.AIBot) {
	convID := f.activeConv
	if f.groupDialogConv != "" {
		convID = f.groupDialogConv
	}
	group, ok := f.groupForConv(convID)
	if !ok || group.Disbanded {
		return
	}
	if group.HasBot(bot.ID) {
		return
	}
	// UI 已经把按钮置灰了，这里再兜一层：直接改界面状态/快捷键也要拦住。
	if gate := f.botGroupGate(group); !gate.ok {
		reason := f.deps.I18n.Tf("lanchat.bot.leaderTooOld", "name", gate.label, "version", botGroupMinVersion)
		if gate.unknown {
			reason = f.deps.I18n.T("lanchat.bot.leaderUnknown")
		}
		f.groupErr = reason
		f.toaster.Show(f.deps.I18n.T("lanchat.bot.leaderTooOldShort"), "", ui.ToastError)
		f.invalidate()
		return
	}
	ref := BotRef{
		ID:     bot.ID,
		Name:   bot.Name,
		Avatar: bot.Avatar,
		Owner:  f.ident.NodeID,
	}
	group.Bots = append(group.Bots, ref)
	if !f.submitGroupOp(group, GroupOpInviteBot, Group{ID: group.ID, Bots: []BotRef{ref}}) {
		return
	}
	f.toaster.Show(f.deps.I18n.Tf("lanchat.bot.invited", "name", bot.Name), "", ui.ToastSuccess)
}

// setBotTriggers 改本群的触发方式覆盖；空 = 跟随机器人默认。
func (f *Feature) setBotTriggers(botID string, triggers []string) {
	convID := f.groupDialogConv
	if convID == "" {
		convID = f.activeConv
	}
	group, ok := f.groupForConv(convID)
	if !ok {
		return
	}
	index := -1
	for i, ref := range group.Bots {
		if ref.ID == botID {
			index = i
			break
		}
	}
	if index < 0 || group.Bots[index].Owner != f.ident.NodeID {
		f.groupErr = f.deps.I18n.T("lanchat.bot.notOwner")
		f.invalidate()
		return
	}
	if gate := f.botGroupGate(group); !gate.ok {
		if gate.unknown {
			f.groupErr = f.deps.I18n.T("lanchat.bot.leaderUnknown")
		} else {
			f.groupErr = f.deps.I18n.Tf("lanchat.bot.leaderTooOld", "name", gate.label, "version", botGroupMinVersion)
		}
		f.invalidate()
		return
	}
	group.Bots[index].Triggers = triggers
	patch := BotRef{ID: botID, Name: group.Bots[index].Name, Avatar: group.Bots[index].Avatar, Triggers: triggers}
	if !f.submitGroupOp(group, GroupOpUpdateBot, Group{ID: group.ID, Bots: []BotRef{patch}}) {
		return
	}
	f.botRuleOpen = false
	f.toaster.Show(f.deps.I18n.T("lanchat.bot.ruleSaved"), "", ui.ToastSuccess)
}

// kickBot 移除机器人：群主或创建者。
func (f *Feature) kickBot(botID, name string) {
	convID := f.groupDialogConv
	if convID == "" {
		convID = f.activeConv
	}
	group, ok := f.groupForConv(convID)
	if !ok {
		return
	}
	ref, exists := group.Bot(botID)
	if !exists {
		return
	}
	if !group.IsOwner(f.ident.NodeID) && ref.Owner != f.ident.NodeID {
		f.groupErr = f.deps.I18n.T("lanchat.bot.notOwner")
		f.invalidate()
		return
	}
	bots := make([]BotRef, 0, len(group.Bots))
	for _, item := range group.Bots {
		if item.ID != botID {
			bots = append(bots, item)
		}
	}
	group.Bots = bots
	if !f.submitGroupOp(group, GroupOpKickBot, Group{ID: group.ID, Bots: []BotRef{{ID: botID}}}) {
		return
	}
	f.botKickConfirm = ""
	f.toaster.Show(f.deps.I18n.Tf("lanchat.bot.removed", "name", name), "", ui.ToastSuccess)
}

// refreshBotAvatars 缓存「机器人 ID → 头像字符」。
//
// 头像/成员行每帧都要画，不能为了一个 emoji 去查库：这里在消息重载时整体刷一次。
func (f *Feature) refreshBotAvatars() {
	if f.chat == nil {
		return
	}
	groups, err := f.chat.Groups()
	if err != nil {
		return
	}
	avatars := make(map[string]string, len(groups))
	for _, group := range groups {
		for _, bot := range group.Bots {
			if avatar := strings.TrimSpace(bot.Avatar); avatar != "" {
				avatars[bot.ID] = avatar
			}
		}
	}
	f.botAvatars = avatars
}
