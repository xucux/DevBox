package aichat

import (
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"
)

// 会话状态与操作（左栏列表 + 切换 + 落盘）。
//
// f.messages 是「当前会话的工作副本」：发送/流式回写都还是改它，
// 只在发送、回复结束、清空、切换、删除这几处与 sessions 里的条目对拷。

// resetSessionList 重建会话列表状态（无选中项，避免删除后按下标误激活）。
func (f *Feature) resetSessionList() {
	f.sessList = ui.ListState{
		NoTypeahead: true,
		Label: func(i int) string {
			if i < 0 || i >= len(f.sessions) {
				return ""
			}
			return f.sessionLabel(f.sessions[i])
		},
	}
}

// sessionLabel 返回会话显示名；空标题回落「新会话」。
func (f *Feature) sessionLabel(session *ChatSession) string {
	if session == nil {
		return ""
	}
	if title := strings.TrimSpace(session.Title); title != "" {
		return title
	}
	return f.deps.I18n.T("aichat.sess.untitled")
}

// sessionIndex 按 ID 找会话下标；找不到返回 -1。
func (f *Feature) sessionIndex(id string) int {
	if id == "" {
		return -1
	}
	for idx, session := range f.sessions {
		if session != nil && session.ID == id {
			return idx
		}
	}
	return -1
}

// loadSessionList 从磁盘加载会话，并激活最近更新的一条。
//
// 只在启动时排序（最近更新在前）；运行期不重排，否则列表下标会在点击与持久化之间漂移，
// 选中项自动同步时就会「点 A 切到 B」。
func (f *Feature) loadSessionList() {
	f.sessions = loadSessions(f.deps.Paths)
	if len(f.sessions) == 0 {
		return
	}
	f.activateSession(f.sessions[0].ID)
}

// activateSession 把某个会话载入工作副本（消息、折叠状态、列表状态全部重建）。
func (f *Feature) activateSession(id string) {
	idx := f.sessionIndex(id)
	if idx < 0 {
		return
	}
	// 发送中切走：先取消在途请求（末尾空占位会标成已停止）并释放 sending，再把当前会话
	// （含已流式写入的部分）落盘；否则旧请求完成时会改写当前工作副本/挡住新会话发送。
	if f.sending {
		f.abortRun()
		f.persistSession()
	}
	f.sessionID = id
	f.messages = cloneMessages(f.sessions[idx].Messages)
	f.mdStates = map[string]*mdview.State{}
	f.reasonOpen = map[string]bool{}
	f.resetMessageList()
	// 列表选中态必须清掉：新建会往前面插一条，旧的选中下标会指到上一段会话，
	// 下一帧的「选中即切换」又把它点回去，表现为「新建后立刻跳回原会话」。
	f.resetSessionList()
}

// ensureSession 返回当前会话；没有就新建一个（发送消息前调用）。
func (f *Feature) ensureSession() *ChatSession {
	if idx := f.sessionIndex(f.sessionID); idx >= 0 {
		return f.sessions[idx]
	}
	session := f.newSessionRecord()
	f.sessions = append([]*ChatSession{session}, f.sessions...)
	f.sessionID = session.ID
	f.messages = nil
	f.mdStates = map[string]*mdview.State{}
	f.reasonOpen = map[string]bool{}
	f.resetMessageList()
	return session
}

// newSessionRecord 造一条空会话。
func (f *Feature) newSessionRecord() *ChatSession {
	return &ChatSession{
		ID:        newID("sess"),
		Title:     f.deps.I18n.T("aichat.sess.untitled"),
		UpdatedAt: time.Now(),
	}
}

// newSession 开一段新对话：先把当前这段存下来，再切到新的空会话。
func (f *Feature) newSession() {
	f.abortRun()
	f.persistSession()
	session := f.newSessionRecord()
	f.sessions = append([]*ChatSession{session}, f.sessions...)
	f.activateSession(session.ID)
	f.saveAllSessions()
	f.toaster.Show(f.deps.I18n.T("aichat.sess.created"), "", ui.ToastSuccess)
	f.invalidate()
}

// persistSession 把工作副本写回当前会话并落盘。
func (f *Feature) persistSession() {
	idx := f.sessionIndex(f.sessionID)
	if idx < 0 {
		return
	}
	session := f.sessions[idx]
	session.Messages = cloneMessages(f.messages)
	session.UpdatedAt = time.Now()
	f.saveAllSessions()
}

// saveAllSessions 整体写盘（原子重写）。
func (f *Feature) saveAllSessions() {
	if err := saveSessions(f.deps.Paths, f.sessions); err != nil {
		f.fail(err)
	}
}

// askDeleteSession 打开删除确认。
func (f *Feature) askDeleteSession(id string) {
	f.sessDeleteID = id
	f.sessDeleteOpen = true
	f.invalidate()
}

// deleteSession 删除一条会话；删的是当前会话就落到最近的一条，没有则回空态。
func (f *Feature) deleteSession(id string) {
	idx := f.sessionIndex(id)
	if idx < 0 {
		return
	}
	deletedActive := f.sessions[idx].ID == f.sessionID
	if deletedActive {
		f.abortRun()
	}
	f.sessions = append(f.sessions[:idx], f.sessions[idx+1:]...)
	if deletedActive {
		if len(f.sessions) > 0 {
			f.activateSession(f.sessions[0].ID)
		} else {
			f.sessionID = ""
			f.messages = nil
			f.mdStates = map[string]*mdview.State{}
			f.reasonOpen = map[string]bool{}
			f.resetMessageList()
		}
	}
	// 删除后列表整体前移，重建列表状态，避免旧选中下标指向了别的会话。
	f.resetSessionList()
	f.saveAllSessions()
	f.toaster.Show(f.deps.I18n.T("aichat.sess.deleted"), "", ui.ToastSuccess)
	f.invalidate()
}

// cloneMessages 复制消息切片（含 Calls），避免工作副本与会话条目共享底层数组。
func cloneMessages(messages []Message) []Message {
	if len(messages) == 0 {
		return nil
	}
	out := make([]Message, len(messages))
	for idx, msg := range messages {
		out[idx] = msg
		if len(msg.Calls) > 0 {
			out[idx].Calls = append([]ToolActivity(nil), msg.Calls...)
		}
		if msg.Usage != nil {
			u := *msg.Usage
			out[idx].Usage = &u
		}
	}
	return out
}
