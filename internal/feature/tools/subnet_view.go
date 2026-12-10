package tools

import (
	"strconv"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// subnetView 是 IPv4 子网计算页：输入一行 + 左侧结果 + 右侧二进制块。
func (f *Feature) subnetView(c ui.C) {
	i18n := f.deps.I18n
	if !f.subnet.loaded {
		f.subnet.loaded = true
		if f.subnet.ipText == "" {
			f.subnet.ipText = subnetDefaultIP
		}
		if f.subnet.maskText == "" {
			f.subnet.maskText = subnetDefaultMask
		}
		f.runSubnet()
	}
	// 输入变化即重算：子网换算的反馈必须是即时的，不需要用户再点一次按钮。
	if f.subnet.ipText != f.subnet.srcIP || f.subnet.maskText != f.subnet.srcMask {
		f.runSubnet()
	}

	f.errorBar(c, &f.subnet.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ip := ui.TextField(c, &f.subnet.ipText, "", "192.168.1.1 / 192.168.1.1/24").Grow(1).Mono()
		if ip.Submitted() {
			f.runSubnet()
		}
		mask := ui.TextField(c, &f.subnet.maskText, "", "255.255.255.0 / 24").Width(190).Mono()
		if mask.Submitted() {
			f.runSubnet()
		}
		if ui.Button(c, i18n.T("tools.subnet.calc")).Clicked() {
			f.runSubnet()
		}
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().
			Disabled(f.subnet.result == nil).Clicked() {
			f.copySubnet()
		}
	})
	ui.Text(c, i18n.T("tools.subnet.hint")).FontSize(10).Muted()

	r := f.subnet.result
	if r == nil {
		ui.Text(c, i18n.T("tools.subnet.empty")).FontSize(11).Muted()
		return
	}

	ui.Row(c).FillWidth().Grow(1).Gap(16).Children(func() {
		ui.Column(c).Width(320).FillHeight().Gap(4).Children(func() {
			kv := func(label, value string) {
				ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
					ui.Text(c, label).Width(108).FontSize(11).Muted()
					ui.Text(c, value).FontSize(12).Mono()
				})
			}
			kv(i18n.T("tools.subnet.ip"), r.IP)
			kv(i18n.T("tools.subnet.mask"), r.Mask)
			kv(i18n.T("tools.subnet.wildcard"), r.Wildcard)
			kv(i18n.T("tools.subnet.cidr"), "/"+strconv.Itoa(r.Prefix))
			kv(i18n.T("tools.subnet.network"), r.Network)
			kv(i18n.T("tools.subnet.broadcast"), r.Broadcast)
			kv(i18n.T("tools.subnet.firstHost"), r.FirstHost)
			kv(i18n.T("tools.subnet.lastHost"), r.LastHost)
			kv(i18n.T("tools.subnet.total"), strconv.FormatUint(r.Total, 10))
			kv(i18n.T("tools.subnet.usable"), strconv.FormatUint(r.Usable, 10))
			kv(i18n.T("tools.subnet.class"), r.Class)
			kv(i18n.T("tools.subnet.classRange"), r.ClassRange)
			kv(i18n.T("tools.subnet.addrType"), r.addrTypeLabel(i18n.T))
			if r.nonContig {
				ui.Paragraph(c, i18n.T("tools.subnet.nonContigWarn"), 3).FontSize(10).Muted().PadTop(6)
			}
		})

		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.subnet.binary")).FontSize(12).Bold()
				ui.Spacer(c)
				if ui.Button(c, i18n.T("tools.copy")).Icon(kit.IconActionCopy).Ghost().Small().Clicked() {
					f.copyText(r.binaryBlock(i18n.T), &f.subnet.err)
				}
			})
			ui.TextArea(c, &f.subnet.bitsText, "", "").
				FillWidth().Grow(1).Mono().ReadOnly(true)
		})
	})
}
