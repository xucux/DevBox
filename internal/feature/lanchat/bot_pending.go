package lanchat

import (
	"fmt"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// botPendingErrMaxRunes 是失败气泡里错误文本的截断长度：供应商报错可能很长，
// 全文进气泡会把聊天区顶爆；完整原因仍在机器人 tab 与日志里。
const botPendingErrMaxRunes = 300

// botPendingReply 是一条本地临时气泡：机器人已被触发、模型还在生成（思考中），
// 或生成失败后的错误提示（失败态）。
//
// 它不是消息——不落库、不同步、不参与触发判定；只在运行机器人的本机显示。
// 思考态在生成结束（成功/失败/空回复）时移除或转为失败态；
// 失败态保留到用户点叉关掉、同一个机器人再次触发（被新占位覆盖）或
// StopBotReplies 清空。与 botCancel 同一个线程约定：只在窗口线程读写
// （HandleMessage 等后台入口与现有 botCancel 的用法一致）。
type botPendingReply struct {
	Key    string // botRateKey（群ID|机器人ID），失败气泡的叉要用它摘除
	ConvID string
	BotID  string
	Name   string
	Avatar string
	Since  time.Time
	Failed bool
	Err    string
}

// setBotPending 登记一个思考占位（限频占位成功之后调用）；
// 同键已有失败气泡时被新占位覆盖。
func (f *Feature) setBotPending(group Group, bot core.AIBot) {
	if f.botPending == nil {
		f.botPending = map[string]botPendingReply{}
	}
	key := botRateKey(group.ID, bot.ID)
	f.botPending[key] = botPendingReply{
		Key:    key,
		ConvID: GroupConvID(group.ID),
		BotID:  bot.ID,
		Name:   bot.Name,
		Avatar: bot.Avatar,
		Since:  time.Now(),
	}
	f.invalidate()
}

// clearBotPending 生成结束（成功/空回复）时移除占位。
func (f *Feature) clearBotPending(key string) {
	if len(f.botPending) == 0 {
		return
	}
	if _, ok := f.botPending[key]; ok {
		delete(f.botPending, key)
		f.invalidate()
	}
}

// failBotPending 生成失败时把占位转成本地错误气泡（不往群里发）。
// 用户已手动关掉占位（或占位不存在）时不动。
func (f *Feature) failBotPending(key, errText string) {
	p, ok := f.botPending[key]
	if !ok {
		return
	}
	p.Failed = true
	p.Err = strings.TrimSpace(errText)
	f.botPending[key] = p
	f.invalidate()
}

// dismissBotPending 用户点叉关掉失败气泡。
func (f *Feature) dismissBotPending(key string) {
	f.clearBotPending(key)
}

// clearAllBotPending 关页面/退群时清空全部占位与失败气泡。
func (f *Feature) clearAllBotPending() {
	if len(f.botPending) == 0 {
		return
	}
	f.botPending = nil
	f.invalidate()
}

// botPendingFor 返回某个会话当前的全部临时气泡（思考中 + 失败态）。
// 顺序稳定（按登记时间）：map 迭代顺序随机，不排的话气泡会跳。
func (f *Feature) botPendingFor(convID string) []botPendingReply {
	if len(f.botPending) == 0 {
		return nil
	}
	out := make([]botPendingReply, 0, 2)
	for _, p := range f.botPending {
		if p.ConvID == convID {
			out = append(out, p)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Since.Before(out[j-1].Since); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// botPendingRowCount 是消息列表要额外渲染的临时气泡行数（当前会话）。
func (f *Feature) botPendingRowCount(convID string) int {
	return len(f.botPendingFor(convID))
}

// botPendingRow 画一条本地临时气泡，外观对齐机器人消息气泡——
// 头像 + 名字 + AI 徽章 + 卡片。思考态是转圈 +「思考中… Ns」，
// 失败态是错误提示 + 可关掉的叉。Spinner 自带帧驱动，挂在屏幕上
// 就会一直转，不需要我们 RequestFrame。
func (f *Feature) botPendingRow(row ui.ListRow, p botPendingReply) {
	row.Element.PadX(kit.PagePad).PadTop(4).PadBottom(4).FillWidth()
	c := row.C
	theme := c.Theme()
	row.Element.Children(func() {
		ui.Row(c).FillWidth().Items(ui.Start).Gap(10).Children(func() {
			f.avatarBadge(c, p.BotID, p.Name, 34)
			ui.Column(c).MaxWidthPercent(bubbleMaxWidthPercent).MaxWidth(bubbleMaxWidth).Gap(3).Children(func() {
				ui.Row(c).Gap(5).Items(ui.Center).Children(func() {
					ui.Text(c, p.Name).FontSize(12).Muted().Ellipsis()
					ui.Badge(c, f.deps.I18n.T("lanchat.bot.badge")).Secondary()
				})
				ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
					if p.Failed {
						f.botFailedCard(c, p)
						return
					}
					elapsed := int(time.Since(p.Since).Seconds())
					text := f.deps.I18n.T("lanchat.bot.thinking")
					if elapsed >= 1 {
						text += fmt.Sprintf(" %ds", elapsed)
					}
					ui.Column(c).PadX(12).PadY(8).Radius(10).Background(theme.Card).
						Shadow(gfx.ShadowXS).Items(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14).Color(theme.MutedForeground)
						ui.Text(c, text).FontSize(13).Muted()
					})
				})
			})
			ui.Spacer(c)
		})
	})
}

// botFailedCard 是失败气泡的卡片：图标 + 「生成失败」 + 截断后的原因，
// 右侧一枚叉把它关掉。错误只留在本机：不进消息表、不同步给群成员。
func (f *Feature) botFailedCard(c ui.C, p botPendingReply) {
	theme := c.Theme()
	// 折行的前提是宽度有约束：与普通气泡一样给 MaxWidthPercent + MaxWidth，
	// 内层 Row FillWidth，长错误才会换行而不是被硬裁。
	ui.Column(c).MaxWidthPercent(bubbleMaxWidthPercent).MaxWidth(bubbleMaxWidth).
		Radius(10).Background(theme.Card).Shadow(gfx.ShadowXS).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Gap(6).PadX(12).PadY(8).Children(func() {
			ui.Icon(c, kit.IconInfo).Size(14, 14).Shrink(0).Color(theme.Danger)
			label := f.deps.I18n.T("lanchat.bot.thinkingFailed")
			if p.Err != "" {
				label += "：" + truncateRunes(p.Err, botPendingErrMaxRunes)
			}
			ui.Wrap(c, label).FontSize(13).Color(theme.Danger).
				OverflowWrap(ui.OverflowWrapAnywhere).Grow(1)
			if ui.Button(c.Key("lanchat.botPending.dismiss."+p.Key), f.deps.I18n.T("lanchat.bot.thinkingDismiss")).
				Icon(kit.IconActionClose).Ghost().IconOnly().Size(26, 26).Shrink(0).
				Color(theme.MutedForeground).Tooltip(f.deps.I18n.T("lanchat.bot.thinkingDismiss")).Clicked() {
				f.dismissBotPending(p.Key)
			}
		})
	})
}
