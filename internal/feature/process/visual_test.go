//go:build visual

// 进程页与端口/路由页的截图巡检：
//
//	go test -tags visual -count=1 ./internal/feature/process ./internal/feature/net -run TestRender -v
//
// 输出到 build/：process-list.png、process-filelock.png、net-ports.png、net-routes.png。
// 这两页的数据来自真机，截图会随机器不同，只用于目检布局与对齐。
package process

import (
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// shot 把当前帧写成 PNG。
func shot(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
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

// TestRenderProcess 渲染进程页与文件占用页。
func TestRenderProcess(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	theme := kit.Build(kit.ThemeDeepSeek, true)
	feature := New(Deps{I18n: i18n, RelaunchElevated: func() {}})
	feature.refresh() // 同步枚举一次（测试里 post 直接执行）

	page := ui.NewPage(ui.PageConfig{View: feature.View, Theme: &theme})
	cfg := ui.Configure(page, app.Config{Title: "process", Width: 1100, Height: 700})
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	// 首帧的 View 会再触发一次异步刷新，要等它回写完成再截图，
	// 否则拍到的是「正在读取进程列表…」的加载态。
	if err := session.Wait(400_000_000); err != nil { // 400ms
		t.Fatal(err)
	}
	shot(t, session, "process-list.png")

	// 表格必须能滚：进程数远超一屏。表格放在 ScrollArea 里时滚动量归外层区域，
	// 所以用「这一帧画出来的文本」判断——滚过之后可见行会换一批。
	before := session.Texts()
	// 正 DeltaY 是向下滚（见 base 的滚动测试）。
	if err := session.Scroll(gfx.ScrollEvent{X: 550, Y: 400, DeltaY: 240}); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	after := session.Texts()
	if len(after) == 0 || reflect.DeepEqual(before, after) {
		t.Fatalf("进程表没有滚动：滚动前后画出的文本相同（%d 行）", len(feature.rows))
	}
	if err := session.Scroll(gfx.ScrollEvent{X: 550, Y: 400, DeltaY: -240}); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}

	// 切到文件占用 tab 再截一张：改 model 后必须显式要求重绘，
	// 否则截到的还是上一帧。
	feature.tab = tabFileLock
	feature.lockPath = os.TempDir()
	feature.lookupLocks()
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "process-filelock.png")

	// 权限不足的状态：错误条 + 「以管理员身份重启」入口。直接摆状态，
	// 不依赖本机恰好撞上受限路径。
	feature.lockState = lockFailed
	feature.lockErr = kit.Humanize(platform.ErrPermission)
	feature.lockPermission = true
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	shot(t, session, "process-filelock-permission.png")
}
