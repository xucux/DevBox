//go:build visual

// MCP 测试台的目检：连一个本地假 server，看工具列表、参数表单与调用结果。
//
//	go test -tags visual -count=1 ./internal/feature/mcp -run TestRenderWorkbench -v
package mcp

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderWorkbench(t *testing.T) {
	i18n := newTestI18n(t)
	sink := &stubLog{}
	server := stubModernServer(t, sink)
	defer server.Close()

	feature := New(Deps{
		I18n:       i18n,
		Cfg:        core.Default(),
		Paths:      core.Paths{Root: t.TempDir()},
		SaveConfig: func() error { return nil },
		AppVersion: "test",
	})
	feature.url = server.URL
	feature.timeoutS = 5

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "mcp-workbench", Width: 1180, Height: 760})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头渲染器不可用: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	feature.connect()
	if !waitConnected(t, session, feature, 3*time.Second) {
		t.Fatalf("连接没有建立：%s", feature.errText)
	}
	waitFrames(t, session, 3)
	if session.HasText("echo") == false && session.HasText("Echo the text") == false {
		t.Fatal("工具列表里没有 echo")
	}
	if !session.HasText("表单") || !session.HasText("原始 JSON") {
		t.Fatal("参数区没有表单/原始 JSON 两个视图")
	}
	if !session.HasText("text") {
		t.Fatal("表单里没有渲染出 text 字段")
	}
	shot(t, session, "mcp-workbench.png")

	// 填一个值再点运行：结果区应出现服务器返回的文本。
	for index := range feature.form.Fields {
		if feature.form.Fields[index].Name == "text" {
			feature.form.Fields[index].Text = "hi"
		}
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel(i18n.T("mcp.detail.call")); err != nil {
		t.Fatalf("点击运行: %v", err)
	}
	waitFrames(t, session, 6)
	if feature.result == nil {
		t.Fatalf("没有拿到调用结果：%s", feature.resultErr)
	}
	if got := feature.result.Text(); got != "hello" {
		t.Fatalf("结果文本 = %q", got)
	}
	if !session.HasText("hello") {
		t.Fatal("结果区没有渲染出返回文本")
	}
	shot(t, session, "mcp-workbench-result.png")
}

// TestRenderResourcesAndPrompts 覆盖 P3 的两个只读面板：资源读取与提示词展开。
func TestRenderResourcesAndPrompts(t *testing.T) {
	i18n := newTestI18n(t)
	server := stubHandshakeServer(t)
	defer server.Close()

	feature := New(Deps{
		I18n:       i18n,
		Cfg:        core.Default(),
		Paths:      core.Paths{Root: t.TempDir()},
		SaveConfig: func() error { return nil },
		AppVersion: "test",
	})
	feature.url = server.URL
	feature.timeoutS = 5

	theme := kit.Build(kit.ThemeDeepSeek, true)
	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "mcp-side-panels", Width: 1180, Height: 760})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Skipf("无头渲染器不可用: %v", err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	feature.connect()
	if !waitConnected(t, session, feature, 3*time.Second) {
		t.Fatalf("连接没有建立：%s", feature.errText)
	}
	waitFrames(t, session, 2)

	if err := session.ClickLabel(i18n.T("mcp.side.resources")); err != nil {
		t.Fatalf("切换到资源 tab: %v", err)
	}
	waitFrames(t, session, 2)
	if err := session.ClickLabel("a.txt"); err != nil {
		t.Fatalf("点击资源: %v", err)
	}
	if !waitUntil(t, session, func() bool { return feature.resResult != nil }, 2*time.Second) {
		t.Fatalf("资源没有读回来：%s", feature.resErr)
	}
	waitFrames(t, session, 2)
	if !session.HasText("content") {
		t.Fatal("资源正文没有渲染出来")
	}
	shot(t, session, "mcp-resources.png")

	if err := session.ClickLabel(i18n.T("mcp.side.prompts")); err != nil {
		t.Fatalf("切换到提示词 tab: %v", err)
	}
	waitFrames(t, session, 2)
	if err := session.ClickLabel("greet"); err != nil {
		t.Fatalf("点击提示词: %v", err)
	}
	waitFrames(t, session, 2)
	// greet 的 who 是必填参数：先填上再点获取。
	if len(feature.promptArgs) > 0 {
		feature.promptArgs[0].Text = "dev"
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel(i18n.T("mcp.prompt.get")); err != nil {
		t.Fatalf("点击获取: %v", err)
	}
	if !waitUntil(t, session, func() bool { return feature.promptResult != nil }, 2*time.Second) {
		t.Fatalf("提示词没有展开：%s", feature.promptErr)
	}
	waitFrames(t, session, 2)
	if !session.HasText("hello there") {
		t.Fatal("提示词展开结果没有渲染出来")
	}
	shot(t, session, "mcp-prompts.png")
}

// waitUntil 轮询等一个后台结果落到窗口线程（每一轮都推进一帧）。
func waitUntil(t *testing.T, session *headless.Session, cond func() bool, limit time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		if err := session.Wait(50 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	return cond()
}

// waitConnected 轮询等后台连接的回写落到窗口线程上。
func waitConnected(t *testing.T, session *headless.Session, feature *Feature, limit time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if feature.connected || feature.errText != "" {
			return feature.connected
		}
		if err := session.Wait(50 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	return feature.connected
}

// waitFrames 等一小会再画几帧，让后台 post 回来的状态落到界面上。
func waitFrames(t *testing.T, session *headless.Session, frames int) {
	t.Helper()
	for i := 0; i < frames; i++ {
		if err := session.Wait(120 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
}

// shot 把当前画面存到 build 目录（与其它 feature 的目检截图一致）。
func shot(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	image, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, image); err != nil {
		t.Fatal(err)
	}
	t.Logf("截图已写入 %s", path)
}

// newTestI18n 返回中文词典（目检里的文案断言也用它）。
//
// 协议层的测试在 internal/mcpkit，那边有一份同名 helper；测试不能跨包共用未导出函数，
// 这里各留一份比导出一个只在测试里用的 API 更干净。
func newTestI18n(t *testing.T) *kit.I18n {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatalf("加载词典失败: %v", err)
	}
	return i18n
}
