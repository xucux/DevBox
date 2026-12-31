package lanchat

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/imagepreview"

	"github.com/xucux/devbox/internal/kit"
)

const fileChunkSize = 64 << 10

// fileCancelSourceUnavailable 是发送方源文件丢失时发给接收方的取消原因码。
// 走固定码而不是 os.Open 的原始错误：原始错误带着发送方本机的完整路径（例如
// 微信 RWTemp 目录），既泄漏隐私又对接收方毫无意义；由接收方按文案表翻译。
const fileCancelSourceUnavailable = "source-unavailable"

// 一次最多同时选择 10 个文件/图片发送。
const maxChatPickFiles = 10

// 图片消息在气泡里的最大显示尺寸：宽不超过 300，高不超过 300，等比缩放。
const (
	imageBubbleMaxWidth  = 300
	imageBubbleMaxHeight = 300
)

type incomingTransfer struct {
	msg        Message
	file       *os.File
	received   int64
	lastNotify time.Time
}

type outgoingTransfer struct {
	cancel chan struct{}
}

// localImageBitmap 读取已下载到本机的图片，按 1400 长边缓存。
//
// 缓存有界（条数 + 字节预算，LRU）：滚动浏览过的图片不再永久常驻内存。
func (f *Feature) localImageBitmap(msg Message) *gfx.Bitmap {
	if msg.File == nil || msg.File.LocalPath == "" {
		return nil
	}
	info, err := os.Stat(msg.File.LocalPath)
	if err != nil || info.IsDir() {
		return nil
	}
	tag := bitmapTag{path: msg.File.LocalPath, mod: info.ModTime(), size: info.Size()}
	if bitmap := f.localImageCache.get(msg.ID, tag); bitmap != nil {
		return bitmap
	}
	bitmap := decodeLocalImage(msg.File.LocalPath, 1400)
	if bitmap == nil {
		return nil
	}
	f.localImageCache.put(msg.ID, tag, bitmap)
	return bitmap
}

func (f *Feature) displayImageBitmap(msg Message) *gfx.Bitmap {
	if bitmap := f.localImageBitmap(msg); bitmap != nil {
		return bitmap
	}
	return f.thumbBitmap(msg)
}

// displayImageFrame 返回图片气泡此刻应显示的帧：GIF 动图按画布时钟逐帧推进，
// 其余情况（非 GIF、未下载、解码失败）退回静态位图。
func (f *Feature) displayImageFrame(c ui.C, msg Message) *gfx.Bitmap {
	if c != nil {
		if bitmap := f.gifImageFrame(c.Canvas(), "bubble:"+msg.ID, msg, gifBubbleMaxDim, c.Canvas().Now()); bitmap != nil {
			return bitmap
		}
	}
	return f.displayImageBitmap(msg)
}

func (f *Feature) openImagePreview(msg Message) {
	bitmap := f.displayImageBitmap(msg)
	if bitmap == nil {
		return
	}
	f.previewBMP = bitmap
	f.previewMsg = msg
	f.imagePreview.Open()
	f.invalidate()
}

// imagePreviewModal 由页面最后声明，叠在聊天界面之上。
func (f *Feature) imagePreviewModal(c ui.C) {
	if f.previewBMP == nil || !f.imagePreview.IsOpen() {
		return
	}
	bitmap := f.previewBMP
	if f.previewMsg.ID != "" {
		if frame := f.gifImageFrame(c.Canvas(), "preview:"+f.previewMsg.ID, f.previewMsg, gifPreviewMaxDim, c.Canvas().Now()); frame != nil {
			bitmap = frame
		}
	}
	bounds := c.Bounds()
	width := min(float32(900), bounds.Width-120)
	height := min(float32(620), bounds.Height-150)
	width = max(width, 320)
	height = max(height, 240)
	f.imagePreview.View(c, imagepreview.Spec{
		Bitmap: *bitmap,
		Title:  f.deps.I18n.T("lanchat.image.previewTitle"),
		Width:  width,
		Height: height,
		Labels: [4]string{
			f.deps.I18n.T("lanchat.image.zoomOut"),
			f.deps.I18n.T("lanchat.image.zoomIn"),
			f.deps.I18n.T("lanchat.image.zoomFit"),
			f.deps.I18n.T("lanchat.image.zoomActual"),
		},
	})
	if !f.imagePreview.IsOpen() {
		if f.previewMsg.ID != "" {
			f.dropGIFCache("preview:" + f.previewMsg.ID)
		}
		f.previewBMP = nil
		f.previewMsg = Message{}
	}
}

func (f *Feature) applyTransferSettings() {
	f.autoAccept.Store(int64(f.cfg.AutoAcceptMB) << 20)
	f.autoAcceptImage.Store(int64(f.cfg.AutoAcceptImageMB) << 20)
	f.imagesManual.Store(f.cfg.ImagesManual)
	f.downloadDir.Store(strings.TrimSpace(f.cfg.DownloadDir))
}

func (f *Feature) downloadDirValue() string {
	value, _ := f.downloadDir.Load().(string)
	return value
}

func (f *Feature) tmpDir() string {
	return filepath.Join(Dir(f.deps.Paths.Root), "tmp")
}

func (f *Feature) partPath(msgID string) string {
	return filepath.Join(f.tmpDir(), msgID+".part")
}

func (f *Feature) downloadPath(msg Message) string {
	dir := f.downloadDirValue()
	if strings.TrimSpace(dir) == "" {
		dir = filepath.Join(Dir(f.deps.Paths.Root), "downloads")
	}
	name := "file"
	if msg.File != nil && strings.TrimSpace(msg.File.Name) != "" {
		name = sanitizeFileName(msg.File.Name)
	}
	return filepath.Join(dir, msg.ID+"-"+name)
}

// pickAndSendFile 打开自绘文件选择器；burnSecs>0 时按阅后即焚图片发送。
//
// 压缩/哈希在后台完成，避免卡住窗口线程。
func (f *Feature) pickAndSendFile(c ui.C, imagesOnly bool, burnSecs int) {
	_ = c
	onPickMany := func(paths []string) {
		go func() {
			prepared := make([]preparedFile, 0, len(paths))
			for _, path := range paths {
				item, prepareErr := prepareOutgoingFile(path, f.tmpDir(), imagesOnly)
				if prepareErr != nil {
					f.post(func() {
						f.toastMessage(prepareErr.Error(), ui.ToastError)
					})
					return
				}
				prepared = append(prepared, item)
			}
			f.post(func() { f.sendPreparedFiles(prepared, imagesOnly, burnSecs) })
		}()
	}
	// 图片与文件走两个独立的选择器：图片选择器只列图片、也不接受扩展名参数。
	if imagesOnly {
		kit.OpenImagePicker(kit.ImagePickerOptions{
			Title:      f.deps.I18n.T("lanchat.file.pickImage"),
			Multiple:   true,
			MaxCount:   maxChatPickFiles,
			OnPickMany: onPickMany,
		})
		return
	}
	kit.OpenFilePicker(kit.FilePickerOptions{
		Title:      f.deps.I18n.T("lanchat.file.pick"),
		Patterns:   []string{"*.*"},
		Multiple:   true,
		MaxCount:   maxChatPickFiles,
		OnPickMany: onPickMany,
	})
}

// sendPreparedFiles 依次发送同一批选中的文件；上限由选择器保证。
// 引用回复只挂在第一条上。
func (f *Feature) sendPreparedFiles(prepared []preparedFile, image bool, burnSecs int) {
	for i, item := range prepared {
		f.sendPreparedFileWithReply(item, image, burnSecs, i == 0)
	}
}

func (f *Feature) sendPreparedFile(prepared preparedFile, image bool) {
	f.sendPreparedFileWithReply(prepared, image, 0, false)
}

func (f *Feature) sendPreparedFileWithReply(prepared preparedFile, image bool, burn int, withReply bool) {
	if f.chat == nil || f.activeConv == "" {
		return
	}
	kind := MsgKindFile
	if image {
		kind = MsgKindImage
	}
	self := f.ident.NodeID
	msg := Message{
		ID:       newMessageID(self),
		ConvID:   f.activeConv,
		From:     self,
		FromNick: f.displayNick(),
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
			Temp:      prepared.Temp,
			Burn:      burn > 0,
			BurnSecs:  burnSecs(burn),
		},
	}
	if withReply {
		msg.ReplyToID, msg.ReplyToNick, msg.ReplyToText = f.replyMeta()
	}

	// 设备会话只保存在本机，手机通过 H5 下载。
	if strings.HasPrefix(f.activeConv, "m:") {
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			f.toastError(err.Error())
			f.invalidate()
			return
		}
		if withReply {
			f.replyTo = nil
		}
		f.reloadChat()
		f.msgList.ScrollToEnd()
		f.invalidate()
		return
	}

	engine := f.currentEngine()
	if engine == nil {
		f.toastError(f.deps.I18n.T("lanchat.chat.disabled"))
		f.invalidate()
		return
	}
	wire := fileWireMessage(msg)

	if groupID := GroupIDFromConv(f.activeConv); groupID != "" {
		group, ok, err := f.chat.Group(groupID)
		if err != nil || !ok {
			f.toastError(f.deps.I18n.T("lanchat.chat.badConversation"))
			f.invalidate()
			return
		}
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			f.toastError(err.Error())
			f.invalidate()
			return
		}
		engine.SendGroupMessage(wire, group.Members)
		if withReply {
			f.replyTo = nil
		}
	} else {
		peerID := DirectPeerID(f.activeConv, self)
		if peerID == "" {
			f.toastError(f.deps.I18n.T("lanchat.chat.badConversation"))
			f.invalidate()
			return
		}
		msg.To = peerID
		msg.ToNick = f.peerNick(peerID)
		wire.To = peerID
		wire.ToNick = msg.ToNick
		if _, err := f.chat.SaveMessage(msg, false); err != nil {
			f.toastError(err.Error())
			f.invalidate()
			return
		}
		engine.SendMessage(wire)
		if withReply {
			f.replyTo = nil
		}
	}
	f.reloadChat()
	f.msgList.ScrollToEnd()
	f.invalidate()
}

// fileWireMessage 生成发到网络上的副本：去掉本机路径与已完成状态。
//
// 阅后即焚还额外清空 Thumb：缩略图随消息走会让接收方未点开就看到图，
// 这一行漏了整条「阅后即焚」就等于没做。
func fileWireMessage(msg Message) Message {
	if msg.File == nil {
		return msg
	}
	file := *msg.File
	file.LocalPath = ""
	file.State = FileStateOffered
	file.Received = 0
	file.ReceiptPeers = nil
	file.ReceiptFailedPeers = nil
	file.BurnReadPeers = nil
	file.Temp = false
	file.OpenedAt = 0
	if file.Burn {
		file.Thumb = nil
	}
	msg.File = &file
	return msg
}

// autoAcceptFile 在收到文件消息后按阈值决定是否自动拉取。
//
// 普通文件只看「自动接收小于（MB）」；图片另有一条默认 2MB 的阈值——
// 聊天里最常发的是截图，还要点一次「接收」才能看到图，体验上是断的。
func (f *Feature) autoAcceptFile(msg Message) {
	// 阅后即焚不自动接收：内容必须在用户点开之前保持「未落地」。
	if msg.File != nil && msg.File.Burn {
		return
	}
	threshold := f.autoAcceptLimit(msg)
	if threshold <= 0 || msg.File == nil || msg.File.Size <= 0 || msg.File.Size > threshold {
		return
	}
	if peer, ok := f.peerByID(msg.From); !ok || !peer.Connected {
		return
	}
	f.startReceiving(msg)
}

// autoAcceptLimit 返回这条消息的自动接收阈值（字节）；0 表示必须手动点接收。
//
// 图片阈值只在「图片也要手动接收」关闭时生效，且取两条阈值的较大者：
// 用户把普通文件阈值设到 10MB 时，图片也按 10MB 走，而不是被 2MB 卡住。
func (f *Feature) autoAcceptLimit(msg Message) int64 {
	threshold := f.autoAccept.Load()
	if msg.Kind == MsgKindImage && !f.imagesManual.Load() {
		if imageLimit := f.autoAcceptImage.Load(); imageLimit > threshold {
			threshold = imageLimit
		}
	}
	return threshold
}

// startReceiving 创建 .part、请求发送方从已有偏移继续。
func (f *Feature) startReceiving(msg Message) bool {
	engine := f.currentEngine()
	if engine == nil || msg.File == nil {
		return false
	}
	f.transferMu.Lock()
	existing := f.incoming[msg.ID] != nil
	f.transferMu.Unlock()
	if existing {
		return true
	}
	incoming, err := f.beginIncoming(msg)
	if err != nil {
		f.post(func() {
			f.toastMessage(err.Error(), ui.ToastError)
		})
		return false
	}
	offset := incoming.received
	if !engine.SendFileAccept(msg.From, msg.ID, offset) {
		f.transferMu.Lock()
		if current := f.incoming[msg.ID]; current == incoming {
			delete(f.incoming, msg.ID)
		}
		f.transferMu.Unlock()
		_ = incoming.file.Close()
		// 对方中途下线/断连是操作结果，不该在页面顶部挂一条常驻错误条。
		f.post(func() {
			f.toastMessage(f.deps.I18n.T("lanchat.file.unavailable"), ui.ToastWarning)
		})
		return false
	}
	msg.File.State = FileStateReceiving
	msg.File.Received = offset
	_ = f.chat.UpdateMessage(msg)
	f.post(func() {
		f.setFileProgress(msg.ID, offset)
		f.reloadChat()
		f.invalidate()
	})
	return true
}

func (f *Feature) setFileProgress(msgID string, value int64) {
	f.transferMu.Lock()
	f.fileProgress[msgID] = value
	f.transferMu.Unlock()
}

func (f *Feature) clearFileProgress(msgID string) {
	f.transferMu.Lock()
	delete(f.fileProgress, msgID)
	f.transferMu.Unlock()
}

func (f *Feature) fileProgressValue(msgID string) int64 {
	f.transferMu.Lock()
	defer f.transferMu.Unlock()
	return f.fileProgress[msgID]
}

func (f *Feature) beginIncoming(msg Message) (*incomingTransfer, error) {
	f.transferMu.Lock()
	defer f.transferMu.Unlock()
	if existing := f.incoming[msg.ID]; existing != nil {
		return existing, nil
	}
	part := f.partPath(msg.ID)
	if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("创建临时文件失败: %w", err)
	}
	info, _ := file.Stat()
	incoming := &incomingTransfer{msg: msg, file: file}
	if info != nil {
		incoming.received = info.Size()
	}
	f.incoming[msg.ID] = incoming
	return incoming, nil
}

func (f *Feature) acceptFile(msg Message) {
	if !f.startReceiving(msg) {
		return
	}
}

func (f *Feature) cancelIncoming(msg Message) {
	if engine := f.currentEngine(); engine != nil {
		engine.SendFileCancel(msg.From, msg.ID, "canceled")
	}
	f.transferMu.Lock()
	if incoming := f.incoming[msg.ID]; incoming != nil {
		_ = incoming.file.Close()
		delete(f.incoming, msg.ID)
	}
	f.transferMu.Unlock()
	_ = os.Remove(f.partPath(msg.ID))
	f.markFileState(msg.ID, FileStateCanceled, "")
}

func (f *Feature) retryIncoming(msg Message) {
	f.transferMu.Lock()
	if incoming := f.incoming[msg.ID]; incoming != nil {
		_ = incoming.file.Close()
		delete(f.incoming, msg.ID)
	}
	f.transferMu.Unlock()
	_ = os.Remove(f.partPath(msg.ID))
	f.startReceiving(msg)
}

// HandleFileAccept 发送方收到接收请求：从 offset 开始流式发送。
func (f *Feature) HandleFileAccept(fromNode, msgID string, offset int64) {
	if f.chat == nil {
		return
	}
	msg, ok, err := f.chat.MessageByID(msgID)
	if err != nil || !ok || msg.From != f.ident.NodeID || msg.File == nil || msg.File.LocalPath == "" {
		return
	}
	file, openErr := os.Open(msg.File.LocalPath)
	if openErr != nil {
		if engine := f.currentEngine(); engine != nil {
			engine.SendFileCancel(fromNode, msgID, fileCancelSourceUnavailable)
		}
		// 发送方也要看到原因并把自己的消息标成失败，否则气泡永远停在「等待接收」。
		f.markFileState(msgID, FileStateFailed, f.deps.I18n.T("lanchat.file.sourceMissing"))
		return
	}
	if offset < 0 || (msg.File.Size > 0 && offset > msg.File.Size) {
		offset = 0
	}
	key := msgID + "|" + fromNode
	f.transferMu.Lock()
	if _, exists := f.outgoing[key]; exists {
		f.transferMu.Unlock()
		_ = file.Close()
		return
	}
	cancel := make(chan struct{})
	f.outgoing[key] = &outgoingTransfer{cancel: cancel}
	f.transferMu.Unlock()

	go f.streamFile(fromNode, msg, file, offset, cancel)
}

func (f *Feature) streamFile(nodeID string, msg Message, file *os.File, offset int64, cancel chan struct{}) {
	key := msg.ID + "|" + nodeID
	defer func() {
		_ = file.Close()
		f.transferMu.Lock()
		delete(f.outgoing, key)
		f.transferMu.Unlock()
	}()
	engine := f.currentEngine()
	if engine == nil {
		return
	}
	buf := make([]byte, fileChunkSize)
	position := offset
	for {
		select {
		case <-cancel:
			return
		default:
		}
		n, readErr := file.ReadAt(buf, position)
		if n > 0 {
			if !engine.SendFileChunk(nodeID, fileChunkMsg{ID: msg.ID, Offset: position, Data: buf[:n]}) {
				f.markFileState(msg.ID, FileStateFailed, "")
				return
			}
			position += int64(n)
		}
		if readErr == io.EOF {
			engine.SendFileDone(nodeID, msg.ID)
			return
		}
		if readErr != nil {
			engine.SendFileCancel(nodeID, msg.ID, fileCancelSourceUnavailable)
			f.markFileState(msg.ID, FileStateFailed, f.deps.I18n.T("lanchat.file.sourceMissing"))
			return
		}
	}
}

// HandleFileReject 接收方拒绝或发送方中断。
func (f *Feature) HandleFileReject(fromNode, msgID, reason string) {
	f.stopOutgoing(msgID, fromNode)
	f.markFileState(msgID, FileStateRejected, reason)
}

// HandleFileReceipt 发送方收到接收方回执：文件已校验落盘，或接收方本地失败。
func (f *Feature) HandleFileReceipt(fromNode, msgID string, ok bool, reason string) {
	if f.chat == nil {
		return
	}
	msg, found, err := f.chat.MessageByID(msgID)
	if err != nil || !found || msg.File == nil || msg.From != f.ident.NodeID {
		return
	}
	if !ok {
		// 接收方已经失败，继续流式发送没有意义。
		f.stopOutgoing(msgID, fromNode)
	}
	if ok {
		msg.File.ReceiptPeers = appendPeerOnce(msg.File.ReceiptPeers, fromNode)
	} else {
		msg.File.ReceiptFailedPeers = appendPeerOnce(msg.File.ReceiptFailedPeers, fromNode)
	}
	if err := f.chat.UpdateMessage(msg); err != nil {
		f.logWarn("更新文件回执", err)
		return
	}
	f.post(func() {
		f.reloadChat()
		f.invalidate()
	})
}

func (f *Feature) stopOutgoing(msgID, nodeID string) {
	key := msgID + "|" + nodeID
	f.transferMu.Lock()
	if outgoing := f.outgoing[key]; outgoing != nil {
		close(outgoing.cancel)
		delete(f.outgoing, key)
	}
	f.transferMu.Unlock()
}

// hasOutgoing 报告某个消息是否还有正在流式发送的接收方。
func (f *Feature) hasOutgoing(msgID string) bool {
	prefix := msgID + "|"
	f.transferMu.Lock()
	defer f.transferMu.Unlock()
	for key := range f.outgoing {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// appendPeerOnce 把节点 ID 追加到列表并去重（重复回执只计一次）。
func appendPeerOnce(peers []string, nodeID string) []string {
	if nodeID == "" {
		return peers
	}
	for _, id := range peers {
		if id == nodeID {
			return peers
		}
	}
	return append(peers, nodeID)
}

// HandleFileChunk 接收方写入分块；进度每 200ms 回写界面一次。
func (f *Feature) HandleFileChunk(fromNode string, chunk fileChunkMsg) {
	if len(chunk.Data) == 0 {
		return
	}
	f.transferMu.Lock()
	incoming := f.incoming[chunk.ID]
	if incoming == nil || incoming.msg.From != fromNode {
		f.transferMu.Unlock()
		return
	}
	if incoming.msg.File != nil && incoming.msg.File.Size > 0 &&
		chunk.Offset+int64(len(chunk.Data)) > incoming.msg.File.Size {
		f.transferMu.Unlock()
		f.failIncoming(fromNode, chunk.ID, "分块超出文件大小")
		return
	}
	n, err := incoming.file.WriteAt(chunk.Data, chunk.Offset)
	if n > 0 {
		incoming.received = chunk.Offset + int64(n)
	}
	received := incoming.received
	notify := false
	now := time.Now()
	if now.Sub(incoming.lastNotify) > 200*time.Millisecond {
		incoming.lastNotify = now
		notify = true
	}
	f.transferMu.Unlock()

	if err != nil {
		f.failIncoming(fromNode, chunk.ID, err.Error())
		return
	}
	if notify {
		f.post(func() {
			f.setFileProgress(chunk.ID, received)
			f.invalidate()
		})
	}
}

// HandleFileDone 接收方完成传输：校验 sha256 后移动到下载目录。
func (f *Feature) HandleFileDone(fromNode, msgID string) {
	f.transferMu.Lock()
	incoming := f.incoming[msgID]
	if incoming == nil || incoming.msg.From != fromNode {
		f.transferMu.Unlock()
		return
	}
	delete(f.incoming, msgID)
	_ = incoming.file.Close()
	f.transferMu.Unlock()

	part := f.partPath(msgID)
	hash, size, err := hashFile(part)
	if err != nil {
		f.failIncomingFile(fromNode, msgID, err.Error())
		return
	}
	msg := incoming.msg
	if msg.File != nil {
		if msg.File.Size > 0 && size != msg.File.Size {
			f.failIncomingFile(fromNode, msgID, f.deps.I18n.T("lanchat.file.hashMismatch"))
			return
		}
		if msg.File.SHA256 != "" && hash != msg.File.SHA256 {
			f.failIncomingFile(fromNode, msgID, f.deps.I18n.T("lanchat.file.hashMismatch"))
			return
		}
	}
	target := f.downloadPath(msg)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		f.failIncomingFile(fromNode, msgID, err.Error())
		return
	}
	if err := moveFile(part, target); err != nil {
		f.failIncomingFile(fromNode, msgID, err.Error())
		return
	}
	// 校验与落盘都成功后才回执：发送方据此把状态改成「对方已接收」。
	f.sendFileReceipt(fromNode, msgID, true, "")
	if msg.File != nil {
		msg.File.State = FileStateDone
		msg.File.Received = size
		msg.File.LocalPath = target
	}
	_ = f.chat.UpdateMessage(msg)
	f.post(func() {
		f.clearFileProgress(msgID)
		f.reloadChat()
		// 阅后即焚：用户点开时正在等这张图，落盘即开预览并开始倒计时；
		// 也不弹「已保存到 …」的路径提示——那会暴露落盘位置。
		if msg.File != nil && msg.File.Burn {
			f.afterBurnDownload(msgID)
			return
		}
		// 点了未下载的媒体卡片：下载完成后自动打开播放器（期间切走会话则作罢）。
		if f.mediaAutoOpen == msgID {
			f.mediaAutoOpen = ""
			if msg.ConvID == f.activeConv {
				f.openMediaMessage(msg)
			}
		}
		f.noticeText = f.deps.I18n.Tf("lanchat.file.doneNotice", "path", target)
		f.invalidate()
	})
}

// HandleFileCancel 对方取消：发送方停流，接收方标记失败并清理临时文件。
func (f *Feature) HandleFileCancel(fromNode, msgID, reason string) {
	f.transferMu.Lock()
	key := msgID + "|" + fromNode
	if outgoing := f.outgoing[key]; outgoing != nil {
		close(outgoing.cancel)
		delete(f.outgoing, key)
	}
	incoming := f.incoming[msgID]
	if incoming != nil && incoming.msg.From == fromNode {
		_ = incoming.file.Close()
		delete(f.incoming, msgID)
	}
	f.transferMu.Unlock()

	_ = os.Remove(f.partPath(msgID))
	f.markFileState(msgID, FileStateFailed, reason)
}

func (f *Feature) failIncoming(fromNode, msgID, reason string) {
	f.transferMu.Lock()
	if incoming := f.incoming[msgID]; incoming != nil {
		_ = incoming.file.Close()
		delete(f.incoming, msgID)
	}
	f.transferMu.Unlock()
	_ = os.Remove(f.partPath(msgID))
	f.sendFileReceipt(fromNode, msgID, false, reason)
	f.markFileState(msgID, FileStateFailed, reason)
}

func (f *Feature) failIncomingFile(fromNode, msgID, reason string) {
	_ = os.Remove(f.partPath(msgID))
	f.sendFileReceipt(fromNode, msgID, false, reason)
	f.markFileState(msgID, FileStateFailed, reason)
}

// sendFileReceipt 把接收结果回给发送方；引擎不在时静默跳过（本地已标记失败）。
func (f *Feature) sendFileReceipt(nodeID, msgID string, ok bool, reason string) {
	if engine := f.currentEngine(); engine != nil {
		engine.SendFileReceipt(nodeID, msgID, ok, reason)
	}
}

func (f *Feature) markFileState(msgID, state, errText string) {
	if f.chat == nil {
		return
	}
	msg, ok, err := f.chat.MessageByID(msgID)
	if err != nil || !ok {
		return
	}
	if msg.File != nil {
		msg.File.State = state
	}
	if err := f.chat.UpdateMessage(msg); err != nil {
		f.logWarn("更新文件状态", err)
	}
	f.post(func() {
		if state == FileStateFailed || state == FileStateRejected {
			f.clearFileProgress(msgID)
			// 传输取消/拒绝是后台事件，用会自动消失的 toast 提示；
			// 之前把对端 reason（"canceled"）填进全局错误条，会一直挂着不消失。
			if text, kind, ok := f.fileTransferToast(state, errText); ok {
				f.toaster.Show(text, "", kind)
			}
		}
		f.reloadChat()
		f.invalidate()
	})
}

// fileTransferToast 把传输失败/拒绝原因转成可读文案与 toast 类型。
// 取消、拒绝是对端操作，换成本地化文案并给 Warning；其余技术原因原样作为 Error 展示。
func (f *Feature) fileTransferToast(state, reason string) (string, ui.ToastKind, bool) {
	reason = strings.TrimSpace(reason)
	switch reason {
	case "canceled":
		return f.deps.I18n.T("lanchat.file.peerCanceled"), ui.ToastWarning, true
	case "rejected":
		return f.deps.I18n.T("lanchat.file.peerRejected"), ui.ToastWarning, true
	case fileCancelSourceUnavailable:
		return f.deps.I18n.T("lanchat.file.sourceUnavailable"), ui.ToastError, true
	case "":
		if state == FileStateFailed {
			return f.deps.I18n.T("lanchat.file.failed"), ui.ToastError, true
		}
		return "", ui.ToastError, false
	default:
		return reason, ui.ToastError, true
	}
}

func (f *Feature) closeTransfers() {
	f.transferMu.Lock()
	for _, outgoing := range f.outgoing {
		close(outgoing.cancel)
	}
	f.outgoing = map[string]*outgoingTransfer{}
	for _, incoming := range f.incoming {
		_ = incoming.file.Close()
	}
	f.incoming = map[string]*incomingTransfer{}
	f.transferMu.Unlock()
}

func moveFile(source, target string) error {
	if err := os.Rename(source, target); err == nil {
		return nil
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	out, err := os.Create(target)
	if err != nil {
		_ = in.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = in.Close()
		_ = os.Remove(target)
		return err
	}
	if err := out.Close(); err != nil {
		_ = in.Close()
		return err
	}
	// Windows 上源文件句柄必须完全关闭后才能删除。
	if err := in.Close(); err != nil {
		return err
	}
	return os.Remove(source)
}

// ownFileStatus 计算发送方气泡上的文件状态：等待接收 / 发送中 / 已接收 / 接收失败。
// 设备会话（H5 下载）不走局域网传输，仍然只显示「已发送」。
func (f *Feature) ownFileStatus(msg Message) (status string, failed bool) {
	i18n := f.deps.I18n
	file := msg.File
	if strings.HasPrefix(msg.ConvID, "m:") {
		if file.State == FileStateFailed {
			return i18n.T("lanchat.file.failed"), true
		}
		return i18n.T("lanchat.file.sent"), false
	}
	if len(file.ReceiptFailedPeers) > 0 {
		return i18n.T("lanchat.file.receiptFailed"), true
	}
	if len(file.ReceiptPeers) > 0 {
		if GroupIDFromConv(msg.ConvID) != "" {
			return i18n.Tf("lanchat.file.receiptCount", "n", strconv.Itoa(len(file.ReceiptPeers))), false
		}
		return i18n.T("lanchat.file.receiptReceived"), false
	}
	switch file.State {
	case FileStateRejected:
		return i18n.T("lanchat.file.receiptRejected"), true
	case FileStateFailed:
		return i18n.T("lanchat.file.failed"), true
	}
	if f.hasOutgoing(msg.ID) {
		return i18n.T("lanchat.file.sending"), false
	}
	return i18n.T("lanchat.file.waitingReceipt"), false
}

// fileContent 在消息气泡里声明文件/图片内容与操作。
func (f *Feature) fileContent(c ui.C, msg Message, own bool) {
	if msg.File == nil {
		return
	}
	i18n := f.deps.I18n
	file := msg.File

	if msg.Kind == MsgKindImage {
		switch {
		case file.Burnt:
			f.burnBurnt(c, msg)
		case file.Burn && file.OpenedAt == 0 && !own:
			// 接收方未点开：只给遮罩，连缩略图都不存在（wire 上已被清空）。
			// 自己发的消息不遮：本机本来就有原图，遮住等于自己都看不了。
			f.burnCover(c, msg)
		default:
			if bitmap := f.displayImageFrame(c, msg); bitmap != nil {
				width, height := fitSize(bitmap.Width, bitmap.Height, imageBubbleMaxWidth, imageBubbleMaxHeight)
				cc := c.Key("lanchat.image." + msg.ID)
				box := ui.Column(cc).MaxWidth(imageBubbleMaxWidth).Hit(ui.ID(cc), file.Name)
				if box.Clicked() {
					// 只有接收方「查看」才触发倒计时；自己点开自己的图不该重置销毁时刻。
					if file.Burn && !own {
						f.markBurnOpened(msg)
					}
					f.openImagePreview(msg)
				}
				box.Children(func() {
					ui.Image(cc, *bitmap).Size(width, height)
				})
			}
		}
	}
	// 让文件名和大小成为卡片主体。长文件名和类型可悬停查看。
	meta := humanFileSize(file.Size)
	if file.MIME != "" {
		meta += " · " + file.MIME
	}
	// mp4 / flv / mp3 的卡片整块可点击播放：图标换成媒体图标，悬浮有手型与提示。
	media := mediaKindForMessage(msg)
	cc := c.Key("lanchat.filecard." + msg.ID)
	header := ui.Row(cc).Gap(10).Items(ui.Center)
	if media != mediaNone {
		label := i18n.Tf("lanchat.media.playFile", "name", file.Name)
		header = header.HitWith(ui.ID(cc), label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
			Tooltip(label)
	}
	headerClicked := header.Clicked()
	header.Children(func() {
		if msg.Kind != MsgKindImage {
			theme := c.Theme()
			icon := kit.IconActionFile
			switch media {
			case mediaVideo:
				icon = kit.IconActionPlay
			case mediaAudio:
				icon = kit.IconActionMusic
			}
			ui.Column(c).Size(34, 36).Shrink(0).Radius(7).Background(theme.Secondary).
				Justify(ui.Center).Items(ui.Center).Children(func() {
				ui.Icon(c, icon).Size(20, 20).Color(kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary))
			})
		}
		ui.Column(c).Gap(3).Children(func() {
			ui.Text(c, file.Name).FontSize(13).Bold().Ellipsis().EllipsisTooltip(true)
			ui.Text(c, meta).MaxWidth(195).FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		})
	})
	if headerClicked && media != mediaNone {
		f.openMediaMessage(msg)
	}

	if own {
		if file.Burn {
			if status := f.burnStatus(msg, true); status != "" {
				ui.Text(c, status).FontSize(10).Muted()
			}
			return
		}
		status, _ := f.ownFileStatus(msg)
		ui.Text(c, status).FontSize(10).Muted()
		return
	}

	if file.Burn {
		if status := f.burnStatus(msg, false); status != "" {
			ui.Text(c, status).FontSize(10).Muted()
		}
		// 已焚毁：只剩占位，不再提供接收/取消/重试的入口。
		if file.Burnt {
			return
		}
		switch file.State {
		case FileStateReceiving:
			received := f.fileProgressValue(msg.ID)
			if received == 0 {
				received = file.Received
			}
			percent := 0
			if file.Size > 0 {
				percent = int(received * 100 / file.Size)
			}
			ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("lanchat.file.receiving", "percent", strconv.Itoa(percent))).FontSize(10).Muted()
				if chatIconButton(c, kit.IconActionClose, i18n.T("lanchat.file.cancel")).Clicked() {
					f.cancelIncoming(msg)
				}
			})
		case FileStateFailed, FileStateCanceled, FileStateRejected:
			ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
				ui.Text(c, i18n.T("lanchat.file.failed")).FontSize(10).Muted()
				if chatIconButton(c, kit.IconActionRefresh, i18n.T("lanchat.file.retry")).Clicked() {
					f.retryIncoming(msg)
				}
			})
		}
		return
	}

	switch file.State {
	case FileStateDone:
		ui.Text(c, i18n.T("lanchat.file.saved")).FontSize(10).Muted()
	case FileStateReceiving:
		received := f.fileProgressValue(msg.ID)
		if received == 0 {
			received = file.Received
		}
		percent := 0
		if file.Size > 0 {
			percent = int(received * 100 / file.Size)
		}
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.Tf("lanchat.file.receiving", "percent", strconv.Itoa(percent))).FontSize(10).Muted()
			if chatIconButton(c, kit.IconActionClose, i18n.T("lanchat.file.cancel")).Clicked() {
				f.cancelIncoming(msg)
			}
		})
	case FileStateFailed, FileStateCanceled, FileStateRejected:
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("lanchat.file.failed")).FontSize(10).Muted()
			if chatIconButton(c, kit.IconActionRefresh, i18n.T("lanchat.file.retry")).Clicked() {
				f.retryIncoming(msg)
			}
		})
	default:
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			acceptLabel := i18n.T("lanchat.file.accept")
			if ui.Button(c, acceptLabel).Icon(kit.IconActionCheck).Outline().Small().Clicked() {
				f.acceptFile(msg)
			}
			if ui.Button(c, i18n.T("lanchat.file.reject")).Ghost().Small().Clicked() {
				f.rejectFile(msg)
			}
		})
	}
}

func (f *Feature) rejectFile(msg Message) {
	if engine := f.currentEngine(); engine != nil {
		engine.SendFileReject(msg.From, msg.ID, "rejected")
	}
	f.markFileState(msg.ID, FileStateRejected, "")
}

func fitSize(width, height int, maxWidth, maxHeight float32) (float32, float32) {
	if width <= 0 || height <= 0 {
		return maxWidth, maxHeight
	}
	w, h := float32(width), float32(height)
	scale := maxWidth / w
	if candidate := maxHeight / h; candidate < scale {
		scale = candidate
	}
	if scale > 1 {
		scale = 1
	}
	return w * scale, h * scale
}

// thumbBitmap 解码并缓存图片缩略图。
func (f *Feature) thumbBitmap(msg Message) *gfx.Bitmap {
	if msg.File == nil || len(msg.File.Thumb) == 0 {
		return nil
	}
	hash := hashBytes(msg.File.Thumb)
	tag := bitmapTag{hash: hash}
	if bitmap := f.thumbCache.get(msg.ID, tag); bitmap != nil {
		return bitmap
	}
	bitmap := decodeThumbBitmap(msg.File.Thumb, 200)
	if bitmap == nil {
		return nil
	}
	f.thumbCache.put(msg.ID, tag, bitmap)
	return bitmap
}
