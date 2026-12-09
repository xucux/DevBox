//go:build visual

// 剪贴板页的目检截图：列表行高、徽标、缩略图、动作按钮的排布都靠肉眼确认。
//
//	go test -tags visual -count=1 ./internal/feature/clipboard -run TestRender -v
package clipboard

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core/handoff"
	corestore "github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/feature/tools"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/caps"
	"github.com/xucux/devbox/internal/shell"
)

// fakeReceiver 是给「带入」菜单用的占位接收方。
type fakeReceiver struct{}

func (fakeReceiver) Receive(handoff.Payload) error { return nil }

// samplePNG 生成一张带渐变和边框的小图，作为图片条目的缩略图来源。
func samplePNG(t *testing.T, path string) (int, int) {
	t.Helper()
	const w, h = 240, 150
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < 3 || y < 3 || x >= w-3 || y >= h-3 {
				img.Set(x, y, color.RGBA{R: 40, G: 60, B: 90, A: 255})
				continue
			}
			img.Set(x, y, color.RGBA{
				R: uint8(x * 255 / w),
				G: uint8(y * 255 / h),
				B: 140,
				A: 255,
			})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建示例图片失败: %v", err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatalf("编码示例图片失败: %v", err)
	}
	return w, h
}

func TestRenderClipboardPage(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	handoff.RegisterNamed("tools", fakeReceiver{}, "tools.base64")

	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "data.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()
	s, err := Open(db, 2000)
	if err != nil {
		t.Fatalf("打开历史失败: %v", err)
	}

	cacheDir := filepath.Join(root, "cache")
	imgDir := filepath.Join(cacheDir, "clipboard")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(imgDir, "sample.png")
	w, h := samplePNG(t, imgPath)
	imgBytes, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatal(err)
	}

	samples := []Item{
		{
			Kind: KindImage, Preview: "PNG 240×150", Hash: hashBytes(imgBytes),
			Size: len(imgBytes), Path: imgPath, Width: w, Height: h, Source: "SnippingTool.exe",
		},
		{
			Kind: KindURL, Text: "https://vivaui.dev/zh/components/", Preview: "https://vivaui.dev/zh/components/",
			Hash: hashBytes([]byte("url-1")), Size: 36, Pinned: true, Source: "chrome.exe",
		},
		{
			Kind:    KindJSON,
			Text:    `{"model":"deepseek-chat","stream":true,"temperature":0.7}`,
			Preview: `{"model":"deepseek-chat","stream":true,"temperature":0.7}`,
			Hash:    hashBytes([]byte("json-1")), Size: 55, Source: "Code.exe",
		},
		{
			Kind: KindPath, Text: `D:\ProjectGoLang\DevBox\plan\2026-12-06-P2剪贴板历史.md`,
			Preview: `D:\ProjectGoLang\DevBox\plan\2026-12-06-P2剪贴板历史.md`,
			Hash:    hashBytes([]byte("path-1")), Size: 62, Source: "explorer.exe",
		},
		{
			Kind:    KindText,
			Text:    "周三前把剪贴板的保留条数定下来，顺便确认数据库放 data.db 还是单独文件。\n第二行用于验证预览会压成一行。",
			Preview: "周三前把剪贴板的保留条数定下来，顺便确认数据库放 data.db 还是单独文件。 第二行用于验证预览会压成一行。",
			Hash:    hashBytes([]byte("text-1")), Size: 120, Source: "notepad.exe",
		},
		{
			Kind: KindFile, Preview: "报价单.xlsx、合同.pdf",
			Hash:  hashStrings([]string{`C:\a\报价单.xlsx`, `C:\a\合同.pdf`}),
			Files: []string{`C:\a\报价单.xlsx`, `C:\a\合同.pdf`}, Size: 30, Source: "explorer.exe",
		},
		{
			Kind: KindText, Text: "长文本截断示例", Preview: "长文本截断示例（已截断）",
			Hash: hashBytes([]byte("long-1")), Size: 2 * 1024 * 1024, Truncated: true, Source: "chrome.exe",
		},
	}
	// 按「最旧 → 最新」收录，列表展示时最新的在上面。
	for idx := len(samples) - 1; idx >= 0; idx-- {
		if _, _, err := s.Upsert(samples[idx]); err != nil {
			t.Fatalf("收录示例条目失败: %v", err)
		}
	}

	feature := New(Deps{
		Store:        s,
		I18n:         i18n,
		CacheDir:     cacheDir,
		MaxTextBytes: 1024 * 1024,
	})

	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Column(c).Width(940).FillHeight().Children(func() { feature.View(c) })
	}})
	cfg := ui.Configure(page, app.Config{Title: "clipboard", Width: 940, Height: 560})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shot(t, session, filepath.Join(dir, "clipboard.png"))

	// 打开「带入」弹窗再截一张：菜单项来自 handoff 注册表。
	if err := session.ClickLabel("带入"); err != nil {
		t.Logf("没点到「带入」按钮: %v", err)
		return
	}
	if err := session.Wait(400 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	shot(t, session, filepath.Join(dir, "clipboard-insert.png"))
}

// previewSession 用一条条目起一个无头会话：预览截图每次只放一条，
// 保证「预览」按钮在整页唯一（按标签点得到确定的那一行）。
func previewSession(t *testing.T, it Item) (*headless.Session, string) {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "data.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := Open(db, 2000)
	if err != nil {
		t.Fatalf("打开历史失败: %v", err)
	}
	if _, _, err := s.Upsert(it); err != nil {
		t.Fatalf("收录示例条目失败: %v", err)
	}

	feature := New(Deps{
		Store:        s,
		I18n:         i18n,
		CacheDir:     filepath.Join(root, "cache"),
		MaxTextBytes: 1024 * 1024,
	})
	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Column(c).Width(940).FillHeight().Children(func() { feature.View(c) })
	}})
	cfg := ui.Configure(page, app.Config{Title: "clipboard", Width: 940, Height: 560})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return session, dir
}

// TestRenderClipboardTextPreview 文本预览：多行长文本要看得到全文、能折行。
func TestRenderClipboardTextPreview(t *testing.T) {
	const text = `package main

import (
	"fmt"
	"strings"
)

// 长行要能折行：下面这行故意写得比弹窗宽，验证 Wrap 而不是横向滚动。
func main() {
	items := []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta"}
	fmt.Println(strings.Join(items, ", "))
}
`
	session, dir := previewSession(t, Item{
		Kind: KindText, Text: text, Preview: previewText(text),
		Hash: hashBytes([]byte(text)), Size: len(text), Source: "Code.exe",
	})
	if err := session.ClickLabel("预览"); err != nil {
		t.Fatalf("没点到「预览」按钮: %v", err)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !session.HasText("package main") {
		t.Error("预览弹窗里看不到正文")
	}
	shot(t, session, filepath.Join(dir, "clipboard-preview-text.png"))
}

// TestRenderClipboardImagePreview 图片预览：整幅图 + 缩放/适应/实际大小工具条。
func TestRenderClipboardImagePreview(t *testing.T) {
	imgPath := filepath.Join(t.TempDir(), "shot.png")
	w, h := samplePNG(t, imgPath)
	imgBytes, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	session, dir := previewSession(t, Item{
		Kind: KindImage, Preview: "PNG 240×150", Hash: hashBytes(imgBytes),
		Size: len(imgBytes), Path: imgPath, Width: w, Height: h, Source: "SnippingTool.exe",
	})
	if err := session.ClickLabel("预览"); err != nil {
		t.Fatalf("没点到「预览」按钮: %v", err)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	shot(t, session, filepath.Join(dir, "clipboard-preview-image.png"))
}

// shot 把当前帧写成 PNG。
func shot(t *testing.T, session *headless.Session, path string) {
	t.Helper()
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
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

// TestRenderClipboardFlow 走一遍真实联动：剪贴板页点「带入」→ 选 Base64 →
// 外壳切到工具箱页且输入已填充。截图用于确认切页与填充都真的发生了。
func TestRenderClipboardFlow(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	db, err := corestore.Open(filepath.Join(root, "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := Open(db, 2000)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		"hello base64",
		"https://vivaui.dev/zh/components/",
	} {
		if _, _, err := s.Upsert(Item{
			Kind: KindText, Text: text, Preview: previewText(text),
			Hash: hashBytes([]byte(text)), Size: len(text),
		}); err != nil {
			t.Fatalf("收录失败: %v", err)
		}
	}

	clipFeature := New(Deps{
		Store: s, I18n: i18n, CacheDir: filepath.Join(root, "cache"), MaxTextBytes: 1024 * 1024,
	})
	toolsFeature := tools.New(tools.Deps{I18n: i18n})
	handoff.RegisterNamed("tools", toolsFeature, "tools.base64")

	sh := shell.New(shell.Deps{
		Views:      map[string]shell.View{"clipboard": clipFeature, "tools": toolsFeature},
		I18n:       i18n,
		ThemeID:    kit.ThemeDeepSeek,
		Mode:       kit.ModeDark,
		SystemDark: true,
		Caps:       caps.Caps{MultiWindow: true, TransparentWindow: true},
		Version:    "0.1.1",
		OS:         "windows",
	})
	handoff.SetNavigate(sh.Activate)

	page := ui.NewPage(ui.PageConfig{View: sh.View, Theme: sh.Theme()})
	cfg := ui.Configure(page, app.Config{Title: "DevBox", Width: 1180, Height: 760})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatalf("无头会话打开失败: %v", err)
	}
	t.Cleanup(session.Close)

	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("剪贴板"); err != nil {
		t.Fatalf("没点到剪贴板导航: %v", err)
	}
	if err := session.ClickLabel("带入"); err != nil {
		t.Fatalf("没点到带入按钮: %v", err)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("带入到 Base64"); err != nil {
		t.Fatalf("没点到带入目标: %v", err)
	}
	// 点击那一帧画的是剪贴板页（切页在下一帧生效），再推一帧让工具箱与弹窗收尾都落定。
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	shot(t, session, filepath.Join(dir, "clipboard-flow.png"))
}
