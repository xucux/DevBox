package app

import (
	"errors"
	"image"
	"strings"
	"testing"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
)

// 离屏渲染在哪些平台可用（viva headless 的 doc.go 写得很清楚）：
//   - Windows：Direct3D 11 + GDI 文字，任何构建都有，所以像素校验真跑；
//   - Linux：Vulkan + Pango，CI 的 ubuntu-latest 没有 Vulkan/显示器 → ErrNoRenderer；
//   - macOS：渲染器只链进 `-tags vivahead` 的构建，普通构建 Image 恒报 ErrNoRenderer。
//
// 因此像素级用例在 Linux/macOS 上是「这台机器测不了」，不是产品坏了：
// skip 而不是 fail，保证 `go test ./...` 三平台都能绿；要看像素在本机（Windows）跑。
// viva 自己的测试也是这个口径（`input_overlay_test.go` 的 openStill）。

// openHeadless 打开离屏会话；渲染器缺失时跳过当前用例。
func openHeadless(t *testing.T, cfg vivaapp.Config) *headless.Session {
	t.Helper()
	session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		if isNoRenderer(err) {
			t.Skipf("本机没有离屏渲染器，跳过像素校验：%v", err)
		}
		t.Fatalf("headless.Open 失败: %v", err)
	}
	t.Cleanup(session.Close)
	return session
}

// frameImage 取当前帧的像素；渲染器缺失时跳过当前用例。
//
// 注意 ErrNoRenderer 是 **Image 阶段**才报的（session.Image → renderer.render），
// 不在 Open 阶段——只在 Open 处判空会漏掉 macOS 的普通构建。
func frameImage(t *testing.T, session *headless.Session) *image.RGBA {
	t.Helper()
	img, err := session.Image()
	if err != nil {
		if isNoRenderer(err) {
			t.Skipf("本机没有离屏渲染器，跳过像素校验：%v", err)
		}
		t.Fatalf("headless Image 失败: %v", err)
	}
	return img
}

// isNoRenderer 判断错误是否为「没有离屏渲染器」。
//
// 优先 errors.Is（viva 导出 ErrNoRenderer）；字符串兜底是防它哪天改成包装错误
// 却没保持 Is 链——漏判会让 CI 变红，误判只会少跑一条像素用例，宁可宽松。
func isNoRenderer(err error) bool {
	if errors.Is(err, headless.ErrNoRenderer) {
		return true
	}
	return err != nil && strings.Contains(err.Error(), "no offscreen renderer")
}
