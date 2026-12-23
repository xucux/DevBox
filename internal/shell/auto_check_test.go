package shell_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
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
	waitCallCount(t, driver, up.calls.Load, want)
}

func waitCallCount(t *testing.T, driver *app.Driver, count func() int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		if count() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("静默检查只跑了 %d 次，期望至少 %d 次", count(), want)
}

// flakyUpdater 前 failCount 次返回 err（默认是网络不通），之后返回「已是最新」。
// 记录每次调用时刻，用来验证重试确实隔了一段时间而不是立刻重跑。
type flakyUpdater struct {
	failCount int
	err       error

	calls atomic.Int32
	mu    sync.Mutex
	stamp []time.Time
}

func (u *flakyUpdater) Check(context.Context) (*updatecore.Release, error) {
	call := u.calls.Add(1)
	u.mu.Lock()
	u.stamp = append(u.stamp, time.Now())
	u.mu.Unlock()
	if int(call) <= u.failCount {
		if u.err != nil {
			return nil, u.err
		}
		return nil, fmt.Errorf("拉取更新信息失败：%w", &url.Error{
			Op:  "Get",
			URL: "https://gh-proxy.org/https://github.com/xucux/DevBox/releases/latest/download/latest.json",
			Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("network is unreachable")},
		})
	}
	return nil, nil
}

func (u *flakyUpdater) Download(context.Context, *updatecore.Release, string, func(float32)) (string, error) {
	return "", errors.New("用例不该走到下载")
}

func (u *flakyUpdater) stamps() []time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]time.Time(nil), u.stamp...)
}

// pumpFor 在闸门时间内反复推帧并让出 CPU：给「已经在途的后台检查」一个收敛窗口。
//
// StopAutoCheckUpdate 只保证不再启动新一轮，被它拦不住的还有两种在途：
// 定时器已经投递、窗口线程正在执行的那一轮，以及 checkUpdate 已经起了 goroutine
// 的那一轮（假后端的 Check 还没跑到计数）。取基准值之前必须先等它们落地。
func pumpFor(t *testing.T, driver *app.Driver, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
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
	// Stop 之后不会再启动新一轮，但已经投递/已经起 goroutine 的那一轮还会落一次：
	// 先等它收敛，再取基准值（否则拿到的是「还在涨」的瞬间值）。
	pumpFor(t, driver, 40*time.Millisecond)
	settled := up.calls.Load()
	pumpFor(t, driver, 120*time.Millisecond)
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
	up.mode.Store(0)
	// 先停静默循环再手动检查：两者共用 updateBusy（静默检查在途时手动检查会被直接丢掉），
	// 20ms 一轮的循环不停，这一下多半撞在「正在检查」上，测出来就成了「手动检查没反应」
	// ——macOS CI 上就是这样等满 2 秒超时的。
	// 停掉之后再手动检查，仍然在验证「panic 没有把 updateBusy 卡死」：真卡住的话
	// CheckUpdate 还是会被挡回去，界面等不到「已是最新版本」。
	sh.StopAutoCheckUpdate()
	pumpFor(t, driver, 40*time.Millisecond)
	sh.CheckUpdate(false)
	waitShows(t, driver, "已是最新版本")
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

// 网络不通时隔重试延迟再试，每轮最多尝试 3 次（含首次），用完不再追着重试。
func TestAutoCheckRetriesNetworkFailureAtMostThreeTimes(t *testing.T) {
	up := &flakyUpdater{failCount: 99}
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateRetryDelay = 30 * time.Millisecond
		deps.AutoUpdateInterval = time.Hour
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) {
			return up, nil
		}
	})
	defer sh.StopAutoCheckUpdate()
	sh.AutoCheckUpdate()

	waitCallCount(t, driver, up.calls.Load, 3)
	pumpFor(t, driver, 120*time.Millisecond)
	if got := up.calls.Load(); got != 3 {
		t.Fatalf("网络不通每轮最多尝试 3 次，实际 %d 次", got)
	}
	stamps := up.stamps()
	for i := 1; i < len(stamps); i++ {
		if gap := stamps[i].Sub(stamps[i-1]); gap < 20*time.Millisecond {
			t.Fatalf("第 %d 次与上一次只隔 %v，期望按重试延迟（30ms）等待", i+1, gap)
		}
	}
}

// 重试期间某次检查成功，就不再继续重试。
func TestAutoCheckNetworkRetryStopsAfterSuccess(t *testing.T) {
	up := &flakyUpdater{failCount: 1}
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateRetryDelay = 30 * time.Millisecond
		deps.AutoUpdateInterval = time.Hour
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) {
			return up, nil
		}
	})
	defer sh.StopAutoCheckUpdate()
	sh.AutoCheckUpdate()

	waitCallCount(t, driver, up.calls.Load, 2)
	pumpFor(t, driver, 100*time.Millisecond)
	if got := up.calls.Load(); got != 2 {
		t.Fatalf("检查成功后不该再重试：实际 %d 次", got)
	}
}

// 非网络原因（验签失败、feed 契约不符等）重试无益：不进入 30 秒重试链。
func TestAutoCheckNonNetworkFailureDoesNotRetry(t *testing.T) {
	up := &flakyUpdater{failCount: 99, err: errors.New("更新包签名校验失败")}
	sh, driver, _ := openWith(t, func(deps *shell.Deps) {
		deps.AutoUpdateDelay = 5 * time.Millisecond
		deps.AutoUpdateRetryDelay = 20 * time.Millisecond
		deps.AutoUpdateInterval = time.Hour
		deps.NewUpdateBackend = func(updatecore.Settings) (shell.UpdateBackend, error) {
			return up, nil
		}
	})
	defer sh.StopAutoCheckUpdate()
	sh.AutoCheckUpdate()

	waitCallCount(t, driver, up.calls.Load, 1)
	pumpFor(t, driver, 120*time.Millisecond)
	if got := up.calls.Load(); got != 1 {
		t.Fatalf("非网络失败不该重试：实际 %d 次", got)
	}
}
