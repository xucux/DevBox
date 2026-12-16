package lanchat

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
)

type h5Conversation struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Kind     string `json:"kind"`
	Unread   int    `json:"unread"`
	LastText string `json:"lastText,omitempty"`
	LastAt   int64  `json:"lastAt,omitempty"`
}

type h5File struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MIME     string `json:"mime,omitempty"`
	Thumb    []byte `json:"thumb,omitempty"`
	Local    bool   `json:"local"`
	State    string `json:"state,omitempty"`
	Received int64  `json:"received,omitempty"`
	// Burn 的图片不在网页端提供内容：网页无法保证「看完即毁」，只给占位文案。
	Burn  bool `json:"burn,omitempty"`
	Burnt bool `json:"burnt,omitempty"`
}

type h5Message struct {
	ID       string  `json:"id"`
	ConvID   string  `json:"convId"`
	From     string  `json:"from"`
	FromNick string  `json:"fromNick,omitempty"`
	Kind     string  `json:"kind"`
	Text     string  `json:"text,omitempty"`
	File     *h5File `json:"file,omitempty"`
	TS       int64   `json:"ts"`
	Own      bool    `json:"own"`
	// Revoked 为真时手机端只显示「消息已撤回」。
	Revoked bool `json:"revoked,omitempty"`
}

func (f *Feature) assistantConvID() string { return "m:" + f.ident.NodeID }

// pcNickname 读取最近一次落盘的昵称，供 HTTP/WS 线程使用。
func (f *Feature) pcNickname() string {
	visibility, _ := f.visibility.Load().(string)
	if visibility == VisibilityAnonymous {
		return ""
	}
	nick, _ := f.nick.Load().(string)
	return nick
}

func (f *Feature) ensureDeviceConversation() {
	if f.chat == nil {
		return
	}
	_ = f.chat.EnsureConversation(Conversation{
		ID:        f.assistantConvID(),
		Kind:      ConvKindDevice,
		Title:     f.deps.I18n.T("lanchat.h5.assistant"),
		UpdatedAt: time.Now(),
	})
}

func (f *Feature) h5Conversations() ([]h5Conversation, error) {
	if f.chat == nil {
		return nil, errors.New("聊天数据库不可用")
	}
	convs, err := f.chat.Conversations()
	if err != nil {
		return nil, err
	}
	assistantID := f.assistantConvID()
	out := make([]h5Conversation, 0, len(convs)+1)
	out = append(out, h5Conversation{
		ID:    assistantID,
		Title: f.deps.I18n.T("lanchat.h5.assistant"),
		Kind:  ConvKindDevice,
	})
	for _, conv := range convs {
		if conv.ID == assistantID || conv.Hidden {
			continue
		}
		title := conv.Title
		if strings.TrimSpace(title) == "" {
			title = shortNode(DirectPeerID(conv.ID, f.ident.NodeID))
		}
		item := h5Conversation{
			ID:       conv.ID,
			Title:    title,
			Kind:     conv.Kind,
			Unread:   conv.Unread,
			LastText: conv.LastText,
		}
		if !conv.LastAt.IsZero() {
			item.LastAt = conv.LastAt.UnixMilli()
		}
		out = append(out, item)
	}
	return out, nil
}

func (f *Feature) h5Messages(session *h5Session, convID string, limit int) ([]h5Message, error) {
	if f.chat == nil {
		return nil, errors.New("聊天数据库不可用")
	}
	messages, err := f.chat.Messages(convID, limit)
	if err != nil {
		return nil, err
	}
	// 手机打开会话即视为已读，桌面端的未读角标与托盘红点同步清零。
	// 只有真正清掉了未读才刷新桌面：否则 reloadChat 会再广播 changed，
	// 手机端收到后重新拉取，形成「一直滚到底部」的死循环。
	if changed, err := f.chat.MarkReadChanged(convID); err == nil && changed {
		f.post(f.reloadChat)
	}
	assistant := convID == f.assistantConvID()
	out := make([]h5Message, 0, len(messages))
	for _, msg := range messages {
		own := msg.From == f.ident.NodeID
		if assistant && session != nil {
			own = msg.From == session.MobileID
		}
		item := h5Message{
			ID:       msg.ID,
			ConvID:   msg.ConvID,
			From:     msg.From,
			FromNick: msg.FromNick,
			Kind:     msg.Kind,
			Text:     msg.Text,
			TS:       msg.TS.UnixMilli(),
			Own:      own,
		}
		// 撤销后不再把正文与附件发给手机，只留一个占位标记。
		if msg.Revoked {
			item.Revoked = true
			item.Text = ""
		}
		if msg.File != nil && !msg.Revoked {
			item.File = &h5File{
				Name:     msg.File.Name,
				Size:     msg.File.Size,
				MIME:     msg.File.MIME,
				Thumb:    msg.File.Thumb,
				Local:    msg.File.LocalPath != "" && !msg.File.Burn,
				State:    msg.File.State,
				Received: msg.File.Received,
				Burn:     msg.File.Burn,
				Burnt:    msg.File.Burnt,
			}
			// 阅后即焚永远不在网页端露出内容：缩略图也不发。
			if msg.File.Burn {
				item.File.Thumb = nil
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (f *Feature) h5SendText(session *h5Session, convID, text string) error {
	if f.chat == nil {
		return errors.New("聊天数据库不可用")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("消息为空")
	}
	if len([]rune(text)) > 8000 {
		return errors.New(f.deps.I18n.T("lanchat.chat.tooLong"))
	}
	self := f.ident.NodeID
	now := time.Now()

	if convID == f.assistantConvID() {
		msg := Message{
			ID:       newMessageID(self),
			ConvID:   convID,
			From:     session.MobileID,
			FromNick: session.Name,
			To:       self,
			ToNick:   f.pcNickname(),
			Kind:     MsgKindText,
			Text:     text,
			TS:       now,
			State:    MsgStateSent,
		}
		if _, err := f.chat.SaveMessage(msg, true); err != nil {
			return err
		}
		f.post(f.reloadChat)
		return nil
	}

	engine := f.currentEngine()
	if engine == nil {
		return errors.New(f.deps.I18n.T("lanchat.chat.disabled"))
	}
	if groupID := GroupIDFromConv(convID); groupID != "" {
		group, ok, err := f.chat.Group(groupID)
		if err != nil || !ok {
			return errors.New(f.deps.I18n.T("lanchat.chat.badConversation"))
		}
		msg := Message{
			ID:       newMessageID(self),
			ConvID:   convID,
			From:     self,
			FromNick: f.pcNickname(),
			Kind:     MsgKindText,
			Text:     text,
			TS:       now,
			State:    MsgStateSent,
		}
		// 手机端手打的「@昵称」同样带结构化字段：桌面端按它精确提醒/计数。
		msg.Mentions, msg.MentionAll = f.mentionsFor(convID, text)
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			return err
		}
		engine.SendGroupMessage(msg, group.Members)
		// 手机代发也算主人发的：显式 @ 机器人时同样要回（判定内部挡掉普通闲聊）。
		f.maybeReplyAsBots(msg)
	} else {
		peerID := DirectPeerID(convID, self)
		if peerID == "" {
			return errors.New(f.deps.I18n.T("lanchat.chat.badConversation"))
		}
		msg := Message{
			ID:       newMessageID(self),
			ConvID:   convID,
			From:     self,
			FromNick: f.pcNickname(),
			To:       peerID,
			ToNick:   f.peerNick(peerID),
			Kind:     MsgKindText,
			Text:     text,
			TS:       now,
			State:    MsgStateSent,
		}
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			return err
		}
		engine.SendMessage(msg)
	}
	f.post(f.reloadChat)
	return nil
}

func (f *Feature) h5SendFile(session *h5Session, convID string, prepared preparedFile, image bool) error {
	if f.chat == nil {
		return errors.New("聊天数据库不可用")
	}
	kind := MsgKindFile
	if image {
		kind = MsgKindImage
	}
	self := f.ident.NodeID
	msg := Message{
		ID:       newMessageID(self),
		ConvID:   convID,
		From:     self,
		FromNick: f.pcNickname(),
		Kind:     kind,
		TS:       time.Now(),
		State:    MsgStateSent,
		File: &FileMeta{
			Name:      prepared.Name,
			Size:      prepared.Size,
			MIME:      prepared.MIME,
			SHA256:    prepared.SHA256,
			Width:     prepared.Width,
			Height:    prepared.Height,
			Thumb:     prepared.Thumb,
			State:     FileStateDone,
			Received:  prepared.Size,
			LocalPath: prepared.Path,
		},
	}

	if convID == f.assistantConvID() {
		msg.From = session.MobileID
		msg.FromNick = session.Name
		msg.To = self
		msg.ToNick = f.pcNickname()
		if _, err := f.chat.SaveMessage(msg, true); err != nil {
			return err
		}
		f.post(f.reloadChat)
		return nil
	}

	engine := f.currentEngine()
	if engine == nil {
		return errors.New(f.deps.I18n.T("lanchat.chat.disabled"))
	}
	wire := fileWireMessage(msg)
	if groupID := GroupIDFromConv(convID); groupID != "" {
		group, ok, err := f.chat.Group(groupID)
		if err != nil || !ok {
			return errors.New(f.deps.I18n.T("lanchat.chat.badConversation"))
		}
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			return err
		}
		engine.SendGroupMessage(wire, group.Members)
	} else {
		peerID := DirectPeerID(convID, self)
		if peerID == "" {
			return errors.New(f.deps.I18n.T("lanchat.chat.badConversation"))
		}
		msg.To = peerID
		msg.ToNick = f.peerNick(peerID)
		wire.To = peerID
		wire.ToNick = msg.ToNick
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			return err
		}
		engine.SendMessage(wire)
	}
	f.post(f.reloadChat)
	return nil
}

// h5FilePath 返回手机可下载的本地文件路径。
func (f *Feature) h5FilePath(msgID string) (string, string, error) {
	if f.chat == nil {
		return "", "", errors.New("聊天数据库不可用")
	}
	msg, ok, err := f.chat.MessageByID(msgID)
	if err != nil || !ok || msg.File == nil {
		return "", "", errors.New("文件不存在")
	}
	// 网页端拿不到阅后即焚图片：浏览器会缓存、可截图，销毁承诺无法落实。
	if msg.File.Burn {
		return "", "", errors.New("阅后即焚图片请在电脑端查看")
	}
	path := msg.File.LocalPath
	if path == "" {
		return "", "", errors.New("文件尚未下载到电脑")
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", "", fmt.Errorf("文件不可用: %v", err)
	}
	return path, msg.File.Name, nil
}

// ---------- 生命周期 ----------

func (f *Feature) currentH5() *h5Server {
	f.h5Mu.RLock()
	defer f.h5Mu.RUnlock()
	return f.h5
}

func (f *Feature) setH5(server *h5Server) {
	f.h5Mu.Lock()
	f.h5 = server
	f.h5Mu.Unlock()
}

func (f *Feature) startH5() {
	if f.chat == nil || !f.cfg.H5.Enabled || f.currentH5() != nil {
		return
	}
	// 引擎已启动时不能再改 UDP/TCP，只给 H5 单独挑一个可用端口。
	f.pickH5Port()
	server := newH5Server(f, f.cfg.H5)
	if err := server.Start(); err != nil {
		f.toastError(f.deps.I18n.Tf("lanchat.h5.startFailed", "err", err.Error()))
		return
	}
	f.setH5(server)
	f.ensureDeviceConversation()
	f.post(f.reloadChat)
}

func (f *Feature) stopH5() {
	server := f.currentH5()
	if server == nil {
		return
	}
	f.setH5(nil)
	server.Stop()
}

func (f *Feature) restartH5IfNeeded() {
	cfg := f.cfg.H5
	if !cfg.Enabled {
		f.stopH5()
		return
	}
	key := h5ConfigKey(cfg)
	if server := f.currentH5(); server != nil && server.key == key {
		return
	}
	f.stopH5()
	f.startH5()
}

func (f *Feature) h5Info() H5Info {
	server := f.currentH5()
	if server == nil {
		return H5Info{}
	}
	return server.Info()
}

func (f *Feature) h5QRBitmap() *gfx.Bitmap {
	server := f.currentH5()
	if server == nil {
		return nil
	}
	return server.QRBitmap()
}
