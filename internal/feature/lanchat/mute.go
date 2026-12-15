package lanchat

import (
	"sort"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// muteConfig 是消息免打扰的运行时快照。
//
// 配置改动发生在窗口线程，提醒判断发生在网络线程（notifyIncoming）：
// 两边不能直接共享 f.cfg，这里用不可变快照经 atomic.Value 发布。
type muteConfig struct {
	all    bool
	peers  map[string]bool
	groups map[string]bool
}

// publishMute 把当前配置里的免打扰项发布成运行时快照。
func (f *Feature) publishMute() {
	m := muteConfig{all: f.cfg.MuteAll, peers: map[string]bool{}, groups: map[string]bool{}}
	for _, id := range f.cfg.MutePeers {
		if id = strings.TrimSpace(id); id != "" {
			m.peers[id] = true
		}
	}
	for _, id := range f.cfg.MuteGroups {
		if id = strings.TrimSpace(id); id != "" {
			m.groups[id] = true
		}
	}
	f.mute.Store(m)
}

// muteSnapshot 读取免打扰快照；尚未发布时返回空配置（全部放行）。
func (f *Feature) muteSnapshot() muteConfig {
	if v, ok := f.mute.Load().(muteConfig); ok {
		return v
	}
	return muteConfig{}
}

// messageMuted 判断这条收到的消息是否命中免打扰：
// 全局免打扰、发送人/私聊对方在指定人名单、群会话在指定群名单，任一成立即静音。
func (f *Feature) messageMuted(msg Message) bool {
	m := f.muteSnapshot()
	if m.all {
		return true
	}
	if msg.From != "" && m.peers[msg.From] {
		return true
	}
	if groupID := GroupIDFromConv(msg.ConvID); groupID != "" {
		return m.groups[groupID]
	}
	if peerID := DirectPeerID(msg.ConvID, f.ident.NodeID); peerID != "" && m.peers[peerID] {
		return true
	}
	return false
}

// convMuted 报告会话列表中该会话是否处于免打扰状态（用于行内提示）。
func (f *Feature) convMuted(conv Conversation) bool {
	m := f.muteSnapshot()
	if m.all {
		return true
	}
	if groupID := GroupIDFromConv(conv.ID); groupID != "" {
		return m.groups[groupID]
	}
	if peerID := DirectPeerID(conv.ID, f.ident.NodeID); peerID != "" {
		return m.peers[peerID]
	}
	return false
}

func (f *Feature) muteHasPeer(id string) bool {
	for _, existing := range f.cfg.MutePeers {
		if existing == id {
			return true
		}
	}
	return false
}

func (f *Feature) muteHasGroup(id string) bool {
	for _, existing := range f.cfg.MuteGroups {
		if existing == id {
			return true
		}
	}
	return false
}

// toggleListID 从名单里加上或去掉一个 ID，结果保持去重且空表为 nil。
func toggleListID(list []string, id string, on bool) []string {
	out := make([]string, 0, len(list)+1)
	for _, existing := range list {
		if existing == id {
			continue
		}
		if existing != "" {
			out = append(out, existing)
		}
	}
	if on {
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (f *Feature) setMutePeer(id string, on bool) {
	if id == "" {
		return
	}
	f.cfg.MutePeers = toggleListID(f.cfg.MutePeers, id, on)
	f.applyAndSave(false)
}

func (f *Feature) setMuteGroup(id string, on bool) {
	if id == "" {
		return
	}
	f.cfg.MuteGroups = toggleListID(f.cfg.MuteGroups, id, on)
	f.applyAndSave(false)
}

type muteTarget struct {
	id   string
	name string
}

// mutePeerTargets 列设置页「指定人免打扰」的候选：发现的节点、已有私聊会话，
// 以及已保存但当前离线/已删会话的名单项（要能取消勾选）。
func (f *Feature) mutePeerTargets() []muteTarget {
	seen := map[string]bool{}
	var out []muteTarget
	add := func(id, name string) {
		id = strings.TrimSpace(id)
		if id == "" || id == f.ident.NodeID || seen[id] {
			return
		}
		if strings.TrimSpace(name) == "" {
			name = shortNode(id)
		}
		seen[id] = true
		out = append(out, muteTarget{id: id, name: name})
	}
	for _, peer := range f.snapshot().Peers {
		name := f.peerLabel(peer)
		if strings.TrimSpace(name) == "" {
			name = shortNode(peer.NodeID)
		}
		add(peer.NodeID, name)
	}
	for _, conv := range f.conversations {
		if GroupIDFromConv(conv.ID) != "" || strings.HasPrefix(conv.ID, "m:") {
			continue
		}
		peerID := DirectPeerID(conv.ID, f.ident.NodeID)
		if peerID == "" {
			continue
		}
		add(peerID, f.convDisplayTitle(conv))
	}
	for _, id := range f.cfg.MutePeers {
		if seen[id] {
			continue
		}
		name := f.aliasFor(id)
		if name == "" {
			if peer, ok := f.peerByID(id); ok {
				name = f.peerLabel(peer)
			}
		}
		add(id, name)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].name != out[j].name {
			return out[i].name < out[j].name
		}
		return out[i].id < out[j].id
	})
	return out
}

// muteGroupTargets 列「指定群免打扰」的候选：已加入且未解散的群，
// 以及已保存但已不存在/已退出的群（要能取消勾选）。
func (f *Feature) muteGroupTargets() []muteTarget {
	seen := map[string]bool{}
	var out []muteTarget
	add := func(id, name string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		if strings.TrimSpace(name) == "" {
			name = id
		}
		seen[id] = true
		out = append(out, muteTarget{id: id, name: name})
	}
	if f.chat != nil {
		if groups, err := f.chat.Groups(); err == nil {
			for _, group := range groups {
				if group.Disbanded || !group.HasMember(f.ident.NodeID) {
					continue
				}
				add(group.ID, group.Name)
			}
		}
	}
	for _, id := range f.cfg.MuteGroups {
		if seen[id] {
			continue
		}
		name := ""
		if f.chat != nil {
			if group, ok, err := f.chat.Group(id); err == nil && ok {
				name = group.Name
			}
		}
		add(id, name)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].name != out[j].name {
			return out[i].name < out[j].name
		}
		return out[i].id < out[j].id
	})
	return out
}

// muteSection 是设置页的「消息免打扰」摘要：只展示配置后的结果，
// 具体开关收进弹窗，避免人和群一多就把设置页铺成长列表。
func (f *Feature) muteSection(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			ui.Text(c, i18n.T("lanchat.mute.title")).FontSize(13).Bold()
			ui.Text(c, i18n.T("lanchat.mute.hint")).FontSize(10).Muted()
		})
		if ui.Button(c, i18n.T("lanchat.mute.configure")).Icon(kit.IconNavSettings).Outline().Small().Clicked() {
			f.openMuteDialog()
		}
	})

	allText, allColor := i18n.T("lanchat.mute.off"), theme.MutedForeground
	if f.cfg.MuteAll {
		allText, allColor = i18n.T("lanchat.mute.on"), theme.Success
	}
	peerNames := make([]string, 0, len(f.cfg.MutePeers))
	for _, target := range f.mutePeerTargets() {
		if f.muteHasPeer(target.id) {
			peerNames = append(peerNames, target.name)
		}
	}
	groupNames := make([]string, 0, len(f.cfg.MuteGroups))
	for _, target := range f.muteGroupTargets() {
		if f.muteHasGroup(target.id) {
			groupNames = append(groupNames, target.name)
		}
	}

	ui.Column(c).FillWidth().Gap(8).PadX(12).PadY(10).Radius(9).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		f.muteSummaryRow(c, i18n.T("lanchat.mute.global"), allText, allColor)
		f.muteSummaryRow(c, i18n.T("lanchat.mute.peers"), f.muteSummary("peer", peerNames), theme.Foreground)
		f.muteSummaryRow(c, i18n.T("lanchat.mute.groups"), f.muteSummary("group", groupNames), theme.Foreground)
	})
}

// muteSummaryRow 是摘要卡片里的一行「分类 + 配置结果」。
func (f *Feature) muteSummaryRow(c ui.C, label, value string, color gfx.Color) {
	ui.Row(c).FillWidth().Items(ui.Start).Gap(12).Children(func() {
		ui.Text(c, label).FontSize(11.5).Muted().Width(96).Shrink(0)
		ui.Wrap(c, value).FontSize(12).Color(color).Grow(1).OverflowWrap(ui.OverflowWrapAnywhere)
	})
}

// muteSummary 把已配置的名单拼成一句结果；名单太长时只列前几个并补「等 N 个」。
func (f *Feature) muteSummary(kind string, names []string) string {
	i18n := f.deps.I18n
	if len(names) == 0 {
		return i18n.T("lanchat.mute.unset")
	}
	shown := names
	suffix := ""
	if len(shown) > 5 {
		suffix = i18n.Tf("lanchat.mute.more", "n", strconv.Itoa(len(shown)-5))
		shown = shown[:5]
	}
	key := "lanchat.mute.peerSummary"
	if kind == "group" {
		key = "lanchat.mute.groupSummary"
	}
	return i18n.Tf(key, "n", strconv.Itoa(len(names)), "names", strings.Join(shown, "、")+suffix)
}

// openMuteDialog 打开配置弹窗：把当前配置复制成草稿，取消不影响已保存结果。
func (f *Feature) openMuteDialog() {
	f.muteDraftAll = f.cfg.MuteAll
	f.muteDraftPeers = map[string]bool{}
	for _, id := range f.cfg.MutePeers {
		if id = strings.TrimSpace(id); id != "" {
			f.muteDraftPeers[id] = true
		}
	}
	f.muteDraftGroups = map[string]bool{}
	for _, id := range f.cfg.MuteGroups {
		if id = strings.TrimSpace(id); id != "" {
			f.muteDraftGroups[id] = true
		}
	}
	f.muteOpen = true
	f.invalidate()
}

// saveMuteDialog 把弹窗草稿一次性写回配置并落盘；校验失败时回滚草稿并保留弹窗。
func (f *Feature) saveMuteDialog() {
	prevAll, prevPeers, prevGroups := f.cfg.MuteAll, f.cfg.MutePeers, f.cfg.MuteGroups
	f.cfg.MuteAll = f.muteDraftAll
	f.cfg.MutePeers = f.muteDraftIDs(f.mutePeerTargets(), f.muteDraftPeers)
	f.cfg.MuteGroups = f.muteDraftIDs(f.muteGroupTargets(), f.muteDraftGroups)
	f.applyAndSave(false)
	if f.errText != "" {
		f.cfg.MuteAll, f.cfg.MutePeers, f.cfg.MuteGroups = prevAll, prevPeers, prevGroups
		f.invalidate()
		return
	}
	f.muteOpen = false
	f.invalidate()
}

// muteDraftIDs 按候选顺序收集草稿里勾选的 ID；未出现在候选里的已保存 ID 兜底保留。
func (f *Feature) muteDraftIDs(targets []muteTarget, draft map[string]bool) []string {
	out := make([]string, 0, len(draft))
	seen := map[string]bool{}
	for _, target := range targets {
		if draft[target.id] && !seen[target.id] {
			out = append(out, target.id)
			seen[target.id] = true
		}
	}
	var rest []string
	for id, on := range draft {
		if on && id != "" && !seen[id] {
			rest = append(rest, id)
			seen[id] = true
		}
	}
	sort.Strings(rest)
	out = append(out, rest...)
	if len(out) == 0 {
		return nil
	}
	return out
}

// muteDialog 声明配置弹窗：全局开关 + 指定人/群开关列表，底部取消/保存。
func (f *Feature) muteDialog(c ui.C) {
	if !f.muteOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.muteOpen, i18n.T("lanchat.mute.dialogTitle"), ui.ModalSpec{Width: 480, Height: 520},
		func() {
			ui.Column(c).Fill().Gap(10).Children(func() {
				ui.Text(c, i18n.T("lanchat.mute.dialogHint")).FontSize(10).Muted()

				keyAll := c.Key("lanchat.muteDialog.all")
				ui.Row(keyAll).FillWidth().Items(ui.Center).Gap(10).Children(func() {
					ui.Text(keyAll, i18n.T("lanchat.mute.global")).FontSize(12).Grow(1)
					value := f.muteDraftAll
					sw := ui.Switch(keyAll, &value, "").Hit(ui.ID(keyAll), i18n.T("lanchat.mute.global"))
					if sw.Clicked() && value != f.muteDraftAll {
						f.muteDraftAll = value
					}
				})
				ui.Divider(c)

				ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						ui.Text(c, i18n.T("lanchat.mute.peers")).FontSize(11).Bold().Muted()
						peers := f.mutePeerTargets()
						if len(peers) == 0 {
							ui.Text(c, i18n.T("lanchat.mute.peersEmpty")).FontSize(10).Muted()
						} else {
							for _, target := range peers {
								f.muteDraftRow(c, "peer", target, f.muteDraftPeers)
							}
						}
						ui.Divider(c)
						ui.Text(c, i18n.T("lanchat.mute.groups")).FontSize(11).Bold().Muted()
						groups := f.muteGroupTargets()
						if len(groups) == 0 {
							ui.Text(c, i18n.T("lanchat.mute.groupsEmpty")).FontSize(10).Muted()
						} else {
							for _, target := range groups {
								f.muteDraftRow(c, "group", target, f.muteDraftGroups)
							}
						}
					})
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.muteOpen = false
			}
			if ui.Button(c, i18n.T("lanchat.mute.save")).Clicked() {
				f.saveMuteDialog()
			}
		})
}

// muteDraftRow 是弹窗里的一行「名字 + 草稿开关」：只改草稿，点保存才落盘。
func (f *Feature) muteDraftRow(c ui.C, kind string, target muteTarget, draft map[string]bool) {
	cc := c.Key("lanchat.muteDialog." + kind + "." + target.id)
	ui.Row(cc).FillWidth().Items(ui.Center).Gap(10).PadX(4).PadY(3).Children(func() {
		ui.Text(cc, target.name).FontSize(12).Grow(1).Ellipsis().EllipsisTooltip(true)
		checked := draft[target.id]
		value := checked
		sw := ui.Switch(cc, &value, "").Hit(ui.ID(cc), target.name)
		if sw.Clicked() && value != checked {
			draft[target.id] = value
		}
	})
}
