package lanchat

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corestore "github.com/xucux/devbox/internal/core/store"
)

// bbolt 桶名；lanchat.db 与 data.db 完全隔离（D-24）。
const (
	bucketMessages = "messages"
	bucketMsgIDs   = "msgids"
	bucketConvs    = "convs"
	bucketGroups   = "groups"
	bucketSync     = "sync"
	bucketSyncIDs  = "syncids"
	bucketInbox    = "inbox"
	bucketMeta     = "meta"

	metaSeq        = "seq"
	metaSyncCursor = "syncCursor"
)

var errNoChatStore = errors.New("聊天数据库不可用")

// ChatStore 是 lanchat.db 的读写封装。
//
// 只做数据，不碰 UI；网络 goroutine 与窗口线程都会调用，bbolt 自己保证
// 并发安全（单写多读）。
type ChatStore struct {
	db        *corestore.DB
	self      string
	pruneMu   sync.Mutex
	lastPrune time.Time
}

// NewChatStore 构造存储；db 可为 nil（页面显示不可用）。
func NewChatStore(db *corestore.DB, self string) *ChatStore {
	return &ChatStore{db: db, self: self}
}

// Available 报告数据库是否可用。
func (s *ChatStore) Available() bool { return s != nil && s.db != nil }

// SaveMessage 保存一条消息并更新会话；已存在同 ID 时返回 false。
func (s *ChatStore) SaveMessage(msg Message, incrementUnread bool) (bool, error) {
	if !s.Available() {
		return false, errNoChatStore
	}
	if msg.TS.IsZero() {
		msg.TS = time.Now()
	}
	var inserted bool
	err := s.db.Update(func(tx *corestore.Tx) error {
		var err error
		inserted, err = s.saveMessageTx(tx, msg, incrementUnread)
		return err
	})
	return inserted, err
}

func (s *ChatStore) saveMessageTx(tx *corestore.Tx, msg Message, incrementUnread bool) (bool, error) {
	messages, err := tx.CreateBucket(bucketMessages)
	if err != nil {
		return false, err
	}
	ids, err := tx.CreateBucket(bucketMsgIDs)
	if err != nil {
		return false, err
	}
	convs, err := tx.CreateBucket(bucketConvs)
	if err != nil {
		return false, err
	}
	if ids.Get(msg.ID) != nil {
		return false, nil
	}

	raw, err := json.Marshal(msg)
	if err != nil {
		return false, fmt.Errorf("序列化消息失败: %w", err)
	}
	key := messageKey(msg)
	if err := messages.Put(key, raw); err != nil {
		return false, err
	}
	if err := ids.Put(msg.ID, []byte(key)); err != nil {
		return false, err
	}

	conv := Conversation{ID: msg.ConvID, Kind: ConvKindDirect}
	if GroupIDFromConv(msg.ConvID) != "" {
		conv.Kind = ConvKindGroup
	} else if strings.HasPrefix(msg.ConvID, "m:") {
		conv.Kind = ConvKindDevice
	}
	if rawConv := convs.Get(msg.ConvID); rawConv != nil {
		if err := json.Unmarshal(rawConv, &conv); err != nil {
			conv = Conversation{ID: msg.ConvID, Kind: ConvKindDirect}
		}
	}
	if conv.Kind == "" {
		conv.Kind = ConvKindDirect
	}
	// 新消息把从「最近会话」移除的会话带回列表，旧历史保持可读。
	conv.Hidden = false
	if title := s.convTitle(msg); title != "" {
		conv.Title = title
	}
	if conv.LastAt.IsZero() || !msg.TS.Before(conv.LastAt) {
		conv.LastText = previewText(msg)
		conv.LastAt = msg.TS
	}
	if conv.UpdatedAt.IsZero() || msg.TS.After(conv.UpdatedAt) {
		conv.UpdatedAt = msg.TS
	}
	if incrementUnread {
		conv.Unread++
		// 「@我」计数与未读同一个事务：分开写会出现「红点变了、@ 角标没变」的半截状态。
		// 这里只认结构化字段；旧客户端发来的消息没有字段，由页面层按昵称匹配后补记（MarkMention）。
		if s.mentionedMe(msg) {
			conv.Mentions++
		}
	}
	rawConv, err := json.Marshal(conv)
	if err != nil {
		return false, fmt.Errorf("序列化会话失败: %w", err)
	}
	if err := convs.Put(conv.ID, rawConv); err != nil {
		return false, err
	}
	return true, nil
}

// Messages 返回某会话最近的 limit 条消息，按时间升序。
//
// 倒序游标扫描：只反序列化真正要的 limit 条，不再全量扫完整个桶再截断
// （大群会话上千条、每条带缩略图时，全量反序列化一次就是十几 MB 临时对象）。
func (s *ChatStore) Messages(convID string, limit int) ([]Message, error) {
	if !s.Available() {
		return nil, errNoChatStore
	}
	var out []Message
	err := s.db.View(func(tx *corestore.Tx) error {
		bucket := tx.Bucket(bucketMessages)
		prefix := convID + "|"
		return bucket.EachPrefixDesc(prefix, limit, func(_ string, val []byte) error {
			var msg Message
			if err := json.Unmarshal(val, &msg); err == nil {
				out = append(out, msg)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	// 游标是新的在前，接口约定是时间升序。
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	return out, nil
}

// Files 返回某会话的文件/图片消息，按时间倒序（最近的在前）。
//
// 同样走倒序游标：凑够 limit 条文件消息就停，不把整段历史读进内存。
func (s *ChatStore) Files(convID string, limit int) ([]Message, error) {
	if !s.Available() {
		return nil, errNoChatStore
	}
	var out []Message
	err := s.db.View(func(tx *corestore.Tx) error {
		bucket := tx.Bucket(bucketMessages)
		prefix := convID + "|"
		return bucket.EachPrefixDesc(prefix, 0, func(_ string, val []byte) error {
			var msg Message
			if err := json.Unmarshal(val, &msg); err != nil || msg.File == nil {
				return nil
			}
			out = append(out, msg)
			if limit > 0 && len(out) >= limit {
				return corestore.ErrStop
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SearchMessages 在一个会话里检索消息：关键字匹配正文与文件名（不区分大小写），
// 时间范围 [from, to]（零值表示该侧无界），按时间倒序（新→旧）返回，最多 limit 条。
// query 为空表示只按时间过滤。
func (s *ChatStore) SearchMessages(convID, query string, from, to time.Time, limit int) ([]Message, error) {
	if !s.Available() {
		return nil, errNoChatStore
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var out []Message
	err := s.db.View(func(tx *corestore.Tx) error {
		bucket := tx.Bucket(bucketMessages)
		prefix := convID + "|"
		return bucket.Each(func(key string, val []byte) error {
			if !strings.HasPrefix(key, prefix) {
				return nil
			}
			var msg Message
			if err := json.Unmarshal(val, &msg); err != nil {
				return nil
			}
			if !msg.TS.IsZero() {
				if !from.IsZero() && msg.TS.Before(from) {
					return nil
				}
				if !to.IsZero() && msg.TS.After(to) {
					return nil
				}
			}
			if query != "" && !messageMatches(&msg, query) {
				return nil
			}
			out = append(out, msg)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	// Each 按 key 升序（key 含时间），倒序 = 新的在前。
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// messageMatches 报告消息是否命中检索关键字：正文、文件名与引用文本都参与匹配。
func messageMatches(msg *Message, lowerQuery string) bool {
	fields := []string{msg.Text}
	if msg.File != nil {
		fields = append(fields, msg.File.Name)
	}
	if msg.Note != nil {
		// 笔记正文也参与检索：搜「笔记里写过的一句话」比搜标题有用得多。
		fields = append(fields, msg.Note.Title, msg.Note.Body)
	}
	if msg.ReplyToText != "" {
		fields = append(fields, msg.ReplyToText)
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), lowerQuery) {
			return true
		}
	}
	return false
}

// DeleteMessages 删除一个会话里时间落在 [from, to] 的消息（含边界），
// 同步清掉 msgids 索引，返回删除条数。from/to 零值表示该侧无界；
// 清空整个会话时把未读计数归零。物理删除，不可恢复。
func (s *ChatStore) DeleteMessages(convID string, from, to time.Time) (int, error) {
	if !s.Available() {
		return 0, errNoChatStore
	}
	var deleted int
	err := s.db.Update(func(tx *corestore.Tx) error {
		messages, err := tx.CreateBucket(bucketMessages)
		if err != nil {
			return err
		}
		ids, err := tx.CreateBucket(bucketMsgIDs)
		if err != nil {
			return err
		}
		convs, err := tx.CreateBucket(bucketConvs)
		if err != nil {
			return err
		}
		// bbolt 的游标遍历中删除自身桶的 key 不安全：先收集，遍历完再删。
		var doomed []string
		var revoked []string
		prefix := convID + "|"
		err = messages.Each(func(key string, val []byte) error {
			if !strings.HasPrefix(key, prefix) {
				return nil
			}
			var msg Message
			if err := json.Unmarshal(val, &msg); err != nil {
				return nil
			}
			if !msg.TS.IsZero() {
				if !from.IsZero() && msg.TS.Before(from) {
					return nil
				}
				if !to.IsZero() && msg.TS.After(to) {
					return nil
				}
			}
			doomed = append(doomed, key)
			revoked = append(revoked, msg.ID)
			return nil
		})
		if err != nil {
			return err
		}
		for i, key := range doomed {
			if err := messages.Delete(key); err != nil {
				return err
			}
			if err := ids.Delete(revoked[i]); err != nil {
				return err
			}
		}
		deleted = len(doomed)
		if deleted == 0 {
			return nil
		}
		// 全范围清除（from/to 均无界）时该会话必然已空：会话 key 全部带本会话
		// 前缀且都被收集删除了。此时未读计数失去意义，归零；部分清除保持原值。
		if from.IsZero() && to.IsZero() {
			if raw := convs.Get(convID); raw != nil {
				var conv Conversation
				if err := json.Unmarshal(raw, &conv); err == nil && conv.Unread != 0 {
					conv.Unread = 0
					updated, err := json.Marshal(conv)
					if err != nil {
						return err
					}
					return convs.Put(convID, updated)
				}
			}
		}
		return nil
	})
	return deleted, err
}

// HideConversation 把会话从本机「最近会话」列表移除（逻辑隐藏，保留全部聊天记录）。
//
// 只在会话项上置 Hidden 并清掉未读/提及计数：messages 与 msgids 索引保持不动，
// 对方与本机群资料、同步日志也不受影响。重新打开或收到新消息时由
// UnhideConversation / saveMessageTx 清除隐藏标记，旧历史照常可见。
func (s *ChatStore) HideConversation(convID string) error {
	if !s.Available() {
		return errNoChatStore
	}
	if convID == "" {
		return nil
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		convs := tx.Bucket(bucketConvs)
		if convs == nil {
			return nil
		}
		raw := convs.Get(convID)
		if raw == nil {
			return nil
		}
		var conv Conversation
		if err := json.Unmarshal(raw, &conv); err != nil {
			return nil
		}
		if conv.Hidden && conv.Unread == 0 && conv.Mentions == 0 {
			return nil
		}
		conv.Hidden = true
		conv.Unread = 0
		conv.Mentions = 0
		updated, err := json.Marshal(conv)
		if err != nil {
			return err
		}
		return convs.Put(convID, updated)
	})
}

// UnhideConversation 清除会话的隐藏标记（从联系人/群聊列表重新打开会话时调用）。
// 本就未隐藏时不写库，避免每次点会话都多一次写事务。
func (s *ChatStore) UnhideConversation(convID string) error {
	if !s.Available() || convID == "" {
		return nil
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		convs := tx.Bucket(bucketConvs)
		if convs == nil {
			return nil
		}
		raw := convs.Get(convID)
		if raw == nil {
			return nil
		}
		var conv Conversation
		if err := json.Unmarshal(raw, &conv); err != nil || !conv.Hidden {
			return nil
		}
		conv.Hidden = false
		updated, err := json.Marshal(conv)
		if err != nil {
			return err
		}
		return convs.Put(convID, updated)
	})
}

// ClearConversations 清空本机全部会话与消息：群资料、联系人与同步日志保留。
func (s *ChatStore) ClearConversations() error {
	if !s.Available() {
		return errNoChatStore
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		for _, name := range []string{bucketConvs, bucketMessages, bucketMsgIDs} {
			bucket := tx.Bucket(name)
			if bucket == nil {
				continue
			}
			var keys []string
			if err := bucket.Each(func(key string, _ []byte) error {
				keys = append(keys, key)
				return nil
			}); err != nil {
				return err
			}
			for _, key := range keys {
				if err := bucket.Delete(key); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Conversations 返回本机全部会话（含已隐藏的会话项，Hidden 字段供调用方过滤）。
func (s *ChatStore) Conversations() ([]Conversation, error) {
	if !s.Available() {
		return nil, errNoChatStore
	}
	var out []Conversation
	err := s.db.View(func(tx *corestore.Tx) error {
		return tx.Bucket(bucketConvs).Each(func(_ string, val []byte) error {
			var conv Conversation
			if err := json.Unmarshal(val, &conv); err == nil && conv.ID != "" {
				out = append(out, conv)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// EnsureConversation 创建空会话（设备互联的「文件传输助手」用），已存在则不动。
func (s *ChatStore) EnsureConversation(conv Conversation) error {
	if !s.Available() {
		return errNoChatStore
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		bucket, err := tx.CreateBucket(bucketConvs)
		if err != nil {
			return err
		}
		if bucket.Get(conv.ID) != nil {
			return nil
		}
		if conv.Kind == "" {
			conv.Kind = ConvKindDirect
		}
		now := time.Now()
		if conv.UpdatedAt.IsZero() {
			conv.UpdatedAt = now
		}
		raw, err := json.Marshal(conv)
		if err != nil {
			return err
		}
		return bucket.Put(conv.ID, raw)
	})
}

// SetConversationTitle 只更新会话标题，不动 UpdatedAt / LastText。
//
// 直聊标题是在消息落库时写死的；对方改昵称后没有新消息就不会刷新，
// 列表与聊天头部会一直显示旧名字。窗口线程在每次渲染前用实时昵称校正。
func (s *ChatStore) SetConversationTitle(convID, title string) error {
	if !s.Available() || convID == "" || title == "" {
		return nil
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		convs := tx.Bucket(bucketConvs)
		raw := convs.Get(convID)
		if raw == nil {
			return nil
		}
		var conv Conversation
		if err := json.Unmarshal(raw, &conv); err != nil {
			return nil
		}
		if conv.Title == title {
			return nil
		}
		conv.Title = title
		updated, err := json.Marshal(conv)
		if err != nil {
			return err
		}
		return convs.Put(convID, updated)
	})
}

// mentionedMe 报告这条消息是否点了本机。
//
// 只认结构化字段（MentionAll / Mentions 含 self）：文本匹配需要昵称与备注，
// 那是页面层的事，存储层不猜。
func (s *ChatStore) mentionedMe(msg Message) bool {
	if msg.MentionAll {
		return true
	}
	return containsString(msg.Mentions, s.self)
}

// MarkMention 给会话补记一条「@我」，不动未读数。
//
// 只用于旧版本客户端发来的消息：它们没有结构化 mention 字段，页面层按昵称匹配出结果后回填。
// 新消息走 SaveMessage 的事务计数，不要再调它，否则同一条会被数两次。
func (s *ChatStore) MarkMention(convID string) error {
	if !s.Available() {
		return errNoChatStore
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		convs := tx.Bucket(bucketConvs)
		raw := convs.Get(convID)
		if raw == nil {
			return nil
		}
		var conv Conversation
		if err := json.Unmarshal(raw, &conv); err != nil {
			return nil
		}
		conv.Mentions++
		updated, err := json.Marshal(conv)
		if err != nil {
			return err
		}
		return convs.Put(convID, updated)
	})
}

// MarkRead 清除某个会话的未读数。
func (s *ChatStore) MarkRead(convID string) error {
	_, err := s.MarkReadChanged(convID)
	return err
}

// MarkReadChanged 清空会话未读，返回是否真的写入了变化。
//
// 返回 bool 是为了避免「未读本来就是 0」时也触发界面刷新：H5 拉取消息会
// 调用它，无变化却刷新会再广播一次 changed，手机端重新拉取后形成死循环。
func (s *ChatStore) MarkReadChanged(convID string) (bool, error) {
	if !s.Available() {
		return false, errNoChatStore
	}
	changed := false
	err := s.db.Update(func(tx *corestore.Tx) error {
		convs := tx.Bucket(bucketConvs)
		raw := convs.Get(convID)
		if raw == nil {
			return nil
		}
		var conv Conversation
		if err := json.Unmarshal(raw, &conv); err != nil {
			return nil
		}
		if conv.Unread == 0 && conv.Mentions == 0 {
			return nil
		}
		conv.Unread = 0
		conv.Mentions = 0
		updated, err := json.Marshal(conv)
		if err != nil {
			return err
		}
		changed = true
		return convs.Put(convID, updated)
	})
	return changed, err
}

// AppendSyncRecord 由主节点调用：给消息分配全局序号并写入同步日志与收件箱。
func (s *ChatStore) AppendSyncRecord(msg Message) (uint64, error) {
	if !s.Available() {
		return 0, errNoChatStore
	}
	var seq uint64
	err := s.db.Update(func(tx *corestore.Tx) error {
		syncBucket, err := tx.CreateBucket(bucketSync)
		if err != nil {
			return err
		}
		ids, err := tx.CreateBucket(bucketSyncIDs)
		if err != nil {
			return err
		}
		meta, err := tx.CreateBucket(bucketMeta)
		if err != nil {
			return err
		}
		inbox, err := tx.CreateBucket(bucketInbox)
		if err != nil {
			return err
		}
		if existing := ids.Get(msg.ID); existing != nil {
			seq = parseUint(string(existing))
			return nil
		}
		seq = parseUint(string(meta.Get(metaSeq))) + 1
		payload, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		record := SyncRecord{
			Seq:     seq,
			Kind:    "dm",
			Entity:  msg.ID,
			Scope:   "private:" + msg.To,
			TS:      msg.TS.UnixMilli(),
			Node:    msg.From,
			Payload: payload,
		}
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		if err := syncBucket.Put(seqKey(seq), raw); err != nil {
			return err
		}
		if err := ids.Put(msg.ID, []byte(strconv.FormatUint(seq, 10))); err != nil {
			return err
		}
		if err := meta.Put(metaSeq, []byte(strconv.FormatUint(seq, 10))); err != nil {
			return err
		}
		if msg.To != "" {
			if err := inbox.Put(inboxKey(msg.To, seq), payload); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.maybePruneInbox(time.Now())
	}
	return seq, err
}

// maybePruneInbox 每小时最多清理一次过期收件箱，避免每条消息都扫全表。
func (s *ChatStore) maybePruneInbox(now time.Time) {
	s.pruneMu.Lock()
	if !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < time.Hour {
		s.pruneMu.Unlock()
		return
	}
	s.lastPrune = now
	s.pruneMu.Unlock()
	_ = s.PruneInbox(now.Add(-7 * 24 * time.Hour))
}

// PruneInbox 删除早于 cutoff 的离线收件箱条目（同步日志保留，供新节点追赶）。
func (s *ChatStore) PruneInbox(cutoff time.Time) error {
	if !s.Available() {
		return errNoChatStore
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		inbox := tx.Bucket(bucketInbox)
		var expired []string
		err := inbox.Each(func(key string, val []byte) error {
			var msg Message
			if json.Unmarshal(val, &msg) == nil && !msg.TS.IsZero() && msg.TS.Before(cutoff) {
				expired = append(expired, key)
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, key := range expired {
			if err := inbox.Delete(key); err != nil {
				return err
			}
		}
		return nil
	})
}

// RecordsSince 返回序号大于 since 的记录（最多 limit 条）与建议游标。
func (s *ChatStore) RecordsSince(since uint64, limit int) ([]SyncRecord, uint64, error) {
	if !s.Available() {
		return nil, since, errNoChatStore
	}
	if limit <= 0 {
		limit = 200
	}
	var records []SyncRecord
	upto := since
	err := s.db.View(func(tx *corestore.Tx) error {
		bucket := tx.Bucket(bucketSync)
		maxSeq := parseUint(string(tx.Bucket(bucketMeta).Get(metaSeq)))
		stop := errors.New("stop")
		iterErr := bucket.Each(func(key string, val []byte) error {
			seq := parseUint(key)
			if seq <= since {
				return nil
			}
			if len(records) >= limit {
				return stop
			}
			var record SyncRecord
			if err := json.Unmarshal(val, &record); err != nil {
				return nil
			}
			records = append(records, record)
			if seq > upto {
				upto = seq
			}
			return nil
		})
		if iterErr != nil && !errors.Is(iterErr, stop) {
			return iterErr
		}
		if len(records) == 0 && maxSeq > upto {
			upto = maxSeq
		}
		return nil
	})
	return records, upto, err
}

// ApplySync 应用主节点下发的记录，返回新的同步游标。
//
// 所有记录都会存一份副本（主节点故障后新主可续号）；只有 scope 指向本机的
// 私聊才会写进会话与消息表，其他节点的私聊在界面上不可见。
func (s *ChatStore) ApplySync(records []SyncRecord, upto uint64, self string) (uint64, error) {
	if !s.Available() {
		return 0, errNoChatStore
	}
	var cursor uint64
	err := s.db.Update(func(tx *corestore.Tx) error {
		syncBucket, err := tx.CreateBucket(bucketSync)
		if err != nil {
			return err
		}
		ids, err := tx.CreateBucket(bucketSyncIDs)
		if err != nil {
			return err
		}
		meta, err := tx.CreateBucket(bucketMeta)
		if err != nil {
			return err
		}
		cursor = parseUint(string(meta.Get(metaSyncCursor)))
		maxSeq := parseUint(string(meta.Get(metaSeq)))
		for _, record := range records {
			raw, err := json.Marshal(record)
			if err != nil {
				continue
			}
			if err := syncBucket.Put(seqKey(record.Seq), raw); err != nil {
				return err
			}
			if record.Entity != "" {
				if err := ids.Put(record.Entity, []byte(strconv.FormatUint(record.Seq, 10))); err != nil {
					return err
				}
			}
			if record.Seq > maxSeq {
				maxSeq = record.Seq
			}
			if record.Seq > cursor {
				cursor = record.Seq
			}
			switch record.Kind {
			case "dm":
				if record.Scope != "private:"+self {
					continue
				}
				var msg Message
				if err := json.Unmarshal(record.Payload, &msg); err != nil {
					continue
				}
				// 撤销是控制消息：只改目标消息的标记，不写消息表。
				if msg.Kind == MsgKindRevoked {
					if _, _, err := s.revokeMessageTx(tx, msg.Text, msg.From); err != nil {
						return err
					}
					continue
				}
				if _, err := s.saveMessageTx(tx, msg, true); err != nil {
					return err
				}
			case "gmsg":
				var msg Message
				if err := json.Unmarshal(record.Payload, &msg); err != nil {
					continue
				}
				if msg.Kind == MsgKindRevoked {
					// 群控制消息同样要求自己是成员，避免退群后还被远端改数据。
					group, ok := groupTx(tx, GroupIDFromConv(msg.ConvID))
					if !ok || !group.HasMember(self) {
						continue
					}
					if _, _, err := s.revokeMessageTx(tx, msg.Text, msg.From); err != nil {
						return err
					}
					continue
				}
				group, ok := groupTx(tx, GroupIDFromConv(msg.ConvID))
				if !ok || !group.HasMember(self) {
					continue
				}
				if _, err := s.saveMessageTx(tx, msg, true); err != nil {
					return err
				}
			case "group":
				var group Group
				if err := json.Unmarshal(record.Payload, &group); err != nil {
					continue
				}
				if err := s.saveGroupTx(tx, group); err != nil {
					return err
				}
			}
		}
		if upto > cursor {
			cursor = upto
		}
		if maxSeq < cursor {
			maxSeq = cursor
		}
		if err := meta.Put(metaSyncCursor, []byte(strconv.FormatUint(cursor, 10))); err != nil {
			return err
		}
		return meta.Put(metaSeq, []byte(strconv.FormatUint(maxSeq, 10)))
	})
	return cursor, err
}

// SyncCursor 返回本机已应用到哪一条同步记录。
func (s *ChatStore) SyncCursor() (uint64, error) {
	if !s.Available() {
		return 0, errNoChatStore
	}
	var cursor uint64
	err := s.db.View(func(tx *corestore.Tx) error {
		cursor = parseUint(string(tx.Bucket(bucketMeta).Get(metaSyncCursor)))
		return nil
	})
	return cursor, err
}

// MessageByID 按消息 ID 读取一条消息。
func (s *ChatStore) MessageByID(id string) (Message, bool, error) {
	if !s.Available() {
		return Message{}, false, errNoChatStore
	}
	var msg Message
	found := false
	err := s.db.View(func(tx *corestore.Tx) error {
		key := tx.Bucket(bucketMsgIDs).Get(id)
		if key == nil {
			return nil
		}
		raw := tx.Bucket(bucketMessages).Get(string(key))
		if raw == nil {
			return nil
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			return err
		}
		found = true
		return nil
	})
	return msg, found, err
}

// UpdateMessage 覆盖一条已存在的消息（文件进度/状态变化用）。
func (s *ChatStore) UpdateMessage(msg Message) error {
	if !s.Available() {
		return errNoChatStore
	}
	return s.db.Update(func(tx *corestore.Tx) error {
		key := tx.Bucket(bucketMsgIDs).Get(msg.ID)
		if key == nil {
			return fmt.Errorf("消息不存在: %s", msg.ID)
		}
		raw, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		return tx.Bucket(bucketMessages).Put(string(key), raw)
	})
}

// RevokeMessage 把本机发出的一条消息标记为已撤销，并同步刷新会话列表预览。
//
// 第二个返回值报告这次调用是否真的改变了状态（重复撤销 / 消息不存在时为 false），
// 调用方据此决定要不要再广播一次。
func (s *ChatStore) RevokeMessage(id string) (Message, bool, error) {
	return s.revokeMessage(id, s.self)
}

// RevokeMessageBy 按控制消息声明的发送方撤销：只允许撤掉 by 自己发的消息。
func (s *ChatStore) RevokeMessageBy(id, by string) (Message, bool, error) {
	return s.revokeMessage(id, by)
}

func (s *ChatStore) revokeMessage(id, by string) (Message, bool, error) {
	if !s.Available() {
		return Message{}, false, errNoChatStore
	}
	var msg Message
	var changed bool
	err := s.db.Update(func(tx *corestore.Tx) error {
		var err error
		msg, changed, err = s.revokeMessageTx(tx, id, by)
		return err
	})
	return msg, changed, err
}

// revokeMessageTx 在给定事务里完成撤销；消息不存在或不是 by 发的都静默忽略。
func (s *ChatStore) revokeMessageTx(tx *corestore.Tx, id, by string) (Message, bool, error) {
	if strings.TrimSpace(id) == "" {
		return Message{}, false, nil
	}
	key := tx.Bucket(bucketMsgIDs).Get(id)
	if key == nil {
		return Message{}, false, nil
	}
	messages := tx.Bucket(bucketMessages)
	raw := messages.Get(string(key))
	if raw == nil {
		return Message{}, false, nil
	}
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		return Message{}, false, err
	}
	if msg.Revoked {
		return msg, false, nil
	}
	// 只能撤自己发的消息：控制消息可能来自任意节点，不能凭一条帧改别人的记录。
	if by != "" && msg.From != by {
		return Message{}, false, nil
	}
	msg.Revoked = true
	updated, err := json.Marshal(msg)
	if err != nil {
		return Message{}, false, err
	}
	if err := messages.Put(string(key), updated); err != nil {
		return Message{}, false, err
	}
	// 被撤销的就是会话最后一条时，列表预览同步改成撤回提示。
	convs := tx.Bucket(bucketConvs)
	if rawConv := convs.Get(msg.ConvID); rawConv != nil {
		var conv Conversation
		if json.Unmarshal(rawConv, &conv) == nil && !conv.LastAt.After(msg.TS) {
			conv.LastText = previewRevoked
			if body, err := json.Marshal(conv); err == nil {
				if err := convs.Put(conv.ID, body); err != nil {
					return msg, true, err
				}
			}
		}
	}
	return msg, true, nil
}

// SaveGroup 保存群资料；只有成员才会在会话列表里看到它。
func (s *ChatStore) SaveGroup(group Group) error {
	if !s.Available() {
		return errNoChatStore
	}
	group = normalizeGroup(group)
	return s.db.Update(func(tx *corestore.Tx) error {
		return s.saveGroupTx(tx, group)
	})
}

// Group 读取群资料。
func (s *ChatStore) Group(id string) (Group, bool, error) {
	if !s.Available() {
		return Group{}, false, errNoChatStore
	}
	var group Group
	found := false
	err := s.db.View(func(tx *corestore.Tx) error {
		raw := tx.Bucket(bucketGroups).Get(id)
		if raw == nil {
			return nil
		}
		if err := json.Unmarshal(raw, &group); err != nil {
			return err
		}
		found = true
		return nil
	})
	return group, found, err
}

// Groups 返回本地已知的全部群资料（含未加入的公开群，用于「可加入」列表）。
func (s *ChatStore) Groups() ([]Group, error) {
	if !s.Available() {
		return nil, errNoChatStore
	}
	var groups []Group
	err := s.db.View(func(tx *corestore.Tx) error {
		bucket := tx.Bucket(bucketGroups)
		if bucket == nil {
			return nil
		}
		return bucket.Each(func(_ string, raw []byte) error {
			var group Group
			if err := json.Unmarshal(raw, &group); err != nil {
				return nil
			}
			groups = append(groups, group)
			return nil
		})
	})
	sort.Slice(groups, func(i, j int) bool {
		return strings.ToLower(groups[i].Name) < strings.ToLower(groups[j].Name)
	})
	return groups, err
}

func (s *ChatStore) saveGroupTx(tx *corestore.Tx, group Group) error {
	groups, err := tx.CreateBucket(bucketGroups)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(group)
	if err != nil {
		return fmt.Errorf("序列化群资料失败: %w", err)
	}
	if err := groups.Put(group.ID, raw); err != nil {
		return err
	}

	convs, err := tx.CreateBucket(bucketConvs)
	if err != nil {
		return err
	}
	convID := GroupConvID(group.ID)
	if !group.HasMember(s.self) {
		// 退了群/被移出：只保留群资料副本，不再出现在会话列表。
		return convs.Delete(convID)
	}
	conv := Conversation{ID: convID, Kind: ConvKindGroup}
	if existing := convs.Get(convID); existing != nil {
		_ = json.Unmarshal(existing, &conv)
	}
	conv.Kind = ConvKindGroup
	conv.Title = group.Name
	conv.Members = append([]string(nil), group.Members...)
	if group.UpdatedAt.After(conv.UpdatedAt) {
		conv.UpdatedAt = group.UpdatedAt
	}
	updated, err := json.Marshal(conv)
	if err != nil {
		return fmt.Errorf("序列化会话失败: %w", err)
	}
	return convs.Put(convID, updated)
}

// AppendGroupRecord 追加一次群资料变更（公开同步）。
func (s *ChatStore) AppendGroupRecord(group Group) (uint64, error) {
	return s.appendRecord("group", fmt.Sprintf("group:%s:%d", group.ID, group.Rev), "public", group)
}

// AppendGroupMessage 追加一条群消息（公开同步）。
func (s *ChatStore) AppendGroupMessage(msg Message) (uint64, error) {
	return s.appendRecord("gmsg", msg.ID, "public", msg)
}

// appendRecord 是私聊/群聊共用的同步日志写入。
func (s *ChatStore) appendRecord(kind, entity, scope string, payload any) (uint64, error) {
	if !s.Available() {
		return 0, errNoChatStore
	}
	var seq uint64
	err := s.db.Update(func(tx *corestore.Tx) error {
		syncBucket, err := tx.CreateBucket(bucketSync)
		if err != nil {
			return err
		}
		ids, err := tx.CreateBucket(bucketSyncIDs)
		if err != nil {
			return err
		}
		meta, err := tx.CreateBucket(bucketMeta)
		if err != nil {
			return err
		}
		if existing := ids.Get(entity); existing != nil {
			seq = parseUint(string(existing))
			return nil
		}
		seq = parseUint(string(meta.Get(metaSeq))) + 1
		rawPayload, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		record := SyncRecord{
			Seq:     seq,
			Kind:    kind,
			Entity:  entity,
			Scope:   scope,
			Rev:     time.Now().UnixMilli(),
			TS:      time.Now().UnixMilli(),
			Node:    s.self,
			Payload: rawPayload,
		}
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		if err := syncBucket.Put(seqKey(seq), raw); err != nil {
			return err
		}
		if err := ids.Put(entity, []byte(strconv.FormatUint(seq, 10))); err != nil {
			return err
		}
		if err := meta.Put(metaSeq, []byte(strconv.FormatUint(seq, 10))); err != nil {
			return err
		}
		return nil
	})
	return seq, err
}

// normalizeGroup 去重成员、补齐时间与版本。
func normalizeGroup(group Group) Group {
	group.Name = strings.TrimSpace(group.Name)
	if group.Name == "" {
		group.Name = "群聊"
	}
	seen := map[string]bool{}
	members := make([]string, 0, len(group.Members))
	for _, member := range group.Members {
		member = strings.TrimSpace(member)
		if member == "" || seen[member] {
			continue
		}
		seen[member] = true
		members = append(members, member)
	}
	group.Members = members
	// 机器人同样要去重去空：群资料会随每个 op 全量传播，脏数据会一直跟着群走。
	seenBot := make(map[string]bool, len(group.Bots))
	bots := make([]BotRef, 0, len(group.Bots))
	for _, bot := range group.Bots {
		bot.ID = strings.TrimSpace(bot.ID)
		if bot.ID == "" || seenBot[bot.ID] || seen[bot.ID] {
			continue
		}
		seenBot[bot.ID] = true
		bot.Name = strings.TrimSpace(bot.Name)
		if bot.Name == "" {
			bot.Name = "AI 助手"
		}
		bot.Triggers = cleanTriggerList(bot.Triggers)
		bots = append(bots, bot)
	}
	group.Bots = bots
	now := time.Now()
	if group.CreatedAt.IsZero() {
		group.CreatedAt = now
	}
	if group.UpdatedAt.IsZero() {
		group.UpdatedAt = now
	}
	if group.Rev == 0 {
		group.Rev = now.UnixMilli()
	}
	return group
}

func groupTx(tx *corestore.Tx, id string) (Group, bool) {
	raw := tx.Bucket(bucketGroups).Get(id)
	if raw == nil {
		return Group{}, false
	}
	var group Group
	if err := json.Unmarshal(raw, &group); err != nil {
		return Group{}, false
	}
	return group, true
}

func (s *ChatStore) convTitle(msg Message) string {
	// 群聊/设备会话标题由资料维护，消息不覆盖。
	if GroupIDFromConv(msg.ConvID) != "" || strings.HasPrefix(msg.ConvID, "m:") {
		return ""
	}
	peer, nick := msg.To, msg.ToNick
	if msg.From != s.self {
		peer, nick = msg.From, msg.FromNick
	}
	if strings.TrimSpace(nick) == "" {
		nick = shortNode(peer)
	}
	return nick
}

func previewText(msg Message) string {
	if msg.Revoked {
		return previewRevoked
	}
	switch msg.Kind {
	case MsgKindText:
		text := strings.TrimSpace(msg.Text)
		if hasStickerToken(text) {
			text = "[表情包]"
		}
		// 机器人说的话在会话列表里带个名字前缀：列表只有一行，不写的话
		// 「主人自己的会话」看起来像自言自语。
		if msg.Bot != nil {
			if name := strings.TrimSpace(msg.Bot.Name); name != "" {
				text = name + "：" + text
			}
		}
		runes := []rune(text)
		if len(runes) > 60 {
			return string(runes[:60]) + "…"
		}
		return text
	case MsgKindFile:
		if msg.File != nil {
			return "[文件] " + msg.File.Name
		}
		return "[文件]"
	case MsgKindImage:
		if msg.File != nil {
			if msg.File.Burn {
				return "[阅后即焚图片]"
			}
			return "[图片] " + msg.File.Name
		}
		return "[图片]"
	case MsgKindDice:
		return "[骰子] " + msg.Text + " 点"
	case MsgKindNote:
		title := strings.TrimSpace(msg.Text)
		if msg.Note != nil && strings.TrimSpace(msg.Note.Title) != "" {
			title = strings.TrimSpace(msg.Note.Title)
		}
		if title == "" {
			return "[笔记]"
		}
		return "[笔记] " + title
	case MsgKindSystem:
		return strings.TrimSpace(msg.Text)
	default:
		// 未来版本新增的消息类型：不渲染载荷，预览提示升级。
		return previewUnsupported
	}
}

func messageKey(msg Message) string {
	return fmt.Sprintf("%s|%020d|%s", msg.ConvID, msg.TS.UnixNano(), msg.ID)
}

func seqKey(seq uint64) string { return fmt.Sprintf("%020d", seq) }

func inboxKey(nodeID string, seq uint64) string {
	return fmt.Sprintf("%s|%020d", nodeID, seq)
}

func parseUint(raw string) uint64 {
	value, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0
	}
	return value
}

func shortNode(nodeID string) string {
	if len(nodeID) <= 8 {
		return nodeID
	}
	return nodeID[:8]
}

// cleanTriggerList 去空去重，只留三种合法触发方式（顺序固定，判定才能确定）。
func cleanTriggerList(list []string) []string {
	has := map[string]bool{}
	for _, raw := range list {
		switch strings.TrimSpace(raw) {
		case "mention", "keyword", "all":
			has[strings.TrimSpace(raw)] = true
		}
	}
	if len(has) == 0 {
		return nil
	}
	out := make([]string, 0, 3)
	for _, name := range []string{"all", "mention", "keyword"} {
		if has[name] {
			out = append(out, name)
		}
	}
	return out
}
