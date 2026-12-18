package aichat

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// traceLimit 是追踪日志保留的最近条数（请求 / 响应各占一条，工具循环每一轮也计入）。
const traceLimit = 200

// traceRecord 是环形缓冲里的一条记录：Seq 让展开状态不随淘汰漂移。
type traceRecord struct {
	Seq   uint64
	Entry aiagent.TraceEntry
}

// traceRing 是线程安全的环形缓冲：aiagent 在请求 goroutine 里写，窗口线程读。
//
// 只留内存不落盘：包含消息明文，长期落盘既占空间又容易把聊天内容留在磁盘上。
type traceRing struct {
	mu   sync.Mutex
	buf  []traceRecord
	head int
	n    int
	seq  uint64
}

// add 写入一条，写满 200 条后覆盖最旧的。
func (r *traceRing) add(entry aiagent.TraceEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.buf == nil {
		r.buf = make([]traceRecord, traceLimit)
	}
	r.seq++
	r.buf[r.head] = traceRecord{Seq: r.seq, Entry: entry}
	r.head = (r.head + 1) % traceLimit
	if r.n < traceLimit {
		r.n++
	}
}

// entries 返回从旧到新的快照。
func (r *traceRing) entries() []traceRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]traceRecord, 0, r.n)
	start := (r.head - r.n + traceLimit) % traceLimit
	for i := 0; i < r.n; i++ {
		out = append(out, r.buf[(start+i)%traceLimit])
	}
	return out
}

// len 返回当前条数。
func (r *traceRing) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.n
}

// clear 清空全部记录（Seq 继续递增，避免清空后旧展开状态误命中新条目）。
func (r *traceRing) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.head, r.n = 0, 0
}

// recordTrace 是传给 aiagent.RunRequest.Trace 的回调：写入环形缓冲并请求重绘。
func (f *Feature) recordTrace(entry aiagent.TraceEntry) {
	f.trace.add(entry)
	f.post(func() { f.invalidate() })
}

// resetTraceList 重建追踪列表状态（打开弹窗时调用，避免沿用上一轮的滚动与选中）。
func (f *Feature) resetTraceList() {
	f.traceList = ui.ListState{NoTypeahead: true}
}

// traceHeader 是一条记录的单行摘要（列表行与复制文本共用）。
func (f *Feature) traceHeader(e aiagent.TraceEntry) string {
	i18n := f.deps.I18n
	arrow := "→"
	label := i18n.T("aichat.trace.dirReq")
	if e.Dir == aiagent.TraceResponse {
		arrow = "←"
		label = i18n.T("aichat.trace.dirResp")
	}
	parts := []string{e.At.Local().Format("15:04:05.000"), arrow, label}
	if e.Status > 0 {
		parts = append(parts, strconv.Itoa(e.Status))
	}
	if e.ElapsedMS > 0 {
		parts = append(parts, strconv.FormatInt(e.ElapsedMS, 10)+"ms")
	}
	if e.Bytes > 0 {
		parts = append(parts, formatTraceBytes(e.Bytes))
	}
	if e.Err != "" {
		parts = append(parts, "ERR: "+e.Err)
	}
	if e.URL != "" {
		parts = append(parts, e.URL)
	}
	return strings.Join(parts, " · ")
}

// formatTraceBytes 把字节数写成易读单位。
func formatTraceBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return strconv.Itoa(n) + " B"
}

// traceText 把全部记录拼成可复制的文本。
func (f *Feature) traceText() string {
	records := f.trace.entries()
	var b strings.Builder
	for _, rec := range records {
		b.WriteString(f.traceHeader(rec.Entry))
		b.WriteString("\n")
		if rec.Entry.Body != "" {
			b.WriteString(rec.Entry.Body)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// traceDialog 是追踪日志弹窗：最近 200 条 HTTP / SSE 请求响应明文，点一条展开 body。
func (f *Feature) traceDialog(c ui.C) {
	if !f.traceOpen {
		return
	}
	i18n := f.deps.I18n
	records := f.trace.entries()
	ui.Modal(c, &f.traceOpen, i18n.T("aichat.trace.dialogTitle"),
		ui.ModalSpec{Width: 920, Height: 620},
		func() {
			ui.Text(c, i18n.T("aichat.trace.hint")).FontSize(10).Muted()
			if len(records) == 0 {
				ui.Text(c, i18n.T("aichat.trace.empty")).FontSize(11).Muted().PadY(16)
				return
			}
			ui.List(c, &f.traceList, len(records), func(row ui.ListRow) {
				f.traceRow(row, records)
			}).Grow(1).FillWidth()
		},
		func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if ui.Button(c, i18n.T("aichat.trace.copy")).Outline().Small().Clicked() {
					_ = clip.SetClipboardText(f.traceText())
					f.toaster.Show(i18n.T("aichat.trace.copied"), "", ui.ToastSuccess)
				}
				if ui.Button(c, i18n.T("aichat.trace.clear")).Ghost().Small().Clicked() {
					f.trace.clear()
					f.traceExpanded = map[uint64]bool{}
					f.resetTraceList()
					f.invalidate()
				}
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("common.close")).Outline().Small().Clicked() {
					f.traceOpen = false
					f.invalidate()
				}
			})
		})
}

// traceRow 声明一条追踪记录：摘要行可点击展开明文 body。
func (f *Feature) traceRow(row ui.ListRow, records []traceRecord) {
	if row.Index < 0 || row.Index >= len(records) {
		return
	}
	rec := records[row.Index]
	e := rec.Entry
	theme := row.C.Theme()
	row.Element.PadX(8).PadY(3).FillWidth()

	color := theme.MutedForeground
	switch {
	case e.Err != "" || e.Status >= 400:
		color = theme.Danger
	case e.Dir == aiagent.TraceRequest:
		color = theme.Primary
	case e.Dir == aiagent.TraceResponse:
		color = theme.Success
	}
	expanded := f.traceExpanded[rec.Seq]

	cc := row.C.Key("aichat.trace." + strconv.FormatUint(rec.Seq, 10))
	row.Element.Children(func() {
		ui.Column(cc).FillWidth().Gap(3).Children(func() {
			head := ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).PadX(4).PadY(2).Radius(6).
				HitWith(ui.ID(cc), f.traceHeader(e), gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand}).
				Hover(ui.Look{}.Background(theme.Hover))
			if head.Clicked() {
				if expanded {
					delete(f.traceExpanded, rec.Seq)
				} else {
					f.traceExpanded[rec.Seq] = true
				}
				f.invalidate()
			}
			head.Children(func() {
				chevron := kit.IconChevronRight
				if expanded {
					chevron = kit.IconChevronDown
				}
				ui.Icon(cc, chevron).Size(10, 10).Color(theme.MutedForeground)
				ui.Text(cc, f.traceHeader(e)).FontSize(10).Mono().Color(color).Ellipsis()
			})
			if expanded && strings.TrimSpace(e.Body) != "" {
				ui.Column(cc).FillWidth().PadX(8).PadY(6).Radius(6).Background(theme.Card).
					Border(1, theme.Border).Children(func() {
					ui.Wrap(cc, e.Body).FontSize(9).Mono().OverflowWrap(ui.OverflowWrapAnywhere)
				})
			}
		})
	})
}
