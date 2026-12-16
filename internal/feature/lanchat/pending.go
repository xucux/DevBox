package lanchat

import (
	"os"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
)

// pendingThumbDim 是待发送条里缩略图的最大边长。
const pendingThumbDim = 80

// pendingAttachment 是粘贴进输入框、等用户点「发送」的附件。
//
// 与直接发送不同：粘贴只准备文件（压缩/哈希/缩略图），真正落库与上网络
// 都推迟到 sendChat。因此这里要自己记录它是图片还是文件、临时文件何时该删。
type pendingAttachment struct {
	item  preparedFile
	image bool
	thumb *gfx.Bitmap
	// temp 为真表示 item.Path 是本次粘贴生成的临时文件，移除时要删掉。
	temp bool
}

// addPending 把准备好的附件挂到待发送条；只在窗口线程调用。
func (f *Feature) addPending(item preparedFile, image, temp bool) {
	if len(f.pending) >= maxChatPickFiles {
		if temp && strings.TrimSpace(item.Path) != "" {
			_ = os.Remove(item.Path)
		}
		f.toastError(f.deps.I18n.Tf("lanchat.paste.tooMany", "max", strconv.Itoa(maxChatPickFiles)))
		f.invalidate()
		return
	}
	att := pendingAttachment{item: item, image: image, temp: temp}
	if image {
		att.thumb = decodeThumbBitmap(item.Thumb, pendingThumbDim)
	}
	f.pending = append(f.pending, att)
	f.invalidate()
}

// removePending 移除第 index 个待发送附件，临时文件顺手删掉。
func (f *Feature) removePending(index int) {
	if index < 0 || index >= len(f.pending) {
		return
	}
	att := f.pending[index]
	f.pending = append(f.pending[:index], f.pending[index+1:]...)
	if att.temp && strings.TrimSpace(att.item.Path) != "" {
		_ = os.Remove(att.item.Path)
	}
	f.invalidate()
}

// clearPending 清空待发送附件（切换会话时用），临时文件一并清理。
func (f *Feature) clearPending() {
	for _, att := range f.pending {
		if att.temp && strings.TrimSpace(att.item.Path) != "" {
			_ = os.Remove(att.item.Path)
		}
	}
	f.pending = nil
}

// sendPendingAttachments 逐条发出待发送附件，引用回复只挂第一条。
func (f *Feature) sendPendingAttachments(withReply bool) {
	if f.chat == nil || f.activeConv == "" || len(f.pending) == 0 {
		return
	}
	// 网络不可用时保留附件：不然点一次发送，附件就凭空消失了。
	if !strings.HasPrefix(f.activeConv, "m:") && f.currentEngine() == nil {
		f.toastError(f.deps.I18n.T("lanchat.chat.disabled"))
		f.invalidate()
		return
	}
	// 先摘下来再发：sendPreparedFileWithReply 会 invalidate，重入时不能再看到它们。
	batch := f.pending
	f.pending = nil
	for i, att := range batch {
		f.sendPreparedFileWithReply(att.item, att.image, 0, withReply && i == 0)
	}
	f.invalidate()
}

// pendingBytes 返回待发送附件的总大小，供工具条提示。
func (f *Feature) pendingBytes() int64 {
	var total int64
	for _, att := range f.pending {
		total += att.item.Size
	}
	return total
}
