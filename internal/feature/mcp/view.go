package mcp

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/mcpkit"
)

// View 声明整页：连接条 + 左列表 + 右详情 + 底部日志。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.loaded = true
		if f.deps.Cfg != nil && f.headersText == "" && len(f.deps.Cfg.MCP.Servers) > 0 {
			// 用最近用过的服务器回填地址与头，省得每次重填 token。
			// 注册表由 AI 助手「MCP 服务」页维护，这里只读。
			server := f.deps.Cfg.MCP.Servers[0]
			for _, candidate := range f.deps.Cfg.MCP.Servers {
				if candidate.LastUsed.After(server.LastUsed) {
					server = candidate
				}
			}
			if f.url == "" {
				f.url = server.URL
			}
			f.headersText = formatHeaderLines(server.Headers)
		}
	}
	ui.Column(c).Fill().Pad(kit.PagePad).Gap(8).Children(func() {
		f.connectBar(c)
		f.errorBar(c)
		ui.Divider(c)
		if f.logFull {
			f.logPanel(c, true)
		} else {
			ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
				f.leftPane(c)
				ui.Divider(c)
				f.detailPane(c)
			})
			f.logPanel(c, false)
		}
	})
	ui.Toasts(c, &f.toaster)
}

// connectBar 是顶部一行：标题/状态 + 传输 + 地址 + 连接 + 历史 + 设置。
func (f *Feature) connectBar(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, i18n.T("mcp.title")).FontSize(16).Bold()
			status := i18n.T("mcp.subtitle")
			switch {
			case f.connecting:
				status = i18n.T("mcp.connecting")
			case f.connected:
				status = f.summary()
			}
			ui.Text(c, status).FontSize(10).Muted().Ellipsis()
		})
		ui.Spacer(c)
		ui.Select(c, &f.transport,
			[]mcpkit.TransportKind{mcpkit.TransportAuto, mcpkit.TransportStream, mcpkit.TransportSSE},
			func(v mcpkit.TransportKind) string { return transportLabel(i18n, v) })
		url := ui.TextField(c, &f.url, "", i18n.T("mcp.urlPlaceholder")).Grow(1).Mono()
		if url.Submitted() {
			f.connect()
		}
		if f.connected || f.connecting {
			if ui.Button(c, i18n.T("mcp.disconnect")).Clicked() {
				f.disconnect()
			}
		} else if ui.Button(c, i18n.T("mcp.connect")).Clicked() {
			f.connect()
		}
		if f.connected {
			if ui.Button(c, i18n.T("mcp.ping")).Ghost().Small().Clicked() {
				f.ping()
			}
		}

		history := ui.Button(c, i18n.T("mcp.history")).Ghost().Small()
		if f.historyOpen {
			history = history.Outline()
		}
		if history.Clicked() {
			f.historyOpen = !f.historyOpen
			f.settingsOpen = false
		}
		ui.Popover(c, history, &f.historyOpen, ui.PopoverSpec{Width: 340, Align: ui.End}, func() {
			f.historyPanel(c)
		})

		settings := ui.Button(c, i18n.T("mcp.settings")).Ghost().Small()
		if f.settingsOpen {
			settings = settings.Outline()
		}
		if settings.Clicked() {
			f.settingsOpen = !f.settingsOpen
			f.historyOpen = false
		}
		ui.Popover(c, settings, &f.settingsOpen, ui.PopoverSpec{Width: 380, Align: ui.End}, func() {
			f.settingsPanel(c)
		})
	})
}

// errorBar 是错误条：给人话，并给「复制详情」。
func (f *Feature) errorBar(c ui.C) {
	if strings.TrimSpace(f.errText) == "" {
		return
	}
	ui.Row(c).FillWidth().Pad(6).Radius(6).Gap(8).Items(ui.Center).
		Background(c.Theme().Card).Border(1, c.Theme().Danger).Children(func() {
		ui.Text(c, f.errText).FontSize(11).Color(c.Theme().Danger).Grow(1)
		if ui.Button(c, f.deps.I18n.T("common.copyDetails")).Ghost().Small().Clicked() {
			f.copyText(f.errText)
		}
		if ui.Button(c, f.deps.I18n.T("common.close")).Ghost().Small().Clicked() {
			f.errText = ""
		}
	})
}

// leftPane 是左栏：工具 / 资源 / 提示词三个子列表。
func (f *Feature) leftPane(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).Width(250).FillHeight().Gap(6).Children(func() {
		ui.Choice(c, &f.sideTab, []sideTab{sideTools, sideResources, sidePrompts}, func(v sideTab) string {
			switch v {
			case sideResources:
				return i18n.T("mcp.side.resources")
			case sidePrompts:
				return i18n.T("mcp.side.prompts")
			default:
				return i18n.T("mcp.side.tools")
			}
		}).Small()
		switch f.sideTab {
		case sideResources:
			f.resourceList(c)
		case sidePrompts:
			f.promptListPane(c)
		default:
			f.toolSidebar(c)
		}
	})
}

// toolSidebar 是工具列表：搜索 + 虚拟化列表 + 计数。
func (f *Feature) toolSidebar(c ui.C) {
	i18n := f.deps.I18n
	ui.TextField(c, &f.query, "", i18n.T("mcp.tools.search")).FillWidth()
	switch {
	case f.connecting:
		ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.T("mcp.tools.loading")).FontSize(11).Muted()
		})
		return
	case !f.connected:
		ui.Text(c, i18n.T("mcp.tools.connectFirst")).FontSize(11).Muted().Pad(4)
		return
	}
	tools := f.visibleTools()
	if len(tools) == 0 {
		ui.Text(c, i18n.T("mcp.tools.empty")).FontSize(11).Muted().Pad(4)
		return
	}
	theme := c.Theme()
	ui.List(c, &f.toolList, len(tools), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(tools) {
			return
		}
		tool := tools[row.Index]
		row.Element.PadY(1).FillWidth()
		row.Element.Children(func() {
			cc := row.C.Key("mcp.tool." + tool.Name)
			item := ui.Column(cc).FillWidth().PadX(8).PadY(6).Radius(6).Gap(2).
				Hit(ui.ID(cc), tool.Name).Hover(ui.Look{}.Background(theme.Hover))
			if tool.Name == f.selected {
				item = item.Background(theme.Secondary)
			}
			clicked := item.Clicked()
			item.Children(func() {
				ui.Text(cc, tool.Display()).FontSize(12).Bold().Ellipsis()
				if desc := strings.TrimSpace(tool.Description); desc != "" {
					ui.Paragraph(cc, desc, 2).FontSize(10).Muted()
				}
			})
			if clicked {
				f.selectTool(tool.Name)
			}
		})
	}).Grow(1).FillWidth()
	ui.Text(c, i18n.Tf("mcp.tools.count", "n", strconv.Itoa(len(tools)))).FontSize(10).Muted()
}

// resourceList 是资源列表。
func (f *Feature) resourceList(c ui.C) {
	i18n := f.deps.I18n
	switch {
	case f.connecting:
		ui.Text(c, i18n.T("mcp.tools.loading")).FontSize(11).Muted().Pad(4)
		return
	case !f.connected:
		ui.Text(c, i18n.T("mcp.tools.connectFirst")).FontSize(11).Muted().Pad(4)
		return
	case len(f.resources) == 0:
		ui.Text(c, i18n.T("mcp.res.empty")).FontSize(11).Muted().Pad(4)
		return
	}
	theme := c.Theme()
	ui.List(c, &f.resList, len(f.resources), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(f.resources) {
			return
		}
		res := f.resources[row.Index]
		row.Element.PadY(1).FillWidth()
		row.Element.Children(func() {
			cc := row.C.Key("mcp.res." + res.URI)
			item := ui.Column(cc).FillWidth().PadX(8).PadY(5).Radius(6).Gap(2).
				Hit(ui.ID(cc), res.URI).Hover(ui.Look{}.Background(theme.Hover))
			if res.URI == f.selectedR {
				item = item.Background(theme.Secondary)
			}
			clicked := item.Clicked()
			item.Children(func() {
				ui.Text(cc, res.Display()).FontSize(12).Bold().Ellipsis()
				ui.Text(cc, res.URI).FontSize(9).Muted().Mono().Ellipsis()
			})
			if clicked {
				f.readResource(res.URI)
			}
		})
	}).Grow(1).FillWidth()
	ui.Text(c, i18n.Tf("mcp.res.count", "n", strconv.Itoa(len(f.resources)))).FontSize(10).Muted()
}

// promptListPane 是提示词列表。
func (f *Feature) promptListPane(c ui.C) {
	i18n := f.deps.I18n
	switch {
	case f.connecting:
		ui.Text(c, i18n.T("mcp.tools.loading")).FontSize(11).Muted().Pad(4)
		return
	case !f.connected:
		ui.Text(c, i18n.T("mcp.tools.connectFirst")).FontSize(11).Muted().Pad(4)
		return
	case len(f.prompts) == 0:
		ui.Text(c, i18n.T("mcp.prompt.empty")).FontSize(11).Muted().Pad(4)
		return
	}
	theme := c.Theme()
	ui.List(c, &f.promptList, len(f.prompts), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(f.prompts) {
			return
		}
		prompt := f.prompts[row.Index]
		row.Element.PadY(1).FillWidth()
		row.Element.Children(func() {
			cc := row.C.Key("mcp.prompt." + prompt.Name)
			item := ui.Column(cc).FillWidth().PadX(8).PadY(5).Radius(6).Gap(2).
				Hit(ui.ID(cc), prompt.Name).Hover(ui.Look{}.Background(theme.Hover))
			if prompt.Name == f.selectedP {
				item = item.Background(theme.Secondary)
			}
			clicked := item.Clicked()
			item.Children(func() {
				ui.Text(cc, prompt.Display()).FontSize(12).Bold().Ellipsis()
				if desc := strings.TrimSpace(prompt.Description); desc != "" {
					ui.Paragraph(cc, desc, 2).FontSize(10).Muted()
				}
			})
			if clicked {
				f.selectPrompt(prompt)
			}
		})
	}).Grow(1).FillWidth()
	ui.Text(c, i18n.Tf("mcp.prompt.count", "n", strconv.Itoa(len(f.prompts)))).FontSize(10).Muted()
}

// detailPane 是右侧：按左栏当前子列表切换内容。
func (f *Feature) detailPane(c ui.C) {
	switch f.sideTab {
	case sideResources:
		f.resourcePane(c)
	case sidePrompts:
		f.promptPane(c)
	default:
		f.toolDetail(c)
	}
}

// toolDetail 是选中工具的参数、调用按钮与结果。
func (f *Feature) toolDetail(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).Grow(1).FillHeight().Gap(8).Children(func() {
		if f.selected == "" {
			ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("mcp.detail.pick")).FontSize(12).Muted().Pad(24)
			})
			return
		}
		tool := f.toolByName(f.selected)
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, tool.Display()).FontSize(14).Bold()
			if tool.Display() != tool.Name {
				ui.Text(c, tool.Name).FontSize(10).Muted().Mono()
			}
			ui.Spacer(c)
			if tool.Annotations != nil {
				for _, key := range []string{"readOnlyHint", "destructiveHint", "idempotentHint"} {
					if value, ok := tool.Annotations[key].(bool); ok && value {
						ui.Badge(c, key).Secondary()
					}
				}
			}
			schemaLabel := i18n.T("mcp.detail.schema")
			if f.schemaOpen {
				schemaLabel = i18n.T("mcp.detail.hideSchema")
			}
			if ui.Button(c, schemaLabel).Ghost().Small().Clicked() {
				f.schemaOpen = !f.schemaOpen
			}
		})
		if desc := strings.TrimSpace(tool.Description); desc != "" {
			ui.Paragraph(c, desc, 3).FontSize(11).Muted()
		}
		if f.schemaOpen {
			ui.TextArea(c, &f.schemaText, "", "{}").FillWidth().Height(150).Mono().ReadOnly(true)
		}

		f.argsEditor(c)
		ui.Divider(c)
		f.resultView(c)
	})
}

// logPanel 是底部日志：标题行可折叠，展开后是虚拟化列表。
func (f *Feature) logPanel(c ui.C, full bool) {
	i18n := f.deps.I18n
	entries := f.logEntries()
	wrapper := ui.Column(c).FillWidth().Background(c.Theme().Card).Radius(8)
	if full {
		wrapper = wrapper.Grow(1)
	}
	wrapper.Children(func() {
		ui.Row(c).FillWidth().PadX(8).PadY(4).Gap(8).Items(ui.Center).Children(func() {
			label := i18n.Tf("mcp.log.title", "n", strconv.Itoa(len(entries)))
			if ui.Button(c, label).Ghost().Small().Clicked() {
				f.logOpen = !f.logOpen
			}
			ui.Spacer(c)
			if ui.Button(c, i18n.T("mcp.log.copy")).Ghost().Small().Clicked() {
				f.copyText(f.logsText())
			}
			if ui.Button(c, i18n.T("mcp.log.export")).Ghost().Small().Clicked() {
				f.exportLog()
			}
			if ui.Button(c, i18n.T("mcp.log.clear")).Ghost().Small().Clicked() {
				f.clearLogs()
			}
			fullLabel := i18n.T("mcp.log.fullscreen")
			if full {
				fullLabel = i18n.T("mcp.log.exitFullscreen")
			}
			if ui.Button(c, fullLabel).Ghost().Small().Clicked() {
				f.logFull = !f.logFull
				f.logOpen = true
			}
		})
		if !f.logOpen {
			return
		}
		if len(entries) == 0 {
			ui.Text(c, i18n.T("mcp.log.empty")).FontSize(10).Muted().Pad(6)
			return
		}
		// 新条目到达时自动贴底；用户往回翻时不抢位置（列表没有滚动事件，只在变长时贴底）。
		if len(entries) != f.logCount {
			f.logCount = len(entries)
			f.logList.ScrollToEnd()
		}
		theme := c.Theme()
		list := ui.List(c, &f.logList, len(entries), func(row ui.ListRow) {
			if row.Index < 0 || row.Index >= len(entries) {
				return
			}
			entry := entries[row.Index]
			row.Element.PadX(8).PadY(1).FillWidth()
			row.Element.Children(func() {
				color := theme.Foreground
				switch entry.Dir {
				case mcpkit.DirResponse:
					color = theme.MutedForeground
				case mcpkit.DirError:
					color = theme.Danger
				case mcpkit.DirNotify:
					color = theme.Primary
				}
				ui.Text(row.C, formatLogEntry(entry)).FontSize(10).Mono().Color(color).Ellipsis()
			})
		}).FillWidth()
		if full {
			list.Grow(1)
		} else {
			list.Height(150)
		}
	})
}

// exportLog 把日志写成 JSON 文件并提示路径。
func (f *Feature) exportLog() {
	path, err := f.exportLogs()
	if err != nil {
		f.errText = err.Error()
		f.invalidate()
		return
	}
	f.toaster.Show(f.deps.I18n.Tf("mcp.log.exported", "path", path), "", ui.ToastSuccess)
	f.invalidate()
}

// historyPanel 是「已配置服务器」弹层：按最近使用排序，取前 8 条。
//
// 数据源是 AI 助手「MCP 服务」页维护的注册表（config.mcp.servers）；
// 旧版的「最近 8 个」已单向迁移进去，这里不再有第二份记录。
func (f *Feature) historyPanel(c ui.C) {
	i18n := f.deps.I18n
	servers := []core.MCPServer(nil)
	if f.deps.Cfg != nil {
		servers = append(servers, f.deps.Cfg.MCP.Servers...)
		sort.SliceStable(servers, func(i, j int) bool {
			return servers[i].LastUsed.After(servers[j].LastUsed)
		})
		if len(servers) > 8 {
			servers = servers[:8]
		}
	}
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, i18n.T("mcp.history.title")).FontSize(11).Muted().Pad(4)
		if len(servers) == 0 {
			ui.Text(c, i18n.T("mcp.history.empty")).FontSize(11).Muted().Pad(6)
			return
		}
		theme := c.Theme()
		for index, server := range servers {
			cc := c.KeyInt(7200 + index)
			row := ui.Column(cc).FillWidth().PadX(8).PadY(5).Radius(6).Gap(1).
				Hit(ui.ID(cc), server.URL).Hover(ui.Look{}.Background(theme.Hover))
			clicked := row.Clicked()
			row.Children(func() {
				name := strings.TrimSpace(server.Name)
				if name == "" {
					name = mcpkit.RedactText(server.URL)
				}
				ui.Text(cc, name).FontSize(11).Mono().Ellipsis()
				meta := strings.TrimSpace(server.Transport)
				if server.Detected != "" {
					meta += " · " + server.Detected
				}
				if server.ServerName != "" {
					meta += " · " + server.ServerName
				}
				if !server.Enabled {
					meta += " · " + i18n.T("aichat.mcp.status.off")
				}
				ui.Text(cc, meta).FontSize(9).Muted()
			})
			if clicked {
				f.pickServer(server)
			}
		}
	})
}

// settingsPanel 是请求头与超时的设置弹层。
func (f *Feature) settingsPanel(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, i18n.T("mcp.settings.headers")).FontSize(11).Muted()
		ui.TextArea(c, &f.headersText, "", "Authorization: Bearer …").FillWidth().Height(110).Mono()
		ui.Text(c, i18n.T("mcp.settings.headersHint")).FontSize(9).Muted()
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("mcp.settings.timeout")).FontSize(11).Muted()
			ui.Select(c, &f.timeoutS, []int{10, 30, 60, 120, 300}, func(v int) string {
				return fmt.Sprintf("%ds", v)
			})
			ui.Spacer(c)
			if ui.Button(c, i18n.T("mcp.settings.save")).Clicked() {
				f.savePreferences()
			}
		})
		if f.connected {
			if ui.Button(c, i18n.T("mcp.settings.copyConfig")).Ghost().Small().Clicked() {
				f.copyMCPConfig()
			}
		}
	})
}

// savePreferences 把传输/超时/头写回配置（地址在连接成功时已写过）。
func (f *Feature) savePreferences() {
	if f.deps.Cfg == nil {
		f.settingsOpen = false
		return
	}
	f.deps.Cfg.MCP.TimeoutS = f.timeoutS
	f.deps.Cfg.MCP.Transport = string(f.transport)
	if f.deps.SaveConfig != nil {
		if err := f.deps.SaveConfig(); err != nil {
			f.errText = err.Error()
		} else {
			f.toaster.Show(f.deps.I18n.T("mcp.settings.saved"), "", ui.ToastSuccess)
		}
	}
	f.settingsOpen = false
	f.invalidate()
}

// prettyArguments 把参数框里的 JSON 缩进重排；非法 JSON 保持原样并报错。
func (f *Feature) prettyArguments() {
	var value json.RawMessage
	text := strings.TrimSpace(f.argsText)
	if text == "" {
		return
	}
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		f.argsErr = f.deps.I18n.T("mcp.detail.badJson")
		f.invalidate()
		return
	}
	formatted, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		f.argsErr = err.Error()
		f.invalidate()
		return
	}
	f.argsErr = ""
	f.argsText = string(formatted)
	f.invalidate()
}

// logsText 把日志拼成可复制的纯文本（最新在前，便于贴到工单里看最近的）。
func (f *Feature) logsText() string {
	entries := f.logEntries()
	var builder strings.Builder
	for i := len(entries) - 1; i >= 0; i-- {
		builder.WriteString(formatLogEntry(entries[i]))
		builder.WriteString("\n")
		if entries[i].Payload != "" {
			builder.WriteString(entries[i].Payload)
			builder.WriteString("\n")
		}
	}
	return builder.String()
}

// formatLogEntry 是一行日志摘要。
func formatLogEntry(entry mcpkit.LogEntry) string {
	arrow := "<-"
	if entry.Dir == mcpkit.DirRequest {
		arrow = "->"
	}
	line := entry.At.Format("15:04:05") + " " + arrow + " " + entry.Method
	if entry.ID != "" {
		line += " #" + entry.ID
	}
	if entry.HTTP > 0 {
		line += " " + strconv.Itoa(entry.HTTP)
	}
	if entry.ElapsedMS > 0 {
		line += " " + strconv.FormatInt(entry.ElapsedMS, 10) + "ms"
	}
	if entry.Bytes > 0 {
		line += " " + strconv.Itoa(entry.Bytes) + "B"
	}
	if entry.Err != "" {
		line += " ! " + entry.Err
	}
	if entry.Payload != "" {
		first := strings.SplitN(strings.TrimSpace(entry.Payload), "\n", 2)[0]
		if len(first) > 140 {
			first = first[:140] + "…"
		}
		line += "  " + first
	}
	return line
}

// resultSummary 是结果的一行元信息。
func resultSummary(result *mcpkit.CallResult) string {
	return fmt.Sprintf("%dms · %s", result.ElapsedMS, humanBytes(result.Bytes))
}

// humanBytes 把字节数格式化成 1.2KB。
func humanBytes(size int) string {
	if size < 1024 {
		return strconv.Itoa(size) + "B"
	}
	units := []string{"KB", "MB"}
	value := float64(size)
	for _, unit := range units {
		value /= 1024
		if value < 1024 {
			return fmt.Sprintf("%.1f%s", value, unit)
		}
	}
	return fmt.Sprintf("%.1fGB", value/1024)
}

// transportLabel 是传输下拉的文案。
func transportLabel(i18n *kit.I18n, kind mcpkit.TransportKind) string {
	switch kind {
	case mcpkit.TransportStream:
		return i18n.T("mcp.transport.stream")
	case mcpkit.TransportSSE:
		return i18n.T("mcp.transport.sse")
	default:
		return i18n.T("mcp.transport.auto")
	}
}
