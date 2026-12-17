package lanchat

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

// maxFrameSize 是控制帧上限；文件分块在 P11.4 用单独类型，不受这个限制。
const maxFrameSize = 4 << 20

// TCP 帧类型。
const (
	frameHello byte = iota + 1
	frameHeartbeat
	frameBye
	frameMsg
	frameAck
	frameSubmit
	frameSyncReq
	frameSyncResp
	frameGroupOp
	frameGroupState
	frameAvatarReq
	frameAvatarResp
	frameFileAccept
	frameFileReject
	frameFileChunk
	frameFileDone
	frameFileCancel
	frameGameInvite
	frameGameState
	frameGameAction
	frameGameJoin
	frameGameLeave
	frameGameChat
	frameFileReceipt
	// 实时对战房间：房主广播房间状态、成员提交加入/准备/返回等请求。
	frameGameRoom
	frameGameRoomOp
	// frameBurnRead 是阅后即焚的「已查看」回执：接收方点开后告诉发送方。
	frameBurnRead
	// frameGroupOpResult 是主节点对 groupOp 的处理结果回执（失败原因要能显示出来）。
	frameGroupOpResult
	// 局域网共享更新包（LanCache）：查询 → 提供 → 接受 → 分块 → 完成/取消。
	// 帧号只追加在末尾；旧版本节点收到未知帧会在 readLoop 的默认分支静默忽略。
	frameUpdateQuery
	frameUpdateOffer
	frameUpdateReject
	frameUpdateAccept
	frameUpdateChunk
	frameUpdateDone
	frameUpdateCancel
)

// 节点角色。
const (
	RoleLeader   = "leader"
	RoleStandby  = "standby"
	RoleFollower = "follower"
)

// UDP 发现报文类型。
const (
	discoveryVersion = 1
	kindAnnounce     = "announce"
	kindProbe        = "probe"
	kindBye          = "bye"
)

// discoveryMsg 是 UDP 广播/探测报文。
//
// 匿名模式会把 Nick、AvatarVer 清空；隐身模式不主动广播 announce，
// 但仍回应单播 probe（手动加 IP 依赖这条路径）。
type discoveryMsg struct {
	Version   int    `json:"v"`
	Kind      string `json:"kind"`
	NodeID    string `json:"nodeId"`
	Nick      string `json:"nick,omitempty"`
	AvatarVer int    `json:"avatarVer,omitempty"`
	// Signature 是个性签名（已通过「emoji 开头」校验），匿名模式下随昵称一起清空。
	Signature string `json:"sig,omitempty"`
	Role      string `json:"role,omitempty"`
	Epoch     uint64 `json:"epoch,omitempty"`
	TCPPort   int    `json:"tcpPort"`
	H5Port    int    `json:"h5Port,omitempty"`
	Anonymous bool   `json:"anonymous,omitempty"`
	Invisible bool   `json:"invisible,omitempty"`
	// AppVersion 是对端的应用版本（如 0.1.17），用于判断它认不认新的群操作。
	// 旧版本没有这个字段，反序列化为空串，按「太旧」处理（见 botGroupSupported）。
	AppVersion string `json:"appVersion,omitempty"`
	TS         int64  `json:"ts"`
}

// helloMsg 是 TCP 握手报文。
type helloMsg struct {
	NodeID     string `json:"nodeId"`
	Nick       string `json:"nick"`
	AvatarVer  int    `json:"avatarVer"`
	Signature  string `json:"sig,omitempty"`
	Role       string `json:"role"`
	Epoch      uint64 `json:"epoch"`
	TCPPort    int    `json:"tcpPort"`
	Nonce      string `json:"nonce"`
	Anonymous  bool   `json:"anonymous"`
	Invisible  bool   `json:"invisible"`
	SyncSeq    uint64 `json:"syncSeq"`
	AppVersion string `json:"appVersion,omitempty"`
}

// heartbeatMsg 是 TCP 心跳，同时携带角色与纪元，供从节点判断主节点存活。
type heartbeatMsg struct {
	NodeID     string `json:"nodeId"`
	Nick       string `json:"nick"`
	AvatarVer  int    `json:"avatarVer"`
	Signature  string `json:"sig,omitempty"`
	Role       string `json:"role"`
	Epoch      uint64 `json:"epoch"`
	TCPPort    int    `json:"tcpPort"`
	Anonymous  bool   `json:"anonymous"`
	Invisible  bool   `json:"invisible"`
	SyncSeq    uint64 `json:"syncSeq"`
	AppVersion string `json:"appVersion,omitempty"`
}

// ackMsg 确认一条消息已落盘，发送方据此停止关注（P11.2 只用于日志/诊断）。
type ackMsg struct {
	ID string `json:"id"`
}

// syncReqMsg 向对端请求序号大于 since 的同步记录。
type syncReqMsg struct {
	Since uint64 `json:"since"`
}

// syncRespMsg 返回同步记录与建议游标。
type syncRespMsg struct {
	Records []SyncRecord `json:"records"`
	Upto    uint64       `json:"upto"`
}

// groupOpMsg 是建群/邀请/退群请求；由主节点盖章后写入同步日志。
type groupOpMsg struct {
	Op    string `json:"op"`
	Actor string `json:"actor"`
	Group Group  `json:"group"`
	// ReqID 是发起方的请求号：主节点把处理结果（成功/拒绝原因）按它回给发起方，
	// 让「点了没反应」变成一条可见的错误（见 groupOpResultMsg）。
	ReqID string `json:"reqId,omitempty"`
}

// groupOpResultMsg 是主节点对 groupOpMsg 的处理结果回执。
//
// 只有 ReqID 非空时才回：旧版本主节点不回，发起方按超时处理（见 pendingGroupOp）。
type groupOpResultMsg struct {
	ReqID   string `json:"reqId"`
	GroupID string `json:"groupId"`
	Op      string `json:"op"`
	OK      bool   `json:"ok"`
	// Reason 是给人看的失败原因（版本太旧 / 不是创建者 / 不是群成员 …），
	// 由主节点给出，发起方直接显示，不用自己再猜一遍。
	Reason string `json:"reason,omitempty"`
}

// groupStateMsg 是主节点把权威群资料推给在线节点。
type groupStateMsg struct {
	Group Group `json:"group"`
}

// avatarRespMsg 返回某个节点的头像 PNG 与版本号。
type avatarRespMsg struct {
	Version int    `json:"version"`
	Data    []byte `json:"data"`
}

// 文件传输帧。
type fileAcceptMsg struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
}

type fileRejectMsg struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

type fileChunkMsg struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
}

type fileDoneMsg struct {
	ID string `json:"id"`
}

type fileCancelMsg struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

// fileReceiptMsg 是接收方给发送方的回执：文件是否已校验并落盘。
type fileReceiptMsg struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// burnReadMsg 是阅后即焚图片的「已查看」回执；Actor 用于群聊区分是谁看的。
//
// 旧版本节点收到这个未知帧会落到 switch 的默认分支静默丢弃，不会断连。
type burnReadMsg struct {
	ID    string `json:"id"`
	Actor string `json:"actor,omitempty"`
}

// 斗地主帧。
//
// 旧的点对点邀请（frameGameInvite）已经并入实时对战房间，帧号保留占位，
// 不再发送也不再处理，避免与旧版本节点错帧。
type gameRoomMsg struct {
	Room GameRoom `json:"room"`
}

// gameRoomOpMsg 是成员发给房主的房间操作；Host 只认 Actor 与连接节点一致的消息。
type gameRoomOpMsg struct {
	RoomID    string `json:"roomId"`
	Op        string `json:"op"` // join | leave | ready | unready | again
	Actor     string `json:"actor"`
	ActorNick string `json:"actorNick,omitempty"`
}

type gameJoinMsg struct {
	GameID string `json:"gameId"`
}

type gameActionMsg struct {
	GameID string `json:"gameId"`
	Actor  string `json:"actor"`
	Kind   string `json:"kind"` // ddz: bid|play|pass；gomoku: place；mahjong: discard|hu|gang|peng|pass
	Value  bool   `json:"value,omitempty"`
	Cards  []int  `json:"cards,omitempty"`
	Cell   int    `json:"cell,omitempty"`
	Tile   int    `json:"tile,omitempty"`
}

type gameStateMsg struct {
	State gameStateView `json:"state"`
}

type gameLeaveMsg struct {
	GameID string `json:"gameId"`
	// Reason 决定接收方的提示：again=本局结束等待再来；close/bye=房间关闭。
	Reason string `json:"reason,omitempty"`
}

// gameChatMsg 是牌局内的伴生聊天：点对点直发，不落库、不进会话。
type gameChatMsg struct {
	GameID   string `json:"gameId"`
	From     string `json:"from"`
	FromNick string `json:"fromNick"`
	Text     string `json:"text"`
	TS       int64  `json:"ts"`
}

// 局域网共享更新包（LanCache）帧。
//
// 仅传递安装包字节与摘要：接收方必须按签名 feed 的 size + sha256 全量校验，
// 服务端只按 sha256 查本地索引，不接受任何客户端提供的路径。
type updateQueryMsg struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type updateOfferMsg struct {
	ID      string `json:"id"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Version string `json:"version,omitempty"`
}

type updateRejectMsg struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

type updateAcceptMsg struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Offset int64  `json:"offset"`
}

type updateChunkMsg struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
}

type updateDoneMsg struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

type updateCancelMsg struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

// writeFrame 写一帧：[4 字节大端长度][1 字节类型][payload]。
func writeFrame(w io.Writer, typ byte, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("序列化帧失败: %w", err)
	}
	if len(payload) > maxFrameSize {
		return fmt.Errorf("帧过大: %d 字节", len(payload))
	}
	buf := make([]byte, 5+len(payload))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(payload)))
	buf[4] = typ
	copy(buf[5:], payload)
	if _, err := w.Write(buf); err != nil {
		return err
	}
	return nil
}

// readFrame 读一帧；长度超限直接报错，避免恶意报文撑爆内存。
func readFrame(r io.Reader) (byte, []byte, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(header[:4])
	if size == 0 || size > maxFrameSize {
		return 0, nil, fmt.Errorf("非法帧长度: %d", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return header[4], payload, nil
}

// elect 按 nodeId 升序选出主节点与从节点。
//
// P11 没有「服务器优先级」配置项，排序键暂时只有 nodeId；以后加优先级时
// 在这里换成 (priority, nodeId) 即可，调用方不用动。
func elect(alive []string) (leader, standby string) {
	if len(alive) == 0 {
		return "", ""
	}
	sorted := append([]string(nil), alive...)
	sort.Strings(sorted)
	leader = sorted[0]
	if len(sorted) > 1 {
		standby = sorted[1]
	}
	return leader, standby
}
