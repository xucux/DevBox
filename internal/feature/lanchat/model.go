package lanchat

import (
	"encoding/json"
	"time"
)

// 会话类型。
const (
	ConvKindDirect = "direct"
	ConvKindGroup  = "group"
	ConvKindDevice = "device"
)

// 消息类型与状态。
const (
	MsgKindText  = "text"
	MsgKindFile  = "file"
	MsgKindImage = "image"
	// MsgKindDice 是骰子消息：Text 存点数（1–6），界面自绘拟物骰子。
	MsgKindDice = "dice"
	// MsgKindSystem 是群系统提示（某某加入群聊）：居中展示，没有发送人、不进未读。
	MsgKindSystem = "system"
	// MsgKindNote 是笔记消息：Text 存标题（供列表预览与检索），正文在 Note 里。
	MsgKindNote = "note"
	// MsgKindRevoked 是撤销控制消息：Text 存被撤销消息的 ID，本身不落消息表。
	MsgKindRevoked = "revoked"

	MsgStateSent    = "sent"
	MsgStateFailed  = "failed"
	MsgStateReceive = "received"
)

// revokeWindow 是允许撤销的时间窗口：超过后气泡菜单不再出现「撤销」。
const revokeWindow = 3 * time.Minute

// systemSender 是系统消息的发送人占位：它不是某个节点，界面也不为它画头像。
const systemSender = "system"

// previewRevoked 是会话列表里已撤销消息的预览文案，与 "[文件]"/"[图片]" 风格一致。
const previewRevoked = "[消息已撤回]"

// previewUnsupported 是会话列表/检索摘要里未知消息类型的预览：旧版本收到新版本新增的
// 消息类型时不展示载荷，只提示升级。
const previewUnsupported = "[版本过低，请升级后查看]"

// knownMsgKind 报告本版本能否渲染这种消息类型。
//
// 新增消息类型时必须同步在这里登记；未登记的 kind 一律按「版本过低」兜底渲染，
// 旧客户端不会把未来消息的载荷误当正文展示。
func knownMsgKind(kind string) bool {
	switch kind {
	case MsgKindText, MsgKindFile, MsgKindImage, MsgKindDice, MsgKindSystem, MsgKindNote, MsgKindRevoked:
		return true
	default:
		return false
	}
}

// 文件传输状态。
const (
	FileStateOffered   = "offered"
	FileStateReceiving = "receiving"
	FileStateDone      = "done"
	FileStateRejected  = "rejected"
	FileStateCanceled  = "canceled"
	FileStateFailed    = "failed"
)

// FileMeta 是消息附带的文件/图片信息。
//
// LocalPath 只在发送方与下载完成后的接收方本地有意义；发送到网络前必须清空。
type FileMeta struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	MIME      string `json:"mime,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Thumb     []byte `json:"thumb,omitempty"`
	State     string `json:"state"`
	Received  int64  `json:"received,omitempty"`
	LocalPath string `json:"localPath,omitempty"`
	// ReceiptPeers / ReceiptFailedPeers 只在发送方本地有意义：记录已回执的接收方。
	// 群聊按节点去重计数；发送到网络前必须清空。
	ReceiptPeers       []string `json:"receiptPeers,omitempty"`
	ReceiptFailedPeers []string `json:"receiptFailedPeers,omitempty"`

	// 阅后即焚：Burn 为真时图片在接收方点开后按 BurnSecs 秒销毁。
	// 这类消息的 Thumb 绝不随消息发出（否则接收方未点开就先看到了图）。
	Burn     bool  `json:"burn,omitempty"`
	BurnSecs int   `json:"burnSecs,omitempty"`
	OpenedAt int64 `json:"openedAt,omitempty"`
	Burnt    bool  `json:"burnt,omitempty"`
	// BurnReadPeers 是已回执「已查看」的节点，只在发送方本地有意义。
	BurnReadPeers []string `json:"burnReadPeers,omitempty"`
	// Temp 表示 LocalPath 是本机压缩副本（tmp/send-*.jpg）：销毁时可以删。
	// 用户选的原文件永远是 Temp=false，任何情况下都不许删。
	Temp bool `json:"temp,omitempty"`
}

// 阅后即焚允许的销毁时长；其它值一律按 5 秒收口。
const (
	BurnSec3  = 3
	BurnSec5  = 5
	BurnSec10 = 10
)

// Message 是一条聊天消息。
//
// FromNick/ToNick 随消息一起走：接收方无需先拿到通讯录也能显示历史标题；
// 匿名模式下发送方会把昵称留空。
type Message struct {
	ID       string    `json:"id"`
	ConvID   string    `json:"convId"`
	From     string    `json:"from"`
	FromNick string    `json:"fromNick,omitempty"`
	To       string    `json:"to,omitempty"`
	ToNick   string    `json:"toNick,omitempty"`
	Kind     string    `json:"kind"`
	Text     string    `json:"text,omitempty"`
	File     *FileMeta `json:"file,omitempty"`
	// ReplyTo 是引用回复的快照：原消息删除后仍能显示引用块。
	ReplyToID   string    `json:"replyToId,omitempty"`
	ReplyToNick string    `json:"replyToNick,omitempty"`
	ReplyToText string    `json:"replyToText,omitempty"`
	TS          time.Time `json:"ts"`
	State       string    `json:"state"`
	// Mentions / MentionAll 是这条消息 @ 了谁：结构化字段保证「备注名不一致」时也能准确提醒，
	// Text 里的 "@昵称" 仍然保留，供旧版本客户端显示。旧消息没有这两个字段，按空处理。
	Mentions   []string `json:"mentions,omitempty"`
	MentionAll bool     `json:"mentionAll,omitempty"`
	// Revoked 表示发送方已撤销这条消息：界面只显示提示语，不再展示正文与附件。
	Revoked bool `json:"revoked,omitempty"`
	// Bot 标记这条消息是机器人发的：From 仍是主人 NodeID（机器人不占节点，见计划 §3.3），
	// 展示层用 Bot 里的名字与头像覆盖「我是谁」。旧版本忽略该字段，靠 FromNick 降级显示。
	Bot *BotMeta `json:"bot,omitempty"`
	// Note 是笔记消息的正文快照（markdown 原文）：随消息一起走，接收方无需
	// 持有发送方的笔记目录也能看全文、存进自己的笔记。
	Note *NoteMeta `json:"note,omitempty"`
}

// BotMeta 是随机器人消息一起走的身份快照。
type BotMeta struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	Owner  string `json:"owner,omitempty"`
}

// NoteMeta 是随笔记消息发送的快照。
//
// 存全文而不是「笔记 ID + 读取路径」：接收方没有发送方的文件系统，
// 笔记随时可能被改/删，快照才是「发出去那一刻的内容」。
type NoteMeta struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Conversation 是会话列表的一项。
type Conversation struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Title   string   `json:"title"`
	Members []string `json:"members,omitempty"`
	Unread  int      `json:"unread"`
	// Mentions 是未读里「@我」的条数：会话列表用它把红点换成 @ 角标。
	// 旧库没有这个字段，反序列化为 0。
	Mentions int `json:"mentions,omitempty"`
	// Hidden 表示会话已从本机「最近会话」列表移除，但会话项与全部消息仍保留：
	// 重新打开（联系人/群聊列表）或收到新消息时清除。旧库没有这个字段，默认 false。
	Hidden    bool      `json:"hidden,omitempty"`
	LastText  string    `json:"lastText,omitempty"`
	LastAt    time.Time `json:"lastAt,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Group 是一个群聊资料。Rev 由主节点在落同步日志时盖章，用于覆盖旧版本。
//
// Owner 是群主（建群者）；Announcement 是群公告，仅群主可改。
// Hidden 表示隐藏群：不出现在公开群列表，只能被邀请加入；默认 false = 公开。
// Avatar 是预设头像 ID，随群资料同步，各节点本地渲染。
// Disbanded 只用于记录“群已解散”的墓碑，成员列表会被清空，会话随之隐藏。
type Group struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Owner        string   `json:"owner"`
	Announcement string   `json:"announcement,omitempty"`
	Avatar       string   `json:"avatar,omitempty"`
	Hidden       bool     `json:"hidden,omitempty"`
	Members      []string `json:"members"`
	// Bots 是群里的机器人成员：不进 Members，避免造出「永远离线的虚拟节点」。
	Bots      []BotRef  `json:"bots,omitempty"`
	Disbanded bool      `json:"disbanded,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Rev       int64     `json:"rev"`
}

// 群操作类型。
const (
	GroupOpCreate     = "create"
	GroupOpInvite     = "invite"
	GroupOpJoin       = "join"
	GroupOpLeave      = "leave"
	GroupOpRename     = "rename"
	GroupOpAnnounce   = "announce"
	GroupOpKick       = "kick"
	GroupOpDisband    = "disband"
	GroupOpTransfer   = "transfer"
	GroupOpVisibility = "visibility"
	GroupOpAvatar     = "avatar"
	// 机器人成员相关：只能由创建者邀请自己的机器人，群主或创建者可移除（计划 §4.5）。
	GroupOpInviteBot = "inviteBot"
	GroupOpUpdateBot = "updateBot"
	GroupOpKickBot   = "kickBot"
)

// BotRef 是群里的机器人快照：主人离线时其他成员也能显示名字与头像。
type BotRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	// Owner 是机器人创建者的 NodeID：只有他能代表这个机器人发消息、改本群规则。
	Owner string `json:"owner"`
	// Triggers 是本群对触发方式的覆盖；空 = 用机器人自己的默认（计划 D-35）。
	// 存在群资料里而不是机器人配置里，是为了规则随群同步、换机不丢、其他成员也看得见。
	Triggers []string `json:"triggers,omitempty"`
}

// HasBot 报告机器人是否在群里。
func (g Group) HasBot(botID string) bool {
	_, ok := g.Bot(botID)
	return ok
}

// Bot 按 ID 取群里的机器人快照。
func (g Group) Bot(botID string) (BotRef, bool) {
	for _, bot := range g.Bots {
		if bot.ID == botID {
			return bot, true
		}
	}
	return BotRef{}, false
}

// IsOwner 报告 nodeID 是否是群主。
func (g Group) IsOwner(nodeID string) bool { return g.Owner != "" && g.Owner == nodeID }

// GroupConvID 返回群会话 ID。
func GroupConvID(groupID string) string { return "g:" + groupID }

// GroupIDFromConv 从群会话 ID 取群 ID；不是群会话时返回空。
func GroupIDFromConv(convID string) string {
	if len(convID) < 3 || convID[:2] != "g:" {
		return ""
	}
	return convID[2:]
}

// HasMember 报告 nodeID 是否在成员列表里。
func (g Group) HasMember(nodeID string) bool {
	for _, member := range g.Members {
		if member == nodeID {
			return true
		}
	}
	return false
}

// SyncRecord 是一条可同步记录。
//
// Scope 为 public 或 private:<nodeId>；私聊记录只允许收件人应用到会话，
// 其他节点仅保存副本用于主节点故障后的恢复。
type SyncRecord struct {
	Seq     uint64          `json:"seq"`
	Kind    string          `json:"kind"` // dm | group | profile（P11.3 扩展）
	Entity  string          `json:"entity"`
	Scope   string          `json:"scope"`
	Rev     int64           `json:"rev"`
	TS      int64           `json:"ts"`
	Node    string          `json:"node"`
	Deleted bool            `json:"deleted,omitempty"`
	Payload json.RawMessage `json:"payload"`
}

// DirectConvID 生成两点会话的稳定 ID（顺序无关）。
func DirectConvID(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return "d:" + a + ":" + b
}

// DirectPeerID 从两点会话 ID 里取出对方的 nodeId；不是两点会话时返回空。
func DirectPeerID(convID, self string) string {
	if len(convID) < 3 || convID[:2] != "d:" {
		return ""
	}
	rest := convID[2:]
	for i := 0; i < len(rest); i++ {
		if rest[i] != ':' {
			continue
		}
		left, right := rest[:i], rest[i+1:]
		if left == self {
			return right
		}
		if right == self {
			return left
		}
		return ""
	}
	return ""
}
