package lanchat

import (
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
)

// 笔记消息：把一篇 md 笔记作为一条消息发出去。
//
// 消息里存的是「发出去那一刻的快照」（标题 + 正文），不是笔记路径：
// 接收方没有发送方的文件系统，笔记也可能随时被改或删。
const (
	// noteBodyLimit 是随消息发送的正文上限：一篇 32KB 的 md 已经能写满几屏，
	// 再大就该走文件而不是聊天消息（同步日志也会跟着变大）。
	noteBodyLimit = 32 << 10
	// notePreviewRunes 是气泡里预览的字符数：只渲染开头一段，全文点开弹窗看。
	notePreviewRunes = 420
	// notePreviewLines 是气泡预览最多保留的行数。
	notePreviewLines = 12
)

// NoteRef 是笔记入口列表里的一项（只读桥接用，lanchat 不 import notes）。
type NoteRef struct {
	Rel   string
	Title string
	Group string
}

// NoteSource 让聊天页能列出 / 读取笔记。
//
// 只读：写入走 handoff.Send("notes", Payload{Kind: "markdown"})——那条通道已经把
// markdown 建成笔记并打开，符合 AGENTS §6「跨功能联动走 handoff」。
type NoteSource interface {
	ListNotes() ([]NoteRef, error)
	ReadNote(rel string) (string, error)
}

// 笔记弹窗状态。
type noteState struct {
	pickerOpen bool
	query      string
	seen       string
	refs       []NoteRef
	list       ui.ListState
	notice     string

	// 全文弹窗：viewID 指向正在看的那条消息。
	viewOpen bool
	viewID   string
	// markdown 渲染状态按消息 ID 缓存：解析与排版都不便宜，滚出视野再回来别重做。
	md map[string]*mdview.State
}

// openNotePicker 打开选笔记弹窗并加载列表。
func (f *Feature) openNotePicker() {
	if f.deps.Notes == nil || f.chat == nil || f.activeConv == "" {
		return
	}
	refs, err := f.deps.Notes.ListNotes()
	if err != nil {
		f.toastError(err.Error())
		f.invalidate()
		return
	}
	f.note.pickerOpen = true
	f.note.query = ""
	f.note.seen = ""
	f.note.notice = ""
	f.note.refs = refs
	f.invalidate()
}

// notePickerDialog 是「发送笔记」弹窗：搜索 + 列表，点一行就发出去。
func (f *Feature) notePickerDialog(c ui.C) {
	if !f.note.pickerOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.note.pickerOpen, i18n.T("lanchat.note.title"), ui.ModalSpec{Width: 560, Height: 480},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, kit.IconActionSearch).Size(16, 16).Color(c.Theme().MutedForeground)
					ui.TextField(c, &f.note.query, "", i18n.T("lanchat.note.search")).FillWidth().Grow(1)
				})
				shown := f.noteFiltered()
				if f.note.notice != "" {
					ui.Text(c, f.note.notice).FontSize(10).Muted()
				}
				if len(shown) == 0 {
					ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
						ui.Text(c, i18n.T("lanchat.note.empty")).FontSize(12).Muted().Pad(24)
					})
					return
				}
				ui.List(c, &f.note.list, len(shown), func(row ui.ListRow) {
					f.notePickerRow(row, shown)
				}).Grow(1).FillWidth().Label(i18n.T("lanchat.note.title"))
			})
		}, nil)
	if !f.note.pickerOpen {
		f.note.refs = nil
		f.note.query = ""
	}
}

// noteFiltered 按搜索词过滤笔记（标题与目录，不区分大小写）。
func (f *Feature) noteFiltered() []NoteRef {
	query := strings.ToLower(strings.TrimSpace(f.note.query))
	if query == "" {
		return f.note.refs
	}
	out := make([]NoteRef, 0, len(f.note.refs))
	for _, ref := range f.note.refs {
		if strings.Contains(strings.ToLower(ref.Title), query) ||
			strings.Contains(strings.ToLower(ref.Group), query) {
			out = append(out, ref)
		}
	}
	return out
}

// notePickerRow 是选择弹窗里的一行：标题 + 目录，点一下发送那篇笔记。
func (f *Feature) notePickerRow(row ui.ListRow, shown []NoteRef) {
	if row.Index < 0 || row.Index >= len(shown) {
		return
	}
	ref := shown[row.Index]
	theme := row.C.Theme()
	label := ref.Title
	cc := row.C.Key("lanchat.note.pick." + ref.Rel)
	box := ui.Row(cc).FillWidth().PadX(10).PadY(8).Radius(6).Gap(8).Items(ui.Center).
		Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(theme.Hover))
	clicked := box.Clicked()
	box.Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, ref.Title).FontSize(12).Bold().Ellipsis()
			if ref.Group != "" {
				ui.Text(cc, ref.Group).FontSize(10).Muted().Ellipsis()
			}
		})
		ui.Icon(cc, kit.IconChevronRight).Size(14, 14).Color(theme.MutedForeground)
	})
	if clicked {
		f.sendNote(ref)
	}
}

// sendNote 读取一篇笔记并作为笔记消息发出。
func (f *Feature) sendNote(ref NoteRef) {
	if f.deps.Notes == nil {
		return
	}
	body, err := f.deps.Notes.ReadNote(ref.Rel)
	if err != nil {
		f.note.notice = f.deps.I18n.Tf("lanchat.note.readFailed", "err", err.Error())
		f.invalidate()
		return
	}
	if len(body) > noteBodyLimit {
		f.note.notice = f.deps.I18n.T("lanchat.note.tooLarge")
		f.invalidate()
		return
	}
	title := strings.TrimSpace(ref.Title)
	if title == "" {
		title = strings.TrimSuffix(ref.Rel, ".md")
	}
	msg := Message{
		ID:       newMessageID(f.ident.NodeID),
		ConvID:   f.activeConv,
		From:     f.ident.NodeID,
		FromNick: f.displayNick(),
		Kind:     MsgKindNote,
		Text:     title,
		Note:     &NoteMeta{Title: title, Body: body},
		TS:       time.Now(),
		State:    MsgStateSent,
	}
	if !f.deliverMessage(msg) {
		return
	}
	f.note.pickerOpen = false
	f.note.refs = nil
	f.note.query = ""
	f.afterSend(MsgKindNote, "", false)
}

// noteStateFor 返回某条笔记消息的 md 渲染状态（按消息 ID 缓存）。
func (f *Feature) noteStateFor(msgID string) *mdview.State {
	if f.note.md == nil {
		f.note.md = map[string]*mdview.State{}
	}
	if state, ok := f.note.md[msgID]; ok {
		return state
	}
	if len(f.note.md) > 64 {
		f.note.md = map[string]*mdview.State{}
	}
	state := &mdview.State{}
	f.note.md[msgID] = state
	return state
}

// noteContent 画气泡里的笔记：标题 + 开头一段 md + 两枚操作。
//
// 只是预览：正文按行/字数截断后再交给 md 渲染（不嵌套滚动区——气泡里再套一个
// 滚轮目标会让「滚消息」变成「滚预览」）。全文在点开的弹窗里看。
func (f *Feature) noteContent(c ui.C, msg Message) {
	note := msg.Note
	if note == nil {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, kit.IconNavNotes).Size(14, 14).Color(theme.MutedForeground)
			ui.Text(c, note.Title).FontSize(13).Bold().Ellipsis()
		})
		if body := strings.TrimSpace(note.Body); body != "" {
			f.renderNoteMarkdown(c.Key("lanchat.note.md."+msg.ID), msg.ID, notePreview(body), 12)
		}
		ui.Row(c).Gap(6).Children(func() {
			viewLabel := i18n.T("lanchat.note.view")
			if ui.Button(c, viewLabel).Icon(kit.IconActionPreview).Ghost().Small().Clicked() {
				f.openNoteView(msg.ID)
			}
			if f.deps.Notes != nil {
				saveLabel := i18n.T("lanchat.note.saveMine")
				if ui.Button(c, saveLabel).Icon(kit.IconActionImport).Ghost().Small().Clicked() {
					f.saveNoteToMine(*note)
				}
			}
		})
	})
}

// renderNoteMarkdown 用框架的 markdown 渲染一段笔记正文。
//
// mdview 是自绘控件（ui.Control）：自己不知道文档多高，必须显式给高度。
// 文档高度要排版之后才知道，所以首帧先按上一帧的高度（没有就给个占位），
// 画完发现对不上就再要一帧——与笔记预览页的处理一致。
func (f *Feature) renderNoteMarkdown(c ui.C, msgID, source string, fontSize float32) ui.Box {
	theme := c.Theme()
	state := f.noteStateFor(msgID)
	state.Source = source
	state.Style = mdview.Style{
		Size:       fontSize,
		LineHeight: fontSize * 1.55,
		Highlight:  kit.HighlightCode,
	}
	state.Look = kit.MarkdownLook(*theme)
	height := state.Height()
	if height <= 0 {
		height = fontSize * 4 // 首帧占位，下一帧就换成真实高度
	}
	box := mdview.View(c, f.deps.I18n.T("lanchat.note.body"), state).FillWidth().Height(height)
	c.After(func() {
		if state.Height() != height {
			f.invalidate()
		}
	})
	return box
}

// openNoteView 打开笔记全文弹窗。
func (f *Feature) openNoteView(msgID string) {
	f.note.viewID = msgID
	f.note.viewOpen = true
	f.invalidate()
}

// noteViewDialog 是笔记全文弹窗：整篇 md + 保存到我的笔记。
func (f *Feature) noteViewDialog(c ui.C) {
	if !f.note.viewOpen {
		return
	}
	msg, ok := f.messageByID(f.note.viewID)
	if !ok || msg.Note == nil {
		f.note.viewOpen = false
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	note := msg.Note
	ui.Modal(c, &f.note.viewOpen, note.Title, ui.ModalSpec{Width: 720, Height: 620},
		func() {
			ui.Scroll(c).Fill().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
						ui.Icon(c, kit.IconNavNotes).Size(14, 14).Color(theme.MutedForeground)
						ui.Text(c, i18n.Tf("lanchat.note.fromSender", "name", f.senderName(msg))).
							FontSize(10).Muted()
					})
					f.renderNoteMarkdown(c.Key("lanchat.note.full."+msg.ID), msg.ID+"full", note.Body, 13)
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.close")).Ghost().Clicked() {
				f.note.viewOpen = false
			}
			if f.deps.Notes != nil {
				saveLabel := i18n.T("lanchat.note.saveMine")
				if ui.Button(c, saveLabel).Icon(kit.IconActionImport).Clicked() {
					f.saveNoteToMine(*note)
				}
			}
		})
	// 弹窗关掉但消息还在：缓存留着，下次打开不必重新排版。
	if !f.note.viewOpen {
		f.note.viewID = ""
	}
}

// saveNoteToMine 把笔记正文存进本机笔记：走 handoff 交给笔记页建成新笔记。
func (f *Feature) saveNoteToMine(note NoteMeta) {
	title := strings.TrimSpace(note.Title)
	if title == "" {
		title = f.deps.I18n.T("lanchat.note.untitled")
	}
	err := handoff.Send("notes", handoff.Payload{Kind: "markdown", Title: title, Text: note.Body})
	if err != nil {
		f.toastError(f.deps.I18n.Tf("lanchat.note.saveFailed", "err", err.Error()))
		f.invalidate()
		return
	}
	f.toaster.Show(f.deps.I18n.T("lanchat.note.saved"), "", ui.ToastSuccess)
}

// messageByID 在已加载的消息里按 ID 找一条（主列表只保留最近 300 条）。
func (f *Feature) messageByID(id string) (Message, bool) {
	for _, msg := range f.messages {
		if msg.ID == id {
			return msg, true
		}
	}
	return Message{}, false
}

// dropLeadingTitle 去掉正文开头与笔记标题重复的 `# 标题` 行（含其后紧跟的空行）。
func dropLeadingTitle(lines []string) []string {
	first := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		first = i
		break
	}
	if first < 0 {
		return lines
	}
	line := strings.TrimSpace(lines[first])
	if !strings.HasPrefix(line, "#") {
		return lines
	}
	// 只处理一级标题：`## 议题` 是正文结构，不能删。
	title := strings.TrimSpace(strings.TrimPrefix(line, "#"))
	if strings.HasPrefix(title, "#") {
		return lines
	}
	rest := lines[first+1:]
	for len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
		rest = rest[1:]
	}
	return rest
}

// notePreview 截取正文开头一段用于气泡预览：按行与字数双重截断，
// 末尾补省略号，避免把半行切断。
//
// 正文的首个一级标题如果就是笔记标题（笔记页新建笔记时自动写的那行 `# 标题`），
// 预览里会与气泡头部的标题重复，这里直接跳过它。
func notePreview(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	lines = dropLeadingTitle(lines)
	var out []string
	runes := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if len(out) >= notePreviewLines || runes+len([]rune(trimmed)) > notePreviewRunes {
			break
		}
		out = append(out, trimmed)
		runes += len([]rune(trimmed)) + 1
	}
	if len(out) == 0 {
		// 第一行就超出字数上限（比如一整段没换行的文字）：按字符硬截，
		// 否则气泡里只剩标题，预览就失去意义。
		runes := []rune(strings.TrimSpace(body))
		if len(runes) > notePreviewRunes {
			return string(runes[:notePreviewRunes]) + "…"
		}
		return string(runes)
	}
	text := strings.Join(out, "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if len(out) < len(lines) {
		text += "\n…"
	}
	return text
}
