package proxy

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 分栏两栏最小宽度（Splitter 约束）。
const (
	minListWidth   = 260
	minDetailWidth = 380
)

// listPane 是左栏：域名列表 / 全部请求 两个 tab + 类型与状态筛选 + 虚拟列表 + 搜索框。
func (f *Feature) listPane(c ui.C, flows []Flow) {
	i18n := f.deps.I18n
	ui.Column(c).FillWidth().FillHeight().Children(func() {
		ui.Tabs(c, &f.listTab, []int{listTabHosts, listTabAll}, func(v int) string {
			if v == listTabHosts {
				return i18n.T("proxy.tab.hosts")
			}
			return i18n.Tf("proxy.tab.all", "n", strconv.Itoa(len(flows)))
		}).Line()

		var moreBtn ui.Box
		ui.Row(c).FillWidth().PadTop(6).Gap(6).Items(ui.Center).Children(func() {
			ui.Select(c, &f.typeFilter,
				[]int{typeAll, typeXHR, typeAsset, typeImage, typeDoc, typeOther},
				func(v int) string { return typeFilterLabel(i18n, v) })
			ui.Select(c, &f.statusFilter,
				[]int{statusAll, status2xx, status3xx, status4xx, status5xx, statusFail},
				func(v int) string { return statusFilterLabel(i18n, v) })
			ui.Spacer(c)
			label := i18n.T("proxy.more")
			moreBtn = ui.Button(c, label).Icon(kit.IconActionMore).Ghost().Small().
				IconOnly().Tooltip(label)
			if moreBtn.Clicked() {
				f.moreOpen = !f.moreOpen
			}
		})
		// ⋮ 菜单：复制选中 URL / 导出 HAR / 清空。
		ui.Menu(c, moreBtn, &f.moreOpen, func(menu *ui.MenuItems) {
			if menu.Item(i18n.T("proxy.menu.copyUrl")).Icon(kit.IconActionCopy).
				Disabled(f.selectedID == 0).Clicked() {
				f.copySelectedURL()
			}
			if menu.Item(i18n.T("proxy.menu.exportHar")).Icon(kit.IconActionExport).
				Disabled(f.store.Count() == 0).Clicked() {
				f.exportHAR()
			}
			menu.Separator()
			if menu.Item(i18n.T("proxy.clear")).Destructive().
				Disabled(f.store.Count() == 0).Clicked() {
				f.clearFlows()
			}
		})
		if f.hostFilter != "" {
			ui.Row(c).FillWidth().PadTop(4).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.Tf("proxy.filter.host", "host", f.hostFilter)).
					FontSize(11).Muted().Grow(1).Ellipsis()
				if ui.Button(c, i18n.T("proxy.filter.hostClear")).Ghost().Small().Clicked() {
					f.hostFilter = ""
					f.invalidate()
				}
			})
		}

		if f.listTab == listTabHosts {
			f.hostsList(c, flows)
		} else {
			f.flowList(c, flows)
		}

		ui.Row(c).FillWidth().PadTop(8).Items(ui.Center).Children(func() {
			search := ui.TextField(c, &f.search, "", i18n.T("proxy.search.placeholder")).
				FillWidth().Grow(1).Icon(kit.IconActionSearch)
			if ui.Shortcut(c, ui.Primary, "f") {
				search.RequestFocus()
			}
		})
	})
}

// filterFlows 按域名、类型、状态与搜索词过滤记录（输入已是最新在前）。
func (f *Feature) filterFlows(flows []Flow) []Flow {
	q := strings.ToLower(strings.TrimSpace(f.search))
	out := make([]Flow, 0, len(flows))
	for _, fl := range flows {
		if f.hostFilter != "" && !strings.EqualFold(fl.Host, f.hostFilter) {
			continue
		}
		if f.typeFilter != typeAll && contentKind(fl.Resp.ContentType) != f.typeFilter {
			continue
		}
		if !statusMatches(fl, f.statusFilter) {
			continue
		}
		if q != "" && !flowMatches(fl, q) {
			continue
		}
		out = append(out, fl)
	}
	return out
}

// statusMatches 判断记录是否落在状态筛选档位内。
func statusMatches(fl Flow, status int) bool {
	switch status {
	case statusAll:
		return true
	case statusFail:
		return fl.Status == 0
	case status2xx:
		return fl.Status >= 200 && fl.Status < 300
	case status3xx:
		return fl.Status >= 300 && fl.Status < 400
	case status4xx:
		return fl.Status >= 400 && fl.Status < 500
	case status5xx:
		return fl.Status >= 500 && fl.Status < 600
	default:
		return true
	}
}

// flowMatches 搜索匹配 URL、方法、状态码或失败原因（q 已小写）。
func flowMatches(fl Flow, q string) bool {
	if strings.Contains(strings.ToLower(fl.URL), q) {
		return true
	}
	if strings.Contains(strings.ToLower(fl.Method), q) {
		return true
	}
	if fl.Status > 0 && strings.Contains(strconv.Itoa(fl.Status), q) {
		return true
	}
	return fl.Err != "" && strings.Contains(strings.ToLower(fl.Err), q)
}

// flowList 是「全部请求」列表：最新在最上面，选中项用 Flow ID 跨帧追踪。
func (f *Feature) flowList(c ui.C, flows []Flow) {
	i18n := f.deps.I18n
	rows := f.filterFlows(flows)
	if len(rows) == 0 {
		msg := i18n.T("proxy.flow.noRequests")
		if len(flows) > 0 {
			msg = i18n.T("proxy.list.emptyFiltered")
		}
		ui.Column(c).FillWidth().Grow(1).Center().Children(func() {
			ui.Text(c, msg).FontSize(12).Muted()
		})
		return
	}
	// Key 用 Flow ID：新记录从顶部插入时，选中的行跟着记录走而不是跟着行号走。
	f.list.Key = func(i int) int { return int(rows[i].ID) }
	f.list.Label = func(i int) string { return rows[i].Method + " " + rows[i].URL }
	ui.List(c, &f.list, len(rows), func(lr ui.ListRow) {
		f.flowRow(c, lr, rows[lr.Index])
	}).Grow(1).FillWidth()
	if f.list.Changed() {
		if sel := f.list.Selected(); sel >= 0 && sel < len(rows) {
			f.selectedID = rows[sel].ID
		}
	}
	if sel, ok := f.list.Submitted(); ok && sel >= 0 && sel < len(rows) {
		f.selectedID = rows[sel].ID
	}
}

// flowRow 画一条请求：方法、host/path、状态码与耗时。
func (f *Feature) flowRow(c ui.C, lr ui.ListRow, fl Flow) {
	theme := c.Theme()
	row := lr.Element.FillWidth().Height(40).PadX(8).Gap(8).Items(ui.Center).Radius(6)
	if fl.ID == f.selectedID {
		row = row.Background(theme.Secondary)
	} else {
		row = row.Hover(ui.Look{}.Background(theme.Hover))
	}
	row.Children(func() {
		ui.Text(lr.C, fl.Method).FontSize(9.5).Bold().Mono().
			Color(methodColor(theme, fl.Method)).Width(40)
		ui.Text(lr.C, flowTarget(fl)).FontSize(12).Grow(1).Ellipsis()
		status, color := flowStatusLabel(theme, f.deps.I18n, fl)
		ui.Text(lr.C, status).FontSize(10.5).Bold().Mono().Color(color)
		ui.Text(lr.C, formatDuration(fl.Duration)).FontSize(10).Mono().Muted()
	})
}

// flowTarget 是列表行里的 host+path（隧道请求只有 host）。
func flowTarget(fl Flow) string {
	if fl.Tunnel {
		return fl.Host
	}
	return fl.Host + fl.Path
}

// methodColor 给方法徽标着色（全部取主题令牌）。
func methodColor(t *gfx.Theme, method string) gfx.Color {
	switch method {
	case http.MethodGet:
		return t.Primary
	case http.MethodPost:
		return t.Success
	case http.MethodPut, http.MethodPatch:
		return t.Warning
	case http.MethodDelete:
		return t.Danger
	default:
		return t.MutedForeground
	}
}

// flowStatusLabel 返回列表里的状态文字与颜色：成功码、错误码、失败或隧道。
func flowStatusLabel(t *gfx.Theme, i18n *kit.I18n, fl Flow) (string, gfx.Color) {
	if fl.Status == 0 {
		switch {
		case fl.Err != "":
			return i18n.T("proxy.flow.failed"), t.Danger
		case fl.Tunnel:
			return i18n.T("proxy.flow.tunnel"), t.MutedForeground
		default:
			return "—", t.MutedForeground
		}
	}
	code := strconv.Itoa(fl.Status)
	switch {
	case fl.Status == http.StatusSwitchingProtocols:
		return code, t.Primary
	case fl.Status >= 200 && fl.Status < 300:
		return code, t.Success
	case fl.Status >= 300 && fl.Status < 400:
		return code, t.Primary
	case fl.Status >= 400 && fl.Status < 500:
		return code, t.Warning
	default:
		return code, t.Danger
	}
}

// typeFilterLabel 是「类型」下拉的选项文案；未选时显示「全部类型」。
func typeFilterLabel(i18n *kit.I18n, v int) string {
	switch v {
	case typeXHR:
		return i18n.T("proxy.filter.typeXHR")
	case typeAsset:
		return i18n.T("proxy.filter.typeAsset")
	case typeImage:
		return i18n.T("proxy.filter.typeImage")
	case typeDoc:
		return i18n.T("proxy.filter.typeDoc")
	case typeOther:
		return i18n.T("proxy.filter.typeOther")
	default:
		return i18n.T("proxy.filter.typeAll")
	}
}

// statusFilterLabel 是「状态」下拉的选项文案；未选时显示「全部状态」。
func statusFilterLabel(i18n *kit.I18n, v int) string {
	switch v {
	case status2xx:
		return i18n.T("proxy.filter.status2xx")
	case status3xx:
		return i18n.T("proxy.filter.status3xx")
	case status4xx:
		return i18n.T("proxy.filter.status4xx")
	case status5xx:
		return i18n.T("proxy.filter.status5xx")
	case statusFail:
		return i18n.T("proxy.filter.statusFail")
	default:
		return i18n.T("proxy.filter.statusAll")
	}
}

// hostStat 是域名列表的一行：主机名与请求条数。
type hostStat struct {
	Host  string
	Count int
}

// aggregateHosts 按 host 聚合计数（条数多的在前，同数按名字）。
func aggregateHosts(flows []Flow) []hostStat {
	index := make(map[string]int, 8)
	out := make([]hostStat, 0, 8)
	for _, fl := range flows {
		host := fl.Host
		if i, ok := index[host]; ok {
			out[i].Count++
			continue
		}
		index[host] = len(out)
		out = append(out, hostStat{Host: host, Count: 1})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Host < out[j].Host
	})
	return out
}

// hostsList 是「域名列表」tab：点击某个 host 后切回全部请求并只看该域名。
func (f *Feature) hostsList(c ui.C, flows []Flow) {
	i18n := f.deps.I18n
	stats := aggregateHosts(flows)
	if len(stats) == 0 {
		ui.Column(c).FillWidth().Grow(1).Center().Children(func() {
			ui.Text(c, i18n.T("proxy.hosts.empty")).FontSize(12).Muted()
		})
		return
	}
	theme := c.Theme()
	f.hosts.Key = func(i int) int { return i + 1 }
	f.hosts.Label = func(i int) string { return stats[i].Host }
	f.hosts.NoTypeahead = true
	ui.List(c, &f.hosts, len(stats), func(lr ui.ListRow) {
		st := stats[lr.Index]
		row := lr.Element.FillWidth().Height(36).PadX(8).Gap(8).Items(ui.Center).Radius(6)
		if strings.EqualFold(st.Host, f.hostFilter) {
			row = row.Background(theme.Secondary)
		} else {
			row = row.Hover(ui.Look{}.Background(theme.Hover))
		}
		host := st.Host
		ui.ContextMenu(c, row, func(menu *ui.MenuItems) {
			if menu.Item(i18n.T("proxy.host.copy")).Icon(kit.IconActionCopy).Clicked() {
				f.copyHost(host)
			}
			if menu.Item(i18n.T("proxy.host.only")).Clicked() {
				f.onlyHost(host)
			}
		})
		row.Children(func() {
			ui.Text(lr.C, host).FontSize(12).Mono().Grow(1).Ellipsis()
			ui.Text(lr.C, strconv.Itoa(st.Count)).FontSize(10.5).Mono().Muted()
		})
	}).Grow(1).FillWidth()
	if f.hosts.Changed() {
		if sel := f.hosts.Selected(); sel >= 0 && sel < len(stats) {
			f.hostFilter = stats[sel].Host
			f.listTab = listTabAll
			f.invalidate()
		}
	}
}

// removeSelected 移除当前选中的记录（Delete 快捷键）；只删这一条，不影响抓包。
func (f *Feature) removeSelected() {
	if f.selectedID == 0 {
		return
	}
	if f.store.Remove(f.selectedID) {
		f.selectedID = 0
		f.invalidate()
	}
}

// copySelectedURL 复制选中记录的完整 URL。
func (f *Feature) copySelectedURL() {
	fl, ok := f.store.Get(f.selectedID)
	if !ok {
		return
	}
	i18n := f.deps.I18n
	if err := clip.SetClipboardText(fl.URL); err != nil {
		f.toaster.Show(i18n.Tf("proxy.menu.copyFailed", "err", err.Error()), "", ui.ToastError)
		return
	}
	f.toaster.Show(i18n.T("proxy.menu.copied"), "", ui.ToastSuccess)
	f.invalidate()
}

// copyHost 复制域名（域名列表右键菜单）。
func (f *Feature) copyHost(host string) {
	if err := clip.SetClipboardText(host); err != nil {
		f.toaster.Show(f.deps.I18n.Tf("proxy.menu.copyFailed", "err", err.Error()), "", ui.ToastError)
		return
	}
	f.toaster.Show(f.deps.I18n.T("proxy.host.copied"), "", ui.ToastSuccess)
	f.invalidate()
}

// onlyHost 只看某个域名：切回全部请求并设置域名筛选（域名列表右键菜单）。
func (f *Feature) onlyHost(host string) {
	f.hostFilter = host
	f.listTab = listTabAll
	f.invalidate()
}
