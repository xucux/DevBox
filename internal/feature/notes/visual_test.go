//go:build visual

// 笔记预览的目检截图：标题层级、行内样式、表格、代码块、引用、列表的排布靠肉眼确认。
//
//	go test -tags visual -count=1 ./internal/feature/notes -run TestRender -v
package notes

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// sampleNote 覆盖渲染器要支持的每一类块与行内样式。
const sampleNote = `# 预览渲染验收

段落里有 **加粗**、*斜体*、~~删除线~~、行内代码 ` + "`ui.Memo`" + ` 和
[一个链接](https://vivaui.dev/zh/components/)。

## 列表

- 第一项
- 第二项
  - 嵌套项
1. 有序第一
2. 有序第二

> 引用块：这里应该有一条竖线，而不是一个字符。

## 代码块

` + "```go" + `
func main() {
	fmt.Println("hello", 42) // 注释
}
` + "```" + `

` + "```bash" + `
docker run --rm -it $HOME:/data
` + "```" + `

` + "```json" + `
{"name": "devbox", "port": 8080}
` + "```" + `

## 表格

| 名称 | 用途 | 默认 |
|---|---|---|
| mono | 黑白 | 是 |
| claude | 橙 | 否 |

---

最后一段。
`

// TestRenderNotesRename 重命名弹窗：入口可点、预填文件名、保存后磁盘文件真的改名。
func TestRenderNotesRename(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateWithTitle("旧名字", "# 旧名字\n\n正文\n"); err != nil {
		t.Fatal(err)
	}

	feature := New(Deps{Store: store, I18n: i18n})
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(940).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "notes", Width: 940, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	if err := session.ClickLabel("重命名"); err != nil {
		t.Fatalf("点不到重命名入口: %v", err)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !feature.renameOpen || feature.renameText != "旧名字" {
		t.Fatalf("重命名弹窗状态不对: open=%t text=%q", feature.renameOpen, feature.renameText)
	}
	if !session.HasText("重命名笔记") {
		t.Error("重命名弹窗没有渲染")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "notes-rename.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()

	feature.renameText = "新名字"
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("保存"); err != nil {
		t.Fatalf("点不到保存按钮: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if feature.renameOpen {
		t.Fatal("保存后弹窗应关闭")
	}
	if feature.active != "新名字.md" {
		t.Fatalf("重命名后 active = %q", feature.active)
	}
	if _, err := os.Stat(filepath.Join(root, "新名字.md")); err != nil {
		t.Fatalf("磁盘上找不到新文件名: %v", err)
	}
}

// TestRenderNotesPreview 把预览页渲染成截图。
func TestRenderNotesPreview(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateWithTitle("预览渲染验收", sampleNote); err != nil {
		t.Fatal(err)
	}

	feature := New(Deps{Store: store, I18n: i18n})
	feature.viewMode = viewPreview

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(940).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "notes", Width: 940, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// 预览控件的高度要等排版之后才知道：多推几帧让滚动区按真实高度排布。
	for i := 0; i < 3; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !session.HasText("预览渲染验收") {
		t.Error("预览里看不到标题")
	}
	// 代码块右上角的复制按钮是绝对定位的：点得到、且不触发框选，才算真的可用。
	if err := session.ClickLabel("复制代码"); err != nil {
		t.Fatalf("点不到复制按钮: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("代码已复制") {
		t.Error("点复制按钮后没有出现「代码已复制」")
	}

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "notes-preview.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("截图已写入 %s", path)
}

// TestRenderNotesSplitAndSidebar 目检分屏、全文搜索摘要与隐藏目录栏：
//
//	go test -tags visual -count=1 ./internal/feature/notes -run TestRenderNotesSplitAndSidebar -v
func TestRenderNotesSplitAndSidebar(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateWithTitle("部署手册", "# 部署\n\n轮询间隔要设成 500 毫秒。\n\n## 步骤\n\n- 启动\n- 验证\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateWithTitle("购物清单", "# 购物\n\n牛奶、鸡蛋\n"); err != nil {
		t.Fatal(err)
	}

	feature := New(Deps{Store: store, I18n: i18n})
	feature.viewMode = viewSplit

	theme := kit.Build(kit.ThemeMint, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(940).FillHeight().Children(func() { feature.View(c) }) },
		Theme: &theme,
	})
	cfg := ui.Configure(page, app.Config{Title: "notes", Width: 940, Height: 620})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	// 分屏：编辑与预览并存，mode 分段控件三项都在；预览渲染当前笔记正文。
	for _, label := range []string{"编辑", "分屏", "预览", "牛奶、鸡蛋"} {
		if !session.HasText(label) {
			t.Errorf("分屏模式下看不到 %q", label)
		}
	}

	// 打开部署手册再搜正文：标题不含关键词 → 命中行应出现摘要，
	// 且「购物清单」应从列表里过滤掉（行标签取首行标题「购物」）。
	if err := session.ClickLabel("部署"); err != nil {
		t.Fatalf("点不到部署手册行: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	feature.query = "轮询间隔"
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if session.HasText("购物") {
		t.Error("搜「轮询间隔」不应显示购物清单")
	}
	if !session.HasText("轮询间隔要设成 500 毫秒。") {
		t.Error("命中行没有摘要")
	}

	snapshot := func(name string) {
		dir := filepath.Join("..", "..", "..", "build")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		img, err := session.Image()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, img); err != nil {
			t.Fatal(err)
		}
		t.Logf("截图已写入 %s", path)
	}
	snapshot("notes-split.png")

	// 隐藏目录栏：列表消失，header 还在（IconOnly 按钮的文案不进画面，
	// 但标签可以点）；再用状态断言确认恢复。
	if err := session.ClickLabel("隐藏目录栏"); err != nil {
		t.Fatalf("点不到隐藏目录栏: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if !feature.listHidden {
		t.Fatal("点击后 listHidden 应为真")
	}
	if session.HasText("根目录") {
		t.Error("目录栏隐藏后列表不应出现")
	}
	snapshot("notes-sidebar-hidden.png")

	if err := session.ClickLabel("显示目录栏"); err != nil {
		t.Fatalf("点不到显示目录栏: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if feature.listHidden {
		t.Fatal("再点一次目录栏应恢复")
	}
	if !session.HasText("根目录") {
		t.Error("恢复后列表应回来")
	}
}
