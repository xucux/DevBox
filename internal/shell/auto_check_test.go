package shell_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/app"

	"github.com/xucux/devbox/internal/core"
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/shell"
)

// autoUpdater 是静默检查用的假后端：按 mode 决定结果，并记下每次拿到的配置。
//
// mode：0 = 已是最新（返回 nil），1 = 有新版本，2 = 报错，3 = panic。
type autoUpdater struct {
	calls   atomic.Int32
	mode    atomic.Int32
	release *updatecore.Release
	err     error

	mu   sync.Mutex
	seen []updatecore.Settings
}

func (u *autoUpdater) Check(context.Context) (*updatecore.Release, error) {
	u.calls.Add(1)
	switch u.mode.Load() {
	case 3:
		panic("假后端故意崩溃")
	case 2:
		return nil, u.err
	case 1:
		return u.release, nil
	default:
		return nil, nil
	}
}

func (u *autoUpdater) Download(context.Context, *updatecore.Release, string, func(float32)) (string, error) {
	return "", errors.New("用例不该走到下载")
}

func (u *autoUpdater) remember(settings updatecore.Settings) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.seen = append(u.seen, settings)
}

func (u *autoUpdater) settings() []updatecore.Settings {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]updatecore.Settings(nil), u.seen...)
}

// waitCalls 推帧直到假后端被调够 want 次：定时器与投递都在后台，不泵帧回调不会执行。
func waitCalls(t *testing.T, driver *app.Driver, up *autoUpdater, want int32) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		if up.calls.Load() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("静默检查只跑了 %d 次，期望至少 %d 次", up.calls.Load(), want)
}

// 静默检查按固定间隔反复跑，而且**不管用户把更新源设成什么，都走镜像通道**。
func TestAutoCheckRepeatsOnIntervalThroughMirror(t *testing.T) {
	up := &autoUpdater{err: errors.New("dial tcp 20.205.243.166:443: i/o timeout")}
	up.mode.Store(2)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		// 用户显式选了 GitHub 直连：静默检查照样要能发现新版。
		deps.UpdateSource = core.UpdateSourceGitHub
		deps.UpdateMirror = core.DefaultUpdateMirror
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateInterval = 20 * time.Millisecond
		deps.NewUpdateBackend = func(settings updatecore.Settings) (shell.UpdateBackend, error) {
			up.remember(settings)
			return up, nil
		}
	})
	defer sh.StopAutoCheckUpdate()
	sh.AutoCheckUpdate()

	waitCalls(t, driver, up, 3)
	for index, settings := range up.settings() {
		if settings.Source != core.UpdateSourceMirror {
			t.Fatalf("第 %d 次静默检查的更新源 = %q，期望 mirror", index, settings.Source)
		}
		if settings.Mirror != core.DefaultUpdateMirror {
			t.Fatalf("第 %d 次静默检查的镜像前缀 = %q", index, settings.Mirror)
		}
	}

	// 失败保持安静：设置页的「更新」分类不出现红字。
	click(t, driver, "设置")
	click(t, driver, "更新")
	if shows(driver, "更新失败") {
		t.Fatal("自动检查失败不该在设置页留红字")
	}
}

// StopAutoCheckUpdate 之后定时器不再续期，检查次数停在原地。
func TestAutoCheckStops(t *testing.T) {
	up := &autoUpdater{}
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateInterval = 10 * time.Millisecond
		deps.NewUpdateBackend = func(settings updatecore.Settings) (shell.UpdateBackend, error) {
			up.remember(settings)
			return up, nil
		}
	})
	sh.AutoCheckUpdate()
	waitCalls(t, driver, up, 2)

	sh.StopAutoCheckUpdate()
	settled := up.calls.Load()
	deadline := time.Now().Add(120 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := up.calls.Load(); got != settled {
		t.Fatalf("停掉之后还在检查：%d → %d 次", settled, got)
	}
}

// 静默检查失败不能抹掉已经发现的版本：顶栏更新入口留着，也没有红字。
func TestAutoCheckFailureKeepsFoundRelease(t *testing.T) {
	up := &autoUpdater{release: &updatecore.Release{Version: "9.9.9", Date: time.Now()}}
	up.mode.Store(1)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateInterval = 30 * time.Millisecond
		deps.NewUpdateBackend = func(settings updatecore.Settings) (shell.UpdateBackend, error) {
			up.remember(settings)
			return up, nil
		}
	})
	defer sh.StopAutoCheckUpdate()
	sh.AutoCheckUpdate()

	waitShows(t, driver, "DevBox 9.9.9 可更新。")
	if !hasHit(driver, "有新版本可更新") {
		t.Fatal("发现更新后顶栏没有更新入口")
	}

	// 之后每一轮都失败：入口与结果都得留着。
	up.mode.Store(2)
	before := up.calls.Load()
	waitCalls(t, driver, up, before+2)
	if !hasHit(driver, "有新版本可更新") {
		t.Fatal("静默检查失败后顶栏更新入口被抹掉了")
	}
	click(t, driver, "设置")
	click(t, driver, "更新")
	if shows(driver, "更新失败") {
		t.Fatal("自动检查失败不该在设置页留红字")
	}
	// 更新弹窗里仍应是那个已发现的新版本，而不是被失败抹成「已是最新」。
	click(t, driver, "完成")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	click(t, driver, "有新版本可更新")
	waitShows(t, driver, "当前版本 test")
}

// 后端 panic 不得掀掉进程，也不能把状态卡在「检查中」：下一轮照跑。
func TestAutoCheckSurvivesPanic(t *testing.T) {
	up := &autoUpdater{}
	up.mode.Store(3)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateInterval = 20 * time.Millisecond
		deps.NewUpdateBackend = func(settings updatecore.Settings) (shell.UpdateBackend, error) {
			up.remember(settings)
			return up, nil
		}
	})
	defer sh.StopAutoCheckUpdate()
	sh.AutoCheckUpdate()

	// 三轮都 panic：能数到 3 就说明循环没被 panic 掐断、状态也没卡死。
	waitCalls(t, driver, up, 3)
	if err := driver.Paint(); err != nil {
		t.Fatalf("panic 之后界面画不出来：%v", err)
	}
	click(t, driver, "设置")
	click(t, driver, "更新")
	if shows(driver, "更新失败") {
		t.Fatal("自动检查崩溃不该在设置页留红字")
	}
	// calls 在 Check 入口累加。停止继续调度，等在途的恢复回调释放按钮后再手动检查。
	sh.StopAutoCheckUpdate()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == "检查更新" && !hit.IsLabel && !hit.Disabled {
				up.mode.Store(0)
				click(t, driver, "检查更新")
				waitShows(t, driver, "已是最新版本")
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("自动检查崩溃后，手动检查按钮仍然不可用")
}

// 同一个版本重复发现时不再堆第二份通知：Toast 里只有一个「查看」。
func TestAutoCheckToastsSameVersionOnce(t *testing.T) {
	up := &autoUpdater{release: &updatecore.Release{Version: "9.9.9", Date: time.Now()}}
	up.mode.Store(1)
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateInterval = 15 * time.Millisecond
		deps.NewUpdateBackend = func(settings updatecore.Settings) (shell.UpdateBackend, error) {
			up.remember(settings)
			return up, nil
		}
	})
	defer sh.StopAutoCheckUpdate()
	sh.AutoCheckUpdate()

	waitShows(t, driver, "DevBox 9.9.9 可更新。")
	before := up.calls.Load()
	waitCalls(t, driver, up, before+2)
	count := 0
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "查看" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("同一个版本的 Toast 出现了 %d 次，期望 1 次", count)
	}
}
