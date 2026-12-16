package lanchat

import (
	"strconv"

	"github.com/vivaui/viva/ui"
)

// openScanDialog 打开扫描弹窗并立即重发一轮探测。
func (f *Feature) openScanDialog() {
	engine := f.currentEngine()
	if engine == nil {
		f.toastError(f.deps.I18n.T("lanchat.chat.disabled"))
		f.invalidate()
		return
	}
	f.scanOpen = true
	engine.ProbeNow()
	f.invalidate()
}

// scanDialog 展示扫描范围与最近的 UDP 发现日志。
func (f *Feature) scanDialog(c ui.C) {
	if !f.scanOpen {
		return
	}
	i18n := f.deps.I18n
	engine := f.currentEngine()
	ui.Modal(c, &f.scanOpen, i18n.T("lanchat.scan.title"), ui.ModalSpec{Width: 780, Height: 560},
		func() {
			ui.Scroll(c).Grow(1).FillHeight().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					if engine == nil {
						ui.Text(c, i18n.T("lanchat.scan.disabled")).FontSize(11).Muted()
						return
					}

					ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
						ui.Text(c, i18n.T("lanchat.scan.targets")).FontSize(12).Bold().Grow(1)
						if ui.Button(c, i18n.T("lanchat.scan.rescan")).Outline().Small().Clicked() {
							engine.ProbeNow()
							f.invalidate()
						}
					})
					for _, target := range engine.ScanTargets() {
						f.scanTargetRow(c, target)
					}

					ui.Divider(c)
					events := engine.ScanLog()
					ui.Text(c, i18n.Tf("lanchat.scan.count", "n", strconv.Itoa(len(events)))).
						FontSize(12).Bold()
					if len(events) == 0 {
						ui.Text(c, i18n.T("lanchat.scan.empty")).FontSize(11).Muted()
						return
					}
					// 新的在上：排查时先看到刚刚发生的事。
					for i := len(events) - 1; i >= 0; i-- {
						f.scanEventRow(c, events[i])
					}
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("lanchat.scan.close")).Clicked() {
				f.scanOpen = false
			}
		})
}

// scanTargetRow 画一条扫描范围。
func (f *Feature) scanTargetRow(c ui.C, target scanTarget) {
	i18n := f.deps.I18n
	text := target.Interface + " · " + target.Subnet + " → " + target.Broadcast
	if target.Interface == "" {
		text = i18n.T("lanchat.scan.global") + " → " + target.Broadcast
	}
	ui.Text(c, text).FontSize(10).Muted().Mono()
}

// scanEventRow 画一条发现日志。
func (f *Feature) scanEventRow(c ui.C, event scanEvent) {
	i18n := f.deps.I18n
	var label string
	switch event.Kind {
	case scanEventListen:
		label = i18n.Tf("lanchat.scan.event.listen", "port", event.Target)
	case scanEventProbeSend:
		label = i18n.Tf("lanchat.scan.event.probeSend", "target", event.Target)
	case scanEventSeedSend:
		label = i18n.Tf("lanchat.scan.event.seedSend", "target", event.Target)
	case scanEventReplySend:
		label = i18n.Tf("lanchat.scan.event.replySend", "target", event.Target)
	case scanEventProbeRecv:
		label = i18n.Tf("lanchat.scan.event.probeRecv", "peer", event.Peer, "target", event.Target)
	case scanEventAnnounceRecv:
		label = i18n.Tf("lanchat.scan.event.announceRecv", "peer", event.Peer, "target", event.Target)
	case scanEventByeRecv:
		label = i18n.Tf("lanchat.scan.event.byeRecv", "peer", event.Peer)
	case scanEventSweep:
		label = i18n.Tf("lanchat.scan.event.sweep", "subnet", event.Target, "n", event.Peer)
	case scanEventError:
		label = i18n.Tf("lanchat.scan.event.error", "target", event.Target, "detail", event.Peer)
	default:
		label = event.Kind
	}
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, event.Time.Local().Format("15:04:05")).FontSize(10).Muted().Mono()
		ui.Text(c, label).FontSize(11).Ellipsis().Grow(1)
	})
}
