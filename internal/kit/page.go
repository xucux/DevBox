package kit

// PagePad 是页面外层的统一内边距。
//
// 各功能页以前各写各的（16 / 20 / 12+16+20），同一窗口里切页时内容边缘会跳。
// 页面外层一律用它；页面内部的局部间距仍由各页自己决定。
const PagePad = 16

// TopBar 是功能页对内容区顶部栏的自定义声明。
//
// 外壳默认**不画顶栏**：模块名由侧栏高亮表达，计划迭代是开发期信息，主题属于设置项。
// 只有实现了 TopBarProvider 且返回了非空内容的页面才有这一行（如局域网聊天的服务器与在线人数）。
type TopBar struct {
	// Hidden 为真时不画顶栏（等价于不实现该接口）。
	Hidden bool
	// Title 是左侧标题；为空则只画 Meta。
	Title string
	// Meta 是标题右侧的补充说明（状态、人数等）。
	Meta string
	// Right 是右侧的附注；为空则不占位。
	Right string
}

// TopBarProvider 由需要在内容区顶部展示状态的页面实现（如局域网聊天的服务器/在线人数）。
//
// 外壳在每帧声明顶栏时做一次类型断言；不实现该接口的页面没有顶栏，内容直接从顶部开始。
type TopBarProvider interface {
	TopBar() TopBar
}
