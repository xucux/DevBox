package tools

import (
	"fmt"
	"strconv"

	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/kit"
)

// portCheckView 是远程端口检测页：参数一行 + 进度/摘要 + 结果表。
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
