package lanchat

import (
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core/handoff"
)

// fakeNotes 是只读笔记源：内存里的几篇 md。
type fakeNotes struct {
	refs []NoteRef
	body map[string]string
}

func (n fakeNotes) ListNotes() ([]NoteRef, error) { return n.refs, nil }

func (n fakeNotes) ReadNote(rel string) (string, error) { return n.body[rel], nil }

func TestSendNoteStoresSnapshot(t *testing.T) {
	i18n := mustI18n(t)
	feature, _ := newTestChatFeature(t, i18n)
	feature.activeConv = feature.assistantConvID()
	feature.deps.Notes = fakeNotes{
		refs: []NoteRef{{Rel: "会议/周会.md", Title: "周会", Group: "会议"}},
		body: map[string]string{"会议/周会.md": "# 周会\n\n- 讨论登录改造\n"},
	}

	feature.sendNote(NoteRef{Rel: "会议/周会.md", Title: "周会", Group: "会议"})

	messages, err := feature.chat.Messages(feature.activeConv, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 {
		t.Fatalf("应发出一条笔记消息，实际 %d", len(messages))
	}
	msg := messages[0]
	if msg.Kind != MsgKindNote {
		t.Fatalf("Kind = %q", msg.Kind)
	}
	if msg.Note == nil || msg.Note.Title != "周会" {
		t.Fatalf("笔记快照缺失: %+v", msg.Note)
	}
	// 发出去的是「那一刻的正文」，与源文件一致。
	if msg.Note.Body != "# 周会\n\n- 讨论登录改造\n" {
		t.Fatalf("正文快照 = %q", msg.Note.Body)
	}
	if msg.Text != "周会" {
		t.Fatalf("Text 应存标题供列表预览: %q", msg.Text)
	}
	// 发完关掉选择弹窗。
	if feature.note.pickerOpen {
		t.Fatal("发送后应关闭选择弹窗")
	}
}

func TestNotePreviewText(t *testing.T) {
	msg := Message{Kind: MsgKindNote, Text: "周会", Note: &NoteMeta{Title: "周会", Body: "x"}}
	if got := previewText(msg); got != "[笔记] 周会" {
		t.Fatalf("会话预览 = %q", got)
	}
	// 标题为空时退回 Text，再空就给个类型标签。
	empty := Message{Kind: MsgKindNote}
	if got := previewText(empty); got != "[笔记]" {
		t.Fatalf("空标题预览 = %q", got)
	}
}

func TestNoteMessageMatchesBody(t *testing.T) {
	msg := Message{Kind: MsgKindNote, Text: "周会", Note: &NoteMeta{Title: "周会", Body: "讨论登录改造"}}
	if !messageMatches(&msg, strings.ToLower("登录改造")) {
		t.Fatal("笔记正文应参与检索")
	}
	if messageMatches(&msg, "不存在的词") {
		t.Fatal("未命中不该算匹配")
	}
}

func TestNotePreviewTruncates(t *testing.T) {
	// 正文开头的 `# 标题` 会与气泡头部重复，预览里跳过它。
	short := "# 标题\n\n一句话"
	if got := notePreview(short); got != "一句话" {
		t.Fatalf("应跳过重复标题: %q", got)
	}
	// 二级标题是正文结构，不能删。
	withH2 := "## 议题\n- 一条"
	if got := notePreview(withH2); got != withH2 {
		t.Fatalf("二级标题应保留: %q", got)
	}
	// 行数超限：截断并补省略号。
	long := strings.Repeat("一行内容\n", 20)
	got := notePreview(long)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("超长应补省略号: %q", got)
	}
	if lines := strings.Count(got, "\n"); lines > notePreviewLines {
		t.Fatalf("行数 = %d，上限 %d", lines, notePreviewLines)
	}
	// 一整段没有换行：按字符硬截。
	huge := strings.Repeat("字", notePreviewRunes*2)
	if runes := []rune(notePreview(huge)); len(runes) > notePreviewRunes+1 {
		t.Fatalf("字符截断后长度 = %d", len(runes))
	}
}

// noteSink 收 handoff 投递，供「保存到我的笔记」验证。
type noteSink struct{ got []handoff.Payload }

func (s *noteSink) Receive(p handoff.Payload) error {
	s.got = append(s.got, p)
	return nil
}

func TestSaveNoteToMineSendsMarkdown(t *testing.T) {
	i18n := mustI18n(t)
	feature, _ := newTestChatFeature(t, i18n)
	sink := &noteSink{}
	handoff.Register("notes", sink)

	feature.note.viewOpen = true
	feature.saveNoteToMine(NoteMeta{Title: "周会", Body: "# 周会\n\n- 讨论\n"})

	if len(sink.got) != 1 {
		t.Fatalf("handoff 投递次数 = %d", len(sink.got))
	}
	payload := sink.got[0]
	if payload.Kind != "markdown" || payload.Title != "周会" {
		t.Fatalf("投递内容 = %+v", payload)
	}
	if !strings.Contains(payload.Text, "讨论") {
		t.Fatalf("正文没带上: %q", payload.Text)
	}
	// 弹窗里的保存不该顺手把它关掉（用户可能还想读）。
	if !feature.note.viewOpen {
		t.Fatal("保存后全文弹窗应保持打开")
	}
}
