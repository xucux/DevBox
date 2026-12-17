package lanchat

import (
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xucux/devbox/internal/core"
)

const (
	heartbeatInterval   = 2 * time.Second
	peerTimeout         = 6 * time.Second
	announceInterval    = 5 * time.Second
	manualProbeInterval = 10 * time.Second
	// peerOnlineWindow 是「最近可见」的在线窗口；广播周期 5s，留出抖动余量。
	peerOnlineWindow = 12 * time.Second
	watchInterval    = time.Second
	dialInterval     = time.Second
	dialTimeout      = 3 * time.Second
	handshakeTimeout = 5 * time.Second
	dialBackoffMin   = time.Second
	dialBackoffMax   = 30 * time.Second
	peerStaleAfter   = 30 * time.Second
)

// Handler 是引擎与聊天存储之间的回调；测试可不设置。
type Handler interface {
	// HandleMessage 收到发给本机的消息（直连或主节点投递）。
	HandleMessage(msg Message)
	// HandleSubmit 主节点收到一条需要落同步日志的消息。
	HandleSubmit(msg Message)
	// HandleSyncReq 返回序号大于 since 的记录与建议游标。
	HandleSyncReq(since uint64) ([]SyncRecord, uint64)
	// HandleSyncResp 应用对端下发的记录。
	HandleSyncResp(records []SyncRecord, upto uint64)
	// SyncCursor 返回本机已同步到的序号。
	SyncCursor() uint64
	// HandleGroupOp 由主节点处理群操作并返回权威群资料；拒绝时返回零值。
	HandleGroupOp(op groupOpMsg) Group
	// HandleGroupState 应用主节点推送的群资料。
	HandleGroupState(group Group)
}

// GroupOpReasoner 可选实现：主节点给出拒绝群操作的原因（给人看的一句话），
// 通过 groupOpResultMsg 回给发起方显示，避免「点了没反应」。
type GroupOpReasoner interface {
	GroupOpRejectReason(op groupOpMsg) string
}

// FileHandler 是可选的文件传输回调；Feature 实现它，测试可不实现。
type FileHandler interface {
	HandleFileAccept(fromNode, msgID string, offset int64)
	HandleFileReject(fromNode, msgID, reason string)
	HandleFileChunk(fromNode string, chunk fileChunkMsg)
	HandleFileDone(fromNode, msgID string)
	HandleFileCancel(fromNode, msgID, reason string)
	// HandleFileReceipt 发送方收到接收方的接收结果（落盘成功或失败）。
	HandleFileReceipt(fromNode, msgID string, ok bool, reason string)
	// HandleBurnRead 发送方收到「对方已查看阅后即焚图片」的回执。
	HandleBurnRead(fromNode, msgID, actor string)
}

// UpdateHandler 是局域网共享更新包的可选回调；Feature 实现它。
//
// 回调在对应连接的读循环 goroutine 上执行：不得阻塞做重活（大文件读写另起 goroutine）。
type UpdateHandler interface {
	HandleUpdateQuery(fromNode string, msg updateQueryMsg)
	HandleUpdateOffer(fromNode string, msg updateOfferMsg)
	HandleUpdateReject(fromNode string, msg updateRejectMsg)
	HandleUpdateAccept(fromNode string, msg updateAcceptMsg)
	HandleUpdateChunk(fromNode string, msg updateChunkMsg)
	HandleUpdateDone(fromNode string, msg updateDoneMsg)
	HandleUpdateCancel(fromNode string, msg updateCancelMsg)
}

// PeerGoneHandler 可选：TCP 连接断开时通知（更新包共享用来尽快停掉发送/拉取）。
type PeerGoneHandler interface {
	HandlePeerDisconnected(nodeID string)
}

// GameHandler 是实时对战的可选回调。
type GameHandler interface {
	HandleGameRoom(fromNode string, msg gameRoomMsg)
	HandleGameRoomOp(fromNode string, msg gameRoomOpMsg)
	HandleGameState(fromNode string, msg gameStateMsg)
	HandleGameAction(fromNode string, msg gameActionMsg)
	HandleGameJoin(fromNode string, msg gameJoinMsg)
	HandleGameLeave(fromNode string, msg gameLeaveMsg)
	HandleGameChat(fromNode string, msg gameChatMsg)
}

// PeerHandler 在 TCP 连接建立后回调，用于牌局断线重连补状态。
type PeerHandler interface {
	HandlePeerConnected(nodeID string)
}

// EngineDeps 是引擎的依赖；Notify、Log、Handler 可为 nil（测试）。
type EngineDeps struct {
	Identity      Identity
	Config        Config
	Notify        func()
	Log           *core.Logger
	Handler       Handler
	InitialCursor uint64
	// LocalAvatar 是本机头像 PNG；为空表示没有头像。
	LocalAvatar    []byte
	LocalAvatarVer int
	// AppVersion 是本机应用版本（如 0.1.17），广播给对端用于判断它认不认新的群操作。
	AppVersion string
}

// PeerView 是网络里一个节点的只读快照。
type PeerView struct {
	NodeID    string
	Nick      string
	AvatarVer int
	// Signature 是对方的个性签名（空表示没写）：随 discovery / hello / heartbeat 同步。
	Signature string
	IP        string
	TCPPort   int
	Role      string
	Epoch     uint64
	SyncSeq   uint64
	Anonymous bool
	Invisible bool
	Connected bool
	// AppVersion 是对端应用版本（空 = 旧版本，不认识新的群操作）。
	AppVersion string
	// Online 是联系人页展示的可达性：TCP 已连或最近一次 UDP 可见。
	Online   bool
	LastSeen time.Time
}

// Snapshot 是页面每帧读取的引擎状态。
type Snapshot struct {
	Running bool
	Role    string
	Epoch   uint64
	UDPPort int
	TCPPort int
	Err     string
	Peers   []PeerView
	// Leader 是当前主节点的 NodeID（空 = 没有主节点或本机就是主节点）。
	Leader string
	// LeaderVersion 是主节点的应用版本：机器人进群前要确认它认识新的群操作。
	LeaderVersion string
}

type peer struct {
	info     PeerView
	conn     *peerConn
	lastSeen time.Time // 只由 TCP 帧刷新，用于判断连接是否假死
	udpSeen  time.Time // UDP 广播/探测时间，用于过期清理
	nextDial time.Time
	backoff  time.Duration
	manual   bool
}

type avatarData struct {
	version int
	data    []byte
}

type manualSeed struct {
	raw       string
	host      string
	tcpPort   int
	tcpAddr   string
	udpAddr   string
	nextDial  time.Time
	nextProbe time.Time
	backoff   time.Duration
}

// Engine 负责 UDP 发现、TCP 连接、心跳与主从选举。
//
// 状态由 mu 保护；页面通过 Snapshot 读取，不直接碰内部字段。
type Engine struct {
	deps  EngineDeps
	ident Identity
	log   *core.Logger

	mu       sync.RWMutex
	cfg      Config
	running  bool
	role     string
	epoch    uint64
	localSeq uint64
	nodes    map[string]*peer
	seeds    []*manualSeed
	errText  string
	udpPort  int
	tcpPort  int

	stopCh    chan struct{}
	syncKick  chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
	udp       *net.UDPConn
	listener  net.Listener
	nonce     string

	avatarVer  int
	avatarData []byte
	avatars    map[string]avatarData
	avatarReq  map[string]int

	// appVersion 是本机版本号，随 discovery/hello/heartbeat 广播（只在启动时定下）。
	appVersion string

	// 群操作回执：groupOpWait 按 ReqID 记着发起方的回调，由超时与回执两路消费。
	groupOpMu   sync.Mutex
	groupOpSeq  uint64
	groupOpWait map[string]func(ok bool, reason string)

	// 发现扫描日志只存内存：环形上限 + 按节点限频，供扫描弹窗展示。
	scanLog        []scanEvent
	announceLogged map[string]time.Time
}

// NewEngine 构造引擎；Start 之前不会占用任何端口。
func NewEngine(d EngineDeps) *Engine {
	return &Engine{
		deps:           d,
		ident:          d.Identity,
		cfg:            d.Config.WithDefaults(),
		nodes:          map[string]*peer{},
		announceLogged: map[string]time.Time{},
		log:            d.Log,
		appVersion:     d.AppVersion,
	}
}

// Start 绑定 TCP/UDP 并启动后台循环。
//
// TCP 绑定失败直接返回错误（没有控制通道就没法工作）；UDP 失败只记录到
// Snapshot.Err，TCP 与手动添加 IP 仍可用。
func (e *Engine) Start() error {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return nil
	}
	cfg := applyEnvPorts(e.cfg.WithDefaults())
	nonce, err := randomHex()
	if err != nil {
		e.mu.Unlock()
		return err
	}
	e.cfg = cfg
	e.seeds = parseSeeds(cfg.ManualPeers, cfg.UDPPort)
	e.nodes = map[string]*peer{}
	e.avatars = map[string]avatarData{}
	e.avatarReq = map[string]int{}
	e.avatarVer = e.deps.LocalAvatarVer
	e.avatarData = append([]byte(nil), e.deps.LocalAvatar...)
	e.stopCh = make(chan struct{})
	e.syncKick = make(chan struct{}, 1)
	e.nonce = nonce
	e.role = ""
	e.epoch = 0
	e.localSeq = e.deps.InitialCursor
	e.errText = ""
	e.mu.Unlock()

	if err := e.startTCP(); err != nil {
		return err
	}
	e.startDiscovery()

	e.wg.Add(4)
	go e.watchLoop()
	go e.dialLoop()
	go e.probeLoop()
	go e.syncLoop()

	e.probeSeeds()
	e.recomputeAndNotify()

	e.mu.RLock()
	tcpPort := e.tcpPort
	e.mu.RUnlock()
	if e.log != nil {
		e.log.Info("局域网聊天已启动", "node", e.ident.NodeID, "tcp", tcpPort)
	}
	return nil
}

// Stop 关闭端口与所有连接；同一个 Engine 不设计成可重复启动。
func (e *Engine) Stop() {
	e.closeOnce.Do(func() {
		e.mu.RLock()
		running := e.running
		stop := e.stopCh
		e.mu.RUnlock()
		if !running || stop == nil {
			return
		}

		close(stop)
		e.sendBye()
		if e.udp != nil {
			_ = e.udp.Close()
		}
		if e.listener != nil {
			_ = e.listener.Close()
		}

		e.mu.Lock()
		var conns []*peerConn
		for _, p := range e.nodes {
			if p.conn != nil {
				conns = append(conns, p.conn)
				p.conn = nil
			}
		}
		e.mu.Unlock()
		for _, conn := range conns {
			conn.close()
		}

		e.wg.Wait()

		e.mu.Lock()
		e.running = false
		e.role = ""
		e.nodes = map[string]*peer{}
		e.udp = nil
		e.listener = nil
		e.mu.Unlock()
		e.Notify()
	})
}

// Snapshot 返回当前状态，页面每帧调用一次。
func (e *Engine) Snapshot() Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	snap := Snapshot{
		Running: e.running,
		Role:    e.role,
		Epoch:   e.epoch,
		UDPPort: e.udpPort,
		TCPPort: e.tcpPort,
		Err:     e.errText,
	}
	now := time.Now()
	for _, p := range e.nodes {
		info := p.info
		info.Online = info.Connected || now.Sub(p.udpSeen) < peerOnlineWindow
		snap.Peers = append(snap.Peers, info)
	}
	// 主节点版本：本机就是主节点时用自己的版本，否则从连通的对端里按 elect 找。
	if e.role == RoleLeader {
		snap.Leader = e.ident.NodeID
		snap.LeaderVersion = e.appVersion
	} else {
		alive := []string{e.ident.NodeID}
		for id, p := range e.nodes {
			if p.conn != nil && now.Sub(p.lastSeen) <= peerTimeout {
				alive = append(alive, id)
			}
		}
		if leader, _ := elect(alive); leader != "" && leader != e.ident.NodeID {
			snap.Leader = leader
			if p := e.nodes[leader]; p != nil {
				snap.LeaderVersion = p.info.AppVersion
			}
		}
	}
	sort.SliceStable(snap.Peers, func(i, j int) bool {
		a, b := snap.Peers[i], snap.Peers[j]
		if roleRank(a.Role) != roleRank(b.Role) {
			return roleRank(a.Role) < roleRank(b.Role)
		}
		if a.Online != b.Online {
			return a.Online
		}
		if a.Connected != b.Connected {
			return a.Connected
		}
		return a.Nick < b.Nick
	})
	return snap
}

// ScanLog 返回最近的发现日志（旧的在前）。
func (e *Engine) ScanLog() []scanEvent {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return append([]scanEvent(nil), e.scanLog...)
}

// ScanTargets 返回当前扫描使用的网段与广播地址。
func (e *Engine) ScanTargets() []scanTarget {
	e.mu.RLock()
	port := e.udpPort
	if port == 0 {
		port = e.cfg.UDPPort
	}
	e.mu.RUnlock()
	return scanTargets(port)
}

// recordScan 追加一条扫描记录并请求重绘。
func (e *Engine) recordScan(kind, target, peer string) {
	e.mu.Lock()
	e.appendScanLocked(kind, target, peer)
	e.mu.Unlock()
	e.Notify()
}

// appendScanLocked 必须在持锁时调用。
func (e *Engine) appendScanLocked(kind, target, peer string) {
	e.scanLog = append(e.scanLog, scanEvent{Time: time.Now(), Kind: kind, Target: target, Peer: peer})
	if len(e.scanLog) > scanLogLimit {
		e.scanLog = append([]scanEvent(nil), e.scanLog[len(e.scanLog)-scanLogLimit:]...)
	}
}

// recordAnnounce 记录发现应答，同一节点 10s 内只记一条，避免周期广播刷屏。
func (e *Engine) recordAnnounce(nodeID, target, peer string) {
	now := time.Now()
	e.mu.Lock()
	if last, ok := e.announceLogged[nodeID]; ok && now.Sub(last) < scanAnnounceLogInterval {
		e.mu.Unlock()
		return
	}
	e.announceLogged[nodeID] = now
	e.appendScanLocked(scanEventAnnounceRecv, target, peer)
	e.mu.Unlock()
	e.Notify()
}

func roleRank(role string) int {
	switch role {
	case RoleLeader:
		return 0
	case RoleStandby:
		return 1
	default:
		return 2
	}
}

// SetProfile 在昵称/签名/可见性变化后刷新广播内容。
func (e *Engine) SetProfile(cfg Config) {
	e.mu.Lock()
	e.cfg.Nickname = cfg.Nickname
	e.cfg.Signature = cfg.Signature
	e.cfg.Visibility = cfg.Visibility
	e.cfg.H5 = cfg.H5
	running := e.running
	e.mu.Unlock()
	if running {
		e.broadcast(kindAnnounce)
	}
}

// SetManualPeers 替换手动地址并立即探测一次。
func (e *Engine) SetManualPeers(list []string) {
	e.mu.Lock()
	e.cfg.ManualPeers = append([]string(nil), list...)
	e.seeds = parseSeeds(list, e.cfg.UDPPort)
	for _, p := range e.nodes {
		p.manual = p.manual || e.marksManualLocked(p.info.IP, p.info.TCPPort)
	}
	e.mu.Unlock()
	e.probeSeeds()
}

// ProbeNow 立即重发一轮发现探测，供「刷新好友列表」使用。
//
// 广播探测让同广播域的节点当场应答，单播探测打手动地址；同时把节点与种子的
// 拨号退避清零，卡在 30s 长退避里的连接会马上重试，不用等下一个周期。
func (e *Engine) ProbeNow() {
	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		return
	}
	for _, p := range e.nodes {
		p.nextDial = time.Time{}
		p.backoff = 0
	}
	for _, seed := range e.seeds {
		seed.nextProbe = time.Time{}
		seed.nextDial = time.Time{}
		seed.backoff = 0
	}
	e.mu.Unlock()

	// 隐身模式仍不向广播域暴露自己，但手动地址的单播探测照发（与 broadcastLoop 一致）。
	if e.visibility() != VisibilityInvisible {
		e.broadcast(kindProbe)
		e.probeSubnets()
	}
	e.probeSeeds()
	e.Notify()
}

// Notify 请求页面重绘；Invalidator.Invalidate 本身允许任意 goroutine 调用。
func (e *Engine) Notify() {
	if e.deps.Notify != nil {
		e.deps.Notify()
	}
}

// SetSyncCursor 由聊天层在应用同步记录后回写，供心跳广播给其他节点。
func (e *Engine) SetSyncCursor(seq uint64) {
	e.mu.Lock()
	if seq > e.localSeq {
		e.localSeq = seq
	}
	e.mu.Unlock()
}

// SendMessage 发送一条消息。
//
// 主节点：写入同步日志并尝试实时投递；普通节点：先直连收件人降低延迟，
// 同时提交给主节点做离线兜底。重复投递由消息 ID 在存储层去重。
func (e *Engine) SendMessage(msg Message) (direct, submitted bool) {
	e.mu.RLock()
	role := e.role
	self := e.ident.NodeID
	leader := e.leaderConnLocked()
	e.mu.RUnlock()

	if role == RoleLeader {
		if e.deps.Handler != nil {
			e.deps.Handler.HandleSubmit(msg)
		}
		if msg.To != "" && msg.To != self {
			direct = e.sendTo(msg.To, frameMsg, msg)
		}
		return direct, true
	}

	if msg.To != "" && msg.To != self {
		direct = e.sendTo(msg.To, frameMsg, msg)
	}
	if leader != nil {
		submitted = leader.send(frameSubmit, msg) == nil
	}
	return direct, submitted
}

func (e *Engine) sendTo(nodeID string, typ byte, value any) bool {
	e.mu.RLock()
	p := e.nodes[nodeID]
	var pc *peerConn
	if p != nil {
		pc = p.conn
	}
	e.mu.RUnlock()
	if pc == nil || pc.closed.Load() {
		return false
	}
	return pc.send(typ, value) == nil
}

// 文件传输的发送入口：接收方发 accept/reject/cancel，发送方发 chunk/done/cancel。
func (e *Engine) SendFileAccept(nodeID, msgID string, offset int64) bool {
	return e.sendTo(nodeID, frameFileAccept, fileAcceptMsg{ID: msgID, Offset: offset})
}

func (e *Engine) SendFileReject(nodeID, msgID, reason string) bool {
	return e.sendTo(nodeID, frameFileReject, fileRejectMsg{ID: msgID, Reason: reason})
}

func (e *Engine) SendFileChunk(nodeID string, chunk fileChunkMsg) bool {
	return e.sendTo(nodeID, frameFileChunk, chunk)
}

func (e *Engine) SendFileDone(nodeID, msgID string) bool {
	return e.sendTo(nodeID, frameFileDone, fileDoneMsg{ID: msgID})
}

func (e *Engine) SendFileCancel(nodeID, msgID, reason string) bool {
	return e.sendTo(nodeID, frameFileCancel, fileCancelMsg{ID: msgID, Reason: reason})
}

// SendFileReceipt 把「接收成功/失败」回执发给发送方。
func (e *Engine) SendFileReceipt(nodeID, msgID string, ok bool, reason string) bool {
	return e.sendTo(nodeID, frameFileReceipt, fileReceiptMsg{ID: msgID, OK: ok, Reason: reason})
}

// SendBurnRead 告诉发送方「这条阅后即焚消息已被查看」。
func (e *Engine) SendBurnRead(nodeID, msgID, actor string) bool {
	return e.sendTo(nodeID, frameBurnRead, burnReadMsg{ID: msgID, Actor: actor})
}

// 局域网更新包共享的发送入口。
func (e *Engine) SendUpdateQuery(nodeID string, msg updateQueryMsg) bool {
	return e.sendTo(nodeID, frameUpdateQuery, msg)
}

func (e *Engine) SendUpdateOffer(nodeID string, msg updateOfferMsg) bool {
	return e.sendTo(nodeID, frameUpdateOffer, msg)
}

func (e *Engine) SendUpdateReject(nodeID string, msg updateRejectMsg) bool {
	return e.sendTo(nodeID, frameUpdateReject, msg)
}

func (e *Engine) SendUpdateAccept(nodeID string, msg updateAcceptMsg) bool {
	return e.sendTo(nodeID, frameUpdateAccept, msg)
}

func (e *Engine) SendUpdateChunk(nodeID string, msg updateChunkMsg) bool {
	return e.sendTo(nodeID, frameUpdateChunk, msg)
}

func (e *Engine) SendUpdateDone(nodeID string, msg updateDoneMsg) bool {
	return e.sendTo(nodeID, frameUpdateDone, msg)
}

func (e *Engine) SendUpdateCancel(nodeID string, msg updateCancelMsg) bool {
	return e.sendTo(nodeID, frameUpdateCancel, msg)
}

func (e *Engine) updateHandler() UpdateHandler {
	handler, ok := e.deps.Handler.(UpdateHandler)
	if !ok {
		return nil
	}
	return handler
}

func (e *Engine) fileHandler() FileHandler {
	handler, ok := e.deps.Handler.(FileHandler)
	if !ok {
		return nil
	}
	return handler
}

func (e *Engine) gameHandler() GameHandler {
	handler, ok := e.deps.Handler.(GameHandler)
	if !ok {
		return nil
	}
	return handler
}

func (e *Engine) SendGameRoom(nodeID string, room GameRoom) bool {
	return e.sendTo(nodeID, frameGameRoom, gameRoomMsg{Room: room})
}

func (e *Engine) SendGameRoomOp(hostNodeID string, msg gameRoomOpMsg) bool {
	return e.sendTo(hostNodeID, frameGameRoomOp, msg)
}

func (e *Engine) SendGameState(nodeID string, state gameStateView) bool {
	return e.sendTo(nodeID, frameGameState, gameStateMsg{State: state})
}

func (e *Engine) SendGameAction(hostNodeID string, msg gameActionMsg) bool {
	return e.sendTo(hostNodeID, frameGameAction, msg)
}

func (e *Engine) SendGameJoin(hostNodeID string, msg gameJoinMsg) bool {
	return e.sendTo(hostNodeID, frameGameJoin, msg)
}

func (e *Engine) SendGameLeave(nodeID string, msg gameLeaveMsg) bool {
	return e.sendTo(nodeID, frameGameLeave, msg)
}

func (e *Engine) SendGameChat(nodeID string, msg gameChatMsg) bool {
	return e.sendTo(nodeID, frameGameChat, msg)
}

// leaderConnLocked 返回当前主节点的连接；调用方需持有 mu。
func (e *Engine) leaderConnLocked() *peerConn {
	alive := []string{e.ident.NodeID}
	for id, p := range e.nodes {
		if p.conn != nil && time.Since(p.lastSeen) <= peerTimeout {
			alive = append(alive, id)
		}
	}
	leader, _ := elect(alive)
	if leader == "" || leader == e.ident.NodeID {
		return nil
	}
	if p := e.nodes[leader]; p != nil {
		return p.conn
	}
	return nil
}

func (e *Engine) isLeader() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.role == RoleLeader
}

func (e *Engine) syncLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
		case <-e.syncKick:
		}
		e.requestSync()
	}
}

func (e *Engine) kickSync() {
	e.mu.RLock()
	kick := e.syncKick
	e.mu.RUnlock()
	if kick == nil {
		return
	}
	select {
	case kick <- struct{}{}:
	default:
	}
}

// requestSync 向「已知同步序号最高」的连接请求增量；没有更高序号时，
// 非主节点仍向主节点问一次，确保游标能推进。
func (e *Engine) requestSync() {
	if e.deps.Handler == nil {
		return
	}
	e.mu.RLock()
	own := e.localSeq
	role := e.role
	var target *peerConn
	var best uint64
	for _, p := range e.nodes {
		if p.conn == nil {
			continue
		}
		if p.info.SyncSeq > best {
			best = p.info.SyncSeq
			target = p.conn
		}
	}
	if target == nil && role != RoleLeader {
		target = e.leaderConnLocked()
	}
	e.mu.RUnlock()
	if target == nil {
		return
	}
	if best <= own && role == RoleLeader {
		return
	}
	_ = target.send(frameSyncReq, syncReqMsg{Since: own})
}

func (e *Engine) answerSync(pc *peerConn, req syncReqMsg) {
	if e.deps.Handler == nil {
		return
	}
	records, upto := e.deps.Handler.HandleSyncReq(req.Since)
	_ = pc.send(frameSyncResp, syncRespMsg{Records: records, Upto: upto})
}

func (e *Engine) handleSubmit(msg Message) {
	if e.deps.Handler == nil || !e.isLeader() {
		return
	}
	e.deps.Handler.HandleSubmit(msg)
	if GroupIDFromConv(msg.ConvID) != "" || msg.To == "" {
		return
	}
	if msg.To != e.ident.NodeID {
		e.sendTo(msg.To, frameMsg, msg)
	}
}

// SendGroupMessage 把一条群消息发给所有在线成员，并提交主节点做离线同步。
func (e *Engine) SendGroupMessage(msg Message, members []string) (delivered, submitted bool) {
	self := e.ident.NodeID
	if e.isLeader() {
		if e.deps.Handler != nil {
			e.deps.Handler.HandleSubmit(msg)
		}
		for _, member := range members {
			if member == self {
				continue
			}
			if e.sendTo(member, frameMsg, msg) {
				delivered = true
			}
		}
		return delivered, true
	}
	for _, member := range members {
		if member == self {
			continue
		}
		if e.sendTo(member, frameMsg, msg) {
			delivered = true
		}
	}
	e.mu.RLock()
	leader := e.leaderConnLocked()
	e.mu.RUnlock()
	if leader != nil {
		submitted = leader.send(frameSubmit, msg) == nil
	}
	return delivered, submitted
}

// SendGroupOp 把群操作交给主节点；本机是主节点时直接处理。
//
// done 可为 nil。非 nil 时保证只回调一次：主节点给出结果、超时、或没有可用的
// 主节点。它是把「点了没反应」变成可见错误的唯一入口（计划 §4.5）。
func (e *Engine) SendGroupOp(op groupOpMsg, done func(ok bool, reason string)) {
	if e.isLeader() {
		group, reason := e.applyGroupOp(op, nil)
		if done != nil {
			done(group.ID != "", reason)
		}
		return
	}
	e.mu.RLock()
	leader := e.leaderConnLocked()
	e.mu.RUnlock()
	if leader == nil {
		if done != nil {
			done(false, "")
		}
		return
	}
	reqID := e.nextGroupOpReqID()
	op.ReqID = reqID
	if done != nil {
		e.rememberGroupOp(reqID, done)
	}
	if err := leader.send(frameGroupOp, op); err != nil {
		e.forgetGroupOp(reqID)
		if done != nil {
			done(false, "")
		}
	}
}

// groupOpTimeout 是等主节点回执的上限：超过就按「没响应」处理，
// 避免一个永远不来的回执把界面上的错误提示吞掉。
const groupOpTimeout = 6 * time.Second

func (e *Engine) nextGroupOpReqID() string {
	e.groupOpMu.Lock()
	defer e.groupOpMu.Unlock()
	e.groupOpSeq++
	return e.ident.NodeID + "-" + strconv.FormatUint(e.groupOpSeq, 36)
}

// rememberGroupOp 登记一个等回执的回调，并挂一个超时兜底。
func (e *Engine) rememberGroupOp(reqID string, done func(ok bool, reason string)) {
	if e.groupOpWait == nil {
		e.groupOpWait = map[string]func(ok bool, reason string){}
	}
	e.groupOpWait[reqID] = done
	time.AfterFunc(groupOpTimeout, func() { e.forgetGroupOp(reqID) })
}

// forgetGroupOp 取下回调并调用（reason 为空表示超时/无响应）。
func (e *Engine) forgetGroupOp(reqID string) {
	e.groupOpMu.Lock()
	done, ok := e.groupOpWait[reqID]
	if ok {
		delete(e.groupOpWait, reqID)
	}
	e.groupOpMu.Unlock()
	if ok && done != nil {
		done(false, "")
	}
}

// resolveGroupOp 是收到主节点回执时的入口：取下回调并带结果调用。
func (e *Engine) resolveGroupOp(msg groupOpResultMsg) {
	e.groupOpMu.Lock()
	done, ok := e.groupOpWait[msg.ReqID]
	if ok {
		delete(e.groupOpWait, msg.ReqID)
	}
	e.groupOpMu.Unlock()
	if ok && done != nil {
		done(msg.OK, msg.Reason)
	}
}

// applyGroupOp 处理一条群操作：本机是主节点时盖章并广播，返回权威群资料与拒绝原因。
//
// from 为 nil 表示本机自己发起的（主节点本地处理）；非 nil 时会按 ReqID 回执，
// 让发起方知道这次操作到底成没成。
func (e *Engine) applyGroupOp(op groupOpMsg, from *peerConn) (Group, string) {
	if e.deps.Handler == nil || !e.isLeader() {
		return Group{}, ""
	}
	group := e.deps.Handler.HandleGroupOp(op)
	reason := ""
	if group.ID == "" {
		if reasoner, ok := e.deps.Handler.(GroupOpReasoner); ok {
			reason = reasoner.GroupOpRejectReason(op)
		}
	} else {
		e.publishGroup(group)
	}
	if from != nil && op.ReqID != "" {
		_ = from.send(frameGroupOpResult, groupOpResultMsg{
			ReqID:   op.ReqID,
			GroupID: op.Group.ID,
			Op:      op.Op,
			OK:      group.ID != "",
			Reason:  reason,
		})
	}
	return group, reason
}

// publishGroup 把主节点盖章后的群资料推给所有在线节点（发送方也收，覆盖乐观版本）。
func (e *Engine) publishGroup(group Group) {
	e.mu.RLock()
	conns := make([]*peerConn, 0, len(e.nodes))
	for _, p := range e.nodes {
		if p.conn != nil {
			conns = append(conns, p.conn)
		}
	}
	e.mu.RUnlock()
	for _, pc := range conns {
		_ = pc.send(frameGroupState, groupStateMsg{Group: group})
	}
	e.Notify()
}

// SetAvatar 更新本机头像与版本，下一次心跳即可广播。
func (e *Engine) SetAvatar(version int, data []byte) {
	e.mu.Lock()
	e.avatarVer = version
	e.avatarData = append([]byte(nil), data...)
	e.mu.Unlock()
	e.Notify()
}

// Avatar 返回某个节点缓存的头像；本机返回自己的。
func (e *Engine) Avatar(nodeID string) (int, []byte) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if nodeID == e.ident.NodeID {
		return e.avatarVer, append([]byte(nil), e.avatarData...)
	}
	entry, ok := e.avatars[nodeID]
	if !ok {
		return 0, nil
	}
	return entry.version, append([]byte(nil), entry.data...)
}

// AvatarVersion 只返回版本号，供界面每帧做缓存判断，避免复制头像字节。
func (e *Engine) AvatarVersion(nodeID string) int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if nodeID == e.ident.NodeID {
		return e.avatarVer
	}
	return e.avatars[nodeID].version
}

func (e *Engine) requestAvatar(pc *peerConn, nodeID string, version int, anonymous bool) {
	if anonymous || version <= 0 {
		return
	}
	e.mu.Lock()
	if entry, ok := e.avatars[nodeID]; ok && entry.version >= version {
		e.mu.Unlock()
		return
	}
	if e.avatarReq[nodeID] >= version {
		e.mu.Unlock()
		return
	}
	e.avatarReq[nodeID] = version
	e.mu.Unlock()
	_ = pc.send(frameAvatarReq, struct{}{})
}

func (e *Engine) handleAvatarResp(pc *peerConn, resp avatarRespMsg) {
	if resp.Version <= 0 || len(resp.Data) == 0 || len(resp.Data) > 512<<10 {
		return
	}
	e.mu.Lock()
	old, ok := e.avatars[pc.nodeID]
	if !ok || resp.Version > old.version {
		e.avatars[pc.nodeID] = avatarData{version: resp.Version, data: append([]byte(nil), resp.Data...)}
	}
	delete(e.avatarReq, pc.nodeID)
	e.mu.Unlock()
	e.Notify()
}

func (e *Engine) serveAvatar(pc *peerConn) {
	e.mu.RLock()
	version := e.avatarVer
	data := append([]byte(nil), e.avatarData...)
	anonymous := e.cfg.Visibility == VisibilityAnonymous
	e.mu.RUnlock()
	if anonymous || version <= 0 || len(data) == 0 {
		return
	}
	_ = pc.send(frameAvatarResp, avatarRespMsg{Version: version, Data: data})
}

func (e *Engine) recomputeAndNotify() {
	e.mu.Lock()
	changed := e.recomputeRoleLocked()
	role, epoch := e.role, e.epoch
	e.mu.Unlock()
	if changed {
		if e.log != nil {
			e.log.Info("局域网角色变化", "role", role, "epoch", epoch)
		}
		e.Notify()
	}
}

// recomputeRoleLocked 用「已建立 TCP 连接且心跳未超时」的节点集合重算角色。
//
// 只有 TCP 连通的节点才算存活：UDP 能听到但 TCP 连不上时，选它也当不了服务器。
func (e *Engine) recomputeRoleLocked() bool {
	alive := []string{e.ident.NodeID}
	maxEpoch := e.epoch
	for id, p := range e.nodes {
		if p.conn == nil {
			continue
		}
		if time.Since(p.lastSeen) > peerTimeout {
			continue
		}
		alive = append(alive, id)
		if p.info.Epoch > maxEpoch {
			maxEpoch = p.info.Epoch
		}
	}
	leader, standby := elect(alive)
	desired := RoleFollower
	switch e.ident.NodeID {
	case leader:
		desired = RoleLeader
	case standby:
		desired = RoleStandby
	}

	if desired == RoleLeader && e.role != RoleLeader {
		if maxEpoch > e.epoch {
			e.epoch = maxEpoch
		}
		e.epoch++
	} else if e.epoch < maxEpoch {
		e.epoch = maxEpoch
	}
	if e.role == desired {
		return false
	}
	e.role = desired
	return true
}

func (e *Engine) watchLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			e.prunePeers()
		}
	}
}

func (e *Engine) prunePeers() {
	now := time.Now()
	e.mu.Lock()
	changed := false
	var stale []*peerConn
	for id, p := range e.nodes {
		if p.conn != nil && now.Sub(p.lastSeen) > peerTimeout {
			stale = append(stale, p.conn)
			p.conn = nil
			p.info.Connected = false
			p.backoff = dialBackoffMin
			p.nextDial = now.Add(dialBackoffMin)
			changed = true
		}
		if p.conn == nil && now.Sub(p.udpSeen) > peerStaleAfter && now.Sub(p.lastSeen) > peerStaleAfter {
			delete(e.nodes, id)
			changed = true
		}
	}
	if e.recomputeRoleLocked() {
		changed = true
	}
	e.mu.Unlock()
	for _, conn := range stale {
		conn.close()
	}
	if changed {
		e.Notify()
	}
}

func (e *Engine) dialLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(dialInterval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case now := <-ticker.C:
			e.scheduleDials(now)
		}
	}
}

func (e *Engine) scheduleDials(now time.Time) {
	e.mu.Lock()
	var targets []string
	for id, p := range e.nodes {
		if p.conn != nil || p.info.IP == "" || p.info.TCPPort <= 0 {
			continue
		}
		if !p.manual && e.ident.NodeID >= id {
			continue
		}
		if now.Before(p.nextDial) {
			continue
		}
		if p.nextDial.IsZero() || p.backoff == 0 {
			p.backoff = dialBackoffMin
		}
		p.nextDial = now.Add(p.backoff)
		if p.backoff < dialBackoffMax {
			p.backoff *= 2
		}
		targets = append(targets, net.JoinHostPort(p.info.IP, strconv.Itoa(p.info.TCPPort)))
	}
	for _, seed := range e.seeds {
		if e.seedPeerLocked(seed) || now.Before(seed.nextDial) {
			continue
		}
		if seed.nextDial.IsZero() || seed.backoff == 0 {
			seed.backoff = dialBackoffMin
		}
		seed.nextDial = now.Add(seed.backoff)
		if seed.backoff < dialBackoffMax {
			seed.backoff *= 2
		}
		targets = append(targets, seed.tcpAddr)
	}
	e.mu.Unlock()

	for _, addr := range targets {
		addr := addr
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.dial(addr)
		}()
	}
}

func (e *Engine) probeLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(manualProbeInterval)
	defer ticker.Stop()
	sweep := time.NewTicker(subnetSweepInterval)
	defer sweep.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			e.probeSeeds()
		case <-sweep.C:
			// 隐身模式不主动暴露自己，跳过整段扫描。
			if e.visibility() != VisibilityInvisible {
				e.probeSubnets()
			}
		}
	}
}

// seedPeerLocked 判断某个手动地址是否已经在节点表里（无论是否已连接）。
func (e *Engine) seedPeerLocked(seed *manualSeed) bool {
	for _, p := range e.nodes {
		if p.info.IP != seed.host {
			continue
		}
		if seed.tcpPort == 0 || p.info.TCPPort == seed.tcpPort {
			return true
		}
	}
	return false
}

// marksManualLocked 判断节点是否来自手动地址：手动节点不受「小 nodeId 主动拨号」约束。
func (e *Engine) marksManualLocked(ip string, tcpPort int) bool {
	for _, seed := range e.seeds {
		if seed.host != ip {
			continue
		}
		if seed.tcpPort == 0 || seed.tcpPort == tcpPort {
			return true
		}
	}
	return false
}

func parseSeeds(list []string, udpPort int) []*manualSeed {
	out := make([]*manualSeed, 0, len(list))
	for _, raw := range list {
		seed, err := parseManualSeed(raw, udpPort)
		if err != nil {
			continue
		}
		out = append(out, seed)
	}
	return out
}

// parseManualSeed 接受 `IP` 或 `IP:端口`；没有端口时按默认 TCP 端口拨号。
func parseManualSeed(raw string, udpPort int) (*manualSeed, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("地址为空")
	}
	host := raw
	tcpPort := DefaultTCPPort
	if strings.Contains(raw, ":") {
		parsedHost, parsedPort, err := net.SplitHostPort(raw)
		if err != nil {
			return nil, fmt.Errorf("地址格式应为 IP 或 IP:端口: %s", raw)
		}
		port, err := strconv.Atoi(parsedPort)
		if err != nil || port <= 0 || port > 65535 {
			return nil, fmt.Errorf("端口无效: %s", parsedPort)
		}
		host = parsedHost
		tcpPort = port
	}
	host = strings.TrimSpace(host)
	if host == "" || strings.ContainsAny(host, " \t/") || len(host) > 255 {
		return nil, fmt.Errorf("地址无效: %s", raw)
	}
	return &manualSeed{
		raw:     raw,
		host:    host,
		tcpPort: tcpPort,
		tcpAddr: net.JoinHostPort(host, strconv.Itoa(tcpPort)),
		udpAddr: net.JoinHostPort(host, strconv.Itoa(udpPort)),
	}, nil
}

// applyEnvPorts 允许联调时用环境变量改端口（发行版不宣传、不影响正常配置）。
func applyEnvPorts(cfg Config) Config {
	if raw := strings.TrimSpace(os.Getenv("DEVBOX_LANCHAT_UDP_PORT")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 && value <= 65535 {
			cfg.UDPPort = value
		}
	}
	if raw := strings.TrimSpace(os.Getenv("DEVBOX_LANCHAT_TCP_PORT")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 && value <= 65535 {
			cfg.TCPPort = value
		}
	}
	return cfg
}
