package aichat

import (
	"context"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// fetchModels 按供应商协议拉取远端模型清单（后台执行，不阻塞窗口线程）。
//
// 拉取只填草稿（f.remoteModels），用户勾选并「添加选中」后才进 f.form.Models，
// 而 f.form.Models 仍需点保存才落盘——与「拉取不该偷偷改配置」一致。
func (f *Feature) fetchModels() {
	i18n := f.deps.I18n
	if f.remoteBusy {
		return
	}
	p, err := f.providerFromForm()
	if err != nil {
		f.remoteErr = i18n.Tf("aichat.provider.fetchFail", "err", err.Error())
		f.invalidate()
		return
	}
	// 密钥优先用输入框里刚填的；没填就读已保存的。
	key := f.keyText()
	if key == "" {
		existing := f.providerAt(findProvider(f.deps.Cfg, p.ID))
		key, err = f.loadSecret(existing)
		if err != nil {
			f.remoteErr = i18n.Tf("aichat.provider.fetchFail", "err", err.Error())
			f.invalidate()
			return
		}
	}
	if strings.TrimSpace(key) == "" && p.KeyRef != "" {
		f.remoteErr = i18n.T("aichat.provider.fetchNoKey")
		f.invalidate()
		return
	}

	f.remoteBusy = true
	f.remoteErr = ""
	f.remoteRun++
	run := f.remoteRun
	f.invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		models, fetchErr := aiagent.ListModels(ctx, f.client(), p, key)
		f.post(func() {
			if run != f.remoteRun {
				return
			}
			f.remoteBusy = false
			if fetchErr != nil {
				f.remoteErr = i18n.Tf("aichat.provider.fetchFail", "err", kit.Humanize(fetchErr))
				f.invalidate()
				return
			}
			if len(models) == 0 {
				f.remoteErr = i18n.T("aichat.provider.fetchEmpty")
				f.invalidate()
				return
			}
			f.remoteModels = models
			f.remoteQuery = ""
			f.remoteL = ui.ListState{}
			// 默认勾选「本地还没有的」，已存在的不勾（避免用户以为要重新加一遍）。
			f.remotePick = make(map[string]bool, len(models))
			for _, m := range models {
				if !f.formHasModel(m.ID) {
					f.remotePick[m.ID] = true
				}
			}
			f.remoteOpen = true
			f.invalidate()
		})
	}()
}

// formHasModel 报告草稿里是否已有这个模型。
func (f *Feature) formHasModel(id string) bool {
	for _, m := range f.form.Models {
		if strings.EqualFold(strings.TrimSpace(m.ID), strings.TrimSpace(id)) {
			return true
		}
	}
	return false
}

// remoteModelsFiltered 按搜索词过滤远端清单（匹配 ID 与名字）。
func (f *Feature) remoteModelsFiltered() []core.AIModel {
	query := strings.ToLower(strings.TrimSpace(f.remoteQuery))
	if query == "" {
		return f.remoteModels
	}
	words := strings.Fields(query)
	out := make([]core.AIModel, 0, len(f.remoteModels))
	for _, m := range f.remoteModels {
		haystack := strings.ToLower(m.ID + " " + m.Name)
		matched := true
		for _, word := range words {
			if !strings.Contains(haystack, word) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, m)
		}
	}
	return out
}

// pickedRemoteModels 返回用户勾选的远端模型（只含本地还没有的）。
func (f *Feature) pickedRemoteModels() []core.AIModel {
	out := make([]core.AIModel, 0, len(f.remotePick))
	for _, m := range f.remoteModels {
		if f.remotePick[m.ID] && !f.formHasModel(m.ID) {
			out = append(out, m)
		}
	}
	return out
}

// pickAllRemoteModels 全选/取消全选当前搜出来（看得见）的远端模型。
//
// 「已在列表」的不参与：它们本来就加不进去，勾上只会让计数虚高。
func (f *Feature) pickAllRemoteModels(on bool) {
	if f.remotePick == nil {
		f.remotePick = map[string]bool{}
	}
	for _, m := range f.remoteModelsFiltered() {
		if f.formHasModel(m.ID) {
			continue
		}
		f.remotePick[m.ID] = on
	}
	f.invalidate()
}

// remoteModelDialog 是「远端模型」多选弹窗。
func (f *Feature) remoteModelDialog(c ui.C) {
	if !f.remoteOpen {
		return
	}
	i18n := f.deps.I18n
	title := i18n.Tf("aichat.provider.fetchTitle", "name", f.form.Name, "n", intText(len(f.remoteModels)))
	rows := f.remoteModelsFiltered()
	picked := f.pickedRemoteModels()

	ui.Modal(c, &f.remoteOpen, title, ui.ModalSpec{Width: 620, Height: 520},
		func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.TextField(c, &f.remoteQuery, i18n.T("aichat.provider.fetchSearch"), "").FillWidth()
				if ui.Button(c, i18n.T("aichat.provider.fetchSelectAll")).Ghost().Small().Clicked() {
					f.pickAllRemoteModels(true)
				}
				if ui.Button(c, i18n.T("aichat.provider.fetchSelectNone")).Ghost().Small().Clicked() {
					f.pickAllRemoteModels(false)
				}
			})
			// Scroll 必须是弹窗正文的直接子元素：包一层没有确定高度的 Column 时
			// Grow(1) 分不到空间，清单会被压成零高（看起来像没拉到模型）。
			ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for _, m := range rows {
						f.remoteModelRow(c, m)
					}
					if len(rows) == 0 {
						ui.Text(c, i18n.T("aichat.provider.fetchEmpty")).FontSize(11).Muted().PadY(8)
					}
				})
			})
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("common.cancel")).Outline().Small().Clicked() {
					f.remoteOpen = false
					f.invalidate()
				}
				label := i18n.Tf("aichat.provider.fetchAdd", "n", intText(len(picked)))
				if ui.Button(c, label).Small().Disabled(len(picked) == 0).Clicked() {
					f.addPickedModels()
				}
			})
		})
}

// remoteModelRow 是远端模型清单的一行：复选框 + 名字 + ID + 「已在列表」标记。
func (f *Feature) remoteModelRow(c ui.C, m core.AIModel) {
	i18n := f.deps.I18n
	exists := f.formHasModel(m.ID)
	cc := c.Key("aichat.remote." + m.ID)
	ui.Row(cc).FillWidth().PadY(4).Gap(8).Items(ui.Center).Children(func() {
		checked := f.remotePick[m.ID]
		box := ui.Checkbox(cc, &checked, chooseName(m.Name, m.ID)).Disabled(exists)
		if box.Clicked() && !exists {
			f.remotePick[m.ID] = checked
			f.invalidate()
		}
		ui.Spacer(cc).Grow(1)
		if m.Name != "" {
			ui.Text(cc, m.ID).FontSize(9).Muted().Ellipsis()
		}
		if exists {
			ui.Badge(cc, i18n.T("aichat.provider.fetchExists")).Secondary()
		}
	})
}

// addPickedModels 把勾选的远端模型合并进草稿。
//
// 用 MergeModels 而不是直接 append：它保留本地已有模型的元信息（用户调过的
// ContextMax/Temperature 不能被冲掉），也不会删掉远端没返回的本地模型。
func (f *Feature) addPickedModels() {
	picked := f.pickedRemoteModels()
	if len(picked) == 0 {
		f.remoteOpen = false
		f.invalidate()
		return
	}
	merged, added := aiagent.MergeModels(f.form.Models, picked)
	f.form.Models = merged
	f.modelL = ui.ListState{}
	f.remoteOpen = false
	if added > 0 {
		f.toaster.Show(f.deps.I18n.Tf("aichat.provider.fetchAdded", "n", intText(added)), "", ui.ToastSuccess)
	}
	f.invalidate()
}
