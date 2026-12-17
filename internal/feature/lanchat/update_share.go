package lanchat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	updatecore "github.com/xucux/devbox/internal/core/update"
)

// 局域网共享更新包（LanCache）协议参数。
const (
	// lanUpdateMinVersion 是认识更新包共享帧的最低版本；旧版本节点收到未知帧会静默忽略，
	// 所以只向达到该版本的在线节点发查询，避免空等。
	lanUpdateMinVersion = "0.2.6"
	// updateChunkSize 是分块大小，与聊天文件传输一致；JSON base64 后约 87KB，远低于 4MB 帧上限。
	updateChunkSize = 64 << 10
	// updateMaxServeConcurrent 是本机同时作为共享方向外发送的会话上限。
	updateMaxServeConcurrent = 2
)

// 这两个等待时间允许测试缩短（测试串行执行，不并发改写）。
var (
	updateQueryWait   = 800 * time.Millisecond
	updateIdleTimeout = 10 * time.Second
)

// UpdateShareHub 管理本机进行中的局域网更新拉取（pull）与对外提供（send）会话。
type updateShareHub struct {
	mu    sync.Mutex
	pulls map[string]*updatePull
	sends map[string]*updateSend
}

func newUpdateShareHub() *updateShareHub {
	return &updateShareHub{
		pulls: map[string]*updatePull{},
		sends: map[string]*updateSend{},
	}
}

func (h *updateShareHub) addPull(p *updatePull) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, exists := h.pulls[p.id]; exists {
		return false
	}
	h.pulls[p.id] = p
	return true
}

func (h *updateShareHub) removePull(id string, p *updatePull) {
	h.mu.Lock()
	if current, ok := h.pulls[id]; ok && current == p {
		delete(h.pulls, id)
	}
	h.mu.Unlock()
}

func (h *updateShareHub) pull(id string) *updatePull {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pulls[id]
}

func (h *updateShareHub) removeSend(s *updateSend) {
	h.mu.Lock()
	if current, ok := h.sends[s.key]; ok && current == s {
		delete(h.sends, s.key)
	}
	h.mu.Unlock()
}

func (h *updateShareHub) cancelSend(peer, id, reason string) {
	h.mu.Lock()
	var found *updateSend
	for key, send := range h.sends {
		if send.peer == peer && send.id == id {
			found = send
			delete(h.sends, key)
			break
		}
	}
	h.mu.Unlock()
	if found != nil {
		found.stop()
	}
}

// closeAll 在 Feature 关闭时停掉全部拉取与提供会话。
func (h *updateShareHub) closeAll() {
	h.mu.Lock()
	sends := make([]*updateSend, 0, len(h.sends))
	for _, send := range h.sends {
		sends = append(sends, send)
	}
	pulls := make([]*updatePull, 0, len(h.pulls))
	for _, pull := range h.pulls {
		pulls = append(pulls, pull)
	}
	h.mu.Unlock()
	for _, send := range sends {
		send.stop()
	}
	for _, pull := range pulls {
		pull.failAll(errors.New("局域网聊天已关闭"))
	}
}

// peerGone 在节点断线时终止它与本机之间的更新会话，避免空等到超时。
func (h *updateShareHub) peerGone(nodeID string) {
	h.mu.Lock()
	var sends []*updateSend
	for _, send := range h.sends {
		if send.peer == nodeID {
			sends = append(sends, send)
		}
	}
	pulls := make([]*updatePull, 0, len(h.pulls))
	for _, pull := range h.pulls {
		pulls = append(pulls, pull)
	}
	h.mu.Unlock()
	for _, send := range sends {
		send.stop()
	}
	for _, pull := range pulls {
		pull.failPeer(nodeID, errors.New("局域网节点已断开"))
	}
}

type updateSend struct {
	key    string
	id     string
	peer   string
	cancel chan struct{}
	once   sync.Once
}

func (s *updateSend) stop() {
	s.once.Do(func() { close(s.cancel) })
}

type updateOfferEvent struct {
	from  string
	offer *updateOfferMsg
}

// updateOfferCandidate 把 offer 与来源节点绑定（offer 帧本身不带节点 ID）。
type updateOfferCandidate struct {
	peer string
	msg  updateOfferMsg
}

// updatePull 是一次局域网拉取的上下文；events 收集查询窗口内的 offer/reject。
type updatePull struct {
	id     string
	req    updatecore.PeerFetchRequest
	dir    string
	events chan updateOfferEvent

	mu   sync.Mutex
	peer string
	recv *updateRecv
}

func (p *updatePull) setRecv(peer string, recv *updateRecv) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.recv != nil {
		return false
	}
	p.peer = peer
	p.recv = recv
	return true
}

func (p *updatePull) clearRecv(recv *updateRecv) {
	p.mu.Lock()
	if p.recv == recv {
		p.recv = nil
		p.peer = ""
	}
	p.mu.Unlock()
}

// snapshotRecv 同步读取接收进度与摘要状态（文件写由连接读循环持 p.mu 完成）。
func (p *updatePull) snapshotRecv(recv *updateRecv) (offset int64, digest []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return recv.offset, recv.hasher.Sum(nil)
}

func (p *updatePull) failPeer(peer string, err error) {
	p.mu.Lock()
	recv := p.recv
	current := p.peer
	p.mu.Unlock()
	if recv != nil && current == peer {
		recv.fail(err)
	}
}

func (p *updatePull) failAll(err error) {
	p.mu.Lock()
	recv := p.recv
	p.mu.Unlock()
	if recv != nil {
		recv.fail(err)
	}
}

// updateRecv 是某个对端的接收状态：只由对应连接的读循环写文件、由拉取 goroutine 等待完成。
type updateRecv struct {
	peer     string
	file     *os.File
	hasher   hash.Hash
	offset   int64
	total    int64
	activity chan struct{}
	failed   chan error
	done     chan struct{}
	doneOnce sync.Once
	failOnce sync.Once
}

func newUpdateRecv(peer string, file *os.File, hasher hash.Hash, offset, total int64) *updateRecv {
	return &updateRecv{
		peer:     peer,
		file:     file,
		hasher:   hasher,
		offset:   offset,
		total:    total,
		activity: make(chan struct{}, 1),
		failed:   make(chan error, 1),
		done:     make(chan struct{}),
	}
}

func (r *updateRecv) touch() {
	select {
	case r.activity <- struct{}{}:
	default:
	}
}

func (r *updateRecv) fail(err error) {
	r.failOnce.Do(func() {
		select {
		case r.failed <- err:
		default:
		}
	})
}

func (r *updateRecv) finish() {
	r.doneOnce.Do(func() { close(r.done) })
}

// SetLANShare 已在 view.go 定义；本文件实现引擎回调与 updatecore.PeerFetcher。

// FetchUpdate 向在线且版本达标的邻居查询摘要并拉取安装包（支持从 .lanpart 断点续传）。
//
// 信任边界：sha256/size 来自 shell 已验签的 feed；本方法只负责取字节并做全量校验，
// 全部邻居失败时返回错误，由 shell 静默回退 HTTP。
func (f *Feature) FetchUpdate(ctx context.Context, req updatecore.PeerFetchRequest, onSource func(string), progress func(done, total int64)) (updatecore.FetchResult, error) {
	if !f.LANShareEnabled() || f.updateHub == nil || f.deps.UpdateShare == nil {
		return updatecore.FetchResult{}, updatecore.ErrNoPeer
	}
	engine := f.currentEngine()
	if engine == nil {
		return updatecore.FetchResult{}, updatecore.ErrNoPeer
	}
	sha := updatecore.NormalizeSHA256(req.SHA256)
	name := strings.TrimSpace(req.FileName)
	if !updatecore.ValidSHA256(sha) || !updatecore.ValidArtifactFileName(name) || req.Size <= 0 {
		return updatecore.FetchResult{}, errors.New("局域网更新请求无效")
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		dir = f.deps.UpdateShare.Dir()
	}
	if dir == "" {
		return updatecore.FetchResult{}, errors.New("更新缓存目录为空")
	}

	snap := engine.Snapshot()
	peers := make([]PeerView, 0, len(snap.Peers))
	for _, peer := range snap.Peers {
		if !peer.Connected {
			continue
		}
		if strings.TrimSpace(peer.AppVersion) == "" ||
			compareAppVersion(peer.AppVersion, lanUpdateMinVersion) < 0 {
			continue
		}
		peers = append(peers, peer)
	}
	if len(peers) == 0 {
		return updatecore.FetchResult{}, updatecore.ErrNoPeer
	}

	id := "upd-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + randomSuffix(8)
	pull := &updatePull{
		id:     id,
		req:    updatecore.PeerFetchRequest{SHA256: sha, FileName: name, Size: req.Size, Dir: dir},
		dir:    dir,
		events: make(chan updateOfferEvent, len(peers)+8),
	}
	if !f.updateHub.addPull(pull) {
		return updatecore.FetchResult{}, errors.New("重复的局域网更新请求")
	}
	defer f.updateHub.removePull(id, pull)

	sent := 0
	for _, peer := range peers {
		if engine.SendUpdateQuery(peer.NodeID, updateQueryMsg{ID: id, SHA256: sha, Size: req.Size}) {
			sent++
		}
	}
	if sent == 0 {
		return updatecore.FetchResult{}, updatecore.ErrNoPeer
	}

	// 收集窗口：全部被查询节点都答复（offer/reject）或 800ms 到点即结束。
	var offers []updateOfferCandidate
	responded := map[string]bool{}
	timer := time.NewTimer(updateQueryWait)
	defer timer.Stop()
collect:
	for len(responded) < sent {
		select {
		case <-ctx.Done():
			return updatecore.FetchResult{}, ctx.Err()
		case <-timer.C:
			break collect
		case event := <-pull.events:
			if event.from == "" {
				continue
			}
			responded[event.from] = true
			if event.offer != nil {
				offers = append(offers, updateOfferCandidate{peer: event.from, msg: *event.offer})
				break collect // 首个 offer 即开始拉取，不等最慢的节点
			}
		}
	}
	if len(offers) == 0 {
		return updatecore.FetchResult{}, updatecore.ErrNoPeer
	}

	var lastErr error
	for index := range offers {
		if err := ctx.Err(); err != nil {
			return updatecore.FetchResult{}, err
		}
		result, err := f.fetchFromPeer(ctx, engine, pull, offers[index].peer, offers[index].msg, onSource, progress)
		if err == nil {
			return result, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = updatecore.ErrNoPeer
	}
	return updatecore.FetchResult{}, lastErr
}

func (f *Feature) fetchFromPeer(ctx context.Context, engine *Engine, pull *updatePull, peer string, offer updateOfferMsg, onSource func(string), progress func(done, total int64)) (updatecore.FetchResult, error) {
	if updatecore.NormalizeSHA256(offer.SHA256) != pull.req.SHA256 || offer.Size != pull.req.Size {
		return updatecore.FetchResult{}, errors.New("局域网节点返回的更新包信息不一致")
	}
	if err := os.MkdirAll(pull.dir, 0o755); err != nil {
		return updatecore.FetchResult{}, fmt.Errorf("创建更新缓存目录失败: %w", err)
	}
	partial := filepath.Join(pull.dir, updatecore.PartialFileName(pull.req.FileName, pull.req.SHA256))
	var existing int64
	if info, err := os.Stat(partial); err == nil {
		if !info.Mode().IsRegular() || info.Size() > pull.req.Size {
			_ = os.Remove(partial)
		} else {
			existing = info.Size()
		}
	} else if !os.IsNotExist(err) {
		return updatecore.FetchResult{}, err
	}
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return updatecore.FetchResult{}, fmt.Errorf("打开更新临时文件失败: %w", err)
	}
	hasher := sha256.New()
	if existing > 0 {
		if _, err := io.CopyN(hasher, io.NewSectionReader(file, 0, existing), existing); err != nil {
			_ = file.Close()
			return updatecore.FetchResult{}, fmt.Errorf("读取续传临时文件失败: %w", err)
		}
	}
	if err := file.Truncate(existing); err != nil {
		_ = file.Close()
		return updatecore.FetchResult{}, err
	}

	recv := newUpdateRecv(peer, file, hasher, existing, pull.req.Size)
	if !pull.setRecv(peer, recv) {
		_ = file.Close()
		return updatecore.FetchResult{}, errors.New("已有进行中的更新拉取")
	}
	defer func() {
		pull.clearRecv(recv)
		_ = file.Close()
	}()

	peerName := f.peerDisplayName(peer)
	if onSource != nil {
		onSource(peerName)
	}
	if progress != nil && existing > 0 {
		progress(existing, pull.req.Size)
	}
	if !engine.SendUpdateAccept(peer, updateAcceptMsg{
		ID: pull.id, SHA256: pull.req.SHA256, Offset: existing,
	}) {
		return updatecore.FetchResult{}, errors.New("发送局域网更新请求失败")
	}

	idle := time.NewTimer(updateIdleTimeout)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			engine.SendUpdateCancel(peer, updateCancelMsg{ID: pull.id, Reason: "canceled"})
			return updatecore.FetchResult{}, ctx.Err()
		case <-recv.done:
			offset, digest := pull.snapshotRecv(recv)
			if offset != pull.req.Size || hex.EncodeToString(digest) != pull.req.SHA256 {
				_ = file.Close()
				_ = os.Remove(partial)
				engine.SendUpdateCancel(peer, updateCancelMsg{ID: pull.id, Reason: "hash-mismatch"})
				return updatecore.FetchResult{}, errors.New("局域网更新包校验失败")
			}
			_ = file.Close()
			dest := filepath.Join(pull.dir, pull.req.FileName)
			if err := os.Rename(partial, dest); err != nil {
				if removeErr := os.Remove(dest); removeErr == nil || os.IsNotExist(removeErr) {
					if err2 := os.Rename(partial, dest); err2 != nil {
						return updatecore.FetchResult{}, fmt.Errorf("保存更新包失败: %w", err2)
					}
				} else {
					return updatecore.FetchResult{}, fmt.Errorf("保存更新包失败: %w", err)
				}
			}
			if progress != nil {
				progress(pull.req.Size, pull.req.Size)
			}
			return updatecore.FetchResult{Path: dest, PeerName: peerName}, nil
		case err := <-recv.failed:
			engine.SendUpdateCancel(peer, updateCancelMsg{ID: pull.id, Reason: "failed"})
			return updatecore.FetchResult{}, err
		case <-recv.activity:
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(updateIdleTimeout)
			if progress != nil {
				offset, _ := pull.snapshotRecv(recv)
				progress(offset, pull.req.Size)
			}
		case <-idle.C:
			engine.SendUpdateCancel(peer, updateCancelMsg{ID: pull.id, Reason: "idle"})
			return updatecore.FetchResult{}, errors.New("局域网更新下载超时")
		}
	}
}

// HandleUpdateQuery 处理邻居的更新包查询：命中索引且大小一致才回 offer。
func (f *Feature) HandleUpdateQuery(fromNode string, msg updateQueryMsg) {
	if !f.LANShareEnabled() || f.deps.UpdateShare == nil {
		return
	}
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	sha := updatecore.NormalizeSHA256(msg.SHA256)
	if msg.ID == "" || !updatecore.ValidSHA256(sha) || msg.Size <= 0 {
		engine.SendUpdateReject(fromNode, updateRejectMsg{ID: msg.ID, Reason: "bad-request"})
		return
	}
	artifact, ok := f.deps.UpdateShare.Lookup(sha)
	if !ok || artifact.Size != msg.Size {
		engine.SendUpdateReject(fromNode, updateRejectMsg{ID: msg.ID, Reason: "miss"})
		return
	}
	engine.SendUpdateOffer(fromNode, updateOfferMsg{
		ID: msg.ID, SHA256: sha, Size: artifact.Size, Version: artifact.Version,
	})
}

// HandleUpdateOffer 记录邻居愿意提供某个摘要。
func (f *Feature) HandleUpdateOffer(fromNode string, msg updateOfferMsg) {
	pull := f.updateHub.pull(msg.ID)
	if pull == nil {
		return
	}
	offer := msg
	select {
	case pull.events <- updateOfferEvent{from: fromNode, offer: &offer}:
	default:
	}
}

// HandleUpdateReject 记录邻居拒绝/没有该包。
func (f *Feature) HandleUpdateReject(fromNode string, msg updateRejectMsg) {
	pull := f.updateHub.pull(msg.ID)
	if pull == nil {
		return
	}
	select {
	case pull.events <- updateOfferEvent{from: fromNode}:
	default:
	}
	pull.failPeer(fromNode, fmt.Errorf("局域网节点拒绝提供更新包: %s", msg.Reason))
}

// HandleUpdateAccept 开始向邻居分块发送已校验缓存包。
func (f *Feature) HandleUpdateAccept(fromNode string, msg updateAcceptMsg) {
	if !f.LANShareEnabled() || f.deps.UpdateShare == nil {
		return
	}
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	sha := updatecore.NormalizeSHA256(msg.SHA256)
	artifact, release, ok := f.deps.UpdateShare.Acquire(sha)
	if !ok {
		engine.SendUpdateCancel(fromNode, updateCancelMsg{ID: msg.ID, Reason: "miss"})
		return
	}
	if msg.ID == "" || msg.Offset < 0 || msg.Offset > artifact.Size {
		release()
		engine.SendUpdateCancel(fromNode, updateCancelMsg{ID: msg.ID, Reason: "bad-offset"})
		return
	}
	key := fromNode + "\x00" + msg.ID
	hub := f.updateHub
	hub.mu.Lock()
	if _, exists := hub.sends[key]; exists {
		hub.mu.Unlock()
		release()
		engine.SendUpdateCancel(fromNode, updateCancelMsg{ID: msg.ID, Reason: "duplicate"})
		return
	}
	if len(hub.sends) >= updateMaxServeConcurrent {
		hub.mu.Unlock()
		release()
		engine.SendUpdateCancel(fromNode, updateCancelMsg{ID: msg.ID, Reason: "busy"})
		return
	}
	for _, other := range hub.sends {
		if other.peer == fromNode {
			hub.mu.Unlock()
			release()
			engine.SendUpdateCancel(fromNode, updateCancelMsg{ID: msg.ID, Reason: "busy"})
			return
		}
	}
	send := &updateSend{key: key, id: msg.ID, peer: fromNode, cancel: make(chan struct{})}
	hub.sends[key] = send
	hub.mu.Unlock()
	go f.serveUpdate(engine, send, artifact, msg.Offset, release)
}

// serveUpdate 从 offset 起按 64KB 分块发送缓存文件；发送失败/对端取消/断连即停。
func (f *Feature) serveUpdate(engine *Engine, send *updateSend, artifact updatecore.Artifact, offset int64, release func()) {
	defer func() {
		f.updateHub.removeSend(send)
		release()
	}()
	file, err := os.Open(filepath.Join(f.deps.UpdateShare.Dir(), artifact.FileName))
	if err != nil {
		engine.SendUpdateCancel(send.peer, updateCancelMsg{ID: send.id, Reason: "open-failed"})
		return
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		engine.SendUpdateCancel(send.peer, updateCancelMsg{ID: send.id, Reason: "seek-failed"})
		return
	}
	buf := make([]byte, updateChunkSize)
	sentOffset := offset
	for sentOffset < artifact.Size {
		select {
		case <-send.cancel:
			return
		default:
		}
		remaining := artifact.Size - sentOffset
		want := int64(len(buf))
		if remaining < want {
			want = remaining
		}
		n, readErr := file.Read(buf[:want])
		if n > 0 {
			if !engine.SendUpdateChunk(send.peer, updateChunkMsg{
				ID: send.id, Offset: sentOffset, Data: buf[:n],
			}) {
				return
			}
			sentOffset += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			engine.SendUpdateCancel(send.peer, updateCancelMsg{ID: send.id, Reason: "read-failed"})
			return
		}
	}
	if sentOffset != artifact.Size {
		engine.SendUpdateCancel(send.peer, updateCancelMsg{ID: send.id, Reason: "short-read"})
		return
	}
	engine.SendUpdateDone(send.peer, updateDoneMsg{ID: send.id, SHA256: artifact.SHA256})
}

// HandleUpdateChunk 在连接读循环里按顺序写入临时文件并增量哈希；错序/越界立即失败。
func (f *Feature) HandleUpdateChunk(fromNode string, msg updateChunkMsg) {
	pull := f.updateHub.pull(msg.ID)
	if pull == nil {
		return
	}
	pull.mu.Lock()
	recv := pull.recv
	if recv == nil || pull.peer != fromNode {
		pull.mu.Unlock()
		return
	}
	var writeErr error
	switch {
	case len(msg.Data) == 0 || len(msg.Data) > updateChunkSize:
		writeErr = errors.New("局域网更新分块长度非法")
	case msg.Offset != recv.offset:
		writeErr = fmt.Errorf("局域网更新分块错序: offset=%d want=%d", msg.Offset, recv.offset)
	case recv.offset+int64(len(msg.Data)) > recv.total:
		writeErr = errors.New("局域网更新分块超出文件大小")
	default:
		if _, err := recv.file.WriteAt(msg.Data, recv.offset); err != nil {
			writeErr = fmt.Errorf("写入更新临时文件失败: %w", err)
		} else {
			_, _ = recv.hasher.Write(msg.Data)
			recv.offset += int64(len(msg.Data))
		}
	}
	pull.mu.Unlock()
	if writeErr != nil {
		recv.fail(writeErr)
		return
	}
	recv.touch()
}

// HandleUpdateDone 标记对端已发完，唤醒拉取方做全量校验。
func (f *Feature) HandleUpdateDone(fromNode string, msg updateDoneMsg) {
	pull := f.updateHub.pull(msg.ID)
	if pull == nil {
		return
	}
	pull.mu.Lock()
	recv := pull.recv
	matched := recv != nil && pull.peer == fromNode
	pull.mu.Unlock()
	if matched {
		recv.finish()
	}
}

// HandleUpdateCancel 在对端取消时同时停掉本机作为接收方/发送方的对应会话。
func (f *Feature) HandleUpdateCancel(fromNode string, msg updateCancelMsg) {
	f.updateHub.cancelSend(fromNode, msg.ID, msg.Reason)
	if pull := f.updateHub.pull(msg.ID); pull != nil {
		pull.failPeer(fromNode, fmt.Errorf("对端取消了局域网更新: %s", msg.Reason))
	}
}

// HandlePeerDisconnected 在 TCP 断线时快速结束相关会话（不必等 10s 空闲超时）。
func (f *Feature) HandlePeerDisconnected(nodeID string) {
	if f.updateHub != nil {
		f.updateHub.peerGone(nodeID)
	}
}

func (f *Feature) peerDisplayName(nodeID string) string {
	if engine := f.currentEngine(); engine != nil {
		for _, peer := range engine.Snapshot().Peers {
			if peer.NodeID != nodeID {
				continue
			}
			if !peer.Anonymous && strings.TrimSpace(peer.Nick) != "" {
				return peer.Nick
			}
			if strings.TrimSpace(peer.IP) != "" {
				return peer.IP
			}
			break
		}
	}
	return nodeID
}

func randomSuffix(n int) string {
	if raw, err := randomHex(); err == nil && raw != "" {
		if len(raw) > n {
			raw = raw[:n]
		}
		return raw
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}
