// Package tools 是工具箱，包含可搜索的分组首页和各工具详情。
//
// 剪贴板「带入 Base64」依赖 handoff.RegisterNamed("tools", …) 与 Receive 的语义，
// 改造时必须保持（AGENTS §6）：带入后直接进编码工具箱的 Base64 标签并完成编码。
package tools

import (
	"fmt"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// Deps 是工具箱的依赖。
type Deps struct {
	I18n *kit.I18n
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
	// DB 是 data.db（bbolt）：目前只给 cURL 历史用，可为 nil（测试或库打不开）。
	DB *store.DB
	// Pinned 报告某工具当前是否固定在标题栏；TogglePin 切换固定状态。
	// 由装配层经外壳注入；任一为 nil 时（测试）卡片不提供固定菜单。
	Pinned    func(id string) bool
	TogglePin func(id string)
	// OpenPage 跳转到其它页面（如入口卡片「速查手册」→ feature/manual）。
	// 由装配层经外壳注入；为 nil 时（测试）入口卡片不响应点击。
	OpenPage func(pageID string)
}

// Feature 是工具箱页。字段只在窗口线程读写；工具自己的状态都留在本结构里，
// 切到别的工具再回来不丢。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	// active 为空表示卡片首页，否则是正在使用的工具。
	active toolID
	query  string // 首页搜索，进入详情再返回时保留，不写入磁盘。

	enc    encodingState
	hex    hexState
	hexgen hexGenState
	calc   calcState
	json   jsonState
	yaml   yamlState
	base   baseState
	uuid   uuidState
	snow   snowState
	jwt    jwtState
	sym    symState
	asym   asymState
	pqc    pqcState
	image  imageState
	qr     qrState
	cron   cronState
	pass   passwordState
	edit   imgEditState
	color  colorState
	regex  regexState
	adb    adbState

	curl   curlState
	pc     portCheckState
	subnet subnetState

	sslcheck   sslCheckState
	sslextract sslExtractState
	pfx        pfxToPemState
	sslgen     sslGenState

	// toaster 是操作反馈（已复制…）；errToasts 负责把工具错误去重后弹成 toast。
	toaster   ui.Toaster
	errToasts kit.ToasterOnce
}

// New 构造工具箱页。
func New(d Deps) *Feature {
	f := &Feature{
		deps:   d,
		enc:    encodingState{charset: charsets[0], fromBase: 16, toBase: 10},
		base:   baseState{from: 10},
		hex:    hexStateZero(),
		snow:   snowState{count: 1},
		hexgen: hexGenState{digitsText: "16"},
		sym:    symState{shift: 3},
		asym:   asymState{rsa: rsaState{size: 2048}, sm2: sm2State{uid: sm2DefaultUID, sigFmt: symOutHex}},
		qr:     qrState{size: 256},
		cron:   cronState{expr: "*/15 * * * *", count: 5},
		pass:   passwordState{length: 16, upper: true, lower: true, digits: true, symbols: true, count: 1},
		edit:   imgEditState{keepRatio: true, format: 0, quality: 85},
		color:  newColorState(),
		curl:   curlState{method: "GET", timeoutS: curlDefaultTimeoutS},
		pc:     portCheckState{host: "127.0.0.1", ports: "22,80,443,3306,6379", timeoutS: 3},
		subnet: subnetState{ipText: subnetDefaultIP, maskText: subnetDefaultMask},
		sslgen: sslGenState{rsaBits: 2048, storePwd: "12345678", alias: "ssl-demo", country: "CN"},
	}
	f.color.sv = ui.Handlers{Cursor: gfx.PointerCursorCrosshair, Pointer: f.pickSV}
	f.color.hue = ui.Handlers{Cursor: gfx.PointerCursorCrosshair, Pointer: f.pickHue}
	return f
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "tools" }

// Title 返回页面标题（已按当前语言）。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.tools") }

// ToolEntries 实现 kit.Toolbox：向外壳提供全部工具的目录（文案按当前语言解析）。
func (f *Feature) ToolEntries() []kit.ToolEntry {
	i18n := f.deps.I18n
	out := make([]kit.ToolEntry, 0, len(toolCatalog))
	for _, t := range toolCatalog {
		out = append(out, kit.ToolEntry{
			ID:    string(t.id),
			Title: i18n.T(t.titleKey),
			Desc:  i18n.T(t.descKey),
			Group: i18n.T(groupTitleKey(t.group)),
			Icon:  t.icon,
		})
	}
	return out
}

// OpenTool 实现 kit.Toolbox：按稳定 ID 直达工具页；未知 ID 返回 false 且不改当前页。
//
// 入口型工具（工具→页面，如速查手册）不切工具箱内部状态，而是经 OpenPage 跳到目标页面；
// 装配层没注入跳转（测试）时返回 false。
func (f *Feature) OpenTool(id string) bool {
	for _, t := range toolCatalog {
		if string(t.id) != id {
			continue
		}
		if route, ok := toolRoutes[t.id]; ok {
			if f.deps.OpenPage == nil {
				return false
			}
			f.deps.OpenPage(route)
			return true
		}
		f.active = t.id
		f.invalidate()
		return true
	}
	return false
}

// TopBar 隐藏外壳顶栏：工具箱首页自带卡片标题。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

// Receive 接收剪贴板「带入」：进编码工具箱，填入 Base64 标签并立即编码。
//
// 实现 handoff.Receiver；不切页（切页由发送方 handoff.Navigate 负责）。
func (f *Feature) Receive(p handoff.Payload) error {
	f.active = toolEncoding
	f.enc.tab = encTabBase64
	f.enc.input = p.Text
	f.runBase64(false)
	return nil
}

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if f.active == toolHome {
		f.homeView(c)
	} else {
		f.toolView(c)
	}
	// Toast 声明在页面最后：它自带层级，压在内容之上。
	ui.Toasts(c, &f.toaster)
}

// homeView 的搜索栏固定在滚动区上方。卡片始终以工具 ID 为键。
func (f *Feature) homeView(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).Fill().Pad(kit.PagePad).Gap(8).Children(func() {
		submitted := false
		ui.Row(c).FillWidth().Gap(16).Items(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, i18n.T("tools.title")).FontSize(20).Bold()
				ui.Paragraph(c, i18n.T("tools.subtitle"), 2).FontSize(12).Muted()
			})
			label := i18n.T("tools.search")
			search := ui.TextField(c, &f.query, label, label).Width(252).Icon(kit.IconActionSearch)
			if ui.Shortcut(c, ui.Primary, "f") {
				search.RequestFocus()
			}
			if f.query != "" && search.Action(kit.IconActionClose, i18n.T("tools.clearSearch")).ActionClicked() {
				f.query = ""
			}
			submitted = search.Submitted()
		})

		groups, count := f.matchingTools()
		if count == 0 {
			ui.Column(c).FillWidth().Grow(1).Gap(10).Center().Children(func() {
				ui.Icon(c, kit.IconActionSearch).Size(28, 28).Color(c.Theme().MutedForeground)
				ui.Text(c, i18n.T("tools.noResults")).FontSize(15).Bold()
				if ui.Button(c, i18n.T("tools.showAll")).Outline().Clicked() {
					f.query = ""
				}
			})
			return
		}
		// 查询改变时用新的滚动区，让新结果在输入当帧就从顶部开始。
		ui.Scroll(c.Key(f.query)).Grow(1).FillWidth().Scrollbars().PadRight(8).Children(func() {
			// 按结果数跨列，较小的分组可共享一行，例如设备与网络。
			ui.Grid(c, minToolWidth).FillWidth().Gap(10).PadTop(8).Children(func() {
				for group, indices := range groups {
					if len(indices) == 0 {
						continue
					}
					if submitted && count == 1 {
						f.active = toolCatalog[indices[0]].id
					}
					f.toolGroup(c.Key(groupTitleKey(group)), group, indices)
				}
			})
		})
	})
}

const minToolWidth = 210

func (f *Feature) toolGroup(c ui.C, group int, indices []int) {
	ui.Column(c).ColSpan(len(indices)).FillWidth().Gap(8).PadTop(4).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, f.deps.I18n.T(groupTitleKey(group))).FontSize(13).Bold()
			ui.Text(c, intLabel(len(indices))).FontSize(12).Muted()
			ui.Slot(c).Grow(1).Height(1).Background(c.Theme().Border)
		})
		ui.Grid(c, minToolWidth).FillWidth().Gap(10).Children(func() {
			for _, idx := range indices {
				tool := toolCatalog[idx]
				f.toolCard(c.Key(string(tool.id)), tool)
			}
		})
	})
}

// toolIcon 让首页和详情使用同一枚图标。深色与高亮主题要保证图标在浅色强调底上可辨。
func toolIcon(c ui.C, icon gfx.Icon) {
	theme := c.Theme()
	ink := kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary)
	ui.Row(c).Size(32, 32).Shrink(0).Center().Radius(8).Background(theme.Secondary).Children(func() {
		ui.Icon(c, icon).Size(18, 18).Color(ink)
	})
}

// toolCard 保持左对齐，整张卡片都可点击。说明在窄列最多两行，悬停可查看完整文本。
func (f *Feature) toolCard(c ui.C, t toolInfo) {
	theme := c.Theme()
	label, desc := f.deps.I18n.T(t.titleKey), f.deps.I18n.T(t.descKey)
	card := ui.Row(c).FillWidth().Height(76).PadX(12).PadTop(12).Gap(10).Items(ui.Start).Radius(10).
		Background(theme.Card).Border(1, theme.Border).EllipsisTooltip(true).
		HitWith(ui.ID(c), label, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand, Description: desc}).
		Hover(ui.Look{}.Border(theme.Primary).Background(kit.TintSurface(theme.Card, theme.Secondary, 0.4))).
		Focus(ui.Look{}.Ring(1, theme.Ring)).Pressed(ui.Look{}.Background(theme.Secondary)).Transition()
	if card.Clicked() {
		if route, ok := toolRoutes[t.id]; ok {
			if f.deps.OpenPage != nil {
				f.deps.OpenPage(route)
			}
		} else {
			f.active = t.id
		}
	}
	// 右键卡片固定/取消固定到标题栏；装配层没注入回调（测试）时不出这一项。
	if f.deps.Pinned != nil && f.deps.TogglePin != nil {
		id := string(t.id)
		pinned := f.deps.Pinned(id)
		ui.ContextMenu(c, card, func(menu *ui.MenuItems) {
			key := "tools.pin"
			if pinned {
				key = "tools.unpin"
			}
			if menu.Item(f.deps.I18n.T(key)).Icon(kit.IconActionPin).Clicked() {
				f.deps.TogglePin(id)
			}
		})
	}
	card.Children(func() {
		toolIcon(c, t.icon)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, label).FontSize(13).Bold().Ellipsis()
			ui.Paragraph(c, desc, 2).FontSize(12).LineHeight(16).Muted()
		})
	})
}

// toolView 是工具详情：返回 + 标题，然后交给各工具自己的页面。
func (f *Feature) toolView(c ui.C) {
	t := toolByID(f.active)
	if t.id == toolHome {
		f.active = toolHome
		f.homeView(c)
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Column(c).Fill().Pad(kit.PagePad).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			if ui.Button(c, i18n.T("tools.back")).Ghost().Small().Clicked() {
				f.active = toolHome
			}
			toolIcon(c, t.icon)
			ui.Text(c, i18n.T(t.titleKey)).FontSize(16).Bold()
			ui.Paragraph(c, i18n.T(t.descKey), 2).Grow(1).FontSize(12).Muted().EllipsisTooltip(true)
			// 进制转换输入即换算：页头给一个状态胶囊，和实时结果呼应。
			if f.active == toolBase {
				ui.Row(c).Shrink(0).Gap(6).PadX(10).PadY(4).Radius(12).
					Background(theme.Card).Border(1, theme.Border).Items(ui.Center).Children(func() {
					ui.Row(c).Size(6, 6).Radius(3).Background(theme.Primary)
					ui.Text(c, i18n.T("tools.base.live")).FontSize(11).Muted()
				})
			}
			// Hex 查看只读、单次上限 64 KB：页头标明，避免误以为可以编辑或会整文件加载。
			if f.active == toolHex {
				ui.Row(c).Shrink(0).Gap(6).PadX(10).PadY(4).Radius(12).
					Background(theme.Card).Border(1, theme.Border).Items(ui.Center).Children(func() {
					ui.Row(c).Size(6, 6).Radius(3).Background(theme.Primary)
					ui.Text(c, i18n.T("tools.hex.readOnlyPill")).FontSize(11).Muted()
				})
			}
		})
		ui.Divider(c)

		switch f.active {
		case toolEncoding:
			f.encodingView(c)
		case toolHex:
			f.hexView(c)
		case toolHexGen:
			f.hexgenView(c)
		case toolCalc:
			f.calcView(c)
		case toolJSON:
			f.jsonView(c)
		case toolYAML:
			f.yamlView(c)
		case toolBase:
			f.baseView(c)
		case toolUUID:
			f.uuidView(c)
		case toolSnow:
			f.snowflakeView(c)
		case toolJWT:
			f.jwtView(c)
		case toolSym:
			f.symView(c)
		case toolRSA:
			f.asymView(c)
		case toolPQC:
			f.pqcView(c)
		case toolImage:
			f.imageBody(c)
		case toolQR:
			f.qrView(c)
		case toolCron:
			f.cronView(c)
		case toolPassword:
			f.passwordView(c)
		case toolImgEdit:
			f.imgEditView(c)
		case toolColor:
			f.colorView(c)
		case toolRegex:
			f.regexView(c)
		case toolADB:
			f.adbView(c)
		case toolCurl:
			f.curlView(c)
		case toolPort:
			f.portCheckView(c)
		case toolSubnet:
			f.subnetView(c)
		case toolSSLCheck:
			f.sslCheckView(c)
		case toolSSLExtract:
			f.sslExtractView(c)
		case toolPfxToPem:
			f.pfxToPEMView(c)
		case toolSSLGen:
			f.sslGenView(c)
		}
	})
}

// errorBar 把工具错误以自动消失的 toast 提示；保留原字段给工具页内联展示与状态判断。
// 同一来源的同一错误只弹一次，清空后再次出错会重新提示。
func (f *Feature) errorBar(c ui.C, err *string) {
	_ = c
	f.errToasts.Show(&f.toaster, err, *err, ui.ToastError)
}

// copyText 把结果放回剪贴板并提示（自身回写由剪贴板页的抑制窗口兜住）。
func (f *Feature) copyText(text string, err *string) {
	if text == "" {
		return
	}
	if e := clip.SetClipboardText(text); e != nil {
		*err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.copyFailed"), e)
		f.invalidate()
		return
	}
	*err = ""
	f.toaster.Show(f.deps.I18n.T("tools.copied"), "", ui.ToastSuccess)
	f.invalidate()
}

// invalidate 请求重绘。
func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

// post 把后台结果送回窗口线程；测试没有 application 时直接执行。
func (f *Feature) post(fn func()) {
	if f.app != nil {
		f.app.Post(fn)
		return
	}
	fn()
}
