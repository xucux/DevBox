package tools

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/kit"
)

// curlMethods 是方法下拉的候选。curl 允许任意方法，这里只列常用的，
// 输入其它方法可以在命令行里用 -X 指定。
var curlMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

// curlView 是 cURL 请求页：请求面板 + 历史两个 tab。
func (f *Feature) curlView(c ui.C) {
	if !f.curl.loaded {
		f.curl.loaded = true
		if f.curl.method == "" {
			f.curl.method = "GET"
		}
		if f.curl.timeoutS <= 0 {
			f.curl.timeoutS = curlDefaultTimeoutS
		}
		f.loadCurlHistory()
	}
	i18n := f.deps.I18n

	tabs := []int{curlTabRequest, curlTabHistory}
	ui.Tabs(c, &f.curl.tab, tabs, func(v int) string {
		if v == curlTabHistory {
			return i18n.T("tools.curl.tab.history")
		}
		return i18n.T("tools.curl.tab.request")
	}).Line()

	if f.curl.tab == curlTabHistory {
		f.curlHistoryView(c)
		return
	}
	f.curlRequestView(c)
}

// curlRequestView 是请求面板：上半粘贴解析、下半请求/响应两栏。
func (f *Feature) curlRequestView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.curl.err)

	ui.Row(c).FillWidth().Gap(8).Children(func() {
		ui.TextArea(c, &f.curl.cmd, i18n.T("tools.curl.paste"), i18n.T("tools.curl.pastePlaceholder")).
			FillWidth().Grow(1).Height(74).Mono()
		ui.Column(c).Gap(6).Justify(ui.End).Children(func() {
			if ui.Button(c, i18n.T("tools.curl.parse")).Clicked() {
				f.parseCurlPanel()
			}
			if ui.Button(c, i18n.T("tools.curl.clearPaste")).Ghost().Small().Clicked() {
				f.curl.cmd, f.curl.parseErr, f.curl.notes = "", "", nil
			}
		})
	})

	if f.curl.parseErr != "" {
		ui.Text(c, f.curl.parseErr).FontSize(11).Color(c.Theme().Danger)
	} else if len(f.curl.notes) > 0 {
		ui.Paragraph(c, i18n.T("tools.curl.notes")+" "+strings.Join(f.curl.notes, "；"), 2).
			FontSize(10).Muted()
	}
	ui.Text(c, i18n.T("tools.curl.pasteHint")).FontSize(10).Muted()
	ui.Divider(c)

	ui.Row(c).FillWidth().Grow(1).Gap(16).Children(func() {
		ui.Column(c).Width(380).FillHeight().Gap(6).Children(func() {
			ui.TextField(c, &f.curl.urlText, "", i18n.T("tools.curl.urlPlaceholder")).FillWidth().Mono()

			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.curl.method")).FontSize(11).Muted()
				ui.Select(c, &f.curl.method, curlMethodOptions(f.curl.method), nil)
				ui.Text(c, i18n.T("tools.curl.timeout")).FontSize(11).Muted()
				ui.Select(c, &f.curl.timeoutS, curlTimeoutOptions(f.curl.timeoutS), func(v int) string {
					return fmt.Sprintf("%ds", v)
				})
				ui.Spacer(c)
				if ui.Button(c, i18n.T("tools.curl.send")).Loading(f.curl.sending).Clicked() {
					f.sendCurl()
				}
			})

			ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
				ui.Checkbox(c, &f.curl.insecure, i18n.T("tools.curl.insecure"))
				ui.Checkbox(c, &f.curl.follow, i18n.T("tools.curl.follow"))
				ui.Checkbox(c, &f.curl.compress, i18n.T("tools.curl.compress"))
			})
			ui.TextField(c, &f.curl.proxy, "", i18n.T("tools.curl.proxyPlaceholder")).FillWidth().Mono()

			ui.Text(c, i18n.T("tools.curl.headers")).FontSize(11).Muted()
			ui.TextArea(c, &f.curl.headersText, "", "Content-Type: application/json").
				FillWidth().Height(110).Mono()

			ui.Text(c, i18n.T("tools.curl.body")).FontSize(11).Muted()
			ui.TextArea(c, &f.curl.bodyText, "", i18n.T("tools.curl.bodyPlaceholder")).
				FillWidth().Grow(1).Mono()
			if len(f.curl.form) > 0 {
				ui.Text(c, i18n.Tf("tools.curl.formFields", "n", strconv.Itoa(len(f.curl.form)))).
					FontSize(10).Muted()
			}
		})

		ui.Divider(c)
		f.curlResponseView(c)
	})
}

// curlResponseView 是响应区：状态行 + 头 + 体。
func (f *Feature) curlResponseView(c ui.C) {
	i18n := f.deps.I18n
	res := f.curl.resp

	ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("tools.curl.response")).FontSize(12).Bold()
			if res != nil {
				ui.Text(c, res.statusLine()).FontSize(12).Bold().Color(curlStatusColor(*c.Theme(), res.Status))
				ui.Text(c, fmt.Sprintf("%d ms · %s", res.ElapsedMS, curlBytes(res.Size))).
					FontSize(11).Muted()
				if res.Truncated {
					ui.Text(c, i18n.T("tools.curl.truncated")).FontSize(10).Color(c.Theme().Warning)
				}
				if res.BodyCut {
					ui.Text(c, i18n.T("tools.curl.bodyCut")).FontSize(10).Color(c.Theme().Warning)
				}
			}
			ui.Spacer(c)
			if res != nil {
				if ui.Checkbox(c, &f.curl.pretty, i18n.T("tools.curl.pretty")).Changed() {
					f.syncCurlResponseText()
				}
				if ui.Button(c, i18n.T("tools.curl.copyHeaders")).Icon(kit.IconActionCopy).Ghost().Small().Clicked() {
					f.copyText(curlHeadersText(res.Headers), &f.curl.err)
				}
				if ui.Button(c, i18n.T("tools.curl.copyBody")).Outline().Small().Clicked() {
					f.copyText(prettyOrRaw(res, f.curl.pretty), &f.curl.err)
				}
			}
		})
		if res == nil {
			ui.Text(c, i18n.T("tools.curl.noResponse")).FontSize(11).Muted()
			return
		}

		ui.Text(c, i18n.T("tools.curl.responseHeaders")).FontSize(11).Muted()
		ui.TextArea(c, &f.curl.respHeaders, "", "").FillWidth().Height(100).Mono().ReadOnly(true)

		ui.Text(c, i18n.T("tools.curl.responseBody")).FontSize(11).Muted()
		ui.TextArea(c, &f.curl.respBody, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
	})
}

// curlHistoryView 是历史列表。
func (f *Feature) curlHistoryView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.Tf("tools.curl.historyCount", "n", strconv.Itoa(len(f.curl.history)))).
			FontSize(12).Bold()
		ui.Text(c, i18n.T("tools.curl.historyHint")).FontSize(10).Muted()
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.curl.historyClear")).Icon(kit.IconActionDelete).DestructiveOutline().
			Small().Disabled(len(f.curl.history) == 0 && f.curl.histErr == "").Clicked() {
			f.clearCurlHistory()
		}
	})
	if f.curl.histErr != "" {
		ui.Text(c, f.curl.histErr).FontSize(11).Color(c.Theme().Danger)
	}

	if len(f.curl.history) == 0 {
		empty.View(c, empty.Spec{Icon: kit.IconEmptyInbox, Boxed: true, Title: i18n.T("tools.curl.historyEmpty")}, nil).
			Grow(1).FillWidth()
		return
	}

	columns := []ui.TableColumn{
		{Title: i18n.T("tools.curl.col.time"), Width: 150},
		{Title: i18n.T("tools.curl.col.method"), Width: 80},
		{Title: i18n.T("tools.curl.col.status"), Width: 80},
		{Title: i18n.T("tools.curl.col.latency"), Width: 100},
		{Title: i18n.T("tools.curl.col.url")},
	}
	table := ui.Table(c, &f.curl.histTable, ui.TableSpec{
		Source:  &curlHistorySource{rows: f.curl.history, errLabel: i18n.T("tools.curl.col.failed")},
		Columns: columns,
		Striped: true,
	})
	if row, ok := table.RowClicked(); ok && row >= 0 && row < len(f.curl.history) {
		f.replayCurlHistory(f.curl.history[row])
	}
}

// curlMethodOptions 保证下拉里一定有当前值：curl 允许任意方法（-X PURGE），
// 不在候选表里的值要临时补进选项，否则下拉会显示成空。
func curlMethodOptions(current string) []string {
	current = strings.ToUpper(strings.TrimSpace(current))
	if current == "" {
		return curlMethods
	}
	for _, method := range curlMethods {
		if method == current {
			return curlMethods
		}
	}
	return append([]string{current}, curlMethods...)
}

// curlTimeoutOptions 同上：解析出来的 --max-time 可能不在候选里（例如 7s）。
func curlTimeoutOptions(current int) []int {
	options := []int{5, 10, 15, 30, 60, 120}
	if current <= 0 {
		return options
	}
	for _, value := range options {
		if value == current {
			return options
		}
	}
	options = append(options, current)
	sort.Ints(options)
	return options
}

// curlHistorySource 是历史表的 ui.Table 数据源。
type curlHistorySource struct {
	rows     []curlHistoryEntry
	errLabel string
}

// Len 返回行数。
func (s *curlHistorySource) Len() int { return len(s.rows) }

// Cell 返回单元格文本。
func (s *curlHistorySource) Cell(row, col int) string {
	if row < 0 || row >= len(s.rows) {
		return ""
	}
	e := s.rows[row]
	switch col {
	case 0:
		return e.at().Format("2006-01-02 15:04:05")
	case 1:
		return e.Method
	case 2:
		if e.Err != "" {
			return s.errLabel
		}
		return strconv.Itoa(e.Status)
	case 3:
		return fmt.Sprintf("%d ms", e.ElapsedMS)
	case 4:
		return e.URL
	}
	return ""
}

// statusLine 是「200 OK」这样的一行。
func (r *curlResult) statusLine() string {
	if r == nil {
		return ""
	}
	if r.StatusText == "" {
		return strconv.Itoa(r.Status)
	}
	return fmt.Sprintf("%d %s", r.Status, r.StatusText)
}

// curlStatusColor 按状态码给一个颜色（2xx 成功、3xx 提示、4xx/5xx 危险）。
func curlStatusColor(theme gfx.Theme, status int) gfx.Color {
	switch {
	case status >= 200 && status < 300:
		return theme.Success
	case status >= 300 && status < 400:
		return theme.Warning
	case status >= 400:
		return theme.Danger
	}
	return theme.Foreground
}

// curlHeadersText 把响应头拼成可复制的多行文本。
func curlHeadersText(headers []curlHeader) string {
	lines := make([]string, 0, len(headers))
	for _, h := range headers {
		lines = append(lines, h.Name+": "+h.Value)
	}
	return strings.Join(lines, "\n")
}

// curlBytes 把字节数换成好读的尺寸。
func curlBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	for _, suffix := range []string{"KB", "MB", "GB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.1f TB", value/unit)
}
