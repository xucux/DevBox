// Package tools 是工具箱：卡片首页 + 一组全部本地计算的工具。
//
// 剪贴板「带入 Base64」依赖 handoff.RegisterNamed("tools", …) 与 Receive 的语义，
// 改造时必须保持（AGENTS §6）：带入后直接进编码工具箱的 Base64 标签并完成编码。
package tools

import (
	"fmt"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"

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
}

// Feature 是工具箱页。字段只在窗口线程读写；工具自己的状态都留在本结构里，
// 切到别的工具再回来不丢。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	// active 为空表示卡片首页，否则是正在使用的工具。
	active toolID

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
	rsa    rsaState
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

	// toaster 是操作反馈（已复制…）；notice 是错误条的开关状态。
	toaster ui.Toaster
	notice  *alert.Alert
}

// New 构造工具箱页。
func New(d Deps) *Feature {
	f := &Feature{
		deps:   d,
		notice: alert.New(),
		enc:    encodingState{charset: charsets[0], fromBase: 16, toBase: 10},
		base:   baseState{from: 10},
		snow:   snowState{count: 1},
		hexgen: hexGenState{digitsText: "16"},
		rsa:    rsaState{size: 2048},
		qr:     qrState{size: 256},
		cron:   cronState{expr: "*/15 * * * *", count: 5},
		pass:   passwordState{length: 16, upper: true, lower: true, digits: true, symbols: true, count: 1},
		edit:   imgEditState{keepRatio: true, format: 0, quality: 85},
		color:  newColorState(),
		curl:   curlState{method: "GET", timeoutS: curlDefaultTimeoutS},
		pc:     portCheckState{host: "127.0.0.1", ports: "22,80,443,3306,6379", timeoutS: 3},
		subnet: subnetState{ipText: subnetDefaultIP, maskText: subnetDefaultMask},
	}
	f.color.sv = ui.Handlers{Cursor: gfx.PointerCursorCrosshair, Pointer: f.pickSV}
	f.color.hue = ui.Handlers{Cursor: gfx.PointerCursorCrosshair, Pointer: f.pickHue}
	return f
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "tools" }

// Title 返回页面标题（已按当前语言）。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.tools") }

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

// homeView 是首屏卡片网格：按分组列出全部工具。
func (f *Feature) homeView(c ui.C) {
	i18n := f.deps.I18n

	ui.Column(c).Fill().Pad(kit.PagePad).Gap(6).Children(func() {
		ui.Text(c, i18n.T("tools.title")).FontSize(18).Bold()
		ui.Text(c, i18n.T("tools.subtitle")).FontSize(11).Muted()

		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			for group := 0; group < groupCount; group++ {
				ui.Text(c, i18n.T(groupTitleKey(group))).FontSize(11).Muted().PadTop(12)
				ui.Grid(c, 232).FillWidth().Gap(10).Children(func() {
					for idx := range toolCatalog {
						if toolCatalog[idx].group != group {
							continue
						}
						f.toolCard(c, idx)
					}
				})
			}
		})
	})
}

// toolCard 是一张工具卡片：整块可点，悬停高亮。
//
// 与侧栏导航同一套做法（Row/Column + Hit，见 AGENTS 铁律 10）：
// ui.Button 的文字居中，卡片要的是「图标 + 左对齐标题」，所以不用按钮拼。
func (f *Feature) toolCard(c ui.C, idx int) {
	t := toolCatalog[idx]
	theme := c.Theme()
	cc := c.KeyInt(3000 + idx)
	label := f.deps.I18n.T(t.titleKey)

	card := ui.Column(cc).FillWidth().Height(86).Pad(12).Gap(6).Radius(10).
		Background(theme.Card).Border(1, theme.Border).
		Hit(ui.ID(cc), label).
		Hover(ui.Look{}.Background(theme.Secondary))
	clicked := card.Clicked()
	card.Children(func() {
		ui.Row(cc).Gap(8).Items(ui.Center).Children(func() {
			ui.Icon(cc, t.icon).Size(18, 18).Color(theme.Primary)
			ui.Text(cc, label).FontSize(13).Bold()
		})
		ui.Paragraph(cc, f.deps.I18n.T(t.descKey), 2).FontSize(10).Muted()
	})
	if clicked {
		f.active = t.id
	}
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

	ui.Column(c).Fill().Pad(kit.PagePad).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			if ui.Button(c, i18n.T("tools.back")).Ghost().Small().Clicked() {
				f.active = toolHome
			}
			ui.Text(c, i18n.T(t.titleKey)).FontSize(16).Bold()
			ui.Text(c, i18n.T(t.descKey)).FontSize(11).Muted()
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
		case toolRSA:
			f.rsaView(c)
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
		}
	})
}

// errorBar 画一条错误：给人话，并给「复制详情」——原始错误报给开发者时需要原文。
func (f *Feature) errorBar(c ui.C, err *string) {
	if *err == "" {
		return
	}
	f.notice.Reopen()
	f.notice.View(c, alert.Spec{
		Status:      ui.StatusDanger,
		Description: *err,
		Action:      f.deps.I18n.T("common.copyDetails"),
		Closable:    true,
	}).FillWidth()
	if f.notice.ActionClicked() {
		_ = clip.SetClipboardText(*err)
	}
	if f.notice.Closed() {
		*err = ""
	}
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
