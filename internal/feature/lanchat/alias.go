package lanchat

import (
	"strings"

	"github.com/vivaui/viva/ui"
)

// aliasFor 返回某个节点的本地备注名。
func (f *Feature) aliasFor(nodeID string) string {
	if nodeID == "" || f.cfg.Aliases == nil {
		return ""
	}
	return strings.TrimSpace(f.cfg.Aliases[nodeID])
}

// openAliasDialog 打开好友备注弹窗。
func (f *Feature) openAliasDialog(peer PeerView) {
	f.aliasPeer = peer.NodeID
	f.aliasName = f.peerLabel(peer)
	f.aliasText = f.aliasFor(peer.NodeID)
	f.aliasOpen = true
	f.invalidate()
}

// aliasDialog 是好友备注编辑弹窗。
func (f *Feature) aliasDialog(c ui.C) {
	if !f.aliasOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.aliasOpen, i18n.T("lanchat.alias.title"), ui.ModalSpec{Width: 460},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				if f.aliasName != "" {
					ui.Text(c, f.aliasName).FontSize(12).Muted()
				}
				ui.TextField(c, &f.aliasText, "", i18n.T("lanchat.alias.placeholder")).FillWidth()
				ui.Text(c, i18n.T("lanchat.alias.hint")).FontSize(10).Muted()
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.aliasOpen = false
			}
			if f.aliasFor(f.aliasPeer) != "" {
				if ui.Button(c, i18n.T("lanchat.alias.clear")).Ghost().Clicked() {
					f.applyAlias(true)
				}
			}
			if ui.Button(c, i18n.T("lanchat.alias.save")).Outline().Clicked() {
				f.applyAlias(false)
			}
		})
}

// applyAlias 写入/清除备注并落盘；clear 为真时忽略输入框内容。
func (f *Feature) applyAlias(clear bool) {
	peerID := f.aliasPeer
	if peerID == "" {
		f.aliasOpen = false
		return
	}
	name := strings.TrimSpace(f.aliasText)
	if clear {
		name = ""
	}
	if f.cfg.Aliases == nil {
		f.cfg.Aliases = map[string]string{}
	}
	if name == "" {
		delete(f.cfg.Aliases, peerID)
	} else {
		f.cfg.Aliases[peerID] = name
	}
	if err := f.persist(); err != nil {
		f.errText = f.deps.I18n.Tf("lanchat.saveFailed", "err", err.Error())
		f.invalidate()
		return
	}
	f.errText = ""
	f.noticeText = f.deps.I18n.T("lanchat.saved")
	f.aliasOpen = false
	f.invalidate()
}
