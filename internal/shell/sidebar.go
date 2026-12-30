package shell

import (
	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/kit"
)

// Item 是左侧导航的一项。ID 是稳定标识，落盘/联动都用它，不得改名。
type Item struct {
	ID       string
	TitleKey string
	Stage    string // 计划迭代号，只在未实现页面的占位文案里出现
	// Icon 是入口图标（kit 里的手写图标集）。零值时不画图标。
	Icon gfx.Icon
	// Hidden 为真时不在侧栏出现，但仍是合法路由：Navigate/current/视图分发照旧
	// （速查手册已收进工具箱，从工具箱卡片进入，页内返回工具箱）。
	Hidden bool
}

// Section 是导航分组。
type Section struct {
	TitleKey string
	Items    []Item
}

// sections 是全部功能入口；新增功能只改这张表，sidebar 渲染逻辑不动。
var sections = []Section{
	{
		TitleKey: "nav.section.daily",
		Items: []Item{
			{ID: "notes", TitleKey: "nav.notes", Stage: "P1", Icon: kit.IconNavNotes},
			{ID: "sticky", TitleKey: "nav.sticky", Stage: "P1", Icon: kit.IconNavSticky},
			{ID: "clipboard", TitleKey: "nav.clipboard", Stage: "P2", Icon: kit.IconNavClipboard},
			{ID: "lanchat", TitleKey: "nav.lanchat", Stage: "P11", Icon: kit.IconNavLanChat},
		},
	},
	{
		TitleKey: "nav.section.system",
		Items: []Item{
			{ID: "process", TitleKey: "nav.process", Stage: "P3", Icon: kit.IconNavProcess},
			{ID: "net", TitleKey: "nav.net", Stage: "P3", Icon: kit.IconNavNet},
			{ID: "env", TitleKey: "nav.env", Stage: "P8", Icon: kit.IconNavEnv},
			{ID: "power", TitleKey: "nav.power", Stage: "P9", Icon: kit.IconNavPower},
		},
	}, {
		TitleKey: "nav.section.dev",
		Items: []Item{
			{ID: "git", TitleKey: "nav.git", Stage: "P4", Icon: kit.IconNavGit},
			{ID: "proxy", TitleKey: "nav.proxy", Stage: "P14", Icon: kit.IconNavProxy},
			{ID: "aichat", TitleKey: "nav.aichat", Stage: "P6", Icon: kit.IconNavAIChat},
			{ID: "translate", TitleKey: "nav.translate", Stage: "P13", Icon: kit.IconNavTranslate},
			{ID: "tools", TitleKey: "nav.tools", Stage: "P7", Icon: kit.IconNavTools},
			{ID: "mcp", TitleKey: "nav.mcp", Stage: "P12", Icon: kit.IconNavMCP},
			// 速查手册已收进工具箱（卡片 → 手册页），侧栏不再占位，但保留路由。
			{ID: "manual", TitleKey: "nav.manual", Stage: "P5", Icon: kit.IconNavManual, Hidden: true},
		},
	},
	{
		TitleKey: "nav.section.misc",
		Items: []Item{
			{ID: "recommend", TitleKey: "nav.recommend", Stage: "P9", Icon: kit.IconNavRecommend},
			{ID: "backup", TitleKey: "nav.backup", Stage: "P9", Icon: kit.IconNavBackup},
		},
	},
}

// items 把分组拍平，便于按 ID 查找。
func items() []Item {
	var all []Item
	for _, sec := range sections {
		all = append(all, sec.Items...)
	}
	return all
}
