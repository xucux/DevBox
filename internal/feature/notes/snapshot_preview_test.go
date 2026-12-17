package notes

import (
	"testing"
)

// 按行对比：相等行两侧对齐，修改行左右配对，纯新增/删除行缺侧标 missing。
func TestDiffTexts(t *testing.T) {
	d := diffTexts("a\nb\nc\nd", "a\nb2\nc\ne\nf")
	if d.Added != 3 || d.Removed != 2 {
		t.Fatalf("增删统计不对: added=%d removed=%d", d.Added, d.Removed)
	}
	if len(d.Rows) != 5 {
		t.Fatalf("应对齐为 5 行，得到 %d: %+v", len(d.Rows), d.Rows)
	}
	if d.Rows[0].Left.State != cellSame || d.Rows[0].Right.State != cellSame {
		t.Fatalf("第 1 行应相等: %+v", d.Rows[0])
	}
	// 第 2 行：b → b2 修改配对。
	if r := d.Rows[1]; r.Left.State != cellRemoved || r.Left.Text != "b" ||
		r.Right.State != cellAdded || r.Right.Text != "b2" ||
		r.Left.No != 2 || r.Right.No != 2 {
		t.Fatalf("第 2 行应是修改配对: %+v", r)
	}
	if r := d.Rows[2]; r.Left.State != cellSame || r.Left.Text != "c" || r.Right.Text != "c" {
		t.Fatalf("第 3 行应相等: %+v", r)
	}
	// 第 4 行：d → e 修改配对。
	if r := d.Rows[3]; r.Left.State != cellRemoved || r.Right.State != cellAdded ||
		r.Left.No != 4 || r.Right.No != 4 {
		t.Fatalf("第 4 行应是修改配对: %+v", r)
	}
	// 第 5 行：右侧新增 f，左侧缺失。
	if r := d.Rows[4]; r.Left.State != cellMissing || r.Left.No != 0 ||
		r.Right.State != cellAdded || r.Right.No != 5 || r.Right.Text != "f" {
		t.Fatalf("第 5 行应是右侧新增: %+v", r)
	}
}

func TestDiffTextsEdges(t *testing.T) {
	// 换行风格与末尾单个换行不产生差异。
	if d := diffTexts("x\r\ny\r\n", "x\ny"); d.Added != 0 || d.Removed != 0 || len(d.Rows) != 2 {
		t.Fatalf("换行差异不应算修改: %+v", d)
	}
	// 两边都空：没有行。
	if d := diffTexts("", "\n"); len(d.Rows) != 0 || d.Added != 0 || d.Removed != 0 {
		t.Fatalf("空文本不应有行: %+v", d)
	}
	// 空快照 → 当前全是新增。
	d := diffTexts("", "n1\nn2")
	if d.Added != 2 || d.Removed != 0 || len(d.Rows) != 2 {
		t.Fatalf("空→新增统计不对: %+v", d)
	}
	for i, r := range d.Rows {
		if r.Left.State != cellMissing || r.Left.No != 0 ||
			r.Right.State != cellAdded || r.Right.No != i+1 {
			t.Fatalf("第 %d 行应是右侧新增: %+v", i+1, r)
		}
	}
	// 清空 → 全是删除。
	d = diffTexts("old\n", "")
	if d.Removed != 1 || d.Added != 0 || len(d.Rows) != 1 ||
		d.Rows[0].Left.State != cellRemoved || d.Rows[0].Right.State != cellMissing {
		t.Fatalf("清空应是左侧删除: %+v", d)
	}
	// 超过 DP 预算时退化为按行对齐，仍能给出结果。
	bigOld := make([]string, 0, 1100)
	bigNew := make([]string, 0, 1100)
	for i := 0; i < 1100; i++ {
		bigOld = append(bigOld, "old")
		bigNew = append(bigNew, "new")
	}
	if d := diffTexts(joinLines(bigOld), joinLines(bigNew)); d.Removed != 1100 || d.Added != 1100 {
		t.Fatalf("大文本退化对齐统计不对: added=%d removed=%d", d.Added, d.Removed)
	}
}

func joinLines(lines []string) string {
	out := ""
	for _, line := range lines {
		out += line + "\n"
	}
	return out
}

// 无头验证：历史快照列表点「预览」打开左右对比弹窗，显示快照与当前内容；
// 点「应用」把快照放回编辑器（可撤销），不直接落盘。
func TestUISnapshotPreviewApply(t *testing.T) {
	v1 := "# A\n\nold-only-line\n"
	f, store, _, _ := newNotesFeature(t, map[string]string{"a.md": v1})
	s := openNotesSession(t, f, 1080, 680)
	v2 := "# A\n\nnew-only-line\n"
	replaceDraft(t, f, "a.md", v2)
	f.requestSave()
	if f.saveWarnOpen {
		t.Fatal("小幅改写不应触发保存告警")
	}
	mustNoErr(t, s.Frame())

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.history")))
	mustNoErr(t, s.Frame())
	if !f.historyOpen || len(f.snapshots) != 2 {
		t.Fatalf("历史弹窗应列出 2 个快照: open=%v len=%d", f.historyOpen, len(f.snapshots))
	}
	// 第 0 行是 v2，第 1 行是 v1 → 预览较早快照。
	clickLabelNth(t, s, f.deps.I18n.T("notes.previewSnapshot"), 1)
	mustNoErr(t, s.Frame())
	if !f.snapPreview || f.historyOpen {
		t.Fatalf("应关闭列表并打开预览弹窗: preview=%v history=%v", f.snapPreview, f.historyOpen)
	}
	if !s.HasText(f.deps.I18n.T("notes.snapshotPreviewTitle")) {
		t.Fatal("预览弹窗未渲染")
	}
	if !s.HasText("old-only-line") || !s.HasText("new-only-line") {
		t.Fatalf("预览应同时展示快照与当前内容，实际绘制文本: %q", s.Texts())
	}
	if f.snapAdded != 1 || f.snapRemoved != 1 {
		t.Fatalf("差异统计应为 1 增 1 删: added=%d removed=%d", f.snapAdded, f.snapRemoved)
	}
	if got := f.draftText(); got != v2 {
		t.Fatalf("预览不应改动草稿，得到 %q", got)
	}

	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.apply")))
	mustNoErr(t, s.Frame())
	if f.snapPreview {
		t.Fatal("应用后应关闭预览弹窗")
	}
	if got := f.draftText(); got != v1 {
		t.Fatalf("应用后草稿应为快照内容，得到 %q", got)
	}
	if got, _, _ := store.Read("a.md"); got != v2 {
		t.Fatalf("应用不应直接改写磁盘，得到 %q", got)
	}
	if !f.undo() {
		t.Fatal("应用应是一次可撤销的编辑")
	}
	if got := f.draftText(); got != v2 {
		t.Fatalf("撤销应用应回到当前内容，得到 %q", got)
	}
}

// 小窗（707×519）下预览弹窗被框架收窄并仍可看到两侧文本、点到「应用」。
func TestUISnapshotPreviewCompact(t *testing.T) {
	v1 := "# A\n\nold-only-line\n"
	f, _, _, _ := newNotesFeature(t, map[string]string{"a.md": v1})
	s := openNotesSession(t, f, 707, 519)
	replaceDraft(t, f, "a.md", "# A\n\nnew-only-line\n")
	f.requestSave()
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.history")))
	mustNoErr(t, s.Frame())
	// 第 0 行是 v2，第 1 行是 v1。
	clickLabelNth(t, s, f.deps.I18n.T("notes.previewSnapshot"), 1)
	mustNoErr(t, s.Frame())
	if !f.snapPreview || !s.HasText("old-only-line") || !s.HasText("new-only-line") {
		t.Fatalf("小窗预览应展示两侧文本: preview=%v texts=%q", f.snapPreview, s.Texts())
	}
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.apply")))
	mustNoErr(t, s.Frame())
	if f.snapPreview || f.draftText() != v1 {
		t.Fatalf("小窗下应用应生效: preview=%v draft=%q", f.snapPreview, f.draftText())
	}
}

// 内容一致时预览弹窗不标红/标绿任何行，统计为 0 增 0 删。
func TestUISnapshotPreviewIdentical(t *testing.T) {
	body := "# A\n\nsame\n"
	f, _, _, _ := newNotesFeature(t, map[string]string{"a.md": body})
	s := openNotesSession(t, f, 1080, 680)
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.history")))
	mustNoErr(t, s.Frame())
	clickLabelNth(t, s, f.deps.I18n.T("notes.previewSnapshot"), 0)
	mustNoErr(t, s.Frame())
	if !f.snapPreview || f.snapAdded != 0 || f.snapRemoved != 0 {
		t.Fatalf("相同内容不应有增删: preview=%v added=%d removed=%d", f.snapPreview, f.snapAdded, f.snapRemoved)
	}
	if len(f.snapRows) == 0 {
		t.Fatal("相同内容也应展示对齐的文本")
	}
	for i, r := range f.snapRows {
		if r.Left.State != cellSame || r.Right.State != cellSame {
			t.Fatalf("第 %d 行不应高亮: %+v", i+1, r)
		}
	}
	if !s.HasText("same") {
		t.Fatalf("应绘制一致的内容: %q", s.Texts())
	}
}
