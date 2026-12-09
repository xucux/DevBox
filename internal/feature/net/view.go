// Package net 是「端口与路由」页：TCP/UDP 端口占用与 IPv4 路由表（只读）。
//
// 两块都是只读查询：路由增删需要提权，统一留到 P8（计划 §8 #1）。
package net

import (
	"net"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 页面 tab 索引。
const (
	tabPorts = iota
	tabRoutes
)

// Deps 是端口与路由页的依赖。
type Deps struct {
	I18n *kit.I18n
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
}

// Feature 是端口与路由页。所有字段只在窗口线程读写。
type Feature struct {
	deps Deps

	app     *vivaapp.Application
	tab     int
	loaded  bool
	visible bool

	// 端口表。
	ports      []portRow
	portQuery  string
	listenOnly bool
	portTable  ui.TableState
	portErr    string
	portBusy   atomic.Bool

	// 路由表。
	routes     []platform.RouteEntry
	routeTable ui.TableState
	routeErr   string
	routeBusy  atomic.Bool

	// notice 是错误条的开关状态（可关闭、可复制详情）。
	notice *alert.Alert
}

// portRow 是端口表的一行：平台条目 + 反查到的进程名。
type portRow struct {
	platform.PortEntry
	ProcName string
}

// New 构造端口与路由页。
func New(d Deps) *Feature { return &Feature{deps: d, notice: alert.New()} }

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "net" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.net") }

// OnShow 在页面被切到时刷新当前 tab。
func (f *Feature) OnShow() {
	f.visible = true
	f.refreshCurrent()
}

// OnHide 在页面被切走时什么也不做：本页没有自动刷新，切走即无开销。
func (f *Feature) OnHide() { f.visible = false }

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.loaded = true
		f.refreshCurrent()
	}
	i18n := f.deps.I18n

	tabs := []int{tabPorts, tabRoutes}
	if ui.Tabs(c, &f.tab, tabs, func(v int) string {
		if v == tabRoutes {
			return i18n.T("net.tab.routes")
		}
		return i18n.T("net.tab.ports")
	}).Line().Changed() {
		// 切 tab 时按需拉取：路由表很少变，不必每次切都读。
		f.refreshCurrent()
	}

	if f.tab == tabRoutes {
		f.routesView(c)
		return
	}
	f.portsView(c)
}

// refreshCurrent 刷新当前 tab。
func (f *Feature) refreshCurrent() {
	if f.tab == tabRoutes {
		f.refreshRoutes()
		return
	}
	f.refreshPorts()
}

// portsView 是端口表：搜索 + 只看监听 + 表格。
func (f *Feature) portsView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &f.portQuery, "", i18n.T("net.searchPort")).FillWidth().Grow(1)
		ui.Checkbox(c, &f.listenOnly, i18n.T("net.listenOnly"))
		if ui.Button(c, i18n.T("net.refresh")).Outline().Clicked() {
			f.refreshPorts()
		}
	})

	f.errorBar(c, &f.portErr)

	rows := filterPorts(f.ports, f.portQuery, f.listenOnly)
	if len(rows) == 0 {
		text := i18n.T("net.noPort")
		if strings.TrimSpace(f.portQuery) != "" {
			text = i18n.T("net.noMatch")
		}
		empty.View(c, empty.Spec{Icon: kit.IconEmptyInbox, Boxed: true, Title: text}, nil).
			Grow(1).FillWidth()
		return
	}

	columns := []ui.TableColumn{
		{Title: i18n.T("net.col.proto"), Width: 60},
		{Title: i18n.T("net.col.local"), Width: 200},
		{Title: i18n.T("net.col.remote"), Width: 200},
		{Title: i18n.T("net.col.state"), Width: 120},
		{Title: "PID", Width: 80},
		{Title: i18n.T("net.col.process")},
	}
	// 表格默认高度是「表头 + 全部行」，直接放在列里会被裁掉且滚不动。
	// 按框架约定放进 ScrollArea：表格按行数撑高、只绘制可见行，表头钉住。
	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Table(c, &f.portTable, ui.TableSpec{
			Source:  &portSource{rows: rows},
			Columns: columns,
			Striped: true,
		})
	})
}

// routesView 是路由表（只读）。
func (f *Feature) routesView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("net.routesReadOnly")).FontSize(11).Muted()
		ui.Spacer(c)
		if ui.Button(c, i18n.T("net.refresh")).Outline().Clicked() {
			f.refreshRoutes()
		}
	})

	f.errorBar(c, &f.routeErr)
	if len(f.routes) == 0 {
		empty.View(c, empty.Spec{Icon: kit.IconEmptyInbox, Boxed: true, Title: i18n.T("net.noRoute")}, nil).
			Grow(1).FillWidth()
		return
	}

	columns := []ui.TableColumn{
		{Title: i18n.T("net.col.destination"), Width: 180},
		{Title: i18n.T("net.col.mask"), Width: 90},
		{Title: i18n.T("net.col.gateway"), Width: 160},
		{Title: i18n.T("net.col.interface"), Width: 160},
		{Title: i18n.T("net.col.metric"), Width: 80, Alignment: ui.TableAlignRight},
		{Title: i18n.T("net.col.origin")},
	}
	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Table(c, &f.routeTable, ui.TableSpec{
			Source:  &routeSource{rows: &f.routes},
			Columns: columns,
			Striped: true,
		})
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

// refreshPorts 枚举端口并反查进程名。
//
// 有窗口时走 goroutine + Post；没有窗口（测试、截图）时同步执行。
func (f *Feature) refreshPorts() {
	if !f.portBusy.CompareAndSwap(false, true) {
		return
	}
	collect := func() ([]portRow, error) {
		entries, err := platform.ListPorts()
		if err != nil {
			return nil, err
		}
		// 进程名一次枚举就够：端口行可能有几百条，逐条查进程会慢十倍。
		names := map[uint32]string{}
		if procs, procErr := platform.ListProcesses(); procErr == nil {
			for _, p := range procs {
				names[p.PID] = p.Name
			}
		}
		rows := make([]portRow, 0, len(entries))
		for _, e := range entries {
			rows = append(rows, portRow{PortEntry: e, ProcName: names[e.PID]})
		}
		sortPorts(rows)
		return rows, nil
	}
	apply := func(rows []portRow, err error) {
		f.portBusy.Store(false)
		if err != nil {
			f.portErr = kit.Humanize(err)
			f.invalidate()
			return
		}
		f.portErr = ""
		f.ports = rows
		f.invalidate()
	}

	if f.app == nil {
		apply(collect())
		return
	}
	go func() {
		rows, err := collect()
		f.post(func() { apply(rows, err) })
	}()
}

// refreshRoutes 枚举路由表。
//
// 有窗口时走 goroutine + Post；没有窗口（测试、截图）时同步执行。
func (f *Feature) refreshRoutes() {
	if !f.routeBusy.CompareAndSwap(false, true) {
		return
	}
	apply := func(routes []platform.RouteEntry, err error) {
		f.routeBusy.Store(false)
		if err != nil {
			f.routeErr = kit.Humanize(err)
			f.invalidate()
			return
		}
		f.routeErr = ""
		sortRoutes(routes)
		f.routes = routes
		f.invalidate()
	}

	if f.app == nil {
		apply(platform.ListRoutes())
		return
	}
	go func() {
		routes, err := platform.ListRoutes()
		f.post(func() { apply(routes, err) })
	}()
}

// filterPorts 按端口/地址/进程名过滤，并可只保留监听态。
func filterPorts(rows []portRow, query string, listenOnly bool) []portRow {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]portRow, 0, len(rows))
	for _, row := range rows {
		if listenOnly && row.State != "LISTEN" {
			continue
		}
		if q != "" {
			hay := strings.ToLower(row.Local + " " + row.Remote + " " + row.State + " " +
				row.Proto + " " + row.ProcName + " " + strconv.FormatUint(uint64(row.PID), 10))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, row)
	}
	return out
}

// sortPorts 按「端口号升序、协议名」排序，同端口把监听态排前面。
//
// 不按 PID 排：用户查端口时脑子里是「8080 被谁占了」，
// 端口号是主键，进程名只是附加信息。
func sortPorts(rows []portRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		pi, pj := portOf(rows[i].Local), portOf(rows[j].Local)
		if pi != pj {
			return pi < pj
		}
		if rows[i].Proto != rows[j].Proto {
			return rows[i].Proto < rows[j].Proto
		}
		// 监听态优先（LISTEN 比 ESTABLISHED 更值得先看）。
		if (rows[i].State == "LISTEN") != (rows[j].State == "LISTEN") {
			return rows[i].State == "LISTEN"
		}
		return rows[i].PID < rows[j].PID
	})
}

// portOf 从 "0.0.0.0:8080" 或 "[::]:443" 里取端口号，取不到返回 0。
func portOf(addr string) int {
	idx := strings.LastIndexByte(addr, ':')
	if idx < 0 || idx == len(addr)-1 {
		return 0
	}
	port, err := strconv.Atoi(addr[idx+1:])
	if err != nil {
		return 0
	}
	return port
}

// sortRoutes 按「目的网段前缀长度升序（默认路由在前）、metric 升序」排序。
func sortRoutes(routes []platform.RouteEntry) {
	sort.SliceStable(routes, func(i, j int) bool {
		if routes[i].PrefixLen != routes[j].PrefixLen {
			return routes[i].PrefixLen < routes[j].PrefixLen
		}
		return routes[i].Metric < routes[j].Metric
	})
}

// maskOf 把前缀长度转成点分子网掩码。
func maskOf(prefix int) string {
	if prefix < 0 || prefix > 32 {
		return "—"
	}
	mask := net.CIDRMask(prefix, 32)
	return net.IP(mask).String()
}

// post 把回调送回窗口线程；没有 Application（测试）时直接执行。
func (f *Feature) post(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	f.app.Post(fn)
}

// invalidate 请求重绘。
func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}
