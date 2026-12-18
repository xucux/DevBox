package aichat

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// thinkingJSONExamples 是模型弹窗里的示例按钮：点击只填草稿，保存才落盘。
var thinkingJSONExamples = []struct {
	LabelKey string
	JSON     string
}{
	{"aichat.model.thinking.exEnabled", `{"type":"enabled","effort":"high","thinkingEffortOptions":["low","medium","high"]}`},
	{"aichat.model.thinking.exDisabled", `{"type":"disabled","effort":"medium","thinkingEffortOptions":["minimal","low","medium","high"]}`},
	{"aichat.model.thinking.exCustom", `{"type":"enabled","effort":"xhigh","thinkingEffortOptions":["low","medium","high","xhigh"]}`},
	{"aichat.model.thinking.exBudget", `{"type":"enabled","effort":"high","budgetTokens":12000,"thinkingEffortOptions":["low","medium","high"]}`},
	{"aichat.model.thinking.exUnsupported", `{"type":"unsupported"}`},
}

// summarizeThinkingJSON 把模型弹窗里的思考 JSON 转成一行摘要。
func summarizeThinkingJSON(text string, i18n *kit.I18n) string {
	t, err := parseThinkingJSON(text)
	if err != nil {
		return i18n.T("aichat.model.thinking.invalidShort")
	}
	if t == nil {
		return i18n.T("aichat.model.thinking.empty")
	}
	if t.Type == "unsupported" {
		return i18n.T("aichat.model.thinking.summaryUnsupported")
	}
	state := i18n.T("aichat.model.thinking.stateOff")
	if t.Type == "enabled" {
		state = i18n.T("aichat.model.thinking.stateOn")
	}
	effort := t.Effort
	if effort == "" {
		effort = i18n.T("aichat.chat.thinking.default")
	}
	summary := i18n.Tf("aichat.model.thinking.summary", "state", state, "effort", effort,
		"options", strings.Join(t.Options(), " / "))
	if t.BudgetTokens > 0 {
		summary += " · " + i18n.Tf("aichat.chat.thinking.budget", "n", strconv.Itoa(t.BudgetTokens))
	}
	return summary
}

// dialogs 声明页面上的全部弹窗；同一时刻只会打开其中一个。
func (f *Feature) dialogs(c ui.C) {
	f.deleteDialog(c)
	f.modelDialog(c)
	f.remoteModelDialog(c)
	f.importDialog(c)
	f.exportDialog(c)
	f.promptDialog(c)
	f.traceDialog(c)
}

// deleteDialog 是删除供应商确认框。
func (f *Feature) deleteDialog(c ui.C) {
	if !f.deleteOpen || f.deleteID == "" {
		return
	}
	i18n := f.deps.I18n
	p := f.providerAt(findProvider(f.deps.Cfg, f.deleteID))
	ui.Modal(c, &f.deleteOpen, i18n.T("aichat.provider.deleteTitle"), ui.ModalSpec{Width: 440},
		func() {
			ui.Text(c, i18n.Tf("aichat.provider.deleteBody", "name", p.Name)).FontSize(12)
			ui.Text(c, i18n.T("aichat.provider.deleteHint")).FontSize(11).Muted()
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.deleteOpen = false
			}
			if ui.Button(c, i18n.T("common.delete")).Destructive().Clicked() {
				f.deleteProvider(f.deleteID)
			}
		})
	if !f.deleteOpen {
		f.deleteID = ""
	}
}

// modelDialog 是新增/编辑模型。
func (f *Feature) modelDialog(c ui.C) {
	if !f.modelOpen {
		return
	}
	i18n := f.deps.I18n
	title := i18n.T("aichat.model.addTitle")
	if f.modelEdit {
		title = i18n.T("aichat.model.editTitle")
	}
	ui.Modal(c, &f.modelOpen, title, ui.ModalSpec{Width: 560},
		func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				// TextField 的 label 只是无障碍名，不会画在界面上；每项自己画一行标题。
				ui.Text(c, i18n.T("aichat.model.id")).FontSize(11).Muted()
				ui.TextField(c, &f.modelForm.ID, i18n.T("aichat.model.id"), i18n.T("aichat.model.idHint"))
				ui.Text(c, i18n.T("aichat.model.name")).FontSize(11).Muted()
				ui.TextField(c, &f.modelForm.Name, i18n.T("aichat.model.name"), "")
				ui.Row(c).FillWidth().Gap(10).Items(ui.End).Children(func() {
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, i18n.T("aichat.model.context")).FontSize(11).Muted()
						ui.TextField(c, &f.modelForm.Context, i18n.T("aichat.model.context"), "")
					})
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, i18n.T("aichat.model.output")).FontSize(11).Muted()
						ui.TextField(c, &f.modelForm.Output, i18n.T("aichat.model.output"), "")
					})
				})
				ui.Switch(c, &f.modelForm.Stream, i18n.T("aichat.model.stream"))

				ui.Text(c, i18n.T("aichat.model.thinking")).FontSize(11).Muted()
				if ui.TextArea(c, &f.modelForm.ThinkingJSON, i18n.T("aichat.model.thinking"),
					i18n.T("aichat.model.thinkingHint")).Mono().Height(106).FillWidth().Changed() {
					f.modelForm.ThinkingErr = ""
				}
				if f.modelForm.ThinkingErr != "" {
					ui.Text(c, f.modelForm.ThinkingErr).FontSize(10).Color(c.Theme().Danger).
						OverflowWrap(ui.OverflowWrapAnywhere)
				} else {
					ui.Text(c, summarizeThinkingJSON(f.modelForm.ThinkingJSON, i18n)).FontSize(10).Muted()
				}
				ui.Text(c, i18n.T("aichat.model.thinking.examples")).FontSize(10).Muted()
				for start := 0; start < len(thinkingJSONExamples); start += 3 {
					end := start + 3
					if end > len(thinkingJSONExamples) {
						end = len(thinkingJSONExamples)
					}
					ui.Row(c).FillWidth().Gap(6).Children(func() {
						for i := start; i < end; i++ {
							example := thinkingJSONExamples[i]
							cc := c.KeyInt(3300 + i)
							if ui.Button(cc, i18n.T(example.LabelKey)).Outline().Small().Clicked() {
								f.modelForm.ThinkingJSON = example.JSON
								f.modelForm.ThinkingErr = ""
								f.invalidate()
							}
						}
					})
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.modelOpen = false
			}
			if ui.Button(c, i18n.T("common.save")).Outline().Clicked() {
				f.commitModel()
			}
		})
}

// importDialog 是导入 i-code 导出包。
func (f *Feature) importDialog(c ui.C) {
	if !f.importOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.importOpen, i18n.T("aichat.import.title"), ui.ModalSpec{Width: 720},
		func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Text(c, i18n.T("aichat.import.hint")).FontSize(11).Muted()
				if ui.TextArea(c, &f.importText, i18n.T("aichat.import.text"), i18n.T("aichat.import.placeholder")).
					Mono().Height(180).Changed() {
					f.importPreview = nil
					f.importErr = ""
				}
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					if ui.Button(c, i18n.T("aichat.import.chooseFile")).Outline().Small().Clicked() {
						f.pickImportFile(c)
					}
					if ui.Button(c, i18n.T("aichat.import.parse")).Small().Clicked() {
						f.parseImport()
					}
					ui.Spacer(c).Grow(1)
					if f.importErr != "" {
						ui.Text(c, f.importErr).FontSize(11).Muted().Ellipsis()
					}
				})
				if f.importPreview != nil {
					f.importPreviewView(c)
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.importOpen = false
				return
			}
			if f.importPreview != nil && ui.Button(c, i18n.T("aichat.import.confirm")).Outline().Clicked() {
				f.confirmImport()
			}
		})
	if !f.importOpen {
		f.importPreview = nil
		f.importErr = ""
	}
}

// importPreviewView 展示解析结果与警告。
func (f *Feature) importPreviewView(c ui.C) {
	i18n := f.deps.I18n
	pv := f.importPreview
	ui.Column(c).FillWidth().Gap(6).Pad(10).Radius(6).Background(c.Theme().Muted).Children(func() {
		ui.Row(c).Gap(10).Items(ui.Center).Children(func() {
			ui.Text(c, pv.Provider.Name).FontSize(13).Bold()
			ui.Badge(c, pv.Provider.Type)
			ui.Text(c, i18n.Tf("aichat.import.summary", "models", fmt.Sprintf("%d", pv.ModelCount()))).
				FontSize(11).Muted()
		})
		ui.Text(c, pv.Provider.BaseURL).FontSize(10).Muted().Ellipsis()
		for _, warn := range pv.Warnings {
			ui.Text(c, importWarningText(i18n, warn)).FontSize(11).Muted()
		}
	})
}

// importWarningText 把警告码翻成一句话。
func importWarningText(i18n *kit.I18n, warn Warning) string {
	text := i18n.T("aichat.import.warn." + warn.Code)
	if strings.TrimSpace(warn.Detail) != "" {
		return i18n.Tf("aichat.import.warnDetail", "text", text, "detail", warn.Detail)
	}
	return text
}

// pickImportFile 打开自绘文件选择器读取导出文本。
func (f *Feature) pickImportFile(c ui.C) {
	_ = c
	kit.OpenFilePicker(kit.FilePickerOptions{
		Title:    f.deps.I18n.T("aichat.import.chooseFile"),
		Patterns: []string{"*.json;*.txt"},
		OnPick: func(path string) {
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				f.importErr = kit.Humanize(readErr)
				f.invalidate()
				return
			}
			if len(raw) > 4<<20 {
				f.importErr = f.deps.I18n.T("aichat.import.fileTooLarge")
				f.invalidate()
				return
			}
			f.importText = strings.TrimSpace(string(raw))
			f.importPreview = nil
			f.importErr = ""
			f.invalidate()
		},
	})
}

// parseImport 解析并生成预览。
func (f *Feature) parseImport() {
	cfg := f.deps.Cfg
	var existing []core.AIProvider
	if cfg != nil {
		existing = cfg.AIChat.Providers
	}
	preview, err := buildImport(f.importText, existing)
	if err != nil {
		f.importPreview = nil
		f.importErr = kit.Humanize(err)
		f.invalidate()
		return
	}
	f.importPreview = preview
	f.importErr = ""
	f.invalidate()
}

// confirmImport 写配置与密钥链。
func (f *Feature) confirmImport() {
	cfg := f.deps.Cfg
	if cfg == nil || f.importPreview == nil {
		return
	}
	p := f.importPreview.Provider
	slug, _ := uniqueSlug(p.Slug, cfg.AIChat.Providers)
	p.Slug = slug
	p.KeyRef = slug
	p.SortOrder = len(cfg.AIChat.Providers)
	cfg.AIChat.Providers = append(cfg.AIChat.Providers, p)
	if key := strings.TrimSpace(f.importPreview.Key); key != "" {
		if err := f.storeSecret(p, key); err != nil {
			f.toaster.Show(f.deps.I18n.Tf("aichat.import.keyFailed", "err", kit.Humanize(err)), "", ui.ToastWarning)
		} else {
			f.markKey(p.ID, true)
		}
	}
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.importOpen = false
	f.importPreview = nil
	f.importText = ""
	f.selID = p.ID
	f.syncForm()
	f.tab = tabProviders
	f.toaster.Show(f.deps.I18n.Tf("aichat.import.done", "name", p.Name), "", ui.ToastSuccess)
	f.invalidate()
}

// exportDialog 是导出当前供应商。
func (f *Feature) exportDialog(c ui.C) {
	if !f.exportOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.exportOpen, i18n.T("aichat.export.title"), ui.ModalSpec{Width: 700},
		func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				if ui.Switch(c, &f.exportSecrets, i18n.T("aichat.export.includeSecrets")).Changed() {
					f.refreshExport()
				}
				ui.Text(c, i18n.T("aichat.export.hint")).FontSize(11).Muted()
				if f.exportErr != "" {
					ui.Text(c, f.exportErr).FontSize(11).Muted()
				}
				ui.TextArea(c, &f.exportText, i18n.T("aichat.export.text"), "").
					Mono().Height(180).ReadOnly(true)
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.exportOpen = false
				return
			}
			if ui.Button(c, i18n.T("aichat.export.saveFile")).Outline().Clicked() {
				f.saveExportFile()
			}
			if ui.Button(c, i18n.T("aichat.export.copy")).Small().Clicked() {
				if f.exportText != "" {
					if err := clip.SetClipboardText(f.exportText); err != nil {
						f.fail(err)
					} else {
						f.toaster.Show(i18n.T("aichat.export.copied"), "", ui.ToastSuccess)
					}
				}
			}
		})
	if !f.exportOpen {
		f.exportErr = ""
	}
}

// openExport 生成导出文本并打开弹窗。
func (f *Feature) openExport() {
	if f.deps.Cfg == nil {
		return
	}
	f.exportSecrets = false
	f.exportOpen = true
	f.refreshExport()
}

// refreshExport 按当前开关重新生成导出文本。
func (f *Feature) refreshExport() {
	f.exportErr = ""
	f.exportText = ""
	p := f.providerAt(findProvider(f.deps.Cfg, f.selID))
	if p.ID == "" {
		f.exportErr = f.deps.I18n.T("aichat.export.noProvider")
		return
	}
	key, err := f.loadSecret(p)
	if err != nil && f.exportSecrets {
		f.exportErr = kit.Humanize(err)
		return
	}
	text, err := encodeExport(p, key, f.exportSecrets)
	if err != nil {
		f.exportErr = kit.Humanize(err)
		return
	}
	f.exportText = text
}

// saveExportFile 把导出文本保存成文件（含密钥时权限 0600）。
func (f *Feature) saveExportFile() {
	if f.exportText == "" {
		return
	}
	p := f.providerAt(findProvider(f.deps.Cfg, f.selID))
	name := strings.TrimSpace(p.Slug)
	if name == "" {
		name = "provider"
	}
	path, err := vivaapp.SaveFile(vivaapp.SaveFileOptions{
		Title:            f.deps.I18n.T("aichat.export.saveFile"),
		SuggestedName:    name + "-provider.txt",
		DefaultExtension: "txt",
		Filters:          []vivaapp.FileFilter{{Name: "Text", Pattern: "*.txt"}},
	})
	if err != nil {
		f.exportErr = kit.Humanize(err)
		f.invalidate()
		return
	}
	if err := os.WriteFile(path, []byte(f.exportText), 0o600); err != nil {
		f.exportErr = kit.Humanize(err)
		f.invalidate()
		return
	}
	f.toaster.Show(f.deps.I18n.T("aichat.export.saved"), "", ui.ToastSuccess)
	f.invalidate()
}

// promptDialog 编辑翻译提示词。
func (f *Feature) promptDialog(c ui.C) {
	if !f.promptOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.promptOpen, i18n.T("aichat.translate.promptTitle"), ui.ModalSpec{Width: 680},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.T("aichat.translate.promptHint")).FontSize(11).Muted()
				ui.TextArea(c, &f.promptDraft, i18n.T("aichat.translate.prompt"), "").
					Mono().Height(180)
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.promptOpen = false
			}
			if ui.Button(c, i18n.T("aichat.translate.promptSave")).Outline().Clicked() {
				if f.deps.Cfg != nil {
					if strings.TrimSpace(f.promptDraft) == "" {
						f.promptDraft = core.DefaultTranslatePrompt
					}
					f.deps.Cfg.AIChat.TranslatePrompt = f.promptDraft
					if err := f.saveConfig(); err != nil {
						f.fail(err)
						return
					}
				}
				f.promptOpen = false
				f.toaster.Show(i18n.T("aichat.translate.promptSaved"), "", ui.ToastSuccess)
				f.invalidate()
			}
		})
}
