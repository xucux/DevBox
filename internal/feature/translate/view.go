package translate

import (
	"fmt"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// View 声明整页：标题与引擎状态、子页分段、内容区、右侧历史、弹窗。
func (f *Feature) View(c ui.C) {
	if f.deps.Cfg == nil {
		ui.Column(c).Fill().Items(ui.Center).Children(func() {
			ui.Text(c, f.deps.I18n.T("translate.err.noConfig")).FontSize(12).Muted()
		})
		return
	}
	f.syncChoices()
	theme := c.Theme()

	f.header(c)
	ui.Divider(c)

	ui.Row(c).Grow(1).Basis(0).FillWidth().FillHeight().Children(func() {
		ui.Column(c).Grow(1).Basis(0).FillHeight().Children(func() { f.body(c) })
		ui.Row(c).Width(1).FillHeight().Background(theme.Border)
		f.historyDrawer(c)
	})

	f.clearDialog(c)
	f.engineDialog(c)
	f.credentialDialog(c)
	ui.Toasts(c, &f.toaster)
}

// header 是页面标题行：标题 + 一句话说明 + 引擎下拉 + 凭证入口。
func (f *Feature) header(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadTop(12).PadBottom(9).Gap(10).Items(ui.Center).Children(func() {
		ui.Column(c).Gap(4).Children(func() {
			ui.Text(c, i18n.T("translate.title")).FontSize(18).Bold()
			ui.Text(c, i18n.T("translate.subtitle")).FontSize(11).Muted().Ellipsis()
		})
		ui.Spacer(c)

		dot := theme.MutedForeground
		if f.engineConfigured(f.engineID()) {
			dot = theme.Success
		}
		ui.Row(c).Size(7, 7).Radius(3.5).Background(dot)
		if ui.Select(c, &f.engineChoice, f.engineLabels, nil).Width(160).Changed() {
			f.selectEngine(f.engineChoice)
		}
		if ui.Button(c, i18n.T("translate.engine.manage")).Icon(kit.IconNavSettings).Ghost().IconOnly().
			Tooltip(i18n.T("translate.engine.manage")).Clicked() {
			f.openEngineDialog()
		}
	})
}

// body 声明分段控件与当前子页。
func (f *Feature) body(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadTop(10).Children(func() {
		ui.Choice(c, &f.page, []string{pageText, pageNaming}, func(v string) string {
			if v == pageNaming {
				return i18n.T("translate.tab.naming")
			}
			return i18n.T("translate.tab.text")
		}).Width(200).Changed()
	})

	switch f.page {
	case pageNaming:
		f.namingPage(c)
	default:
		f.textPage(c)
	}
}

// textPage 是文本翻译子页。
func (f *Feature) textPage(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	f.langRow(c)

	// 原文卡片
	ui.Column(c).Grow(1).FillWidth().PadX(kit.PagePad).PadTop(10).Children(func() {
		ui.Column(c).Grow(1).FillWidth().Pad(10).Radius(8).Background(theme.Card).Children(func() {
			ui.Text(c, i18n.T("translate.label.source")).FontSize(11).Muted()
			ui.TextArea(c, &f.src, i18n.T("translate.label.source"), i18n.T("translate.placeholder.source")).
				FillWidth().Grow(1).Background(theme.Muted)
			ui.Row(c).FillWidth().Children(func() {
				ui.Spacer(c)
				ui.Text(c, fmt.Sprintf("%d", utf8.RuneCountInString(f.src))).FontSize(10).Muted()
			})
		})
	})

	f.actionRow(c)

	// 译文卡片
	ui.Column(c).Grow(1).FillWidth().PadX(kit.PagePad).PadBottom(4).Children(func() {
		ui.Column(c).Grow(1).FillWidth().Pad(10).Radius(8).Background(theme.Card).Children(func() {
			ui.Text(c, i18n.T("translate.label.result")).FontSize(11).Muted()
			ui.TextArea(c, &f.dst, i18n.T("translate.label.result"), i18n.T("translate.placeholder.result")).
				FillWidth().Grow(1).Background(theme.Muted)
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if f.errText != "" {
					ui.Text(c, f.errText).FontSize(11).Color(theme.Danger).Ellipsis().Grow(1)
					if f.errNotConfigured {
						if ui.Button(c, i18n.T("translate.btn.goConfig")).Ghost().Small().Clicked() {
							f.openCredential(f.engineID())
						}
					}
					if f.errDetail != "" {
						if ui.Button(c, i18n.T("translate.btn.copyDetails")).Ghost().Small().Clicked() {
							if err := f.setClipboard(f.errDetail); err == nil {
								f.toast(i18n.T("translate.toast.detailsCopied"), ui.ToastSuccess)
							}
						}
					}
					return
				}
				ui.Spacer(c)
				if f.meta != "" {
					ui.Text(c, f.meta).FontSize(10).Muted()
				}
			})
		})
	})

	f.hintRow(c)
}

// langRow 是语向选择：源语言、交换、目标语言。
func (f *Feature) langRow(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadTop(10).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("translate.label.sourceLang")).FontSize(11).Muted()
		if ui.Select(c, &f.srcChoice, f.srcLabels, nil).Width(150).Changed() {
			if idx := indexOf(f.srcLabels, f.srcChoice); idx >= 0 {
				f.srcLang = f.srcCodes[idx]
				f.persistLangs()
			}
		}
		if ui.Button(c, "⇄").Ghost().Small().Tooltip(i18n.T("translate.label.swap")).Clicked() {
			f.swapLangs()
		}
		ui.Text(c, i18n.T("translate.label.targetLang")).FontSize(11).Muted()
		if ui.Select(c, &f.dstChoice, f.dstLabels, nil).Width(150).Changed() {
			if idx := indexOf(f.dstLabels, f.dstChoice); idx >= 0 {
				f.dstLang = f.dstCodes[idx]
				f.persistLangs()
			}
		}
		ui.Spacer(c)
		if f.detected != LangAuto && f.detected != "" {
			ui.Text(c, i18n.Tf("translate.label.detected", "lang", i18n.T(f.detected.LabelKey()))).
				FontSize(10).Muted()
		}
	})
}

// actionRow 是翻译、粘贴、清空、用作原文、复制译文。
func (f *Feature) actionRow(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("translate.btn.translate")).Loading(f.translating).Clicked() {
			f.startTranslate()
		}
		if f.translating {
			ui.Spinner(c)
			if f.progress != "" {
				ui.Text(c, f.progress).FontSize(10).Muted()
			}
			if ui.Button(c, i18n.T("translate.btn.stop")).DestructiveOutline().Clicked() {
				f.cancelTranslate()
			}
		}
		if ui.Button(c, i18n.T("translate.btn.paste")).Outline().Clicked() {
			f.pasteSource()
		}
		if ui.Button(c, i18n.T("translate.btn.clear")).Ghost().Clicked() {
			f.src, f.dst, f.meta, f.detected = "", "", "", LangAuto
			f.errText, f.errDetail, f.errNotConfigured = "", "", false
			f.invalidate()
		}
		ui.Spacer(c)
		if f.dst != "" {
			if ui.Button(c, i18n.T("translate.btn.useAsSource")).Outline().Clicked() {
				f.useAsSource()
			}
			if ui.Button(c, i18n.T("translate.btn.copy")).Outline().Icon(kit.IconActionCopy).Clicked() {
				f.copyResult()
			}
		}
	})
}

// hintRow 是底部快捷键提示与引擎配置状态。
func (f *Feature) hintRow(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("translate.hint.keys")).FontSize(10).Muted().Ellipsis().Grow(1)
		ui.Text(c, f.engineStatusText()).FontSize(10).Muted()
	})
}

// engineStatusText 拼「阿里云 ✓　腾讯云 未配置」。
func (f *Feature) engineStatusText() string {
	i18n := f.deps.I18n
	parts := make([]string, 0, len(EngineIDs()))
	for _, id := range EngineIDs() {
		label := EngineLabel(i18n, id)
		if f.engineConfigured(id) {
			label += " ✓"
		} else {
			label += " " + i18n.T("translate.engine.missing")
		}
		parts = append(parts, label)
	}
	return oneLine(joinText(parts, "　"))
}

// historyDrawer 是右侧历史栏。
func (f *Feature) historyDrawer(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	var entries []Entry
	if f.svc.History() != nil {
		entries = f.svc.History().Entries()
	}

	ui.Column(c).Width(223).FillHeight().Background(theme.Card).Children(func() {
		ui.Row(c).FillWidth().PadX(10).PadY(8).Gap(6).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("translate.history.title")).FontSize(12).Bold()
			ui.Text(c, fmt.Sprintf("%d", len(entries))).FontSize(10).Muted()
			ui.Spacer(c)
			if len(entries) > 0 {
				if ui.Button(c, i18n.T("translate.history.clear")).Ghost().Small().Clicked() {
					f.clearOpen = true
				}
			}
		})
		ui.Divider(c)

		if len(entries) == 0 {
			ui.Text(c, i18n.T("translate.history.empty")).FontSize(11).Muted().Pad(12)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			// 最新的在最上面：历史按时间升序落盘，展示时倒序。
			for i := len(entries) - 1; i >= 0; i-- {
				f.historyRow(c, i, entries[i])
			}
		})
		ui.Divider(c)
		ui.Text(c, i18n.T("translate.history.hint")).FontSize(10).Muted().Pad(8)
	})
}

// historyRow 是一条历史：时间 + 引擎、原文一行、译文一行；整行可点回填。
func (f *Feature) historyRow(c ui.C, index int, e Entry) {
	theme := c.Theme()
	cc := c.KeyInt(index)
	row := ui.Row(cc).FillWidth().PadX(10).PadY(7).Gap(6).
		Hit(ui.ID(cc), oneLine(e.Text)).
		Hover(ui.Look{}.Background(theme.Hover))
	if row.Clicked() {
		f.fillFromHistory(e)
	}
	row.Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, e.At.Format("15:04")).FontSize(9).Muted()
			ui.Text(cc, oneLine(e.Text)).FontSize(12).Ellipsis()
			ui.Text(cc, oneLine(e.Out)).FontSize(11).Muted().Ellipsis()
		})
	})
}

// clearDialog 是清空历史的确认框。
func (f *Feature) clearDialog(c ui.C) {
	if !f.clearOpen {
		return
	}
	i18n := f.deps.I18n
	count := 0
	if f.svc.History() != nil {
		count = len(f.svc.History().Entries())
	}
	ui.Modal(c, &f.clearOpen, i18n.T("translate.history.clearTitle"), ui.ModalSpec{Width: 440},
		func() {
			ui.Text(c, i18n.Tf("translate.history.clearBody", "count", fmt.Sprintf("%d", count))).FontSize(12)
			ui.Text(c, i18n.T("translate.history.clearHint")).FontSize(11).Muted()
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.clearOpen = false
			}
			if ui.Button(c, i18n.T("common.delete")).Destructive().Clicked() {
				f.clearOpen = false
				if f.svc.History() != nil {
					if err := f.svc.History().Clear(); err != nil {
						f.toast(err.Error(), ui.ToastError)
						return
					}
				}
				f.toast(i18n.T("translate.history.cleared"), ui.ToastSuccess)
			}
		})
}

// selectEngine 处理引擎下拉的选择。
func (f *Feature) selectEngine(choice string) {
	i18n := f.deps.I18n
	// 选到「配置引擎…」：打开引擎列表（三个服务商都能选），并把下拉复位到当前引擎。
	if choice == i18n.T("translate.engine.configure") {
		f.openEngineDialog()
		f.engineChoice = EngineLabel(i18n, f.engineID())
		return
	}
	if choice == i18n.T("translate.engine.notReady") {
		// 一个引擎都没配时下拉里只有这个占位项：点它也该有反应（去配一个）。
		f.openEngineDialog()
		return
	}
	idx := indexOf(f.engineLabels, choice)
	if idx < 0 || idx >= len(f.engineIDs) || f.engineIDs[idx] == "" {
		return
	}
	id := NormalizeEngineID(f.engineIDs[idx])
	if f.deps.Cfg == nil {
		return
	}
	f.deps.Cfg.Translate.Engine = string(id)
	before := f.dstLang
	f.normalizeLangs(id)
	if err := f.saveConfig(); err != nil {
		f.toast(err.Error(), ui.ToastError)
	}
	if before != f.dstLang {
		// 新引擎不支持原目标语种：明确告诉用户，而不是静默改语向。
		f.toast(f.deps.I18n.Tf("translate.lang.fallback", "lang", i18n.T(f.dstLang.LabelKey())), ui.ToastWarning)
	}
	f.syncChoices()
	f.invalidate()
}

// joinText 用小分隔符拼字符串（不用 strings.Join 是为了保持「全角空格」在 i18n 之外）。
func joinText(parts []string, sep string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += sep
		}
		out += p
	}
	return out
}
