package lanchat

import (
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// peerConn 是一条已握手的 TCP 连接。
type peerConn struct {
	conn       net.Conn
	nodeID     string
	dialedByMe bool
	preferred  bool
	writeMu    sync.Mutex
	closed     atomic.Bool
}

func (c *peerConn) send(typ byte, value any) error {
	if c.closed.Load() {
		return net.ErrClosed
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeFrame(c.conn, typ, value)
}

func (c *peerConn) close() {
	if c.closed.CompareAndSwap(false, true) {
		_ = c.conn.Close()
	}
}

func (e *Engine) startTCP() error {
	e.mu.RLock()
	port := e.cfg.TCPPort
	e.mu.RUnlock()

	listener, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return fmt.Errorf("TCP 端口 %d 不可用: %w", port, err)
	}
	actual := listener.Addr().(*net.TCPAddr).Port

	e.mu.Lock()
	e.listener = listener
	e.tcpPort = actual
	e.running = true
	e.mu.Unlock()

	e.wg.Add(1)
	go e.acceptLoop()
	return nil
}

func (e *Engine) acceptLoop() {
	defer e.wg.Done()
	for {
		conn, err := e.listener.Accept()
		if err != nil {
			return
		}
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.handshake(conn, false)
		}()
	}
}

func (e *Engine) dial(addr string) {
	conn, err := net.DialTimeout("tcp4", addr, dialTimeout)
	if err != nil {
		return
	}
	e.handshake(conn, true)
}

// handshake 双向发送 hello 再读取对方 hello；任何一步失败都直接关连接。
func (e *Engine) handshake(conn net.Conn, dialedByMe bool) {
	fail := func() { _ = conn.Close() }
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	if err := writeFrame(conn, frameHello, e.hello()); err != nil {
		fail()
		return
	}
	typ, payload, err := readFrame(conn)
	if err != nil || typ != frameHello {
		fail()
		return
	}
	var remote helloMsg
	if err := json.Unmarshal(payload, &remote); err != nil {
		fail()
		return
	}
	// 同 nodeId / 同 nonce 都是自己连自己（第二个进程或误填本机地址）。
	if remote.NodeID == "" || remote.NodeID == e.ident.NodeID || remote.Nonce == e.nonce {
		fail()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	pc := &peerConn{conn: conn, nodeID: remote.NodeID, dialedByMe: dialedByMe}
	e.registerConn(pc, remote)
}

func (e *Engine) registerConn(pc *peerConn, remote helloMsg) {
	pc.preferred = pc.dialedByMe == (e.ident.NodeID < remote.NodeID)
	remoteIP := ""
	if tcpAddr, ok := pc.conn.RemoteAddr().(*net.TCPAddr); ok {
		remoteIP = tcpAddr.IP.String()
	}

	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		pc.close()
		return
	}
	p := e.nodes[remote.NodeID]
	if p == nil {
		p = &peer{info: PeerView{NodeID: remote.NodeID}}
		e.nodes[remote.NodeID] = p
	}
	// 双向拨号会撞出两条连接：保留「小 nodeId 主动拨」的那条，另一端随后关闭。
	if p.conn != nil && !p.conn.closed.Load() {
		replace := pc.preferred && !p.conn.preferred
		if !replace {
			e.applyRemoteLocked(p, remote)
			e.recomputeRoleLocked()
			e.mu.Unlock()
			pc.close()
			return
		}
		p.conn.close()
	}
	now := time.Now()
	p.conn = pc
	p.info.NodeID = remote.NodeID
	p.info.IP = remoteIP
	p.info.TCPPort = remote.TCPPort
	p.info.Connected = true
	p.info.SyncSeq = remote.SyncSeq
	p.lastSeen = now
	p.udpSeen = now
	p.backoff = dialBackoffMin
	p.nextDial = time.Time{}
	p.manual = p.manual || e.marksManualLocked(remoteIP, remote.TCPPort)
	e.applyRemoteLocked(p, remote)
	e.recomputeRoleLocked()
	e.mu.Unlock()

	e.wg.Add(2)
	go func() {
		defer e.wg.Done()
		e.readLoop(pc)
	}()
	go func() {
		defer e.wg.Done()
		e.heartbeatLoop(pc)
	}()

	if e.log != nil {
		e.log.Info("局域网节点已连接", "peer", remote.NodeID, "ip", remoteIP, "tcp", remote.TCPPort)
	}
	e.requestAvatar(pc, remote.NodeID, remote.AvatarVer, remote.Anonymous)
	e.kickSync()
	e.Notify()
	if handler, ok := e.deps.Handler.(PeerHandler); ok {
		go handler.HandlePeerConnected(remote.NodeID)
	}
}

func (e *Engine) applyRemoteLocked(p *peer, remote helloMsg) {
	p.info.Nick = remote.Nick
	p.info.Signature = remote.Signature
	p.info.AvatarVer = remote.AvatarVer
	p.info.Role = remote.Role
	p.info.Epoch = remote.Epoch
	p.info.SyncSeq = remote.SyncSeq
	p.info.Anonymous = remote.Anonymous
	p.info.Invisible = remote.Invisible
	p.info.AppVersion = remote.AppVersion
	if remote.TCPPort > 0 {
		p.info.TCPPort = remote.TCPPort
	}
	if remote.Epoch > e.epoch {
		e.epoch = remote.Epoch
	}
}

func (e *Engine) readLoop(pc *peerConn) {
	for {
		_ = pc.conn.SetReadDeadline(time.Now().Add(peerTimeout + 3*time.Second))
		typ, payload, err := readFrame(pc.conn)
		if err != nil {
			e.dropConn(pc)
			return
		}
		switch typ {
		case frameHeartbeat:
			var msg heartbeatMsg
			if json.Unmarshal(payload, &msg) == nil {
				e.handleHeartbeat(pc, msg)
			}
		case frameMsg:
			var msg Message
			if json.Unmarshal(payload, &msg) == nil {
				if e.deps.Handler != nil {
					e.deps.Handler.HandleMessage(msg)
				}
				_ = pc.send(frameAck, ackMsg{ID: msg.ID})
			}
		case frameSubmit:
			var msg Message
			if json.Unmarshal(payload, &msg) == nil {
				e.handleSubmit(msg)
			}
		case frameSyncReq:
			var req syncReqMsg
			if json.Unmarshal(payload, &req) == nil {
				e.answerSync(pc, req)
			}
		case frameSyncResp:
			var resp syncRespMsg
			if json.Unmarshal(payload, &resp) == nil && e.deps.Handler != nil {
				e.deps.Handler.HandleSyncResp(resp.Records, resp.Upto)
			}
		case frameGroupOp:
			var op groupOpMsg
			if json.Unmarshal(payload, &op) == nil {
				e.applyGroupOp(op, pc)
			}
		case frameGroupOpResult:
			var msg groupOpResultMsg
			if json.Unmarshal(payload, &msg) == nil {
				e.resolveGroupOp(msg)
			}
		case frameGroupState:
			var state groupStateMsg
			if json.Unmarshal(payload, &state) == nil && e.deps.Handler != nil {
				e.deps.Handler.HandleGroupState(state.Group)
			}
		case frameAvatarReq:
			e.serveAvatar(pc)
		case frameAvatarResp:
			var resp avatarRespMsg
			if json.Unmarshal(payload, &resp) == nil {
				e.handleAvatarResp(pc, resp)
			}
		case frameFileAccept:
			var msg fileAcceptMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.fileHandler(); handler != nil {
					handler.HandleFileAccept(pc.nodeID, msg.ID, msg.Offset)
				}
			}
		case frameFileReject:
			var msg fileRejectMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.fileHandler(); handler != nil {
					handler.HandleFileReject(pc.nodeID, msg.ID, msg.Reason)
				}
			}
		case frameFileChunk:
			var chunk fileChunkMsg
			if json.Unmarshal(payload, &chunk) == nil {
				if handler := e.fileHandler(); handler != nil {
					handler.HandleFileChunk(pc.nodeID, chunk)
				}
			}
		case frameFileDone:
			var msg fileDoneMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.fileHandler(); handler != nil {
					handler.HandleFileDone(pc.nodeID, msg.ID)
				}
			}
		case frameFileCancel:
			var msg fileCancelMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.fileHandler(); handler != nil {
					handler.HandleFileCancel(pc.nodeID, msg.ID, msg.Reason)
				}
			}
		case frameFileReceipt:
			var msg fileReceiptMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.fileHandler(); handler != nil {
					handler.HandleFileReceipt(pc.nodeID, msg.ID, msg.OK, msg.Reason)
				}
			}
		case frameBurnRead:
			var msg burnReadMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.fileHandler(); handler != nil {
					handler.HandleBurnRead(pc.nodeID, msg.ID, msg.Actor)
				}
			}
		case frameGameRoom:
			var msg gameRoomMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.gameHandler(); handler != nil {
					handler.HandleGameRoom(pc.nodeID, msg)
				}
			}
		case frameGameRoomOp:
			var msg gameRoomOpMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.gameHandler(); handler != nil {
					handler.HandleGameRoomOp(pc.nodeID, msg)
				}
			}
		case frameGameState:
			var msg gameStateMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.gameHandler(); handler != nil {
					handler.HandleGameState(pc.nodeID, msg)
				}
			}
		case frameGameAction:
			var msg gameActionMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.gameHandler(); handler != nil {
					handler.HandleGameAction(pc.nodeID, msg)
				}
			}
		case frameGameJoin:
			var msg gameJoinMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.gameHandler(); handler != nil {
					handler.HandleGameJoin(pc.nodeID, msg)
				}
			}
		case frameGameLeave:
			var msg gameLeaveMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.gameHandler(); handler != nil {
					handler.HandleGameLeave(pc.nodeID, msg)
				}
			}
		case frameGameChat:
			var msg gameChatMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.gameHandler(); handler != nil {
					handler.HandleGameChat(pc.nodeID, msg)
				}
			}
		case frameUpdateQuery:
			var msg updateQueryMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.updateHandler(); handler != nil {
					handler.HandleUpdateQuery(pc.nodeID, msg)
				}
			}
		case frameUpdateOffer:
			var msg updateOfferMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.updateHandler(); handler != nil {
					handler.HandleUpdateOffer(pc.nodeID, msg)
				}
			}
		case frameUpdateReject:
			var msg updateRejectMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.updateHandler(); handler != nil {
					handler.HandleUpdateReject(pc.nodeID, msg)
				}
			}
		case frameUpdateAccept:
			var msg updateAcceptMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.updateHandler(); handler != nil {
					handler.HandleUpdateAccept(pc.nodeID, msg)
				}
			}
		case frameUpdateChunk:
			var msg updateChunkMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.updateHandler(); handler != nil {
					handler.HandleUpdateChunk(pc.nodeID, msg)
				}
			}
		case frameUpdateDone:
			var msg updateDoneMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.updateHandler(); handler != nil {
					handler.HandleUpdateDone(pc.nodeID, msg)
				}
			}
		case frameUpdateCancel:
			var msg updateCancelMsg
			if json.Unmarshal(payload, &msg) == nil {
				if handler := e.updateHandler(); handler != nil {
					handler.HandleUpdateCancel(pc.nodeID, msg)
				}
			}
		case frameBye:
			e.dropConn(pc)
			return
		}
	}
}

func (e *Engine) heartbeatLoop(pc *peerConn) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			if pc.closed.Load() {
				return
			}
			if err := pc.send(frameHeartbeat, e.heartbeat()); err != nil {
				e.dropConn(pc)
				return
			}
		}
	}
}

func (e *Engine) handleHeartbeat(pc *peerConn, msg heartbeatMsg) {
	now := time.Now()
	e.mu.Lock()
	p := e.nodes[pc.nodeID]
	if p == nil || p.conn != pc {
		e.mu.Unlock()
		return
	}
	changed := p.info.Role != msg.Role ||
		p.info.Nick != msg.Nick ||
		p.info.Signature != msg.Signature ||
		p.info.AvatarVer != msg.AvatarVer ||
		p.info.Anonymous != msg.Anonymous ||
		p.info.Invisible != msg.Invisible ||
		(msg.AppVersion != "" && p.info.AppVersion != msg.AppVersion)
	p.info.Nick = msg.Nick
	p.info.Signature = msg.Signature
	p.info.AvatarVer = msg.AvatarVer
	p.info.Role = msg.Role
	p.info.Epoch = msg.Epoch
	p.info.Anonymous = msg.Anonymous
	p.info.Invisible = msg.Invisible
	if msg.AppVersion != "" {
		p.info.AppVersion = msg.AppVersion
	}
	p.info.SyncSeq = msg.SyncSeq
	if msg.TCPPort > 0 {
		p.info.TCPPort = msg.TCPPort
	}
	p.lastSeen = now
	if msg.Epoch > e.epoch {
		e.epoch = msg.Epoch
		changed = true
	}
	if e.recomputeRoleLocked() {
		changed = true
	}
	e.mu.Unlock()
	if changed {
		e.Notify()
	}
	e.requestAvatar(pc, pc.nodeID, msg.AvatarVer, msg.Anonymous)
}

func (e *Engine) dropConn(pc *peerConn) {
	pc.close()
	now := time.Now()
	e.mu.Lock()
	p := e.nodes[pc.nodeID]
	changed := false
	if p != nil && p.conn == pc {
		p.conn = nil
		p.info.Connected = false
		p.backoff = dialBackoffMin
		p.nextDial = now.Add(dialBackoffMin)
		changed = true
	}
	if e.recomputeRoleLocked() {
		changed = true
	}
	e.mu.Unlock()
	if changed {
		e.kickSync()
		e.Notify()
	}
	if handler, ok := e.deps.Handler.(PeerGoneHandler); ok {
		handler.HandlePeerDisconnected(pc.nodeID)
	}
}

func (e *Engine) hello() helloMsg {
	e.mu.RLock()
	defer e.mu.RUnlock()
	nick := e.cfg.Nickname
	signature := e.cfg.Signature
	avatarVer := e.avatarVer
	if e.cfg.Visibility == VisibilityAnonymous {
		nick, signature = "", ""
		avatarVer = 0
	}
	return helloMsg{
		NodeID:     e.ident.NodeID,
		Nick:       nick,
		AvatarVer:  avatarVer,
		Signature:  signature,
		Role:       e.role,
		Epoch:      e.epoch,
		TCPPort:    e.tcpPort,
		Nonce:      e.nonce,
		Anonymous:  e.cfg.Visibility == VisibilityAnonymous,
		Invisible:  e.cfg.Visibility == VisibilityInvisible,
		SyncSeq:    e.localSeq,
		AppVersion: e.appVersion,
	}
}

func (e *Engine) heartbeat() heartbeatMsg {
	e.mu.RLock()
	defer e.mu.RUnlock()
	nick := e.cfg.Nickname
	signature := e.cfg.Signature
	avatarVer := e.avatarVer
	if e.cfg.Visibility == VisibilityAnonymous {
		nick, signature = "", ""
		avatarVer = 0
	}
	return heartbeatMsg{
		NodeID:     e.ident.NodeID,
		Nick:       nick,
		AvatarVer:  avatarVer,
		Signature:  signature,
		Role:       e.role,
		Epoch:      e.epoch,
		TCPPort:    e.tcpPort,
		Anonymous:  e.cfg.Visibility == VisibilityAnonymous,
		Invisible:  e.cfg.Visibility == VisibilityInvisible,
		SyncSeq:    e.localSeq,
		AppVersion: e.appVersion,
	}
}
