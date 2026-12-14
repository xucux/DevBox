package aichat

import (
	"context"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
)

// toolConfirm 是一次等待用户决定的工具调用。
//
// 回调在模型 goroutine 上，界面在窗口线程：用 reply 通道把「允许/拒绝」送回去，
// 取消（点停止）时 select 走 ctx.Done，不要留下一个永远等下去的 goroutine。
type toolConfirm struct {
	Call  aiagent.ToolCall
	Tool  aiagent.MCPTool
	reply chan bool
}

// chatTools 按配置准备这次请求的工具集与执行器。
//
// 不带工具的情况都要给出「为什么没带」的可见理由，否则用户只会觉得功能坏了：
// 没启用服务器、供应商是 custom、或者用户关了开关。
func (f *Feature) chatTools(p core.AIProvider) (aiagent.Toolset, aiagent.ToolExecutor) {
	cfg := f.deps.Cfg
	if cfg == nil || cfg.AIChat.MCPDisabled || f.deps.Catalog == nil {
		return aiagent.Toolset{}, nil
	}
	if p.Type != core.AIProtocolOpenAI && p.Type != core.AIProtocolAnthropic {
		return aiagent.Toolset{}, nil
	}
	set := aiagent.BuildToolset(cfg.MCP.Servers, f.deps.Catalog)
	set = set.Filter(cfg.AIChat.ToolPick)
	if set.Len() == 0 {
		return set, nil
	}
	return set, aiagent.NewMCPExecutor(cfg.MCP.Servers, f.mcpHeadersFor, f.deps.AppVersion, nil)
}

// toolPickerButton 是底部操作行的工具入口：显示「全部 N」或「选中 M/N」。
func (f *Feature) toolPickerButton(c ui.C) {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	set := aiagent.BuildToolset(cfg.MCP.Servers, f.deps.Catalog)
	total := set.Len()
	label := f.deps.I18n.T("aichat.tool.none")
	if total > 0 {
		if picks := len(cfg.AIChat.ToolPick); picks > 0 {
			label = f.deps.I18n.Tf("aichat.tool.picked", "n", strconv.Itoa(picks), "total", strconv.Itoa(total))
		} else {
			label = f.deps.I18n.Tf("aichat.tool.all", "n", strconv.Itoa(total))
		}
	}
	// 顶部那行提示搬到底栏后没地方写「为什么没工具」，挂到按钮的 Tooltip 上。
	hint := f.toolPickerHint()
	button := ui.Button(c, label).Ghost().Small()
	if hint != "" {
		button = button.Tooltip(hint)
	}
	if button.Disabled(total == 0).Clicked() {
		f.openToolPicker(set)
	}
}

// toolChips 在输入框上方显示已选工具，点 × 直接取消这一个。
func (f *Feature) toolChips(c ui.C) {
	cfg := f.deps.Cfg
	if cfg == nil || len(cfg.AIChat.ToolPick) == 0 {
		return
	}
	set := aiagent.BuildToolset(cfg.MCP.Servers, f.deps.Catalog)
	if set.Len() == 0 {
		return
	}
	theme := c.Theme()
	picks := append([]string(nil), cfg.AIChat.ToolPick...)
	changed := false
	ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
		ui.Text(c, f.deps.I18n.T("aichat.tool.only")).FontSize(10).Muted()
		shown := 0
		for _, pick := range picks {
			item, ok := toolByPick(set, pick)
			if !ok {
				continue
			}
			if shown >= 4 {
				ui.Text(c, f.deps.I18n.Tf("aichat.tool.more", "n", strconv.Itoa(len(picks)-shown))).FontSize(10).Muted()
				break
			}
			shown++
			cc := c.Key("aichat.chip." + pick)
			ui.Row(cc).Gap(4).Items(ui.Center).PadX(6).PadY(2).Radius(4).
				Background(theme.Secondary).Children(func() {
				ui.Text(cc, item.Tool.Name).FontSize(10).Ellipsis()
				if ui.Button(cc, "×").Ghost().XSmall().Tooltip(f.deps.I18n.T("aichat.tool.remove")).Clicked() {
					picks = removePick(picks, pick)
					changed = true
				}
			})
		}
		if ui.Button(c, f.deps.I18n.T("aichat.tool.clear")).Ghost().XSmall().Clicked() {
			picks = nil
			changed = true
		}
	})
	if changed {
		cfg.AIChat.ToolPick = picks
		if err := f.saveConfig(); err != nil {
			f.fail(err)
		}
		f.invalidate()
	}
}

// toolByPick 按稳定键找工具。
func toolByPick(set aiagent.Toolset, pick string) (aiagent.MCPTool, bool) {
	for _, item := range set.Tools {
		if aiagent.Pick(item.ServerID, item.Tool.Name) == pick {
			return item, true
		}
	}
	return aiagent.MCPTool{}, false
}

// removePick 从列表里删掉一项。
func removePick(list []string, target string) []string {
	out := make([]string, 0, len(list))
	for _, item := range list {
		if item != target {
			out = append(out, item)
		}
	}
	return out
}

// openToolPicker 打开选择器，草稿 = 当前选择（并把已失效的键丢掉）。
func (f *Feature) openToolPicker(set aiagent.Toolset) {
	f.toolDraft = map[string]bool{}
	if cfg := f.deps.Cfg; cfg != nil {
		valid := make(map[string]bool, len(set.Tools))
		for _, item := range set.Tools {
			valid[aiagent.Pick(item.ServerID, item.Tool.Name)] = true
		}
		for _, pick := range cfg.AIChat.ToolPick {
			if valid[pick] {
				f.toolDraft[pick] = true
			}
		}
	}
	f.toolQuery = ""
	// 高度跟着工具数走：固定 540 时只有两三个工具，下面会留一大片空白。
	height := float32(215 + set.Len()*48)
	if height < 300 {
		height = 300
	}
	if height > 560 {
		height = 560
	}
	f.toolPickHeight = height
	f.toolPickOpen = true
	f.invalidate()
}

// toolPickerDialog 是工具选择器：搜索 + 按服务器分组 + 多选。
func (f *Feature) toolPickerDialog(c ui.C) {
	if !f.toolPickOpen {
		return
	}
	cfg := f.deps.Cfg
	if cfg == nil {
		f.toolPickOpen = false
		return
	}
	i18n := f.deps.I18n
	set := aiagent.BuildToolset(cfg.MCP.Servers, f.deps.Catalog)
	height := f.toolPickHeight
	if height <= 0 {
		height = 420
	}
	ui.Modal(c, &f.toolPickOpen, i18n.T("aichat.tool.title"), ui.ModalSpec{Width: 620, Height: height},
		func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.TextField(c, &f.toolQuery, "", i18n.T("aichat.mcp.toolsSearch")).FillWidth()
				if ui.Button(c, i18n.T("aichat.tool.selectAll")).Ghost().Small().Clicked() {
					for _, item := range set.Tools {
						f.toolDraft[aiagent.Pick(item.ServerID, item.Tool.Name)] = true
					}
					f.invalidate()
				}
				if ui.Button(c, i18n.T("aichat.tool.selectNone")).Ghost().Small().Clicked() {
					f.toolDraft = map[string]bool{}
					f.invalidate()
				}
			})
			ui.Text(c, i18n.T("aichat.tool.hint")).FontSize(10).Muted()
			if set.Len() == 0 {
				ui.Text(c, i18n.T("aichat.mcp.toolsEmpty")).FontSize(11).Muted()
				return
			}
			ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					lastServer := ""
					shown := 0
					for _, item := range set.Tools {
						if !matchTool(item, f.toolQuery) {
							continue
						}
						if item.ServerID != lastServer {
							lastServer = item.ServerID
							ui.Text(c, serverTitle(item)).FontSize(10).Muted().PadTop(6)
						}
						shown++
						cc := c.Key("aichat.pick." + item.ServerID + "." + item.Tool.Name)
						pick := aiagent.Pick(item.ServerID, item.Tool.Name)
						ui.Column(cc).FillWidth().Gap(1).PadX(4).PadY(4).Children(func() {
							checked := f.toolDraft[pick]
							if ui.Checkbox(cc, &checked, toolLabel(item)).Clicked() {
								f.toolDraft[pick] = checked
								f.invalidate()
							}
							if desc := strings.TrimSpace(item.Tool.Description); desc != "" {
								ui.Text(cc, desc).FontSize(9).Muted().Ellipsis()
							}
						})
					}
					if shown == 0 {
						ui.Text(c, i18n.T("aichat.mcp.toolsNoMatch")).FontSize(11).Muted()
					}
				})
			})
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.Tf("aichat.tool.count", "n", strconv.Itoa(len(f.toolDraft)))).FontSize(10).Muted()
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("common.cancel")).Outline().Small().Clicked() {
					f.toolPickOpen = false
					f.invalidate()
				}
				if ui.Button(c, i18n.T("aichat.tool.apply")).Small().Clicked() {
					f.applyToolPick()
				}
			})
		})
}

// applyToolPick 把草稿写回配置：全不选 = 全量（不是「一个都不带」）。
func (f *Feature) applyToolPick() {
	cfg := f.deps.Cfg
	if cfg == nil {
		f.toolPickOpen = false
		return
	}
	picks := make([]string, 0, len(f.toolDraft))
	for pick, checked := range f.toolDraft {
		if checked {
			picks = append(picks, pick)
		}
	}
	// map 迭代随机 → 排序后再存，配置里 diff 才稳定。
	sortStrings(picks)
	cfg.AIChat.ToolPick = picks
	f.toolPickOpen = false
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.invalidate()
}

// confirmArgsHeight 按参数行数给一个合适的展示高度（40~140），别让弹窗留一片空白。
func confirmArgsHeight(args string) float32 {
	lines := strings.Count(strings.TrimSpace(args), "\n") + 1
	height := float32(lines*16 + 16)
	if height < 40 {
		return 40
	}
	if height > 140 {
		return 140
	}
	return height
}

// toolConfirmDialog 是「首次调用前确认」的弹窗。
func (f *Feature) toolConfirmDialog(c ui.C) {
	if f.toolConfirmOpen == nil {
		return
	}
	i18n := f.deps.I18n
	pending := f.toolConfirmOpen
	argHeight := confirmArgsHeight(f.toolConfirmArgs)
	ui.Modal(c, &f.toolConfirmShown, i18n.T("aichat.tool.confirmTitle"),
		ui.ModalSpec{Width: 560, Height: 190 + argHeight},
		func() {
			ui.Text(c, i18n.Tf("aichat.tool.confirmBody", "name", pending.Tool.Tool.Name, "server", pending.Tool.ServerName)).
				FontSize(12)
			ui.Text(c, i18n.T("aichat.tool.confirmArgs")).FontSize(10).Muted()
			ui.Column(c).FillWidth().Pad(8).Radius(6).Background(c.Theme().Muted).Children(func() {
				ui.Scroll(c).FillWidth().Height(argHeight - 16).Scrollbars().Children(func() {
					ui.Wrap(c, f.toolConfirmArgs).FontSize(10).Mono()
				})
			})
			ui.Text(c, i18n.T("aichat.tool.confirmRisk")).FontSize(10).Muted()
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("aichat.tool.reject")).Outline().Small().Clicked() {
					f.answerToolConfirm(false, false)
				}
				if ui.Button(c, i18n.T("aichat.tool.always")).Outline().Small().Clicked() {
					f.answerToolConfirm(true, true)
				}
				if ui.Button(c, i18n.T("aichat.tool.allowOnce")).Small().Clicked() {
					f.answerToolConfirm(true, false)
				}
			})
		})
	// 用户用 Esc / 点遮罩关掉弹窗 = 拒绝，绝不能当成允许。
	if !f.toolConfirmShown && f.toolConfirmOpen != nil {
		f.answerToolConfirm(false, false)
	}
}

// askToolConfirm 在模型 goroutine 上问用户；取消时按拒绝处理。
func (f *Feature) askToolConfirm(ctx context.Context, call aiagent.ToolCall, tool aiagent.MCPTool) bool {
	cfg := f.deps.Cfg
	if cfg != nil && cfg.AIChat.AutoApproveTools {
		return true
	}
	if f.toolAllowedSession[tool.Exposed] {
		return true
	}
	pending := &toolConfirm{Call: call, Tool: tool, reply: make(chan bool, 1)}
	f.post(func() {
		f.toolConfirmOpen = pending
		f.toolConfirmShown = true
		f.toolConfirmArgs = string(call.Arguments)
		f.invalidate()
	})
	select {
	case ok := <-pending.reply:
		return ok
	case <-ctx.Done():
		// 用户点了停止：把还挂着的弹窗收掉，否则它会一直停在屏幕上等一个不再回来的回答。
		f.post(func() {
			if f.toolConfirmOpen == pending {
				f.toolConfirmOpen = nil
				f.toolConfirmShown = false
				f.invalidate()
			}
		})
		return false
	}
}

// answerToolConfirm 回填用户的选择并关掉弹窗。
func (f *Feature) answerToolConfirm(allow, remember bool) {
	pending := f.toolConfirmOpen
	f.toolConfirmOpen = nil
	f.toolConfirmShown = false
	if pending == nil {
		return
	}
	if allow && remember {
		if f.toolAllowedSession == nil {
			f.toolAllowedSession = map[string]bool{}
		}
		f.toolAllowedSession[pending.Tool.Exposed] = true
	}
	select {
	case pending.reply <- allow:
	default:
	}
	f.invalidate()
}

// matchTool 是选择器的搜索：名字/描述/服务器名，多关键词全部命中。
func matchTool(item aiagent.MCPTool, query string) bool {
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(terms) == 0 {
		return true
	}
	haystack := strings.ToLower(item.Tool.Name + " " + item.Tool.Description + " " + item.ServerName)
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

// serverTitle 是分组标题：服务器名 + 工具数。
func serverTitle(item aiagent.MCPTool) string {
	name := strings.TrimSpace(item.ServerName)
	if name == "" {
		name = item.ServerID
	}
	return name
}

// toolLabel 是勾选行上的显示名：有 title 用 title，否则用机器名。
func toolLabel(item aiagent.MCPTool) string {
	if title := strings.TrimSpace(item.Tool.Title); title != "" {
		return title
	}
	return item.Tool.Name
}

// sortStrings 是给 picks 排序的小工具（避免为此引 sort 到调用点）。
func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// toolPickerHint 是「为什么没工具」的说明，挂到工具按钮的 Tooltip 上。
func (f *Feature) toolPickerHint() string {
	cfg := f.deps.Cfg
	if cfg == nil {
		return ""
	}
	if cfg.AIChat.MCPDisabled {
		return f.deps.I18n.T("aichat.tool.hintDisabled")
	}
	if len(cfg.AIChat.ToolPick) > 0 && aiagent.BuildToolset(cfg.MCP.Servers, f.deps.Catalog).Filter(cfg.AIChat.ToolPick).Len() == 0 {
		return f.deps.I18n.T("aichat.tool.hintStale")
	}
	return ""
}
