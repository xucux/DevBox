package notes

import (
	"fmt"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
)

// longNote 生成一篇远超一屏的 Markdown：标题、正文、列表、引用、代码块、分隔线都有。
func longNote() string {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "## 第 %d 节\n\n", i+1)
		fmt.Fprintf(&b, "这是第 %d 段的正文，用来撑高文档并验证缩略导航的滚动定位。\n\n", i+1)
		if i%10 == 3 {
			b.WriteString("```go\nfunc demo() {\n\tprintln(\"code block\")\n}\n```\n\n")
			b.WriteString("> 引用一段话\n\n---\n\n")
		}
		if i%10 == 7 {
			b.WriteString("- 列表项一\n- 列表项二\n\n")
		}
	}
	return b.String()
}

func mustHitMinimap(t *testing.T, s *headless.Session, label string) gfx.Rect {
	t.Helper()
	hit, ok := s.Hit(label)
	if !ok {
		t.Fatalf("找不到缩略导航 %q", label)
	}
	return hit.Bounds
}

// 缩略导航：编辑模式下点击/拖动缩略图会滚动编辑器。
func TestMinimapNavigatesEditor(t *testing.T) {
	f, _, _, _ := newNotesFeature(t, map[string]string{"long.md": longNote()})
	s := openNotesSession(t, f, 1080, 680)
	// 新编辑器光标默认在文末：先移到开头，让初始滚动为 0。
	f.cur().editor.MoveTo(0, false)
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Frame())

	label := f.deps.I18n.T("notes.minimap")
	b := mustHitMinimap(t, s, label)
	// 右上角：面板右缘靠近内容区右缘，上缘低于顶栏。
	if b.Width != minimapWidth || b.Height != minimapHeight {
		t.Fatalf("缩略导航尺寸 = %.0fx%.0f，期望 %dx%d", b.Width, b.Height, minimapWidth, minimapHeight)
	}
	if b.Y < 56 || b.X+b.Width < 600 {
		t.Fatalf("缩略导航不在内容区右上角: %+v", b)
	}

	layout := f.cur().field.GetArea()
	if layout == nil || !layout.Painted {
		t.Fatal("编辑器尚未排版")
	}
	content := float32(len(layout.Rows)) * layout.LineHeight
	if content <= layout.Content.Height*2 {
		t.Fatalf("长文应可滚动: content=%.0f viewport=%.0f", content, layout.Content.Height)
	}
	if layout.Scroll != 0 {
		t.Fatalf("初始滚动应为 0，得到 %.1f", layout.Scroll)
	}

	// 点缩略导航约 80% 处：视口跳到文档下半段。
	mustNoErr(t, s.Click(b.X+b.Width/2, b.Y+b.Height*0.8))
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Frame())
	if layout.Scroll <= content*0.4 {
		t.Fatalf("点击缩略导航后编辑器滚动 = %.1f，内容高 %.1f，应到下半段", layout.Scroll, content)
	}

	// 按住视口框往上拖：滚动变小。
	m := f.minimap
	viewY := m.inner.Y + (m.offset+m.viewport/2)/m.content*m.inner.Height
	mustNoErr(t, s.Press(b.X+b.Width/2, viewY))
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Move(b.X+b.Width/2, b.Y+b.Height*0.15))
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Release(b.X+b.Width/2, b.Y+b.Height*0.15))
	mustNoErr(t, s.Frame())
	if layout.Scroll >= content*0.3 {
		t.Fatalf("拖动缩略导航后应回到文档上部，滚动 = %.1f", layout.Scroll)
	}
	if f.minimap.dragging {
		t.Fatal("松手后应结束拖拽状态")
	}
	// 点过缩略导航后键盘焦点应还给编辑器，继续输入不会丢。
	before := f.draftText()
	mustNoErr(t, s.Type("Z"))
	mustNoErr(t, s.Frame())
	if got := f.draftText(); got == before || !strings.Contains(got, "Z") {
		t.Fatal("点击缩略导航后应仍能在编辑器里输入")
	}
}

// 缩略导航：预览模式下点击缩略图会滚动预览区。
func TestMinimapNavigatesPreview(t *testing.T) {
	f, _, _, _ := newNotesFeature(t, map[string]string{"long.md": longNote()})
	s := openNotesSession(t, f, 1080, 680)
	mustNoErr(t, s.ClickLabel(f.deps.I18n.T("notes.modePreview")))
	// 预览文档高度要排版之后才稳定：多画两帧让缩略导航拿到真实指标。
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Frame())

	if f.previewContent <= f.previewViewport*2 {
		t.Fatalf("预览长文应可滚动: content=%.0f viewport=%.0f", f.previewContent, f.previewViewport)
	}
	if f.previewOffset != 0 {
		t.Fatalf("初始预览滚动应为 0，得到 %.1f", f.previewOffset)
	}
	b := mustHitMinimap(t, s, f.deps.I18n.T("notes.minimap"))

	mustNoErr(t, s.Click(b.X+b.Width/2, b.Y+b.Height*0.9))
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Frame())
	if f.previewOffset <= f.previewContent*0.5 {
		t.Fatalf("点击缩略导航后预览滚动 = %.1f，内容高 %.1f，应到下半段", f.previewOffset, f.previewContent)
	}

	// 在缩略图上方滚轮：预览区同样滚动。
	before := f.previewOffset
	mustNoErr(t, s.Scroll(gfx.ScrollEvent{X: b.X + b.Width/2, Y: b.Y + b.Height/2, DeltaY: -200}))
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Frame())
	if f.previewOffset >= before {
		t.Fatalf("滚轮向上应减小预览滚动: %.1f → %.1f", before, f.previewOffset)
	}
}

// 空笔记或内容过短时不显示缩略导航（短内容也不应报错）。
func TestMinimapHiddenWhenEmpty(t *testing.T) {
	f, _, _, _ := newNotesFeature(t, map[string]string{"empty.md": ""})
	s := openNotesSession(t, f, 1080, 680)
	if _, ok := s.Hit(f.deps.I18n.T("notes.minimap")); ok {
		t.Fatal("空笔记不应显示缩略导航")
	}

	// 给空笔记填内容后出现；再清空后消失。
	replaceDraft(t, f, "empty.md", "# 标题\n\n正文\n")
	mustNoErr(t, s.Frame())
	mustNoErr(t, s.Frame())
	if _, ok := s.Hit(f.deps.I18n.T("notes.minimap")); !ok {
		t.Fatal("有内容后应显示缩略导航")
	}
	replaceDraft(t, f, "empty.md", "  \n\t\n")
	mustNoErr(t, s.Frame())
	if _, ok := s.Hit(f.deps.I18n.T("notes.minimap")); ok {
		t.Fatal("清空内容后应隐藏缩略导航")
	}
}

// 缩略行分类与列宽换算：标题/代码/引用/列表/分隔线能区分，CJK 记两列。
func TestMiniSourceLinesClassify(t *testing.T) {
	f := New(Deps{})
	src := "# 一级标题\n\n## 二级标题\n\n正文 **加粗**\n> 引用\n- 列表项\n12. 有序项\n\n```go\nfunc main() {}\n```\n\n---\n"
	lines := f.miniSourceLines(src)
	kinds := map[string]int{}
	for _, ln := range lines {
		kinds[strings.TrimSpace(src[ln.start:ln.end])] = ln.kind
	}
	if kinds["# 一级标题"] != miniHeadingStrong || kinds["## 二级标题"] != miniHeadingStrong {
		t.Fatalf("一二级标题分类不对: %+v", kinds)
	}
	if kinds["正文 **加粗**"] != miniNormal {
		t.Fatalf("正文分类不对: %+v", kinds)
	}
	if kinds["> 引用"] != miniQuote || kinds["- 列表项"] != miniList || kinds["12. 有序项"] != miniList {
		t.Fatalf("引用/列表分类不对: %+v", kinds)
	}
	if kinds["func main() {}"] != miniCode || kinds["```go"] != miniFence {
		t.Fatalf("代码块分类不对: %+v", kinds)
	}
	if kinds["---"] != miniRule {
		t.Fatalf("分隔线分类不对: %+v", kinds)
	}
	if displayCols("ab中\t") != 2+2+4 {
		t.Fatalf("列宽换算不对: %d", displayCols("ab中\t"))
	}
	// 相同文本二次取用命中缓存。
	again := f.miniSourceLines(src)
	if len(again) != len(lines) {
		t.Fatalf("缓存行数不一致: %d vs %d", len(again), len(lines))
	}
}
