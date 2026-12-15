package tools

import (
	"fmt"
	"strconv"

	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/kit"
)

// portCheckView 是远程端口检测页：检测 / 历史两个 tab。
func (f *Feature) portCheckView(c ui.C) {
	i18n := f.deps.I18n
	if !f.pc.loaded {
		f.pc.loaded = true
		if f.pc.host == "" {
			f.pc.host = "127.0.0.1"
		}
		if f.pc.ports == "" {
			f.pc.ports = "22,80,443,3306,6379"
		}
		if f.pc.timeoutS <= 0 {
			f.pc.timeoutS = 3
		}
		f.loadPortHistory()
	}

	ui.Tabs(c, &f.pc.tab, []int{portTabCheck, portTabHistory}, func(tab int) string {
		if tab == portTabHistory {
			return i18n.T("tools.port.tab.history")
		}
		return i18n.T("tools.port.tab.check")
	}).Line()
	if f.pc.tab == portTabHistory {
		f.portHistoryView(c)
		return
	}

	f.errorBar(c, &f.pc.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		host := ui.TextField(c, &f.pc.host, "", i18n.T("tools.port.hostPlaceholder")).Grow(2)
		if host.Submitted() {
			f.runPortCheck()
		}
		ports := ui.TextField(c, &f.pc.ports, "", i18n.T("tools.port.portsPlaceholder")).Grow(3).Mono()
		if ports.Submitted() {
			f.runPortCheck()
		}
		ui.Text(c, i18n.T("tools.port.timeout")).FontSize(11).Muted()
		ui.Select(c, &f.pc.timeoutS, []int{1, 2, 3, 5, 10}, func(v int) string {
			return fmt.Sprintf("%ds", v)
		})
		ui.Checkbox(c, &f.pc.banner, i18n.T("tools.port.banner"))
		if ui.Button(c, i18n.T("tools.port.check")).Loading(f.pc.checking).Clicked() {
			f.runPortCheck()
		}
	})
	// 快捷添加：选应用预设把端口并入输入框；仍可手动改/删。
	if f.pc.preset == "" {
		f.pc.preset = portPresets[0].ID
	}
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.port.quickAdd")).FontSize(11).Muted()
		ui.Select(c, &f.pc.preset, portPresetIDs(), portPresetLabel).Width(224)
		if ui.Button(c, i18n.T("tools.port.quickAdd.button")).Icon(kit.IconActionPlus).
			Outline().Small().Clicked() {
			f.addPresetPorts()
		}
		ui.Text(c, i18n.T("tools.port.quickAdd.hint")).FontSize(10).Muted()
	})
	ui.Text(c, i18n.T("tools.port.hint")).FontSize(10).Muted()

	switch {
	case f.pc.checking:
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.Tf("tools.port.progress", "done", strconv.Itoa(f.pc.done), "total", strconv.Itoa(f.pc.total))).
				FontSize(11).Muted()
		})
	case f.pc.done > 0:
		ui.Row(c).FillWidth().Gap(14).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.Tf("tools.port.summary",
				"open", strconv.Itoa(f.pc.open),
				"total", strconv.Itoa(f.pc.total),
				"ms", strconv.FormatInt(f.pc.elapsed, 10))).FontSize(12).Bold()
			ui.Text(c, i18n.T("tools.port.legend")).FontSize(10).Muted()
		})
	}

	if len(f.pc.rows) == 0 {
		title := i18n.T("tools.port.empty")
		if f.pc.checking {
			title = i18n.T("tools.port.running")
		}
		empty.View(c, empty.Spec{Icon: kit.IconEmptyInbox, Boxed: true, Title: title}, nil).
			Grow(1).FillWidth()
		return
	}

	columns := []ui.TableColumn{
		{Title: i18n.T("tools.port.col.port"), Width: 70},
		{Title: i18n.T("tools.port.col.status"), Width: 100},
		{Title: i18n.T("tools.port.col.latency"), Width: 90},
		{Title: i18n.T("tools.port.col.service"), Width: 150},
		{Title: i18n.T("tools.port.col.banner")},
	}
	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Table(c, &f.pc.table, ui.TableSpec{
			Source:  &portCheckSource{rows: f.pc.rows, statusf: i18n.T},
			Columns: columns,
			Striped: true,
			// 端口表最多 1024 行，虚拟化后滚动开销很小。
		})
	})
}

// portHistoryView 是检测历史列表：点一行把参数回填到检测页。
func (f *Feature) portHistoryView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.Tf("tools.port.historyCount", "n", strconv.Itoa(len(f.pc.history)))).
			FontSize(12).Bold()
		ui.Text(c, i18n.T("tools.port.historyHint")).FontSize(10).Muted()
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.port.historyClear")).Icon(kit.IconActionDelete).DestructiveOutline().
			Small().Disabled(f.pc.checking || len(f.pc.history) == 0).Clicked() {
			f.clearPortHistory()
		}
	})
	if f.pc.histErr != "" {
		ui.Text(c, f.pc.histErr).FontSize(11).Color(c.Theme().Danger)
	}

	if len(f.pc.history) == 0 {
		empty.View(c, empty.Spec{Icon: kit.IconEmptyInbox, Boxed: true, Title: i18n.T("tools.port.historyEmpty")}, nil).
			Grow(1).FillWidth()
		return
	}

	columns := []ui.TableColumn{
		{Title: i18n.T("tools.port.col.time"), Width: 140},
		{Title: i18n.T("tools.port.col.host"), Width: 140},
		{Title: i18n.T("tools.port.col.ports"), Width: 170},
		{Title: i18n.T("tools.port.col.result"), Width: 120},
		// 最后一列不设宽度：吃掉剩余空间，避免前面的列把后两列顶出可视区。
		{Title: i18n.T("tools.port.col.latency")},
	}
	table := ui.Table(c, &f.pc.histTable, ui.TableSpec{
		Source: &portHistorySource{
			rows: f.pc.history,
			resultf: func(e portHistoryEntry) string {
				return i18n.Tf("tools.port.historyResult",
					"open", strconv.Itoa(e.Open),
					"total", strconv.Itoa(e.Total),
				)
			},
		},
		Columns: columns,
		Striped: true,
	})
	if row, ok := table.RowClicked(); ok && !f.pc.checking && row >= 0 && row < len(f.pc.history) {
		f.applyPortHistory(f.pc.history[row])
	}
}
