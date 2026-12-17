package notes

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// replaceDraft 用一次可撤销的整篇替换模拟编辑。
func replaceDraft(t *testing.T, f *Feature, rel, content string) {
	t.Helper()
	s := f.sessions[rel]
	if s == nil {
		t.Fatalf("笔记 %s 没有会话", rel)
	}
	if s.draft() == content {
		return
	}
	mustNoErr(t, s.editor.ReplaceRanges([]text.Replacement{{
		Range: text.Range{Start: 0, End: s.editor.RuneCount()},
		Text:  content,
	}}))
}

func newNotesFeature(t *testing.T, files map[string]string) (*Feature, *Store, *core.Config, *int) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	mustNoErr(t, err)
	for rel, body := range files {
		mustNoErr(t, store.Write(rel, body))
	}
	i18n, err := kit.NewI18n(kit.LangZH)
	mustNoErr(t, err)
	cfg := core.Default()
	saved := 0
	f := New(Deps{Store: store, I18n: i18n, Cfg: cfg, SaveConfig: func() error {
		saved++
		return nil
	}})
	return f, store, cfg, &saved
}

// 默认关闭自动保存；自动保存开关写回配置并落盘。
func TestAutoSaveDefaultsOff(t *testing.T) {
	if core.Default().Notes.AutoSave {
		t.Fatal("默认配置不应开启自动保存")
	}
	f, _, cfg, saved := newNotesFeature(t, map[string]string{"a.md": "# A\n\n正文\n"})
	f.bootstrap()
	if f.autoSave {
		t.Fatal("bootstrap 后自动保存应为关闭")
	}
	f.autoSave = true
	f.persistAutoSave()
	if !cfg.Notes.AutoSave || *saved == 0 {
		t.Fatalf("打开自动保存应落配置: cfg=%v saved=%d", cfg.Notes.AutoSave, *saved)
	}
	n := *saved
	f.persistAutoSave()
	if *saved != n {
		t.Fatalf("无变化不应重复写配置，saved %d → %d", n, *saved)
	}
	f.autoSave = false
	f.persistAutoSave()
	if cfg.Notes.AutoSave || *saved == n {
		t.Fatal("关闭自动保存应写回配置")
	}
}

// 撤销/恢复只作用于当前选中的笔记；各篇保留独立的草稿与撤销栈。
func TestUndoRedoScopedPerNote(t *testing.T) {
	f, _, _, _ := newNotesFeature(t, map[string]string{
		"a.md": "# A\n\nbase\n",
		"b.md": "# B\n\nbase\n",
	})
	f.bootstrap()
	if f.active != "a.md" {
		t.Fatalf("应打开 a.md，得到 %q", f.active)
	}
	replaceDraft(t, f, "a.md", "# A\n\nedit-A\n")
	if !f.undo() {
		t.Fatal("a.md 应可撤销")
	}
	if got := f.draftText(); got != "# A\n\nbase\n" {
		t.Fatalf("撤销后应回到基线，得到 %q", got)
	}
	if !f.redo() {
		t.Fatal("a.md 应可恢复")
	}
	if got := f.draftText(); got != "# A\n\nedit-A\n" {
		t.Fatalf("恢复后应回到 edit-A，得到 %q", got)
	}

	// 切到 b.md（手动保存模式不落盘 a.md 的草稿，也不清掉它）。
	f.open("b.md")
	if f.active != "b.md" {
		t.Fatalf("应切到 b.md，得到 %q", f.active)
	}
	if got := f.sessions["a.md"].draft(); got != "# A\n\nedit-A\n" {
		t.Fatalf("切走后 a.md 草稿应保留，得到 %q", got)
	}
	replaceDraft(t, f, "b.md", "# B\n\nedit-B\n")
	if !f.undo() {
		t.Fatal("b.md 应可撤销")
	}
	if got := f.draftText(); got != "# B\n\nbase\n" {
		t.Fatalf("b.md 撤销应回到自己的基线，得到 %q", got)
	}
	// b.md 没有可恢复内容（replace→undo 后 redo 栈里有 edit-B，确认一次）；a.md 不受影响。
	if got := f.sessions["a.md"].draft(); got != "# A\n\nedit-A\n" {
		t.Fatalf("撤销 b.md 不应影响 a.md，得到 %q", got)
	}

	f.open("a.md")
	if got := f.draftText(); got != "# A\n\nedit-A\n" {
		t.Fatalf("切回 a.md 应保留草稿，得到 %q", got)
	}
	if !f.undo() {
		t.Fatal("切回后 a.md 的撤销栈应还在")
	}
	if got := f.draftText(); got != "# A\n\nbase\n" {
		t.Fatalf("a.md 撤销应回到 base，得到 %q", got)
	}
}

// 删除内容超过最近快照 40% 时，保存请求先弹告警；取消不落盘，确认才落盘并记快照。
func TestRequestSaveWarnsOnLargeDeletion(t *testing.T) {
	base := "# A\n\n" + strings.Repeat("a", 100)
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": base})
	f.bootstrap()
	if f.active != "a.md" {
		t.Fatalf("应打开 a.md，得到 %q", f.active)
	}
	if snaps := store.Snapshots("a.md"); len(snaps) != 1 || snaps[0].Content != base {
		t.Fatalf("打开时应把磁盘内容种子成快照: %+v", snaps)
	}

	short := "# A\n\n" + strings.Repeat("a", 20) // 删除约 80%
	replaceDraft(t, f, "a.md", short)
	f.requestSave()
	if !f.saveWarnOpen {
		t.Fatal("删除超过 40% 应弹保存告警")
	}
	if got, _, _ := store.Read("a.md"); got != base {
		t.Fatalf("告警未确认前不应落盘，得到 %q", got)
	}

	f.cancelSaveWarn()
	if f.saveWarnOpen {
		t.Fatal("取消后应关闭告警")
	}
	if got, _, _ := store.Read("a.md"); got != base {
		t.Fatalf("取消保存不应落盘，得到 %q", got)
	}
	if f.saveWarnPct < 70 || f.saveWarnPct > 90 {
		t.Fatalf("告警百分比异常: %d", f.saveWarnPct)
	}

	f.requestSave()
	if !f.saveWarnOpen {
		t.Fatal("再次保存仍应告警")
	}
	f.confirmSaveWarn()
	if f.saveWarnOpen {
		t.Fatal("确认后应关闭告警")
	}
	if got, _, _ := store.Read("a.md"); got != short {
		t.Fatalf("确认后应落盘，得到 %q", got)
	}
	snaps := store.Snapshots("a.md")
	if len(snaps) != 2 || snaps[0].Content != short || snaps[1].Content != base {
		t.Fatalf("保存成功应新增快照且保留旧版: %+v", snaps)
	}
}

// 小幅删除不告警，直接落盘。
func TestRequestSaveSmallDeletionNoWarn(t *testing.T) {
	base := strings.Repeat("a", 100)
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": base})
	f.bootstrap()
	draft := strings.Repeat("a", 70) // 删 30%
	replaceDraft(t, f, "a.md", draft)
	f.requestSave()
	if f.saveWarnOpen {
		t.Fatal("删除 30% 不应告警")
	}
	if got, _, _ := store.Read("a.md"); got != draft {
		t.Fatalf("应直接落盘，得到 %q", got)
	}
}

// 历史快照可还原：还原只改编辑器（不直接落盘），且还原本身可撤销。
func TestRestoreSnapshot(t *testing.T) {
	v1 := "# A\n\nv1\n"
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": v1})
	f.bootstrap()
	v2 := "# A\n\nv1\nv2\n"
	replaceDraft(t, f, "a.md", v2)
	f.requestSave()
	if f.saveWarnOpen {
		t.Fatal("追加内容不应告警")
	}
	if got, _, _ := store.Read("a.md"); got != v2 {
		t.Fatalf("保存 v2 失败: %q", got)
	}

	f.openHistory()
	if !f.historyOpen || len(f.snapshots) != 2 {
		t.Fatalf("历史弹窗应有 2 个快照: open=%v len=%d", f.historyOpen, len(f.snapshots))
	}
	oldest := f.snapshots[1]
	if oldest.Content != v1 {
		t.Fatalf("第二个快照应是 v1，得到 %q", oldest.Content)
	}
	f.restoreSnapshot(oldest)
	if f.historyOpen {
		t.Fatal("还原后应关闭弹窗")
	}
	if got := f.draftText(); got != v1 {
		t.Fatalf("还原应把内容放回编辑器，得到 %q", got)
	}
	if got, _, _ := store.Read("a.md"); got != v2 {
		t.Fatalf("还原不应直接改写磁盘，得到 %q", got)
	}
	if !f.undo() {
		t.Fatal("还原应是一次可撤销的编辑")
	}
	if got := f.draftText(); got != v2 {
		t.Fatalf("撤销还原应回到 v2，得到 %q", got)
	}
	f.redo()
	f.flush()
	if got, _, _ := store.Read("a.md"); got != v1 {
		t.Fatalf("确认保存后应写入还原内容，得到 %q", got)
	}
}

// openNotesSession 打开无头笔记页，返回会话与页面。
func openNotesSession(t *testing.T, f *Feature, width, height int) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{Theme: &theme, View: f.View})
	s, err := headless.Open(ui.Configure(page, app.Config{Title: "notes", Width: width, Height: height}),
		nil, headless.Options{Strict: true})
	mustNoErr(t, err)
	t.Cleanup(s.Close)
	mustNoErr(t, s.Frame())
	return s
}

// clickLabelNth 点第 n 个（从 0 起）命中可访问名的控件：解析 Tree 行的坐标后点击。
func clickLabelNth(t *testing.T, s *headless.Session, label string, nth int) {
	t.Helper()
	var lines []string
	for _, line := range s.Tree(label) {
		if strings.Contains(line, `label="`+label+`"`) {
			lines = append(lines, line)
		}
	}
	if len(lines) <= nth {
		t.Fatalf("找不到第 %d 个 %q，候选: %v\n全部: %v", nth, label, lines, s.Tree(""))
	}
	line := lines[nth]
	parse := func(key string) float32 {
		for _, token := range strings.Fields(line) {
			if strings.HasPrefix(token, key+"=") {
				v, err := strconv.ParseFloat(strings.TrimPrefix(token, key+"="), 32)
				if err == nil {
					return float32(v)
				}
			}
		}
		t.Fatalf("Tree 行缺少 %s: %q", key, line)
		return 0
	}
	x, y, w, h := parse("x"), parse("y"), parse("w"), parse("h")
	mustNoErr(t, s.Click(x+w/2, y+h/2))
	mustNoErr(t, s.Frame())
}

// 默认不自动保存：输入后等过防抖时间磁盘不变；点保存图标才落盘。
func TestUIManualSaveByDefault(t *testing.T) {
	base := "# A\n\nhello\n"
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": base})
	s := openNotesSession(t, f, 1080, 680)
	if f.active != "a.md" {
		t.Fatalf("bootstrap 应打开 a.md，得到 %q", f.active)
	}
	if f.autoSave {
		t.Fatal("默认不应开启自动保存")
	}

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.body")))
	mustNoErr(t, s.Type(" typed"))
	mustNoErr(t, s.Frame())
	if !strings.Contains(f.draftText(), "typed") {
		t.Fatalf("输入未进入编辑器草稿: %q", f.draftText())
	}
	// 等待远超自动保存防抖时间：关闭自动保存时不应写盘。
	mustNoErr(t, s.Wait(1200*time.Millisecond))
	mustNoErr(t, s.Frame())
	if got, _, _ := store.Read("a.md"); got != base {
		t.Fatalf("自动保存关闭时不应自动落盘，得到 %q", got)
	}
	if !f.cur().dirty() {
		t.Fatal("输入后应标记为未保存")
	}

	// 点保存图标落盘，并记一份快照。
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.save")))
	mustNoErr(t, s.Frame())
	draft := f.draftText()
	if got, _, _ := store.Read("a.md"); got != draft {
		t.Fatalf("点保存后应落盘: disk=%q draft=%q", got, draft)
	}
	if f.cur().dirty() {
		t.Fatal("保存后应不再是未保存状态")
	}
	snaps := store.Snapshots("a.md")
	if len(snaps) < 2 || snaps[0].Content != draft {
		t.Fatalf("保存后应新增快照: %+v", snaps)
	}
}

// 无头验证：撤销/恢复按钮与快捷键只作用于当前选中的笔记。
func TestUIUndoRedoScopedToActiveNote(t *testing.T) {
	f, _, _, _ := newNotesFeature(t, map[string]string{
		"a.md": "# Alpha\n\nAAA\n",
		"b.md": "# Beta\n\nBBB\n",
	})
	s := openNotesSession(t, f, 1080, 680)
	if f.active != "a.md" {
		t.Fatalf("应打开 a.md，得到 %q", f.active)
	}
	baseA := f.draftText()
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.body")))
	mustNoErr(t, s.Type("X"))
	mustNoErr(t, s.Frame())
	if !strings.Contains(f.draftText(), "X") {
		t.Fatalf("A 输入未生效: %q", f.draftText())
	}

	// Ctrl/⌘+Z 撤销 A 的输入（编辑器聚焦时的控件快捷键）。
	handled, err := s.Driver().ShortcutChord(ui.Primary, 'z')
	mustNoErr(t, err)
	if !handled {
		t.Fatal("编辑器聚焦时撤销快捷键应被处理")
	}
	mustNoErr(t, s.Frame())
	if f.draftText() != baseA {
		t.Fatalf("撤销后 A 应回到基线: %q", f.draftText())
	}

	// 工具条「恢复」按钮。
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.redo")))
	mustNoErr(t, s.Frame())
	if got := f.draftText(); !strings.Contains(got, "X") {
		t.Fatalf("恢复后 A 应包含 X: %q", got)
	}
	withX := f.draftText()

	// 切到 B 并输入，撤销 B 不应影响 A 的草稿与撤销栈。
	mustNoErr(t, s.ClickLabel("Beta"))
	mustNoErr(t, s.Frame())
	if f.active != "b.md" {
		t.Fatalf("应切到 b.md，得到 %q", f.active)
	}
	baseB := f.draftText()
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.body")))
	mustNoErr(t, s.Type("Y"))
	mustNoErr(t, s.Frame())
	if !strings.Contains(f.draftText(), "Y") {
		t.Fatalf("B 输入未生效: %q", f.draftText())
	}
	if _, err := s.Driver().ShortcutChord(ui.Primary, 'z'); err != nil {
		t.Fatal(err)
	}
	mustNoErr(t, s.Frame())
	if f.draftText() != baseB {
		t.Fatalf("撤销后 B 应回到基线: %q", f.draftText())
	}
	if got := f.sessions["a.md"].draft(); got != withX {
		t.Fatalf("撤销 B 不应改动 A 的草稿: %q", got)
	}
	if !f.sessions["a.md"].editor.CanUndo() {
		t.Fatal("撤销 B 不应消费 A 的撤销栈")
	}

	// 切回 A：草稿仍在，继续撤销回到基线。
	mustNoErr(t, s.ClickLabel("Alpha"))
	mustNoErr(t, s.Frame())
	if f.active != "a.md" || f.draftText() != withX {
		t.Fatalf("切回 A 应保留草稿: active=%q draft=%q", f.active, f.draftText())
	}
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.undo")))
	mustNoErr(t, s.Frame())
	if f.draftText() != baseA {
		t.Fatalf("A 自己的撤销栈应还在: %q", f.draftText())
	}
}

// 无头验证：删除超过 40% 点保存图标弹警告，取消不落盘；再次保存并确认后落盘。
func TestUISaveWarnDialog(t *testing.T) {
	base := "# A\n\n" + strings.Repeat("a", 100)
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": base})
	s := openNotesSession(t, f, 1080, 680)
	short := "# A\n\n" + strings.Repeat("a", 20)
	replaceDraft(t, f, "a.md", short)
	mustNoErr(t, s.Frame())

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.save")))
	mustNoErr(t, s.Frame())
	if !f.saveWarnOpen {
		t.Fatal("删除超阈值时点保存图标应弹警告")
	}
	if !s.HasText(f.deps.I18n.T("notes.saveWarnTitle")) {
		t.Fatal("警告弹窗未渲染")
	}
	if got, _, _ := store.Read("a.md"); got != base {
		t.Fatalf("警告期间不应落盘: %q", got)
	}

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("common.cancel")))
	mustNoErr(t, s.Frame())
	if f.saveWarnOpen {
		t.Fatal("取消应关闭警告")
	}
	if got, _, _ := store.Read("a.md"); got != base {
		t.Fatalf("取消后不应落盘: %q", got)
	}

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.save")))
	mustNoErr(t, s.Frame())
	if !f.saveWarnOpen {
		t.Fatal("再次保存应再次弹警告")
	}
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.saveWarnConfirm")))
	mustNoErr(t, s.Frame())
	if f.saveWarnOpen {
		t.Fatal("确认后应关闭警告")
	}
	if got, _, _ := store.Read("a.md"); got != short {
		t.Fatalf("确认后应落盘: %q", got)
	}
}

// 无头验证：打开历史快照弹窗，点较早快照的「还原」把旧内容放回编辑器。
func TestUIHistoryRestore(t *testing.T) {
	v1 := "# A\n\nv1\n"
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": v1})
	s := openNotesSession(t, f, 1080, 680)
	v2 := "# A\n\nv1\nv2\n"
	replaceDraft(t, f, "a.md", v2)
	f.requestSave()
	if f.saveWarnOpen {
		t.Fatal("追加保存不应告警")
	}
	mustNoErr(t, s.Frame())

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.history")))
	mustNoErr(t, s.Frame())
	if !f.historyOpen || len(f.snapshots) != 2 {
		t.Fatalf("历史弹窗应列出 2 个快照: open=%v len=%d", f.historyOpen, len(f.snapshots))
	}
	if !s.HasText(f.deps.I18n.T("notes.historyTitle")) {
		t.Fatal("历史弹窗未渲染")
	}
	// 快照按时间倒序：第 0 行是 v2，第 1 行是 v1（更靠下）。
	clickLabelNth(t, s, f.deps.I18n.T("notes.restore"), 1)
	if f.historyOpen {
		t.Fatal("还原后历史弹窗应关闭")
	}
	if got := f.draftText(); got != v1 {
		t.Fatalf("应还原到 v1 并放回编辑器，得到 %q", got)
	}
	if got, _, _ := store.Read("a.md"); got != v2 {
		t.Fatalf("还原后未保存前磁盘应仍为 v2，得到 %q", got)
	}
}

// 打开自动保存后停手会自动落盘；再关掉后输入不再自动写盘。
func TestUIAutoSaveSavesAfterDebounce(t *testing.T) {
	f, store, cfg, _ := newNotesFeature(t, map[string]string{"a.md": "# A\n\nhello\n"})
	s := openNotesSession(t, f, 1080, 680)
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.autoSave")))
	mustNoErr(t, s.Frame())
	if !f.autoSave || !cfg.Notes.AutoSave {
		t.Fatal("点击开关应开启自动保存")
	}

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.body")))
	mustNoErr(t, s.Type("Z"))
	mustNoErr(t, s.Frame())
	want := f.draftText()
	if !strings.Contains(want, "Z") {
		t.Fatalf("输入未生效: %q", want)
	}
	mustNoErr(t, s.Wait(1200*time.Millisecond))
	mustNoErr(t, s.Frame())
	if got, _, _ := store.Read("a.md"); got != want {
		t.Fatalf("自动保存开启后应落盘: got=%q want=%q", got, want)
	}

	// 关闭自动保存后再输入，等待同样时间不应再写盘。
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.autoSave")))
	mustNoErr(t, s.Frame())
	if f.autoSave || cfg.Notes.AutoSave {
		t.Fatal("再点开关应关闭自动保存")
	}
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.body")))
	mustNoErr(t, s.Type("W"))
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Wait(1200*time.Millisecond))
	mustNoErr(t, s.Frame())
	if got, _, _ := store.Read("a.md"); got != want {
		t.Fatalf("关闭自动保存后不应自动写盘: got=%q want=%q", got, want)
	}
	if !strings.Contains(f.draftText(), "W") || !f.cur().dirty() {
		t.Fatalf("关闭后输入应保留为未保存草稿: %q dirty=%v", f.draftText(), f.cur().dirty())
	}
}

// 无头验证：工具条自动保存开关可切换并写回配置。
func TestUIAutoSaveSwitchPersists(t *testing.T) {
	f, _, cfg, saved := newNotesFeature(t, map[string]string{"a.md": "# A\n\nbody\n"})
	s := openNotesSession(t, f, 1080, 680)
	if cfg.Notes.AutoSave || f.autoSave {
		t.Fatal("进入页面时自动保存应默认关闭")
	}
	before := *saved
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.autoSave")))
	mustNoErr(t, s.Frame())
	if !f.autoSave || !cfg.Notes.AutoSave {
		t.Fatalf("点击开关应开启并写配置: f=%v cfg=%v", f.autoSave, cfg.Notes.AutoSave)
	}
	if *saved <= before {
		t.Fatalf("切换自动保存应调用 SaveConfig: %d → %d", before, *saved)
	}
}

// 确保根目录下的 .history 隐藏快照目录不会出现在读盘/扫描结果里。
func TestHistoryDirHidden(t *testing.T) {
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": "# A\n"})
	f.bootstrap()
	root := store.Root()
	if _, err := os.Stat(filepath.Join(root, ".history", "a.md")); err != nil {
		t.Fatalf("打开笔记后应生成种子快照目录: %v", err)
	}
	f.reload()
	if len(f.notes) != 1 || f.notes[0].Rel != "a.md" {
		t.Fatalf("快照目录不应被当作笔记: %+v", f.notes)
	}
	if groups := store.Groups(); len(groups) != 0 {
		t.Fatalf("快照目录不应被当作分组: %v", groups)
	}
}
