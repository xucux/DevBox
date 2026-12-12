// Package process 是进程页：进程列表、搜索、排序、结束进程、打开所在目录。
//
// 文件/文件夹占用查询在 filelock.go，两者共用一个页面（顶部 ui.Tabs 切换）。
package process

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
	"github.com/xucux/devbox/internal/platform/clip"
)

// autoRefreshInterval 是「自动刷新」打开时的刷新间隔。
//
// 1s 是 ToolHelp32 全量枚举的下限：再快就明显吃 CPU，
// 与「空闲 CPU≈0」的约束冲突（路线图 §7.7）。
const autoRefreshInterval = time.Second

// Deps 是进程页的依赖。
type Deps struct {
	I18n *kit.I18n
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
	// RelaunchElevated 请求以管理员身份重启；nil 表示平台不支持或已在提权（测试）。
	RelaunchElevated func()
}

// Feature 是进程页。所有字段只在窗口线程读写。
type Feature struct {
	deps Deps

	app *vivaapp.Application

	tab      int // 0 = 进程列表，1 = 文件占用
	query    string
	procs    []platform.Process
	rows     []platform.Process // 过滤 + 排序后的结果
	cpu      map[uint32]float64
	prev     sample
	loaded    bool
	loading   bool
	loadErr   string
	actionErr string
	// actionPermission 表示 actionErr 是权限不足导致的，页面会补一个提权入口。
	actionPermission bool

	// toaster 是操作反馈（已结束进程…）；notice 是错误条的开关状态。
	toaster ui.Toaster
	notice  *alert.Alert

	// 自动刷新：只在页面可见且开关打开时跑。
	auto     bool
	visible  bool
	autoStop chan struct{}
	// loadingFlag 防重入：同一时刻只允许一次在飞的枚举。
	loadingFlag atomic.Bool

	table ui.TableState
	// 排序状态自己存：ui.Table 只报告「点了哪列」，方向由应用决定。
	sortCol  int
	sortDesc bool

	// 结束进程的确认框：存 PID 而不是整条进程（快照会过期）。
	confirmKill bool
	confirmPID  uint32
	confirmName string
	confirmPath string

	// 文件占用查询（filelock.go）。
	lockPath  string
	lockState lockState
	lockUsers []platform.FileUser
	lockErr   string
	// lockPermission 表示 lockErr 是权限不足导致的，页面会补一个提权入口。
	lockPermission bool
	lockTable      ui.TableState
	lockFlag       atomic.Bool
}

// New 构造进程页。
func New(d Deps) *Feature {
	return &Feature{deps: d, sortCol: -1, notice: alert.New()}
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "process" }

// Title 返回页面标题（已按当前语言）。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.process") }

// OnShow 在页面被切到时调用：置可见并做一次刷新。
func (f *Feature) OnShow() {
	f.visible = true
	f.refresh()
	f.startAuto()
}

// OnHide 在页面被切走时调用：停掉自动刷新，避免后台空转。
func (f *Feature) OnHide() {
	f.visible = false
	f.stopAuto()
}

// Receive 接收剪贴板「带入」的路径：切到文件占用页并立即查询。
//
// 实现 handoff.Receiver（AGENTS §6）：发送方只认注册表，不硬编码本页。
func (f *Feature) Receive(p handoff.Payload) error {
	text := strings.TrimSpace(p.Text)
	if text == "" {
		return fmt.Errorf("%s", f.deps.I18n.T("process.noPath"))
	}
	f.tab = tabFileLock
	f.lockPath = text
	f.lookupLocks()
	return nil
}

// View 声明整页：顶部 tab + 工具条 + 表格。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.loaded = true
		// 首次进入页面才枚举：没打开过就不该有后台开销。
		f.refresh()
	}
	i18n := f.deps.I18n

	tabs := []int{tabList, tabFileLock}
	if ui.Tabs(c, &f.tab, tabs, func(v int) string {
		if v == tabFileLock {
			return i18n.T("process.tab.fileLock")
		}
		return i18n.T("process.tab.list")
	}).Line().Changed() {
		// 切到文件占用页时不需要重新枚举进程。
		if f.tab == tabList {
			f.refresh()
		}
	}

	if f.tab == tabFileLock {
		f.fileLockView(c)
		return
	}

	f.listView(c)
}

// listView 是进程列表：搜索 + 刷新 + 自动刷新 + 表格。
func (f *Feature) listView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &f.query, "", i18n.T("process.search")).FillWidth().Grow(1)
		ui.Text(c, i18n.Tf("process.count", "n", fmt.Sprintf("%d", len(f.rows)))).FontSize(11).Muted()
		ui.Checkbox(c, &f.auto, i18n.T("process.autoRefresh")).Changed()
		if ui.Button(c, i18n.T("process.refresh")).Outline().Disabled(f.loading).Clicked() {
			f.refresh()
		}
	})

	// 自动刷新开关变化后立即生效（不等下一次 OnShow）。
	if f.auto != (f.autoStop != nil) {
		if f.auto {
			f.startAuto()
		} else {
			f.stopAuto()
		}
	}

	f.notices(c)

	if f.loading && len(f.rows) == 0 {
		ui.Row(c).Grow(1).FillWidth().Center().Gap(10).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.T("process.loading")).FontSize(12).Muted()
		})
		return
	}
	if len(f.rows) == 0 {
		text := i18n.T("process.empty")
		if strings.TrimSpace(f.query) != "" {
			text = i18n.T("process.noMatch")
		}
		empty.View(c, empty.Spec{Icon: kit.IconEmptyInbox, Boxed: true, Title: text}, nil).
			Grow(1).FillWidth()
		return
	}

	f.procTable(c)
	f.killDialog(c)
	ui.Toasts(c, &f.toaster)
}

// notices 是错误条：加载失败与操作失败各一条，都带「复制详情」。
func (f *Feature) notices(c ui.C) {
	f.errorBar(c, &f.loadErr)
	f.errorBar(c, &f.actionErr)
	if f.actionPermission {
		f.elevateButton(c)
	}
}

// elevateButton 画「以管理员身份重启」：权限不足时给一条出路，
// 而不是只提示「请以管理员身份运行」让用户自己关掉程序重开。
func (f *Feature) elevateButton(c ui.C) {
	if f.deps.RelaunchElevated == nil {
		return
	}
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadTop(6).Items(ui.Center).Children(func() {
		if ui.Button(c, f.deps.I18n.T("process.relaunchElevated")).Outline().Clicked() {
			f.deps.RelaunchElevated()
		}
	})
}

// errorBar 画一条错误：给人话，并给「复制详情」——原始错误报给开发者时需要原文。
func (f *Feature) errorBar(c ui.C, err *string) {
	if *err == "" {
		return
	}
	f.notice.Reopen()
	f.notice.View(c, alert.Spec{
		Status:      ui.StatusDanger,
		Description: *err,
		Action:      f.deps.I18n.T("common.copyDetails"),
		Closable:    true,
	}).FillWidth().PadX(kit.PagePad)
	if f.notice.ActionClicked() {
		_ = clip.SetClipboardText(*err)
	}
	if f.notice.Closed() {
		*err = ""
	}
}

// procTable 是进程表本体：虚拟化 + 点表头排序 + 行内动作。
func (f *Feature) procTable(c ui.C) {
	i18n := f.deps.I18n

	columns := []ui.TableColumn{
		{Title: "PID", Width: 70, Sortable: true},
		{Title: i18n.T("process.col.name"), Width: 180, Sortable: true},
		{Title: i18n.T("process.col.cpu"), Width: 80, Sortable: true, Alignment: ui.TableAlignRight},
		{Title: i18n.T("process.col.memory"), Width: 100, Sortable: true, Alignment: ui.TableAlignRight},
		{Title: i18n.T("process.col.started"), Width: 150, Sortable: true},
		{Title: i18n.T("process.col.path"), Sortable: true},
	}

	// 表格自身高度是「表头 + 全部行」，放进列里没有剩余空间可分，Grow 也不会把它压缩，
	// 结果就是被裁掉且滚不动。按框架约定：表格放进 ScrollArea——表格按行数撑高、
	// 只绘制可见行，表头钉在可见区顶部，滚动交给外层区域。
	var t ui.Box
	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		t = ui.Table(c, &f.table, ui.TableSpec{
			Source:  &procRows{rows: &f.rows, cpu: f.cpu},
			Columns: columns,
			Striped: true,
		})
	})
	// ui.Table 只报告「点了哪列」，方向在这里翻：同一列再点一次就反向。
	if col, ok := t.HeaderClicked(); ok {
		if f.sortCol == col {
			f.sortDesc = !f.sortDesc
		} else {
			f.sortCol, f.sortDesc = col, false
		}
		f.applySort()
	}

	// 选中行后用键盘/双击/回车打开动作菜单：这里用「选中即显示操作行」，
	// 不弹菜单——结束进程是危险动作，按钮必须显式点。
	if idx, ok := t.RowClicked(); ok {
		if idx >= 0 && idx < len(f.rows) {
			f.askKill(f.rows[idx])
		}
	}
}

// askKill 打开结束进程的确认框。
func (f *Feature) askKill(p platform.Process) {
	f.confirmKill = true
	f.confirmPID = p.PID
	f.confirmName = p.Name
	f.confirmPath = p.Path
	f.actionErr = ""
	f.invalidate()
}

// killDialog 是结束进程的二次确认：显示 PID + 名称 + 路径，避免误杀。
func (f *Feature) killDialog(c ui.C) {
	if !f.confirmKill {
		return
	}
	i18n := f.deps.I18n

	ui.Modal(c, &f.confirmKill, i18n.T("process.killTitle"), ui.ModalSpec{Width: 520, Height: 240},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("process.killBody", "name", f.confirmName, "pid", fmt.Sprintf("%d", f.confirmPID))).FontSize(13)
				if f.confirmPath != "" {
					ui.Text(c, f.confirmPath).FontSize(11).Muted().Ellipsis()
				}
				ui.Text(c, i18n.T("process.killHint")).FontSize(11).Muted()
			})
		},
		func() {
			if ui.Button(c, i18n.T("process.killForce")).Destructive().Clicked() {
				f.doKill(f.confirmPID, true)
			}
			if ui.Button(c, i18n.T("process.killGentle")).Outline().Clicked() {
				f.doKill(f.confirmPID, false)
			}
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.confirmKill = false
			}
		},
	)
}

// doKill 在后台结束进程，回窗口线程刷新列表。
func (f *Feature) doKill(pid uint32, force bool) {
	f.confirmKill = false
	go func() {
		err := platform.KillProcess(pid, force)
		f.post(func() {
			if err != nil {
				f.actionErr = kit.Humanize(err)
				// 权限不足时补一句「怎么做」，只说「失败」帮不上忙。
				if isPermission(err) {
					f.actionErr = f.deps.I18n.T("process.needAdmin")
					f.actionPermission = true
				}
			} else {
				f.actionErr = ""
				f.actionPermission = false
				f.toaster.Show(f.deps.I18n.Tf("process.killed", "pid", fmt.Sprintf("%d", pid)), "", ui.ToastSuccess)
			}
			f.refresh()
		})
	}()
}

// refresh 枚举进程并写回 model。
//
// 有窗口时走 goroutine + Post（窗口线程不能阻塞）；没有窗口（测试、截图）
// 时同步执行，让调用方拿到的就是已完成的状态——否则每处调用都要自己等一轮。
func (f *Feature) refresh() {
	if !f.loadingFlag.CompareAndSwap(false, true) {
		return
	}
	f.loading = true
	f.invalidate()

	collect := func() ([]platform.Process, time.Time, error) {
		procs, err := platform.ListProcesses()
		return procs, time.Now(), err
	}

	if f.app == nil {
		procs, at, err := collect()
		f.applySample(procs, at, err)
		return
	}

	go func() {
		procs, at, err := collect()
		f.post(func() { f.applySample(procs, at, err) })
	}()
}

// applySample 把一次枚举结果写进 model（窗口线程）。
func (f *Feature) applySample(procs []platform.Process, at time.Time, err error) {
	f.loadingFlag.Store(false)
	f.loading = false
	if err != nil {
		f.loadErr = kit.Humanize(err)
		f.invalidate()
		return
	}
	f.loadErr = ""
	f.procs = procs
	cur := sample{At: at, Procs: procs}
	f.cpu = cpuUsage(f.prev, cur)
	f.prev = cur
	f.applyFilter()
}

// applyFilter 重新过滤 + 排序，并请求重绘。
func (f *Feature) applyFilter() {
	f.rows = filterProcs(f.procs, f.query)
	f.applySort()
}

// applySort 按当前排序列/方向排序，并请求重绘。
func (f *Feature) applySort() {
	if f.sortCol >= 0 {
		sortProcs(f.rows, f.cpu, f.sortCol, f.sortDesc)
	}
	f.invalidate()
}

// startAuto 启动自动刷新（幂等）。
func (f *Feature) startAuto() {
	if !f.auto || f.autoStop != nil {
		return
	}
	stop := make(chan struct{})
	f.autoStop = stop
	go func() {
		ticker := time.NewTicker(autoRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				f.post(f.refresh)
			}
		}
	}()
}

// stopAuto 停掉自动刷新（幂等）。
func (f *Feature) stopAuto() {
	if f.autoStop == nil {
		return
	}
	close(f.autoStop)
	f.autoStop = nil
}

// post 把回调送回窗口线程；没有 Application（测试）时直接执行。
func (f *Feature) post(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	f.app.Post(fn)
}

// invalidate 请求重绘；测试里 Deps.Invalidate 为 nil。
func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

// isPermission 报告错误是否为「权限不足」。
func isPermission(err error) bool {
	return errors.Is(err, platform.ErrPermission)
}

// openLocation 在资源管理器里定位到该进程的可执行文件。
func (f *Feature) openLocation(path string) {
	if path == "" {
		return
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		// /select, 让资源管理器打开父目录并选中该文件。
		cmd = exec.Command("explorer", "/select,"+path)
	} else {
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		f.actionErr = f.deps.I18n.T("process.openFailed")
		f.invalidate()
	}
}
