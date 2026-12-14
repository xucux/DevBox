package aichat

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/mcpkit"
)

// mcpMaskedValue 是回填时给「已保存凭据」的占位：既提示这里有值，又不把明文摆到屏幕上。
const mcpMaskedValue = "••••••"

// mcpServerForm 是 MCP 服务器详情的草稿。
//
// 工具勾选状态也放草稿里：改完点「保存」才落盘，避免「刚勾掉一个工具、它在别的会话里
// 已经被带进请求」这种半生效状态。
type mcpServerForm struct {
	ID        string
	Name      string
	URL       string
	Transport string
	TimeoutS  int
	Enabled   bool
	Headers   string
	tools     []mcpToolRow
}

// mcpToolRow 是详情页工具清单的一行。
type mcpToolRow struct {
	Name        string
	Description string
	Enabled     bool
}

// mcpView 声明「MCP 服务」子页：左列表 + 右详情。
func (f *Feature) mcpView(c ui.C) {
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	if cfg == nil {
		f.emptyView(c, i18n.T("aichat.mcp.noConfig"), "", nil)
		return
	}
	servers := cfg.MCP.Servers
	if f.mcpSelID == "" || findServer(cfg, f.mcpSelID) < 0 {
		if len(servers) > 0 {
			f.mcpSelID = servers[0].ID
			f.syncMCPForm()
		} else {
			f.mcpSelID = ""
			f.mcpForm = mcpServerForm{Transport: "auto", TimeoutS: 30}
		}
	}

	ui.Row(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Width(280).FillHeight().Children(func() {
			ui.Row(c).FillWidth().PadX(10).PadY(8).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("aichat.mcp.list")).FontSize(12).Bold()
				if n := len(servers); n > 0 {
					ui.Text(c, strconv.Itoa(n)).FontSize(10).Muted()
				}
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("aichat.mcp.import")).Ghost().Small().Clicked() {
					f.mcpImportOpen = true
					f.mcpImportText = ""
					f.mcpImportErr = ""
				}
				if ui.Button(c, i18n.T("aichat.mcp.add")).Small().Clicked() {
					f.addMCPServer()
				}
			})
			ui.Divider(c)
			if len(servers) == 0 {
				// 左栏只有 280 宽：Wrap 按容器宽度折行，否则长句会横着跑出面板。
				ui.Column(c).Grow(1).FillWidth().Pad(16).Children(func() {
					ui.Wrap(c, i18n.T("aichat.mcp.empty")).FontSize(12).Muted().TextCenter()
				})
				return
			}
			ui.List(c, &f.mcpList, len(servers), func(row ui.ListRow) {
				f.mcpServerRow(row)
			}).Grow(1).FillWidth()
			if idx := f.mcpList.Selected(); idx >= 0 && idx < len(servers) && servers[idx].ID != f.mcpSelID {
				f.mcpSelID = servers[idx].ID
				f.syncMCPForm()
				f.invalidate()
			}
		})
		ui.Divider(c)
		f.mcpDetail(c)
	})
	f.mcpDialogs(c)
}

// mcpServerRow 是左列表的一行：状态点 + 名称 + 工具数/最近错误。
func (f *Feature) mcpServerRow(row ui.ListRow) {
	cfg := f.deps.Cfg
	if cfg == nil || row.Index < 0 || row.Index >= len(cfg.MCP.Servers) {
		return
	}
	server := cfg.MCP.Servers[row.Index]
	theme := row.C.Theme()
	i18n := f.deps.I18n

	row.Element.PadX(10).PadY(7).Gap(8).Items(ui.Center)
	if server.ID == f.mcpSelID {
		row.Element.Background(theme.Secondary)
	}
	row.Element.Children(func() {
		dot := theme.Muted
		switch {
		case !server.Enabled:
			dot = theme.Muted
		case server.LastError != "":
			dot = theme.Danger
		default:
			dot = theme.Success
		}
		ui.Text(row.C, "●").FontSize(9).Color(dot)
		ui.Column(row.C).Grow(1).Gap(2).Children(func() {
			name := strings.TrimSpace(server.Name)
			if name == "" {
				name = server.URL
			}
			ui.Text(row.C, name).FontSize(12).Bold().Ellipsis()
			meta := i18n.Tf("aichat.mcp.toolsCount", "n", strconv.Itoa(server.ToolCount))
			if !server.Enabled {
				meta = i18n.T("aichat.mcp.status.off")
			} else if server.LastError != "" {
				meta = i18n.T("aichat.mcp.status.error")
			} else if !server.LastChecked.IsZero() {
				meta += " · " + server.LastChecked.Format("01-02 15:04")
			}
			ui.Text(row.C, meta).FontSize(10).Muted().Ellipsis()
		})
	})
}

// mcpDetail 是右侧详情：配置 + 工具清单 + 动作。
func (f *Feature) mcpDetail(c ui.C) {
	i18n := f.deps.I18n
	if f.mcpSelID == "" {
		ui.Column(c).Grow(1).FillHeight().Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.mcp.pickHint")).FontSize(12).Muted()
		})
		return
	}
	ui.Column(c).Grow(1).FillHeight().Children(func() {
		ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.mcp.detail")).FontSize(12).Bold()
			ui.Spacer(c).Grow(1)
			if f.mcpBusy {
				ui.Spinner(c)
			}
			if ui.Button(c, i18n.T("aichat.mcp.test")).Outline().Small().
				Loading(f.mcpBusy).Disabled(!f.canConnectMCP()).Clicked() {
				f.refreshMCP(true)
			}
			if ui.Button(c, i18n.T("aichat.mcp.save")).Small().Clicked() {
				f.saveMCPServer()
			}
		})
		ui.Divider(c)
		ui.Scroll(c).Grow(1).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(10).Gap(8).Children(func() {
				ui.Text(c, i18n.T("aichat.mcp.name")).FontSize(11).Muted()
				ui.TextField(c, &f.mcpForm.Name, "", i18n.T("aichat.mcp.name"))
				ui.Text(c, i18n.T("aichat.mcp.url")).FontSize(11).Muted()
				ui.TextField(c, &f.mcpForm.URL, "", "https://example.com/mcp").Mono()
				ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
					ui.Text(c, i18n.T("aichat.mcp.transport")).FontSize(11).Muted()
					transports := []string{"auto", "stream", "sse"}
					ui.Select(c, &f.mcpForm.Transport, transports, func(v string) string {
						switch v {
						case "stream":
							return i18n.T("aichat.mcp.transport.stream")
						case "sse":
							return i18n.T("aichat.mcp.transport.sse")
						}
						return i18n.T("aichat.mcp.transport.auto")
					})
					ui.Text(c, i18n.T("aichat.mcp.timeout")).FontSize(11).Muted()
					ui.Select(c, &f.mcpForm.TimeoutS, []int{10, 30, 60, 120, 300}, func(v int) string {
						return strconv.Itoa(v) + "s"
					})
				})
				ui.Switch(c, &f.mcpForm.Enabled, i18n.T("aichat.mcp.enabled"))
				ui.Text(c, i18n.T("aichat.mcp.enabledHint")).FontSize(10).Muted()

				ui.Text(c, i18n.T("aichat.mcp.headers")).FontSize(11).Muted()
				ui.TextArea(c, &f.mcpForm.Headers, "", "Authorization: Bearer …").
					Mono().Height(84).FillWidth()
				ui.Text(c, i18n.T("aichat.mcp.headersHint")).FontSize(10).Muted()

				f.mcpToolsSection(c)
			})
		})
		// 页脚固定在滚动区外：删除按钮不该跟着内容滚到看不见。
		ui.Divider(c)
		ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
			if status := f.mcpStatusText(); status != "" {
				ui.Text(c, status).FontSize(10).Muted().Grow(1).Ellipsis()
			} else {
				ui.Spacer(c).Grow(1)
			}
			if ui.Button(c, i18n.T("aichat.mcp.delete")).DestructiveOutline().Small().Clicked() {
				f.mcpDeleteID = f.mcpSelID
				f.mcpDeleteOpen = true
			}
		})
	})
}

// mcpStatusText 是详情底部的一行状态：连接结论或最近错误。
func (f *Feature) mcpStatusText() string {
	cfg := f.deps.Cfg
	idx := findServer(cfg, f.mcpSelID)
	if cfg == nil || idx < 0 {
		return ""
	}
	server := cfg.MCP.Servers[idx]
	if server.LastError != "" {
		return f.deps.I18n.Tf("aichat.mcp.lastError", "err", server.LastError)
	}
	if server.LastChecked.IsZero() {
		return f.deps.I18n.T("aichat.mcp.never")
	}
	name := strings.TrimSpace(server.ServerName)
	if name == "" {
		name = server.Detected
	}
	return f.deps.I18n.Tf("aichat.mcp.connected",
		"server", name, "n", strconv.Itoa(server.ToolCount))
}

// mcpToolsSection 是详情里的工具清单：搜索 + 全选 + 逐条勾选。
func (f *Feature) mcpToolsSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("aichat.mcp.tools")).FontSize(12).Bold()
		if n := len(f.mcpForm.tools); n > 0 {
			checked := 0
			for _, tool := range f.mcpForm.tools {
				if tool.Enabled {
					checked++
				}
			}
			ui.Text(c, fmt.Sprintf("%d/%d", checked, n)).FontSize(10).Muted()
		}
		ui.Spacer(c).Grow(1)
		if ui.Button(c, i18n.T("aichat.mcp.fetch")).Ghost().Small().Disabled(!f.canConnectMCP()).Clicked() {
			f.refreshMCP(false)
		}
	})
	if len(f.mcpForm.tools) == 0 {
		ui.Text(c, i18n.T("aichat.mcp.toolsEmpty")).FontSize(11).Muted()
		ui.Text(c, i18n.T("aichat.mcp.toolsEmptyHint")).FontSize(10).Muted()
		return
	}
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &f.mcpToolQuery, "", i18n.T("aichat.mcp.toolsSearch")).FillWidth()
		if ui.Button(c, i18n.T("aichat.mcp.toolsAll")).Ghost().Small().Clicked() {
			for i := range f.mcpForm.tools {
				f.mcpForm.tools[i].Enabled = true
			}
			f.invalidate()
		}
	})

	filtered, indexes := filterMCPTools(f.mcpForm.tools, f.mcpToolQuery)
	if len(filtered) == 0 {
		ui.Text(c, i18n.T("aichat.mcp.toolsNoMatch")).FontSize(11).Muted()
		return
	}
	ui.List(c, &f.mcpToolList, len(filtered), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(indexes) {
			return
		}
		tool := filtered[row.Index]
		target := indexes[row.Index]
		cc := row.C.KeyInt(target + 1)
		row.Element.PadX(6).PadY(5).Gap(8).Items(ui.Center)
		row.Element.Children(func() {
			checked := tool.Enabled
			if ui.Checkbox(cc, &checked, tool.Name).Clicked() {
				f.mcpForm.tools[target].Enabled = checked
				f.invalidate()
			}
			ui.Column(cc).Grow(1).Gap(1).Children(func() {
				if desc := strings.TrimSpace(tool.Description); desc != "" {
					ui.Text(cc, desc).FontSize(10).Muted().Ellipsis()
				}
			})
		})
	}).Height(mcpToolListHeight(len(filtered))).FillWidth()
	ui.Text(c, i18n.T("aichat.mcp.toolsHint")).FontSize(10).Muted()
}

// mcpToolListHeight 让清单高度跟着行数走（最多 190）：两行工具时留一大片空白很难看。
func mcpToolListHeight(rows int) float32 {
	const maxHeight float32 = 190
	height := float32(rows)*36 + 8
	if height > maxHeight {
		return maxHeight
	}
	if height < 40 {
		return 40
	}
	return height
}

// filterMCPTools 按查询词过滤工具，返回展示副本与它在草稿里的下标。
//
// 工具名与描述都参与匹配（名字优先是界面排序，不在这里处理）；多关键词空格分隔要全部命中。
func filterMCPTools(tools []mcpToolRow, query string) ([]mcpToolRow, []int) {
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	out := make([]mcpToolRow, 0, len(tools))
	indexes := make([]int, 0, len(tools))
	for index, tool := range tools {
		haystack := strings.ToLower(tool.Name + " " + tool.Description)
		hit := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				hit = false
				break
			}
		}
		if !hit {
			continue
		}
		out = append(out, tool)
		indexes = append(indexes, index)
	}
	return out, indexes
}

// syncMCPForm 从选中的服务器刷新草稿，并用工具目录填充勾选状态。
func (f *Feature) syncMCPForm() {
	cfg := f.deps.Cfg
	idx := findServer(cfg, f.mcpSelID)
	f.mcpToolQuery = ""
	f.mcpToolList = ui.ListState{Key: func(i int) int { return i + 1 }, NoTypeahead: true}
	if cfg == nil || idx < 0 {
		f.mcpForm = mcpServerForm{Transport: "auto", TimeoutS: 30}
		return
	}
	server := cfg.MCP.Servers[idx]
	f.mcpForm = mcpServerForm{
		ID:        server.ID,
		Name:      server.Name,
		URL:       server.URL,
		Transport: server.Transport,
		TimeoutS:  server.TimeoutS,
		Enabled:   server.Enabled,
		Headers:   formatMCPHeaderLines(server.Headers),
	}
	f.mcpForm.tools = f.toolsForForm(server)
	f.resetMCPToolList()
}

// toolsForForm 把目录里的工具转成草稿行；排除项按 ToolDeny 反推。
func (f *Feature) toolsForForm(server core.MCPServer) []mcpToolRow {
	if f.deps.Catalog == nil {
		return nil
	}
	tools := f.deps.Catalog.Tools(server.ID)
	if len(tools) == 0 {
		return nil
	}
	rows := make([]mcpToolRow, 0, len(tools))
	for _, tool := range tools {
		rows = append(rows, mcpToolRow{
			Name:        tool.Name,
			Description: strings.TrimSpace(tool.Description),
			Enabled:     !mcpHasTool(server.ToolDeny, tool.Name),
		})
	}
	return rows
}

// resetMCPToolList 重建工具列表状态（过滤后行号会变，不能沿用旧选中）。
func (f *Feature) resetMCPToolList() {
	f.mcpToolList = ui.ListState{
		Key:         func(i int) int { return i + 1 },
		NoTypeahead: true,
		Label:       func(i int) string { return "" },
	}
}

// canConnectMCP 报告当前草稿能不能发起连接（地址与超时基本合法）。
func (f *Feature) canConnectMCP() bool {
	url := strings.TrimSpace(f.mcpForm.URL)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return false
	}
	return f.mcpForm.TimeoutS >= 5 && f.mcpForm.TimeoutS <= 300 && !f.mcpBusy
}

// addMCPServer 追加一个空白服务器并立即选中。
func (f *Feature) addMCPServer() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	server := core.MCPServer{
		ID:        newID("mcp"),
		Name:      f.deps.I18n.T("aichat.mcp.newName"),
		Transport: "auto",
		TimeoutS:  30,
		Enabled:   true,
	}
	cfg.MCP.Servers = append(cfg.MCP.Servers, server)
	f.mcpSelID = server.ID
	f.syncMCPForm()
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.mcpList.Select(len(cfg.MCP.Servers) - 1)
	f.toaster.Show(f.deps.I18n.T("aichat.mcp.added"), "", ui.ToastSuccess)
	f.invalidate()
}

// saveMCPServer 校验草稿、落盘配置；启用中的服务器顺手拉一次工具。
func (f *Feature) saveMCPServer() {
	cfg := f.deps.Cfg
	idx := findServer(cfg, f.mcpSelID)
	if cfg == nil || idx < 0 {
		return
	}
	i18n := f.deps.I18n
	url := strings.TrimSpace(f.mcpForm.URL)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		f.failText(i18n.T("aichat.mcp.badURL"))
		return
	}
	if f.mcpForm.TimeoutS < 5 || f.mcpForm.TimeoutS > 300 {
		f.failText(i18n.T("aichat.mcp.badTimeout"))
		return
	}

	server := cfg.MCP.Servers[idx]
	server.Name = strings.TrimSpace(f.mcpForm.Name)
	server.URL = url
	server.Transport = f.mcpForm.Transport
	server.TimeoutS = f.mcpForm.TimeoutS
	server.Enabled = f.mcpForm.Enabled
	server.Headers = f.resolveMCPHeaders(url, f.mcpForm.Headers)
	server.ToolDeny = denyFromTools(f.mcpForm.tools)
	cfg.MCP.Servers[idx] = server
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.mcpForm.ID = server.ID
	f.toaster.Show(i18n.T("aichat.mcp.saved"), "", ui.ToastSuccess)
	f.invalidate()
}

// resolveMCPHeaders 把「Name: Value」文本变成**要落盘的头**。
//
// 名字像凭据的头：填了明文就顺手写进密钥链，配置里只留头名（值留空）——
// 配置与备份里永远不出现明文。连接时再用 sendMCPHeaders 把真值补回来。
func (f *Feature) resolveMCPHeaders(rawURL, text string) []core.MCPHeader {
	parsed := mcpkit.ParseHeaderLines(text)
	out := make([]core.MCPHeader, 0, len(parsed))
	for _, header := range parsed {
		if !mcpkit.IsSecretName(header.Name) {
			out = append(out, core.MCPHeader{Name: header.Name, Value: header.Value})
			continue
		}
		value := header.Value
		// 打码占位或留空 = 用户没改：密钥链里的旧值保持不动。
		if value != "" && !strings.HasPrefix(value, "••") {
			_ = f.storeHeaderSecret(rawURL, header.Name, value)
		}
		out = append(out, core.MCPHeader{Name: header.Name, Value: ""})
	}
	return out
}

// mcpHeadersFor 给执行器用：把配置里的凭据头补回密钥链里的真值。
func (f *Feature) mcpHeadersFor(server core.MCPServer) []mcpkit.Header {
	headers := f.sendMCPHeaders(server.URL, server.Headers)
	out := make([]mcpkit.Header, 0, len(headers))
	for _, header := range headers {
		out = append(out, mcpkit.Header{Name: header.Name, Value: header.Value})
	}
	return out
}

// sendMCPHeaders 在真正发起连接前，把凭据头的值从密钥链补回来。
func (f *Feature) sendMCPHeaders(rawURL string, headers []core.MCPHeader) []core.MCPHeader {
	if len(headers) == 0 {
		return nil
	}
	out := make([]core.MCPHeader, 0, len(headers))
	for _, header := range headers {
		value := header.Value
		if value == "" && mcpkit.IsSecretName(header.Name) {
			if secret, err := f.loadHeaderSecret(rawURL, header.Name); err == nil {
				value = secret
			}
		}
		out = append(out, core.MCPHeader{Name: header.Name, Value: value})
	}
	return out
}

// formatMCPHeaderLines 回填请求头文本：凭据头显示打码占位。
func formatMCPHeaderLines(headers []core.MCPHeader) string {
	lines := make([]string, 0, len(headers))
	for _, header := range headers {
		value := header.Value
		if value == "" && mcpkit.IsSecretName(header.Name) {
			value = mcpMaskedValue
		}
		lines = append(lines, header.Name+": "+value)
	}
	return strings.Join(lines, "\n")
}

// denyFromTools 把勾选状态转成 ToolDeny（未勾选的工具）。
func denyFromTools(tools []mcpToolRow) []string {
	var deny []string
	for _, tool := range tools {
		if !tool.Enabled {
			deny = append(deny, tool.Name)
		}
	}
	return deny
}

// refreshMCP 连一次服务器、刷新工具清单，结果回写窗口线程。
func (f *Feature) refreshMCP(connectOnly bool) {
	cfg := f.deps.Cfg
	idx := findServer(cfg, f.mcpSelID)
	if cfg == nil || idx < 0 || f.mcpBusy {
		return
	}
	catalog := f.deps.Catalog
	if catalog == nil {
		f.failText(f.deps.I18n.T("aichat.mcp.noCatalog"))
		return
	}
	url := strings.TrimSpace(f.mcpForm.URL)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		f.failText(f.deps.I18n.T("aichat.mcp.badURL"))
		return
	}
	// 用草稿里的头去连：用户刚填的新 token 应该立刻能验证，不该先逼他保存。
	server := cfg.MCP.Servers[idx]
	server.URL = url
	server.Transport = f.mcpForm.Transport
	server.TimeoutS = f.mcpForm.TimeoutS
	server.Headers = f.resolveMCPHeaders(url, f.mcpForm.Headers)
	sendHeaders := f.sendMCPHeaders(url, server.Headers)
	serverID := server.ID
	timeout := server.TimeoutS
	appVersion := f.deps.AppVersion

	f.mcpBusy = true
	f.invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout+10)*time.Second)
		defer cancel()
		entry, err := catalog.Refresh(ctx, server, sendHeaders, appVersion)
		f.post(func() {
			f.mcpBusy = false
			f.applyMCPResult(serverID, entry, err, connectOnly)
			f.invalidate()
		})
	}()
}

// applyMCPResult 把一次连接结论写回配置与草稿。
func (f *Feature) applyMCPResult(serverID string, entry aiagent.CatalogEntry, err error, connectOnly bool) {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	idx := findServer(cfg, serverID)
	if idx < 0 {
		return
	}
	i18n := f.deps.I18n
	server := cfg.MCP.Servers[idx]
	server.LastChecked = time.Now()
	server.ToolCount = len(entry.Tools)
	server.ServerName = entry.ServerName
	server.Detected = entry.Protocol
	if err != nil {
		server.LastError = kit.Humanize(err)
		cfg.MCP.Servers[idx] = server
		_ = f.saveConfig()
		f.err = i18n.Tf("aichat.mcp.connectFailed", "err", server.LastError)
		return
	}
	server.LastError = ""
	server.LastUsed = time.Now()
	cfg.MCP.Servers[idx] = server
	_ = f.saveConfig()
	if f.mcpSelID == serverID {
		// 工具清单以目录为准重铺一遍，保留用户已有的排除项（ToolDeny 是唯一真相）。
		deny := server.ToolDeny
		rows := f.toolsForForm(server)
		for i := range rows {
			rows[i].Enabled = !mcpHasTool(deny, rows[i].Name)
		}
		f.mcpForm.tools = rows
		f.resetMCPToolList()
	}
	message := "aichat.mcp.fetchOK"
	if connectOnly {
		message = "aichat.mcp.connectOK"
	}
	f.toaster.Show(i18n.Tf(message, "n", strconv.Itoa(len(entry.Tools))), "", ui.ToastSuccess)
}

// mcpDialogs 是删除确认与导入弹窗。
func (f *Feature) mcpDialogs(c ui.C) {
	i18n := f.deps.I18n
	f.mcpDeleteDialog(c, i18n.T)
	f.mcpImportDialog(c)
}

// mcpDeleteDialog 是删除服务器的二次确认。
func (f *Feature) mcpDeleteDialog(c ui.C, t func(string) string) {
	if !f.mcpDeleteOpen {
		return
	}
	cfg := f.deps.Cfg
	idx := findServer(cfg, f.mcpDeleteID)
	name := f.mcpDeleteID
	if cfg != nil && idx >= 0 {
		name = cfg.MCP.Servers[idx].Name
	}
	ui.Modal(c, &f.mcpDeleteOpen, t("aichat.mcp.deleteTitle"), ui.ModalSpec{Width: 460, Height: 200},
		func() {
			ui.Text(c, t("aichat.mcp.deleteBody")).FontSize(12)
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				if ui.Button(c, t("common.cancel")).Outline().Clicked() {
					f.mcpDeleteOpen = false
					f.invalidate()
				}
				if ui.Button(c, t("aichat.mcp.delete")).Destructive().Clicked() {
					f.deleteMCPServer(f.mcpDeleteID, name)
					f.mcpDeleteOpen = false
					f.invalidate()
				}
			})
		})
}

// deleteMCPServer 删除配置、工具缓存与密钥链里的凭据。
func (f *Feature) deleteMCPServer(serverID, name string) {
	cfg := f.deps.Cfg
	idx := findServer(cfg, serverID)
	if cfg == nil || idx < 0 {
		return
	}
	server := cfg.MCP.Servers[idx]
	cfg.MCP.Servers = append(cfg.MCP.Servers[:idx], cfg.MCP.Servers[idx+1:]...)
	for _, header := range server.Headers {
		if mcpkit.IsSecretName(header.Name) {
			_ = f.deleteHeaderSecret(server.URL, header.Name)
		}
	}
	if f.deps.Catalog != nil {
		f.deps.Catalog.Forget(serverID)
	}
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.mcpSelID = ""
	f.mcpForm = mcpServerForm{Transport: "auto", TimeoutS: 30}
	if len(cfg.MCP.Servers) > 0 {
		f.mcpSelID = cfg.MCP.Servers[0].ID
		f.syncMCPForm()
	}
	f.toaster.Show(f.deps.I18n.Tf("aichat.mcp.deleted", "name", name), "", ui.ToastSuccess)
}

// mcpImportDialog 是粘贴 mcpServers 片段的导入弹窗。
func (f *Feature) mcpImportDialog(c ui.C) {
	if !f.mcpImportOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.mcpImportOpen, i18n.T("aichat.mcp.importTitle"), ui.ModalSpec{Width: 620, Height: 460},
		func() {
			ui.Text(c, i18n.T("aichat.mcp.importHint")).FontSize(11).Muted()
			ui.TextArea(c, &f.mcpImportText, "", i18n.T("aichat.mcp.importPlaceholder")).
				Mono().Height(250).FillWidth()
			if f.mcpImportErr != "" {
				ui.Text(c, f.mcpImportErr).FontSize(10).Color(c.Theme().Danger)
			}
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("common.cancel")).Outline().Clicked() {
					f.mcpImportOpen = false
					f.invalidate()
				}
				if ui.Button(c, i18n.T("aichat.mcp.importDo")).Clicked() {
					f.doImportMCPServers()
				}
			})
		})
}

// doImportMCPServers 解析并批量写入服务器，随后选中第一个新条目。
func (f *Feature) doImportMCPServers() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	i18n := f.deps.I18n
	servers, skipped, err := parseMCPServersJSON(f.mcpImportText)
	if err != nil {
		f.mcpImportErr = err.Error()
		f.invalidate()
		return
	}
	if len(servers) == 0 {
		f.mcpImportErr = i18n.Tf("aichat.mcp.importSkippedOnly", "n", strconv.Itoa(skipped))
		f.invalidate()
		return
	}
	for i := range servers {
		servers[i].ID = newID("mcp")
		servers[i].Enabled = true
	}
	cfg.MCP.Servers = append(cfg.MCP.Servers, servers...)
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.mcpImportOpen = false
	f.mcpSelID = servers[0].ID
	f.syncMCPForm()
	f.toaster.Show(i18n.Tf("aichat.mcp.importDone", "n", strconv.Itoa(len(servers))), "", ui.ToastSuccess)
	if skipped > 0 {
		f.toaster.Show(i18n.Tf("aichat.mcp.importSkipped", "n", strconv.Itoa(skipped)), "", ui.ToastInfo)
	}
	f.invalidate()
}

// parseMCPServersJSON 解析 mcpServers 片段，返回可导入的服务器与被跳过的条目数。
//
// 兼容两种形状：`{"mcpServers":{名:{…}}}` 与直接一层 `{名:{…}}`。
// stdio 条目（带 command）一律跳过：本程序没有 stdio 传输，导入进来只会是个连不上的摆设。
func parseMCPServersJSON(text string) ([]core.MCPServer, int, error) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return nil, 0, fmt.Errorf("内容为空")
	}
	var envelope struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return nil, 0, fmt.Errorf("不是合法的 JSON: %w", err)
	}
	entries := envelope.MCPServers
	if len(entries) == 0 {
		var bare map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &bare); err != nil {
			return nil, 0, fmt.Errorf("不是合法的 JSON: %w", err)
		}
		entries = bare
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)

	type payload struct {
		URL       string            `json:"url"`
		ServerURL string            `json:"serverUrl"`
		Type      string            `json:"type"`
		Transport string            `json:"transport"`
		Timeout   int               `json:"timeout"`
		Headers   map[string]string `json:"headers"`
		Command   string            `json:"command"`
	}
	servers := make([]core.MCPServer, 0, len(names))
	skipped := 0
	for _, name := range names {
		var item payload
		if err := json.Unmarshal(entries[name], &item); err != nil {
			skipped++
			continue
		}
		url := strings.TrimSpace(item.URL)
		if url == "" {
			url = strings.TrimSpace(item.ServerURL)
		}
		if url == "" || strings.TrimSpace(item.Command) != "" {
			skipped++
			continue
		}
		transport := strings.ToLower(strings.TrimSpace(item.Transport))
		if transport == "" {
			transport = strings.ToLower(strings.TrimSpace(item.Type))
		}
		headers := make([]core.MCPHeader, 0, len(item.Headers))
		keys := make([]string, 0, len(item.Headers))
		for key := range item.Headers {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			headers = append(headers, core.MCPHeader{Name: key, Value: item.Headers[key]})
		}
		servers = append(servers, core.MCPServer{
			Name:      name,
			URL:       url,
			Transport: transport,
			TimeoutS:  item.Timeout,
			Headers:   headers,
		})
	}
	return servers, skipped, nil
}
