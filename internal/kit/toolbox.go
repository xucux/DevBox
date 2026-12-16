package kit

import "github.com/vivaui/viva/gfx"

// ToolEntry 是工具箱对外的工具目录项：标题、说明与分组名都已按当前语言解析。
//
// 外壳（标题栏固定图标、下拉菜单、命令面板）只读这份目录，不认识工具箱内部结构；
// 工具箱只实现 Toolbox，不反向依赖外壳。
type ToolEntry struct {
	// ID 是工具的稳定标识（tools.toolID），落盘与直达都用它。
	ID    string
	Title string
	Desc  string
	Group string
	Icon  gfx.Icon
}

// Toolbox 由工具箱页面实现（内部通过类型断言发现，不写进 Deps）。
type Toolbox interface {
	// ToolEntries 返回全部工具，顺序与工具箱首页分组展示顺序一致。
	ToolEntries() []ToolEntry
	// OpenTool 按 ID 直达工具页；未知 ID 返回 false 且不改当前页。
	OpenTool(id string) bool
}
