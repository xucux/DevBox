package lanchat

import (
	"sort"
	"strings"

	"github.com/vivaui/viva/ui"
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

// muteSection 是设置页的「消息免打扰」：全局、指定人、指定群。
func (f *Feature) muteSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("lanchat.mute.title")).FontSize(13).Bold()
	ui.Text(c, i18n.T("lanchat.mute.hint")).FontSize(10).Muted()

	keyAll := c.Key("lanchat.mute.all")
	ui.Row(keyAll).FillWidth().Items(ui.Center).Gap(12).Children(func() {
		ui.Text(keyAll, i18n.T("lanchat.mute.global")).FontSize(12).Grow(1)
		before := f.cfg.MuteAll
		sw := ui.Switch(keyAll, &f.cfg.MuteAll, "").Hit(ui.ID(keyAll), i18n.T("lanchat.mute.global"))
		if sw.Clicked() && f.cfg.MuteAll != before {
			f.applyAndSave(false)
		}
	})

	peers := f.mutePeerTargets()
	ui.Text(c, i18n.T("lanchat.mute.peers")).FontSize(11).Muted()
	if len(peers) == 0 {
		ui.Text(c, i18n.T("lanchat.mute.peersEmpty")).FontSize(10).Muted()
	} else {
		for _, target := range peers {
			f.muteToggleRow(c, "peer", target, f.muteHasPeer(target.id))
		}
	}

	groups := f.muteGroupTargets()
	ui.Text(c, i18n.T("lanchat.mute.groups")).FontSize(11).Muted()
	if len(groups) == 0 {
		ui.Text(c, i18n.T("lanchat.mute.groupsEmpty")).FontSize(10).Muted()
	} else {
		for _, target := range groups {
			f.muteToggleRow(c, "group", target, f.muteHasGroup(target.id))
		}
	}
}

// muteToggleRow 画一行「名字 + 开关」，开关切换立即落盘。
func (f *Feature) muteToggleRow(c ui.C, kind string, target muteTarget, on bool) {
	cc := c.Key("lanchat.mute." + kind + "." + target.id)
	ui.Row(cc).FillWidth().Items(ui.Center).Gap(10).PadY(2).Children(func() {
		ui.Text(cc, target.name).FontSize(12).Grow(1).Ellipsis().EllipsisTooltip(true)
		value := on
		sw := ui.Switch(cc, &value, "").Hit(ui.ID(cc), target.name)
		if sw.Clicked() && value != on {
			if kind == "peer" {
				f.setMutePeer(target.id, value)
			} else {
				f.setMuteGroup(target.id, value)
			}
		}
	})
}
