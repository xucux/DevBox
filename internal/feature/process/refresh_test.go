package process

import (
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// newTestFeature 造一个不依赖窗口的进程页（post 直接执行）。
func newTestFeature(t *testing.T) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{I18n: i18n})
}

// TestRefreshFillsRows 验证一次刷新真的把进程装进 model。
//
// 这条断言守的是「加载态永远不消失」这类回归：refresh 是异步的，
// 只要回写路径断了，界面就停在「正在读取…」。
func TestRefreshFillsRows(t *testing.T) {
	f := newTestFeature(t)
	f.refresh()
	if len(f.procs) == 0 {
		t.Fatal("同步刷新后 procs 仍为空")
	}
	if len(f.rows) == 0 {
		t.Fatal("同步刷新后 rows 仍为空")
	}
	if f.loading {
		t.Fatal("刷新完成后 loading 应为 false")
	}
}
