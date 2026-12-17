package aichat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// providerView 声明供应商配置子页。
func (f *Feature) providerView(c ui.C) {
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	if cfg == nil {
		f.emptyView(c, i18n.T("aichat.provider.noConfig"), "", nil)
		return
	}
	providers := cfg.AIChat.Providers
	if f.selID == "" || findProvider(cfg, f.selID) < 0 {
		if len(providers) > 0 {
			f.selID = providers[0].ID
			f.syncForm()
		} else {
			f.selID = ""
			f.form = providerForm{}
		}
	}

	ui.Row(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Width(270).FillHeight().Children(func() {
			ui.Row(c).FillWidth().PadX(10).PadY(8).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("aichat.provider.list")).FontSize(12).Bold()
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("aichat.import.title")).Ghost().Small().Clicked() {
					f.importOpen = true
					f.importText = ""
					f.importPreview = nil
					f.importErr = ""
				}
				if ui.Button(c, i18n.T("aichat.provider.add")).Small().Clicked() {
					f.addProvider()
				}
			})
			ui.Divider(c)
			if len(providers) == 0 {
				// 与 MCP 列表同一套空态写法：Wrap 折行，避免长句撑出左栏。
				ui.Column(c).Grow(1).FillWidth().Pad(16).Children(func() {
					ui.Wrap(c, i18n.T("aichat.provider.empty")).FontSize(12).Muted().TextCenter()
				})
				return
			}
			ui.List(c, &f.providerL, len(providers), func(row ui.ListRow) {
				f.providerRow(row)
			}).Grow(1).FillWidth()
			if idx := f.providerL.Selected(); idx >= 0 && idx < len(providers) && providers[idx].ID != f.selID {
				f.selID = providers[idx].ID
				f.setKeyText("")
				f.syncForm()
				f.invalidate()
			}
		})
		ui.Divider(c)
		f.providerDetail(c)
	})
}

// providerRow 是左侧供应商的一行。
func (f *Feature) providerRow(row ui.ListRow) {
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	if cfg == nil || row.Index < 0 || row.Index >= len(cfg.AIChat.Providers) {
		return
	}
		p := cfg.AIChat.Providers[row.Index]
		theme := row.C.Theme()
		row.Element.PadX(10).PadY(8).Gap(8).Items(ui.Center)
		if p.ID == f.selID {
			row.Element.Background(theme.Secondary)
		}
		row.Element.Children(func() {
			ui.Column(row.C).Grow(1).Gap(2).Children(func() {
				ui.Text(row.C, p.Name).FontSize(12).Bold().Ellipsis()
				ui.Text(row.C, protocolLabel(p.Type)+" · "+shortURL(p.BaseURL)).FontSize(10).Muted().Ellipsis()
			})
		if !p.Enabled {
			ui.Badge(row.C, i18n.T("aichat.provider.disabled"))
		} else if f.keyChecked[p.ID] && !f.keyState[p.ID] {
			ui.Badge(row.C, i18n.T("aichat.provider.noKey"))
		}
		if ui.Switch(row.C, &cfg.AIChat.Providers[row.Index].Enabled, "").
			Hit(ui.ID(row.C), p.Name).Changed() {
			if err := f.saveConfig(); err != nil {
				f.fail(err)
			}
			f.ensureChatSelection()
			f.invalidate()
		}
	})
}

// providerDetail 是右侧详情表单。
func (f *Feature) providerDetail(c ui.C) {
	i18n := f.deps.I18n
	if f.form.ID == "" {
		ui.Column(c).Grow(1).FillHeight().Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.provider.pick")).FontSize(12).Muted()
		})
		return
	}

	ui.Column(c).Grow(1).FillHeight().Children(func() {
		ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.provider.detail")).FontSize(12).Bold()
			ui.Spacer(c).Grow(1)
			if f.testing {
				ui.Spinner(c)
			}
			if ui.Button(c, i18n.T("aichat.provider.test")).Outline().Small().Loading(f.testing).Clicked() {
				f.testConnection()
			}
			if ui.Button(c, i18n.T("aichat.provider.save")).Small().Clicked() {
				f.saveProvider()
			}
		})
		ui.Divider(c)
		ui.Scroll(c).Grow(1).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(10).Children(func() {
				// 标题一律自己画：ui.TextField/TextArea 的 Label 只进无障碍树，不画在界面上；
				// 只靠 placeholder 的话，填了内容或 placeholder 为空时就认不出这一项是什么。
				ui.Text(c, i18n.T("aichat.provider.name")).FontSize(11).Muted()
				ui.TextField(c, &f.form.Name, i18n.T("aichat.provider.name"), "")
				ui.Text(c, i18n.T("aichat.provider.slug")).FontSize(11).Muted()
				ui.TextField(c, &f.form.Slug, i18n.T("aichat.provider.slug"), "").ReadOnly(true)
				ui.Text(c, i18n.T("aichat.provider.slugHint")).FontSize(10).Muted()

				ui.Text(c, i18n.T("aichat.provider.type")).FontSize(11).Muted()
				f.protocolChooser(c)
				if preview := protocolEndpointPreview(f.form.Type, f.form.BaseURL, f.form.RawURL); preview != "" {
					ui.Text(c, i18n.Tf("aichat.provider.endpointPreview", "url", preview)).FontSize(10).Muted().Ellipsis()
				}

				ui.Text(c, i18n.T("aichat.provider.baseURL")).FontSize(11).Muted()
				ui.TextField(c, &f.form.BaseURL, i18n.T("aichat.provider.baseURL"), i18n.T("aichat.provider.baseURLHint"))
				ui.Switch(c, &f.form.RawURL, i18n.T("aichat.provider.rawURL"))
				ui.Text(c, i18n.T("aichat.provider.rawURLHint")).FontSize(10).Muted()
				ui.Switch(c, &f.form.Enabled, i18n.T("aichat.provider.enabled"))

				// 密钥：绑 ui.Field 才能在运行时切 Secure（显示/隐藏明文）。
				// Secure 是「每帧根据 keyVisible 重设」而不是一次性的 Box 选项。
				ui.Text(c, i18n.T("aichat.provider.apiKey")).FontSize(11).Muted()
				f.keyField.Secure = !f.keyVisible
				ui.Row(c).FillWidth().Gap(8).Items(ui.End).Children(func() {
					ui.Column(c).Grow(1).Children(func() {
						ui.TextField(c, &f.keyField, i18n.T("aichat.provider.apiKey"), f.keyPlaceholder()).FillWidth()
					})
					label := i18n.T("aichat.provider.keyShow")
					if f.keyVisible {
						label = i18n.T("aichat.provider.keyHide")
					}
					if ui.Button(c, label).Ghost().Small().IconOnly().Icon(kit.IconActionPreview).Tooltip(label).Clicked() {
						f.toggleKeyVisible()
					}
				})
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					if f.keyState[f.form.ID] {
						ui.Text(c, i18n.T("aichat.provider.keySaved")).FontSize(10).Muted()
						if ui.Button(c, i18n.T("aichat.provider.clearKey")).Ghost().Small().Clicked() {
							f.clearKey()
						}
					} else {
						ui.Text(c, i18n.T("aichat.provider.keyMissing")).FontSize(10).Muted()
					}
				})

				ui.Text(c, i18n.T("aichat.provider.remark")).FontSize(11).Muted()
				ui.TextField(c, &f.form.Remark, i18n.T("aichat.provider.remark"), "")
				ui.Text(c, i18n.T("aichat.provider.headers")).FontSize(11).Muted()
				ui.TextArea(c, &f.form.Headers, i18n.T("aichat.provider.headers"), i18n.T("aichat.provider.jsonHint")).
					Mono().Height(70).FillWidth()
				ui.Text(c, i18n.T("aichat.provider.body")).FontSize(11).Muted()
				ui.TextArea(c, &f.form.Body, i18n.T("aichat.provider.body"), i18n.T("aichat.provider.jsonHint")).
					Mono().Height(90).FillWidth()

				f.modelSection(c)

				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					if ui.Button(c, i18n.T("aichat.provider.moveUp")).Outline().Small().Clicked() {
						f.moveProvider(-1)
					}
					if ui.Button(c, i18n.T("aichat.provider.moveDown")).Outline().Small().Clicked() {
						f.moveProvider(1)
					}
					if ui.Button(c, i18n.T("aichat.export.title")).Outline().Small().Clicked() {
						f.openExport()
					}
					ui.Spacer(c).Grow(1)
					if ui.Button(c, i18n.T("aichat.provider.delete")).DestructiveOutline().Small().Clicked() {
						f.deleteID = f.form.ID
						f.deleteOpen = true
					}
				})
			})
		})
	})
}

// modelSection 是详情表单里的模型清单。
func (f *Feature) modelSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("aichat.provider.models")).FontSize(12).Bold()
		ui.Text(c, fmt.Sprintf("%d", len(f.form.Models))).FontSize(10).Muted()
		ui.Spacer(c).Grow(1)
		// 三种协议都走 GET /models，统一开放拉取。
		fetchLabel := i18n.T("aichat.provider.fetchModels")
		if ui.Button(c, fetchLabel).Outline().Small().Loading(f.remoteBusy).Clicked() {
			f.fetchModels()
		}
		if ui.Button(c, i18n.T("aichat.provider.addModel")).Small().Clicked() {
			f.openModelDialog(-1)
		}
	})
	// 拉取失败不弹窗（很常见，太吵）：在按钮下面给一行红字。
	if f.remoteErr != "" {
		ui.Text(c, f.remoteErr).FontSize(10).Color(c.Theme().Danger).OverflowWrap(ui.OverflowWrapAnywhere)
	}
	if len(f.form.Models) == 0 {
		ui.Text(c, i18n.T("aichat.provider.noModels")).FontSize(11).Muted()
		return
	}
	ui.List(c, &f.modelL, len(f.form.Models), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(f.form.Models) {
			return
		}
		m := f.form.Models[row.Index]
		row.Element.PadX(8).PadY(6).Gap(8).Items(ui.Center)
		row.Element.Children(func() {
			ui.Column(row.C).Grow(1).Gap(2).Children(func() {
				ui.Row(row.C).Gap(6).Items(ui.Center).Children(func() {
					ui.Text(row.C, chooseName(m.Name, m.ID)).FontSize(12).Ellipsis()
					if badge := thinkingBadge(m, i18n); badge != "" {
						ui.Badge(row.C, badge).Secondary()
					}
				})
				ui.Text(row.C, modelMeta(m)).FontSize(10).Muted().Ellipsis()
			})
			if ui.Button(row.C, i18n.T("aichat.provider.editModel")).Ghost().Small().Clicked() {
				f.openModelDialog(row.Index)
			}
			if ui.Button(row.C, i18n.T("common.delete")).Ghost().Small().IconOnly().
				Icon(kit.IconActionDelete).Tooltip(i18n.T("common.delete")).Clicked() {
				idx := row.Index
				row.C.After(func() { f.deleteModel(idx) })
			}
		})
	}).Height(190).FillWidth()
	if idx, ok := f.modelL.Submitted(); ok && idx >= 0 && idx < len(f.form.Models) {
		f.openModelDialog(idx)
	}
}

// syncForm 从选中的供应商刷新表单。
func (f *Feature) syncForm() {
	cfg := f.deps.Cfg
	idx := findProvider(cfg, f.selID)
	if cfg == nil || idx < 0 {
		f.form = providerForm{}
		return
	}
	p := cfg.AIChat.Providers[idx]
	f.form = providerForm{
		ID:      p.ID,
		Slug:    p.Slug,
		Name:    p.Name,
		Type:    p.Type,
		BaseURL: p.BaseURL,
		RawURL:  p.UseRawBaseURL,
		Enabled: p.Enabled,
		Remark:  p.Remark,
		Headers: jsonText(p.Headers),
		Body:    jsonText(p.Body),
		Models:  append([]core.AIModel(nil), p.Models...),
	}
	f.keyVisible = false
	f.setKeyText("")
}

// keyText 读密钥输入框当前内容。
//
// 必须在声明 TextField 之后读：绑 ui.Field 时读的是编辑器本身，
// 平台在帧一开始就把按键写进去了，声明前读拿到的是上一帧的值。
func (f *Feature) keyText() string {
	return strings.TrimSpace(f.keyField.Text())
}

// setKeyText 把文本写进密钥输入框并复位可见性（切供应商/保存后不该还开着明文）。
func (f *Feature) setKeyText(text string) {
	f.keyField.SetText(text)
	f.keyVisible = false
}

// toggleKeyVisible 切换密钥明文显示。
//
// 已保存的密钥平时不回填输入框（配置里只有 KeyRef，值在系统密钥链），
// 所以点「显示」时若输入框是空的，就按需把密钥链里的那份读出来——
// 否则这个按钮对已保存的密钥等于没用。
func (f *Feature) toggleKeyVisible() {
	f.keyVisible = !f.keyVisible
	if f.keyVisible && f.keyText() == "" {
		f.revealSavedKey()
	}
	f.invalidate()
}

// revealSavedKey 把已保存的密钥读进输入框，供「显示明文」使用。
//
// 明文只停在这个编辑器里，不回填配置、不落盘、不进日志；密钥链里没有值时保持空。
func (f *Feature) revealSavedKey() {
	cfg := f.deps.Cfg
	idx := findProvider(cfg, f.form.ID)
	if cfg == nil || idx < 0 {
		return
	}
	key, err := f.loadSecret(cfg.AIChat.Providers[idx])
	if err != nil {
		f.fail(err)
		return
	}
	if key = strings.TrimSpace(key); key == "" {
		f.markKey(f.form.ID, false)
		return
	}
	f.keyField.SetText(key)
	f.markKey(f.form.ID, true)
}

// addProvider 新建一个空白供应商并立即选中。
func (f *Feature) addProvider() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	slug, _ := uniqueSlug("provider", cfg.AIChat.Providers)
	p := core.AIProvider{
		ID:        newID("p"),
		Slug:      slug,
		Name:      f.deps.I18n.T("aichat.provider.newName"),
		Type:      core.AIProtocolOpenAIChat,
		KeyRef:    slug,
		Enabled:   true,
		SortOrder: len(cfg.AIChat.Providers),
	}
	cfg.AIChat.Providers = append(cfg.AIChat.Providers, p)
	f.selID = p.ID
	f.setKeyText("")
	f.syncForm()
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.providerL.Select(len(cfg.AIChat.Providers) - 1)
	f.toaster.Show(f.deps.I18n.T("aichat.provider.added"), "", ui.ToastSuccess)
	f.invalidate()
}

// providerFromForm 把表单转成供应商；JSON 字段不合法时返回错误。
func (f *Feature) providerFromForm() (core.AIProvider, error) {
	headers := map[string]string(nil)
	if strings.TrimSpace(f.form.Headers) != "" {
		if err := json.Unmarshal([]byte(f.form.Headers), &headers); err != nil {
			return core.AIProvider{}, fmt.Errorf("附加请求头不是合法的 JSON 对象: %w", err)
		}
	}
	body := map[string]any(nil)
	if strings.TrimSpace(f.form.Body) != "" {
		if err := json.Unmarshal([]byte(f.form.Body), &body); err != nil {
			return core.AIProvider{}, fmt.Errorf("附加请求体不是合法的 JSON 对象: %w", err)
		}
	}
	return core.AIProvider{
		ID:            f.form.ID,
		Slug:          f.form.Slug,
		Name:          strings.TrimSpace(f.form.Name),
		Type:          f.form.Type,
		BaseURL:       strings.TrimRight(strings.TrimSpace(f.form.BaseURL), "/"),
		UseRawBaseURL: f.form.RawURL,
		KeyRef:        f.form.Slug,
		Headers:       headers,
		Body:          body,
		Remark:        strings.TrimSpace(f.form.Remark),
		Enabled:       f.form.Enabled,
		Models:        append([]core.AIModel(nil), f.form.Models...),
	}, nil
}

// saveProvider 把详情表单写回配置。
func (f *Feature) saveProvider() {
	if f.deps.Cfg == nil {
		return
	}
	idx := findProvider(f.deps.Cfg, f.form.ID)
	if idx < 0 {
		return
	}
	updated, err := f.providerFromForm()
	if err != nil {
		f.fail(err)
		return
	}
	old := f.deps.Cfg.AIChat.Providers[idx]
	updated.Slug = old.Slug
	updated.KeyRef = old.KeyRef
	updated.ICodeRaw = old.ICodeRaw
	updated.SortOrder = old.SortOrder
	f.deps.Cfg.AIChat.Providers[idx] = updated
	f.deps.Cfg.AIChat = f.deps.Cfg.AIChat.WithDefaults()

	if key := f.keyText(); key != "" {
		if err := f.storeSecret(updated, key); err != nil {
			f.fail(err)
			return
		}
		f.markKey(updated.ID, true)
		f.setKeyText("")
	}
	// WithDefaults 可能重排，按 ID 找回。
	f.selID = updated.ID
	f.syncForm()
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.syncForm()
	f.ensureChatSelection()
	f.toaster.Show(f.deps.I18n.T("aichat.provider.saved"), "", ui.ToastSuccess)
	f.invalidate()
}

// keyPlaceholder 返回密钥输入框的占位提示。
func (f *Feature) keyPlaceholder() string {
	if f.keyState[f.form.ID] {
		return f.deps.I18n.T("aichat.provider.apiKeyKeep")
	}
	return f.deps.I18n.T("aichat.provider.apiKeyHint")
}

// clearKey 删除已保存的密钥。
func (f *Feature) clearKey() {
	cfg := f.deps.Cfg
	idx := findProvider(cfg, f.form.ID)
	if cfg == nil || idx < 0 {
		return
	}
	if err := f.deleteSecret(cfg.AIChat.Providers[idx]); err != nil {
		f.fail(err)
		return
	}
	f.setKeyText("")
	f.markKey(f.form.ID, false)
	f.toaster.Show(f.deps.I18n.T("aichat.provider.keyCleared"), "", ui.ToastSuccess)
	f.invalidate()
}

// moveProvider 调整供应商顺序（-1 上移，1 下移）。
func (f *Feature) moveProvider(delta int) {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	idx := findProvider(cfg, f.form.ID)
	to := idx + delta
	if idx < 0 || to < 0 || to >= len(cfg.AIChat.Providers) {
		return
	}
	providers := cfg.AIChat.Providers
	providers[idx], providers[to] = providers[to], providers[idx]
	for i := range providers {
		providers[i].SortOrder = i
	}
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.providerL.Select(to)
	f.invalidate()
}

// testConnection 用当前表单值做一次连通性测试。
func (f *Feature) testConnection() {
	if f.testing {
		return
	}
	p, err := f.providerFromForm()
	if err != nil {
		f.fail(err)
		return
	}
	model, ok := firstModel(p)
	if !ok {
		f.failText(f.deps.I18n.T("aichat.provider.noModelsTest"))
		return
	}
	key := f.keyText()
	if key == "" {
		existing := f.providerAt(findProvider(f.deps.Cfg, p.ID))
		key, err = f.loadSecret(existing)
		if err != nil {
			f.fail(err)
			return
		}
	}
	f.testing = true
	f.invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := aiagent.TestConnection(ctx, f.client(), p, key, model.ID)
		f.post(func() {
			f.testing = false
			if err != nil {
				f.toaster.Show(f.deps.I18n.Tf("aichat.provider.testFail", "err", kit.Humanize(err)), "", ui.ToastError)
			} else {
				f.toaster.Show(f.deps.I18n.T("aichat.provider.testOK"), "", ui.ToastSuccess)
			}
			f.invalidate()
		})
	}()
}

// openModelDialog 打开新增（idx<0）或编辑模型的弹窗。
func (f *Feature) openModelDialog(idx int) {
	f.modelOpen = true
	f.modelEdit = idx >= 0
	f.modelIndex = idx
	if idx >= 0 && idx < len(f.form.Models) {
		m := f.form.Models[idx]
		f.modelForm = modelForm{
			ID:           m.ID,
			Name:         m.Name,
			Context:      intText(m.ContextMax),
			Output:       intText(m.OutputMax),
			Stream:       m.Stream,
			ThinkingJSON: thinkingJSONText(m.Thinking),
			ThinkingErr:  "",
		}
		return
	}
	f.modelForm = modelForm{Stream: true}
}

// deleteModel 从表单草稿里移除一个模型。
func (f *Feature) deleteModel(idx int) {
	if idx < 0 || idx >= len(f.form.Models) {
		return
	}
	f.form.Models = append(f.form.Models[:idx], f.form.Models[idx+1:]...)
	f.modelL = ui.ListState{}
	f.invalidate()
}

// commitModel 保存模型弹窗。
func (f *Feature) commitModel() {
	form := f.modelForm
	id := strings.TrimSpace(form.ID)
	if id == "" {
		f.failText(f.deps.I18n.T("aichat.model.idRequired"))
		return
	}
	thinking, err := parseThinkingJSON(form.ThinkingJSON)
	if err != nil {
		f.modelForm.ThinkingErr = f.deps.I18n.Tf("aichat.model.thinking.invalid", "err", err.Error())
		f.invalidate()
		return
	}
	f.modelForm.ThinkingErr = ""
	model := core.AIModel{
		ID:         id,
		Name:       strings.TrimSpace(form.Name),
		ContextMax: parsePositive(form.Context),
		OutputMax:  parsePositive(form.Output),
		Stream:     form.Stream,
		Thinking:   thinking,
	}
	if f.modelEdit && f.modelIndex >= 0 && f.modelIndex < len(f.form.Models) {
		for i, existing := range f.form.Models {
			if i != f.modelIndex && existing.ID == id {
				f.failText(f.deps.I18n.T("aichat.model.duplicate"))
				return
			}
		}
		f.form.Models[f.modelIndex] = model
	} else {
		for _, existing := range f.form.Models {
			if existing.ID == id {
				f.failText(f.deps.I18n.T("aichat.model.duplicate"))
				return
			}
		}
		f.form.Models = append(f.form.Models, model)
	}
	f.modelOpen = false
	f.modelL = ui.ListState{}
	f.invalidate()
}

// deleteProvider 删除所选供应商及其密钥。
func (f *Feature) deleteProvider(id string) {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	idx := findProvider(cfg, id)
	if idx < 0 {
		return
	}
	p := cfg.AIChat.Providers[idx]
	cfg.AIChat.Providers = append(cfg.AIChat.Providers[:idx], cfg.AIChat.Providers[idx+1:]...)
	for i := range cfg.AIChat.Providers {
		cfg.AIChat.Providers[i].SortOrder = i
	}
	_ = f.deleteSecret(p)
	delete(f.keyState, id)
	delete(f.keyChecked, id)
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.selID = ""
	f.form = providerForm{}
	f.deleteOpen = false
	f.ensureChatSelection()
	if len(cfg.AIChat.Providers) > 0 {
		f.selID = cfg.AIChat.Providers[0].ID
		f.syncForm()
		f.providerL.Select(0)
	} else {
		f.resetProviderList()
	}
	f.invalidate()
}

// protocolChooser 是三张单选卡片：OpenAI Chat / OpenAI Responses / Anthropic Messages。
func (f *Feature) protocolChooser(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	types := []string{core.AIProtocolOpenAIChat, core.AIProtocolOpenAIResponses, core.AIProtocolAnthropic}
	ui.Row(c).FillWidth().Gap(8).Items(ui.Start).Children(func() {
		for i, typ := range types {
			cc := c.KeyInt(3100 + i)
			active := f.form.Type == typ
			card := ui.Column(cc).Grow(1).Gap(3).Pad(9).Radius(9).Background(theme.Card).
				Border(1, theme.Border).
				Hit(ui.ID(cc), protocolLabel(typ)).
				Hover(ui.Look{}.Background(theme.Hover))
			if active {
				card = card.Border(1, theme.Primary).Background(theme.Secondary)
			}
			if card.Clicked() {
				f.form.Type = typ
				f.invalidate()
			}
			card.Children(func() {
				ui.Text(cc, i18n.T("aichat.provider.protocol."+typ+".name")).FontSize(11).Bold().Ellipsis()
				ui.Text(cc, typ).FontSize(9).Muted().Mono().Ellipsis()
				ui.Wrap(cc, i18n.T("aichat.provider.protocol."+typ+".desc")).FontSize(9).Muted()
			})
		}
	})
}

// protocolEndpointPreview 返回当前协议与 Base URL 拼出来的请求地址（只用于界面提示）。
func protocolEndpointPreview(protocol, baseURL string, raw bool) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	path := "/chat/completions"
	switch protocol {
	case core.AIProtocolAnthropic:
		path = "/messages"
	case core.AIProtocolOpenAIResponses:
		path = "/responses"
	}
	if strings.HasSuffix(base, path) {
		return base
	}
	for _, suffix := range []string{"/chat/completions", "/messages", "/responses"} {
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimSuffix(base, suffix)
			break
		}
	}
	if !raw && !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base + path
}

// thinkingBadge 返回模型行上的思考徽标文案；未配置返回空串。
func thinkingBadge(m core.AIModel, i18n *kit.I18n) string {
	t := m.Thinking
	if t == nil {
		return ""
	}
	switch t.Type {
	case "enabled":
		label := i18n.T("aichat.provider.thinking.enabled")
		if t.Effort != "" {
			label += " " + t.Effort
		}
		return label
	case "unsupported":
		return i18n.T("aichat.provider.thinking.unsupported")
	default:
		return i18n.T("aichat.provider.thinking.disabled")
	}
}

// modelMeta 是模型行的副标题。
func modelMeta(m core.AIModel) string {
	parts := []string{m.ID}
	if m.ContextMax > 0 {
		parts = append(parts, fmt.Sprintf("ctx %d", m.ContextMax))
	}
	if m.OutputMax > 0 {
		parts = append(parts, fmt.Sprintf("out %d", m.OutputMax))
	}
	return strings.Join(parts, " · ")
}

func chooseName(name, fallback string) string {
	if strings.TrimSpace(name) == "" {
		return fallback
	}
	return name
}

func shortURL(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "https://")
	raw = strings.TrimPrefix(raw, "http://")
	return raw
}

func jsonText(v any) string {
	if v == nil {
		return ""
	}
	switch value := v.(type) {
	case map[string]string:
		if len(value) == 0 {
			return ""
		}
	case map[string]any:
		if len(value) == 0 {
			return ""
		}
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return string(raw)
}

func intText(v int) string {
	if v <= 0 {
		return ""
	}
	return strconv.Itoa(v)
}

func parsePositive(raw string) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// thinkingJSONText 把模型思考配置转成弹窗里的 JSON 文本（紧凑单行，避免文本框初始滚动）；nil 返回空串。
func thinkingJSONText(t *core.ModelThinking) string {
	if t == nil {
		return ""
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return ""
	}
	return string(raw)
}

// parseThinkingJSON 解析并校验模型弹窗的思考配置 JSON；空文本表示未声明（nil）。
func parseThinkingJSON(text string) (*core.ModelThinking, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	var t core.ModelThinking
	if err := decoder.Decode(&t); err != nil {
		return nil, fmt.Errorf("JSON 解析失败：%v", err)
	}
	// 拒绝对象后面还跟着多余内容（如多打了括号）。
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("JSON 解析失败：对象后面还有多余内容")
	}
	rawType := strings.ToLower(strings.TrimSpace(t.Type))
	switch rawType {
	case "enabled", "disabled", "unsupported":
		t.Type = rawType
	default:
		return nil, fmt.Errorf("type 只能是 enabled / disabled / unsupported")
	}
	summary := strings.ToLower(strings.TrimSpace(t.Summary))
	switch summary {
	case "", "auto", "concise", "detailed", "none":
		t.Summary = summary
	default:
		return nil, fmt.Errorf("summary 只能是 auto / concise / detailed / none")
	}
	if t.BudgetTokens > 0 && t.BudgetTokens < 1024 {
		t.BudgetTokens = 1024
	}
	if t.BudgetTokens < 0 {
		t.BudgetTokens = 0
	}
	return t.WithDefaults(), nil
}
