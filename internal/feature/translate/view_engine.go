package translate

import (
	"context"
	"fmt"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// 三家服务商的帮助页。放常量而不是配置：换地址只需要改这里。
const (
	aliyunHelpURL  = "https://help.aliyun.com/zh/machine-translation/"
	tencentHelpURL = "https://cloud.tencent.com/document/product/551"
	deeplHelpURL   = "https://developers.deepl.com/docs"
)

// credentialForm 是凭证弹窗的编辑缓冲。
//
// 打开时从密钥链回填；空字段在保存时跳过（只改用户填过的那些）。
type credentialForm struct {
	accessKeyID     string
	accessKeySecret string
	secretID        string
	secretKey       string
	authKey         string
	region          string // 腾讯云地域码
}

// openEngineDialog 打开「引擎与凭证」列表：三个服务商都列出来，点哪行配哪个。
func (f *Feature) openEngineDialog() {
	// 两个弹窗不叠在一起：列表让位给凭证。
	f.credOpen = false
	f.engineOpen = true
	f.invalidate()
}

// engineDialog 是引擎列表：每行一个服务商，带配置状态与「使用中」标记。
//
// 为什么需要它：凭证入口原先只认「当前引擎」（默认阿里云），另外两家在配置里
// 没有 enabled 条目就永远进不了下拉，也就永远配不上。
func (f *Feature) engineDialog(c ui.C) {
	if !f.engineOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.engineOpen, i18n.T("translate.engine.dialogTitle"),
		ui.ModalSpec{Description: i18n.T("translate.engine.dialogBody"), Width: 460},
		func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				cur := f.engineID()
				for i, id := range EngineIDs() {
					f.engineRow(c, i, id, cur)
				}
				ui.Text(c, i18n.T("translate.engine.dialogHint")).FontSize(10).Muted().PadTop(6)
			})
		},
		nil)
}

// engineRow 是一个服务商：状态点 + 名称 +（使用中）+ 右端状态与「配置」。
//
// 整行可点：点它就是给这家配凭证（已配置的等于改凭证），
// 行标签用引擎名而不是「配置」，既读得懂也不会三行重名。
func (f *Feature) engineRow(c ui.C, index int, id EngineID, current EngineID) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.KeyInt(index)
	ready := f.engineConfigured(id)
	row := ui.Row(cc).FillWidth().PadX(10).PadY(9).Radius(6).Gap(8).Items(ui.Center).
		Hit(ui.ID(cc), EngineLabel(i18n, id)).
		Hover(ui.Look{}.Background(theme.Hover))
	clicked := row.Clicked()
	row.Children(func() {
		dot := theme.MutedForeground
		if ready {
			dot = theme.Success
		}
		ui.Row(cc).Size(7, 7).Radius(3.5).Background(dot)
		ui.Text(cc, EngineLabel(i18n, id)).FontSize(12)
		if id == current {
			ui.Text(cc, i18n.T("translate.engine.inUse")).FontSize(9).Color(theme.Primary)
		}
		ui.Spacer(cc)
		status := i18n.T("translate.engine.missing")
		if ready {
			status = i18n.T("translate.engine.ready")
		}
		ui.Text(cc, status).FontSize(10).Muted()
		ui.Text(cc, i18n.T("translate.engine.configureAction")).FontSize(10).Color(theme.Primary)
	})
	if clicked {
		f.engineOpen = false
		f.openCredential(id)
	}
}

// openCredential 打开某个引擎的凭证弹窗。
func (f *Feature) openCredential(id EngineID) {
	id = NormalizeEngineID(string(id))
	cred, err := LoadCredential(id, f.svc.Secrets())
	if err != nil {
		f.toast(err.Error(), ui.ToastError)
		return
	}
	f.credEngine = id
	f.credForm = credentialForm{
		accessKeyID:     cred.AccessKeyID,
		accessKeySecret: cred.AccessKeySecret,
		secretID:        cred.SecretID,
		secretKey:       cred.SecretKey,
		authKey:         cred.AuthKey,
		region:          core.TranslateRegionGuangzhou,
	}
	if f.deps.Cfg != nil {
		if e, ok := f.deps.Cfg.Translate.TranslateEngineByID(string(id)); ok && e.Region != "" {
			f.credForm.region = e.Region
		}
	}
	f.credErr, f.credInfo, f.credBusy = "", "", false
	f.credVisible = false
	f.credOpen = true
	f.invalidate()
}

// secretField 声明一个密钥输入框：Secure 随 credVisible 每帧重设。
//
// 同一个 ID 的 TextField 会复用同一个 widget（base.namedFieldOf），
// 所以这里每帧条件传 .Secure() 是安全的——不需要绑 ui.Field。
func (f *Feature) secretField(c ui.C, value *string, label, placeholder string, autoFocus bool) ui.Box {
	box := ui.TextField(c, value, label, placeholder)
	if !f.credVisible {
		box = box.Secure()
	}
	if autoFocus {
		box = box.AutoFocus()
	}
	return box
}

// secretToggle 是「显示/隐藏明文」按钮。
func (f *Feature) secretToggle(c ui.C) {
	i18n := f.deps.I18n
	label := i18n.T("translate.cred.show")
	if f.credVisible {
		label = i18n.T("translate.cred.hide")
	}
	if ui.Button(c, label).Ghost().Small().IconOnly().Icon(kit.IconActionPreview).Tooltip(label).Clicked() {
		f.credVisible = !f.credVisible
		f.invalidate()
	}
}

// credentialDialog 声明凭证弹窗：字段随引擎变化，确定 = 保存 + 立刻探活。
func (f *Feature) credentialDialog(c ui.C) {
	if !f.credOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	id := f.credEngine

	ui.Modal(c, &f.credOpen, i18n.T("translate.cred.title."+string(id)), ui.ModalSpec{Width: 520},
		func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				// TextField 的 label 只是无障碍名（不画出来），所以每行自己画一个标题。
				switch id {
				case EngineTencent:
					fieldLabel(c, i18n.T("translate.cred.accessKeyId"))
					ui.TextField(c, &f.credForm.secretID, i18n.T("translate.cred.accessKeyId"),
						i18n.T("translate.cred.secretIdHint")).AutoFocus()
					ui.Row(c).FillWidth().Items(ui.End).Gap(6).Children(func() {
						fieldLabel(c, i18n.T("translate.cred.accessKeySecret"))
						ui.Spacer(c).Grow(1)
						f.secretToggle(c)
					})
					f.secretField(c, &f.credForm.secretKey, i18n.T("translate.cred.accessKeySecret"),
						i18n.T("translate.cred.secretKeyHint"), false)
					fieldLabel(c, i18n.T("translate.cred.region"))
					regionLabels, regionCodes := f.regionOptions()
					f.regionChoice = labelForRegion(i18n, f.credForm.region)
					if ui.Select(c, &f.regionChoice, regionLabels, nil).Changed() {
						if idx := indexOf(regionLabels, f.regionChoice); idx >= 0 {
							f.credForm.region = regionCodes[idx]
						}
					}
				case EngineDeepL:
					ui.Row(c).FillWidth().Items(ui.End).Gap(6).Children(func() {
						fieldLabel(c, i18n.T("translate.cred.authKey"))
						ui.Spacer(c).Grow(1)
						f.secretToggle(c)
					})
					f.secretField(c, &f.credForm.authKey, i18n.T("translate.cred.authKey"),
						i18n.T("translate.cred.authKeyHint"), true)
					ui.Text(c, i18n.T("translate.cred.deeplHint")).FontSize(11).Muted()
				default:
					fieldLabel(c, i18n.T("translate.cred.accessKeyId"))
					ui.TextField(c, &f.credForm.accessKeyID, i18n.T("translate.cred.accessKeyId"), "").AutoFocus()
					ui.Row(c).FillWidth().Items(ui.End).Gap(6).Children(func() {
						fieldLabel(c, i18n.T("translate.cred.accessKeySecret"))
						ui.Spacer(c).Grow(1)
						f.secretToggle(c)
					})
					f.secretField(c, &f.credForm.accessKeySecret, i18n.T("translate.cred.accessKeySecret"), "", false)
				}

				if ui.Button(c, i18n.T("translate.cred.help")).Ghost().Small().Clicked() {
					if err := vivaapp.OpenURL(helpURL(id)); err != nil {
						f.credErr = err.Error()
					}
				}

				switch {
				case f.credErr != "":
					ui.Text(c, f.credErr).FontSize(11).Color(theme.Danger)
				case f.credInfo != "":
					ui.Text(c, f.credInfo).FontSize(11).Color(theme.Success)
				default:
					ui.Text(c, i18n.T("translate.cred.hint")).FontSize(11).Muted()
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.credOpen = false
			}
			if ui.Button(c, i18n.T("common.save")).Loading(f.credBusy).Clicked() {
				f.saveCredential()
			}
		})
}

// fieldLabel 画一个字段标题。
func fieldLabel(c ui.C, text string) {
	ui.Text(c, text).FontSize(11).Muted()
}

// regionOptions 返回地域下拉的标签与码值（同下标）。
func (f *Feature) regionOptions() ([]string, []string) {
	i18n := f.deps.I18n
	labels := []string{
		i18n.T("translate.cred.region.gz"),
		i18n.T("translate.cred.region.sh"),
		i18n.T("translate.cred.region.bj"),
	}
	codes := []string{
		core.TranslateRegionGuangzhou,
		core.TranslateRegionShanghai,
		core.TranslateRegionBeijing,
	}
	return labels, codes
}

// labelForRegion 把地域码换成标签；未知码按广州显示。
func labelForRegion(i18n *kit.I18n, code string) string {
	switch code {
	case core.TranslateRegionShanghai:
		return i18n.T("translate.cred.region.sh")
	case core.TranslateRegionBeijing:
		return i18n.T("translate.cred.region.bj")
	}
	return i18n.T("translate.cred.region.gz")
}

// helpURL 返回引擎对应的帮助页。
func helpURL(id EngineID) string {
	switch id {
	case EngineTencent:
		return tencentHelpURL
	case EngineDeepL:
		return deeplHelpURL
	}
	return aliyunHelpURL
}

// saveCredential 保存凭证 → 落盘配置 → 后台探活。
//
// 顺序有讲究：先存密钥链（可能失败），再写配置，最后才探活；
// 探活失败**不撤销**已保存的凭证——用户可能只是断网，重试即可。
func (f *Feature) saveCredential() {
	if f.credBusy {
		return
	}
	i18n := f.deps.I18n
	id := f.credEngine
	if !f.credentialComplete() {
		f.credErr = i18n.T("translate.cred.missing")
		f.invalidate()
		return
	}

	cred := Credential{
		AccessKeyID:     strings.TrimSpace(f.credForm.accessKeyID),
		AccessKeySecret: strings.TrimSpace(f.credForm.accessKeySecret),
		SecretID:        strings.TrimSpace(f.credForm.secretID),
		SecretKey:       strings.TrimSpace(f.credForm.secretKey),
		AuthKey:         strings.TrimSpace(f.credForm.authKey),
	}
	if err := SaveCredential(id, cred, f.svc.Secrets()); err != nil {
		f.credErr = err.Error()
		f.invalidate()
		return
	}

	if f.deps.Cfg != nil {
		entry, ok := f.deps.Cfg.Translate.TranslateEngineByID(string(id))
		if !ok {
			entry = core.TranslateEngine{ID: string(id), KeyRef: string(id)}
		}
		entry.Enabled = true
		entry.KeyRef = string(id)
		if id == EngineTencent {
			entry.Region = f.credForm.region
		}
		f.deps.Cfg.Translate.UpsertEngine(entry)
		f.deps.Cfg.Translate.Engine = string(id)
		if err := f.saveConfig(); err != nil {
			f.credErr = err.Error()
			f.invalidate()
			return
		}
	}
	f.svc.InvalidateEngines()

	f.credBusy = true
	f.credErr = ""
	f.credInfo = i18n.T("translate.cred.checking")
	f.invalidate()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	go func() {
		probe, err := f.svc.Probe(ctx, string(id))
		cancel()
		f.post(func() {
			f.credBusy = false
			if err != nil {
				f.credErr = ErrorText(i18n, err)
				f.credInfo = ""
				f.invalidate()
				return
			}
			info := i18n.Tf("translate.cred.ready", "ms", fmt.Sprintf("%d", probe.Latency.Milliseconds()))
			if probe.Limit > 0 {
				info += " · " + i18n.Tf("translate.cred.usage",
					"used", formatThousands(probe.Used), "limit", formatThousands(probe.Limit))
			}
			f.credInfo = info
			f.credOpen = false
			f.syncChoices()
			f.toast(i18n.T("translate.toast.saved"), ui.ToastSuccess)
			f.invalidate()
		})
	}()
}

// credentialComplete 检查当前引擎要填的字段是否都填了。
func (f *Feature) credentialComplete() bool {
	switch f.credEngine {
	case EngineTencent:
		return strings.TrimSpace(f.credForm.secretID) != "" && strings.TrimSpace(f.credForm.secretKey) != ""
	case EngineDeepL:
		return strings.TrimSpace(f.credForm.authKey) != ""
	}
	return strings.TrimSpace(f.credForm.accessKeyID) != "" && strings.TrimSpace(f.credForm.accessKeySecret) != ""
}

// formatThousands 给用量加千分位（1000000 → 1,000,000）。
func formatThousands(n int64) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	head := len(s) % 3
	if head > 0 {
		b.WriteString(s[:head])
	}
	for i := head; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
