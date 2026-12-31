package proxy

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"
)

// openSettings 打开设置弹窗并用当前配置回填表单。
func (f *Feature) openSettings() {
	cfg := f.cfg()
	f.formPort = strconv.Itoa(cfg.Port)
	f.formMax = strconv.Itoa(cfg.MaxRecords)
	f.formBody = strconv.Itoa(cfg.BodyLimitKB)
	f.formPass = strings.Join(cfg.Passthrough, "\n")
	f.formStrict = cfg.StrictUpstream
	f.formErr = ""
	f.settingsOpen = true
}

// settingsModal 是抓包偏好弹窗：端口、最大记录数、正文上限。
//
// 系统代理接管不在设置里（工具条上的临时开关）；HTTPS 解密 / 透传 / 局域网放在 P2。
func (f *Feature) settingsModal(c ui.C) {
	if !f.settingsOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Modal(c, &f.settingsOpen, i18n.T("proxy.settings.title"), ui.ModalSpec{Width: 440}, func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, i18n.T("proxy.settings.port")).FontSize(11).Muted()
			ui.TextField(c, &f.formPort, "", "8888").FillWidth().Mono()
			ui.Text(c, i18n.T("proxy.settings.portHint")).FontSize(10).Muted()

			ui.Text(c, i18n.T("proxy.settings.maxRecords")).FontSize(11).Muted().PadTop(6)
			ui.TextField(c, &f.formMax, "", "500").FillWidth().Mono()

			ui.Text(c, i18n.T("proxy.settings.bodyLimit")).FontSize(11).Muted().PadTop(6)
			ui.TextField(c, &f.formBody, "", "64").FillWidth().Mono()
			ui.Text(c, i18n.T("proxy.settings.bodyLimitHint")).FontSize(10).Muted()

			ui.Text(c, i18n.T("proxy.settings.strict")).FontSize(11).Muted().PadTop(6)
			var strictOn = f.formStrict
			if ui.Switch(c, &strictOn, i18n.T("proxy.settings.strict")).Changed() && strictOn != f.formStrict {
				f.formStrict = strictOn
			}
			ui.Text(c, i18n.T("proxy.settings.strictHint")).FontSize(10).Muted()

			ui.Text(c, i18n.T("proxy.settings.passthrough")).FontSize(11).Muted().PadTop(6)
			ui.TextArea(c, &f.formPass, "", "*.apple.com\n*.microsoft.com").FillWidth().Height(74).Mono()
			ui.Text(c, i18n.T("proxy.settings.passthroughHint")).FontSize(10).Muted()

			if f.formErr != "" {
				ui.Text(c, f.formErr).FontSize(11).Color(theme.Danger)
			}
		})
	}, func() {
		if ui.Button(c, i18n.T("proxy.settings.cancel")).Ghost().Clicked() {
			f.settingsOpen = false
		}
		if ui.Button(c, i18n.T("proxy.settings.save")).Clicked() {
			f.saveSettings()
		}
	})
}

// saveSettings 校验表单后写回配置并应用到 Store（端口改动在下次开始抓包时生效）。
func (f *Feature) saveSettings() {
	i18n := f.deps.I18n
	port, err1 := strconv.Atoi(strings.TrimSpace(f.formPort))
	maxRec, err2 := strconv.Atoi(strings.TrimSpace(f.formMax))
	bodyKB, err3 := strconv.Atoi(strings.TrimSpace(f.formBody))
	if err1 != nil || err2 != nil || err3 != nil ||
		port < 1024 || port > 65535 || maxRec < 100 || maxRec > 5000 || bodyKB < 4 || bodyKB > 1024 {
		f.formErr = i18n.T("proxy.settings.invalid")
		return
	}
	if f.deps.Cfg != nil {
		cfg := f.deps.Cfg.Proxy.WithDefaults()
		cfg.Port = port
		cfg.MaxRecords = maxRec
		cfg.BodyLimitKB = bodyKB
		cfg.Passthrough = parsePassthrough(f.formPass)
		cfg.StrictUpstream = f.formStrict
		f.deps.Cfg.Proxy = cfg
		if f.deps.SaveConfig != nil {
			if err := f.deps.SaveConfig(); err != nil {
				f.formErr = err.Error()
				return
			}
		}
	}
	f.store.SetLimits(maxRec, bodyKB)
	if f.engine != nil {
		f.engine.SetPassthrough(parsePassthrough(f.formPass))
		f.engine.SetStrictUpstream(f.formStrict)
	}
	f.settingsOpen = false
	f.formErr = ""
	f.toaster.Show(i18n.T("proxy.settings.saved"), "", ui.ToastSuccess)
	f.invalidate()
}

// parsePassthrough 把多行文本拆成透传域名列表：去空白、跳空行、去重，最多 64 条。
func parsePassthrough(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
		if len(out) >= 64 {
			break
		}
	}
	return out
}
