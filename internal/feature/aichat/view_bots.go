package aichat

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// botForm 是机器人详情的草稿。
//
// 与供应商页一致：改完点保存才落盘；触发项、关键词也是这样——机器人一旦进群，
// 半保存的状态会直接影响它在群里的行为（甚至开始刷屏），不能「边填边生效」。
type botForm struct {
	ID           string
	Name         string
	Avatar       string
	Enabled      bool
	ProviderID   string
	ModelID      string
	SystemPrompt string
	Persona      string
	Triggers     []string
	Keywords     []string
	KeywordDraft string
	ContextTurns int
	CooldownS    int
	PerMinute    int
	UseMCP       bool
}

// botTestLine 是试聊窗口里的一行。
type botTestLine struct {
	Role string
	Text string
}

// botAvatars 是可选头像：用 emoji 而不是图片资源，跨端渲染一致且不用改打包清单。
var botAvatars = []string{"🤖", "🧠", "📚", "🛠️", "✍️", "🔍", "🧮", "🎯", "🐱", "🦊"}

// botView 声明「机器人」子页：左列表 + 右详情。
func (f *Feature) botView(c ui.C) {
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	if cfg == nil {
		f.emptyView(c, i18n.T("aichat.bot.noConfig"), "", nil)
		return
	}
	bots := cfg.AIChat.Bots
	if f.botSelID == "" || findBot(cfg, f.botSelID) < 0 {
		if len(bots) > 0 {
			f.botSelID = bots[0].ID
			f.syncBotForm()
		} else {
			f.botSelID = ""
			f.botForm = botForm{Triggers: []string{core.BotTriggerMention}, ContextTurns: 12, CooldownS: 5, PerMinute: 6}
		}
	}

	ui.Row(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Width(250).FillHeight().Children(func() {
			f.botListPanel(c, bots)
		})
		ui.Divider(c)
		f.botDetail(c)
	})
	f.botDialogs(c)
}

// botListPanel 是左栏：标题 + 新建 + 机器人列表 + 底部说明。
func (f *Feature) botListPanel(c ui.C, bots []core.AIBot) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(10).PadY(8).Gap(6).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("aichat.bot.list")).FontSize(12).Bold()
		if n := len(bots); n > 0 {
			ui.Text(c, strconv.Itoa(n)).FontSize(10).Muted()
		}
		ui.Spacer(c).Grow(1)
		if ui.Button(c, i18n.T("aichat.bot.add")).Small().Icon(kit.IconActionPlus).Clicked() {
			f.addBot()
		}
	})
	ui.Divider(c)
	if len(bots) == 0 {
		ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Gap(8).Pad(16).Children(func() {
			ui.Text(c, "🤖").FontSize(26)
			ui.Wrap(c, i18n.T("aichat.bot.empty")).FontSize(12).Muted().TextCenter()
			if ui.Button(c, i18n.T("aichat.bot.add")).Small().Icon(kit.IconActionPlus).Clicked() {
				f.addBot()
			}
		})
		return
	}
	ui.List(c, &f.botList, len(bots), func(row ui.ListRow) {
		f.botRow(row)
	}).Grow(1).FillWidth()
	ui.Text(c, i18n.T("aichat.bot.listHint")).FontSize(10).Muted().PadX(12).PadY(8).Ellipsis()
	if idx := f.botList.Selected(); idx >= 0 && idx < len(bots) && bots[idx].ID != f.botSelID {
		f.botSelID = bots[idx].ID
		f.syncBotForm()
		f.invalidate()
	}
}

// botRow 是左列表的一行：头像 + 名字 + 模型/触发摘要 + 状态点。
func (f *Feature) botRow(row ui.ListRow) {
	cfg := f.deps.Cfg
	if cfg == nil || row.Index < 0 || row.Index >= len(cfg.AIChat.Bots) {
		return
	}
	bot := cfg.AIChat.Bots[row.Index]
	i18n := f.deps.I18n
	theme := row.C.Theme()
	row.Element.PadX(10).PadY(7).Gap(8).Items(ui.Center)
	if bot.ID == f.botSelID {
		row.Element.Background(theme.Secondary)
	}
	row.Element.Children(func() {
		ui.Column(row.C).Size(32, 32).Items(ui.Center).Justify(ui.Center).Radius(9).
			Background(theme.Muted).Children(func() {
			ui.Text(row.C, botAvatar(bot)).FontSize(17)
		})
		ui.Column(row.C).Grow(1).Gap(2).Children(func() {
			ui.Text(row.C, bot.Name).FontSize(12).Bold().Ellipsis()
			meta := i18n.T("aichat.bot.status.off")
			dotColor := theme.MutedForeground
			if bot.Enabled {
				if !botUsable(cfg, bot) {
					meta = i18n.T("aichat.bot.unusable")
					dotColor = theme.Danger
				} else {
					meta = botModelLabel(cfg, bot)
					if triggers := botTriggerSummary(bot); len(triggers) > 0 {
						meta += " · " + strings.Join(triggers, "、")
					}
					dotColor = theme.Success
				}
			}
			ui.Row(row.C).Gap(5).Items(ui.Center).Children(func() {
				ui.Text(row.C, "●").FontSize(8).Color(dotColor)
				ui.Text(row.C, meta).FontSize(10).Muted().Ellipsis().Grow(1)
			})
		})
	})
}

// botAvatar 返回头像字符；空则用默认。
func botAvatar(bot core.AIBot) string {
	if avatar := strings.TrimSpace(bot.Avatar); avatar != "" {
		return avatar
	}
	return "🤖"
}

// botModelLabel 返回「供应商 · 模型」。
func botModelLabel(cfg *core.Config, bot core.AIBot) string {
	idx := findProvider(cfg, bot.ProviderID)
	if idx < 0 {
		return "模型未配置"
	}
	provider := cfg.AIChat.Providers[idx]
	model := bot.ModelID
	if m, ok := findModel(provider, bot.ModelID); ok && strings.TrimSpace(m.Name) != "" {
		model = m.Name
	}
	return provider.Name + " · " + model
}

// botRuntimeBanner 显示机器人最近一次生成失败的原因（红色提示条）。
//
// 生成失败不在群里发消息（会把群刷屏），用户只能在这里看到「为什么它不说话」。
// 保存配置或重新试聊成功后由运行时清掉。
func (f *Feature) botRuntimeBanner(c ui.C) {
	if f.deps.BotError == nil {
		return
	}
	text := strings.TrimSpace(f.deps.BotError(f.botForm.ID))
	if text == "" {
		return
	}
	theme := c.Theme()
	ui.Column(c).FillWidth().PadX(10).PadY(8).Radius(9).Background(theme.Card).
		Border(1, theme.Danger).Children(func() {
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Icon(c, kit.IconInfo).Size(13, 13).Color(theme.Danger)
			ui.Wrap(c, f.deps.I18n.Tf("aichat.bot.lastError", "err", text)).
				FontSize(10).Color(theme.Danger).OverflowWrap(ui.OverflowWrapAnywhere).Grow(1)
		})
	})
}

// botCard 是一张分组卡片（圆角、细边框、卡片底）。
func botCard(c ui.C) ui.Box {
	theme := c.Theme()
	return ui.Column(c).FillWidth().Gap(8).Pad(12).Radius(10).
		Background(theme.Card).Border(1, theme.Border)
}

// botCardTitle 是卡片标题行：图标 + 标题 + 可选副标题。
func botCardTitle(c ui.C, icon gfx.Icon, title, sub string) {
	ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
		ui.Icon(c, icon).Size(13, 13).Color(c.Theme().Primary)
		ui.Text(c, title).FontSize(12).Bold()
		if sub != "" {
			ui.Text(c, sub).FontSize(10).Muted().Ellipsis().Grow(1)
		}
	})
}

// botDetail 是右侧详情：顶栏 + 分组卡片。
func (f *Feature) botDetail(c ui.C) {
	i18n := f.deps.I18n
	if f.botSelID == "" {
		ui.Column(c).Grow(1).FillHeight().Items(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.pickHint")).FontSize(12).Muted()
		})
		return
	}
	cfg := f.deps.Cfg
	theme := c.Theme()
	ui.Column(c).Grow(1).FillHeight().Children(func() {
		// 顶栏：头像 + 名称/状态/副标题 + 本地试聊 / 保存。
		ui.Row(c).FillWidth().Height(52).PadX(kit.PagePad).Gap(10).Items(ui.Center).Children(func() {
			ui.Column(c).Size(36, 36).Items(ui.Center).Justify(ui.Center).Radius(10).
				Background(theme.Secondary).Children(func() {
				ui.Text(c, botAvatar(core.AIBot{Avatar: f.botForm.Avatar})).FontSize(19)
			})
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
					ui.Text(c, f.botForm.Name).FontSize(13).Bold().Ellipsis()
					if f.botForm.Enabled {
						ui.Badge(c, i18n.T("aichat.bot.status.on")).Secondary()
					} else {
						ui.Badge(c, i18n.T("aichat.bot.status.off")).Secondary()
					}
					if idx := findBot(cfg, f.botSelID); idx >= 0 {
						bot := cfg.AIChat.Bots[idx]
						if bot.Enabled && !botUsable(cfg, bot) {
							ui.Badge(c, i18n.T("aichat.bot.unusable")).Secondary()
						}
					}
				})
				sub := f.botForm.ID
				if triggers := f.botFormTriggers(); len(triggers) > 0 {
					sub = strings.Join(triggers, "、") + " · " + f.botForm.ID
				}
				ui.Text(c, sub).FontSize(10).Muted().Ellipsis()
			})
			if ui.Button(c, i18n.T("aichat.bot.test")).Outline().Small().Icon(kit.IconNavAIChat).Clicked() {
				f.openBotTest()
			}
			if ui.Button(c, i18n.T("aichat.bot.save")).Small().Clicked() {
				f.saveBot()
			}
		})
		ui.Divider(c)
		ui.Scroll(c).Grow(1).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(10).Gap(10).Children(func() {
				f.botRuntimeBanner(c)
				f.botBasicCard(c)
				f.botModelCard(c)
				f.botTriggerCard(c)
				f.botPolicyCard(c)
				f.botPromptCard(c)
				f.botMCPCard(c)
				f.botFooterActions(c)
			})
		})
	})
}

// botFormTriggers 把草稿里的触发项翻译成中文摘要。
func (f *Feature) botFormTriggers() []string {
	i18n := f.deps.I18n
	out := make([]string, 0, len(f.botForm.Triggers))
	for _, item := range f.botForm.Triggers {
		switch item {
		case core.BotTriggerMention:
			out = append(out, i18n.T("aichat.bot.trigger.mention"))
		case core.BotTriggerKeyword:
			out = append(out, i18n.T("aichat.bot.trigger.keyword"))
		case core.BotTriggerAll:
			out = append(out, i18n.T("aichat.bot.trigger.all"))
		}
	}
	return out
}

// botBasicCard 是基本信息卡：头像预览 + 名称 + 头像 palette + 启用开关。
func (f *Feature) botBasicCard(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("aichat.bot.card.basic")
	card := botCard(cc)
	card.Children(func() {
		botCardTitle(cc, kit.IconNavAIChat, i18n.T("aichat.bot.basic"), "")
		ui.Row(cc).FillWidth().Gap(12).Items(ui.Start).Children(func() {
			ui.Column(cc).Size(46, 46).Items(ui.Center).Justify(ui.Center).Radius(11).
				Background(theme.Muted).Children(func() {
				ui.Text(cc, botAvatar(core.AIBot{Avatar: f.botForm.Avatar})).FontSize(24)
			})
			ui.Column(cc).Grow(1).Gap(6).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.name")).FontSize(10).Muted()
				ui.TextField(cc, &f.botForm.Name, i18n.T("aichat.bot.name"), i18n.T("aichat.bot.namePlaceholder")).FillWidth()
				f.botAvatarPicker(cc)
			})
			ui.Column(cc).Width(64).Gap(5).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.enabled")).FontSize(10).Muted()
				ui.Switch(cc, &f.botForm.Enabled, "")
			})
		})
	})
}

// botAvatarPicker 是一排可点选的 emoji 头像（选中主色描边 + 「当前 🤖」）。
func (f *Feature) botAvatarPicker(c ui.C) {
	theme := c.Theme()
	ui.Flow(c).FillWidth().Gap(4).LineGap(4).Children(func() {
		current := botAvatar(core.AIBot{Avatar: f.botForm.Avatar})
		for _, emoji := range botAvatars {
			cc := c.Key("aichat.bot.avatar." + emoji)
			selected := current == emoji
			cell := ui.Row(cc).Size(26, 24).Radius(6).Items(ui.Center).Justify(ui.Center).
				Hit(ui.ID(cc), emoji).
				Hover(ui.Look{}.Background(theme.Hover))
			if selected {
				cell = cell.Background(theme.Secondary).Border(1, theme.Primary)
			}
			clicked := cell.Clicked()
			cell.Children(func() {
				ui.Text(cc, emoji).FontSize(13)
			})
			if clicked {
				f.botForm.Avatar = emoji
				f.invalidate()
			}
		}
		ui.Text(c, f.deps.I18n.Tf("aichat.bot.avatarCurrent", "avatar", current)).
			FontSize(9).Muted()
	})
}

// botModelCard 是模型与思考卡：供应商 / 模型两个下拉 + 只读思考配置摘要（不再有温度）。
func (f *Feature) botModelCard(c ui.C) {
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	cc := c.Key("aichat.bot.card.model")
	card := botCard(cc)
	card.Children(func() {
		botCardTitle(cc, kit.IconNavMCP, i18n.T("aichat.bot.modelTitle"), "")
		providers, providerIDs := providerLabels(cfg.AIChat.Providers)
		ui.Row(cc).FillWidth().Gap(10).Items(ui.Start).Children(func() {
			ui.Column(cc).Grow(1).Gap(3).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.provider")).FontSize(10).Muted()
				if picker := ui.Select(cc, &f.botForm.ProviderID, providerIDs, func(v string) string {
					if idx := indexOf(providerIDs, v); idx >= 0 && idx < len(providers) {
						return providers[idx]
					}
					return v
				}); picker.Changed() {
					f.syncBotModel()
				}
			})
			ui.Column(cc).Grow(1).Gap(3).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.model")).FontSize(10).Muted()
				p := f.botProvider()
				labels, modelIDs := modelLabels(p)
				if len(modelIDs) == 0 {
					ui.Text(cc, i18n.T("aichat.chat.noModelShort")).FontSize(10).Muted()
					return
				}
				if _, ok := findModel(p, f.botForm.ModelID); !ok {
					f.botForm.ModelID = modelIDs[0]
				}
				ui.Select(cc, &f.botForm.ModelID, modelIDs, func(v string) string {
					if idx := indexOf(modelIDs, v); idx >= 0 && idx < len(labels) {
						return labels[idx]
					}
					return v
				})
			})
		})
		p := f.botProvider()
		m, ok := findModel(p, f.botForm.ModelID)
		ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			if ok {
				meta := i18n.Tf("aichat.bot.modelMeta", "ctx", contextText(m.ContextMax), "out", contextText(m.OutputMax))
				ui.Text(cc, meta).FontSize(10).Muted()
				if badge := thinkingBadge(m, i18n); badge != "" {
					ui.Badge(cc, badge).Secondary()
				}
			}
			ui.Text(cc, i18n.T("aichat.bot.modelThinkingHint")).FontSize(10).Muted().Ellipsis().Grow(1)
		})
	})
}

// contextText 把 token 上限格式化成 128K / 8K / 空。
func contextText(v int) string {
	if v <= 0 {
		return "—"
	}
	if v >= 1000 {
		return strconv.Itoa(v/1000) + "K"
	}
	return strconv.Itoa(v)
}

// botTriggerCard 是触发方式卡：三张可点选卡片 + 关键词胶囊 + 输入添加。
func (f *Feature) botTriggerCard(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("aichat.bot.card.trigger")
	card := botCard(cc)
	card.Children(func() {
		botCardTitle(cc, kit.IconNavAIChat, i18n.T("aichat.bot.triggersTitle"), i18n.T("aichat.bot.triggersSub"))
		ui.Row(cc).FillWidth().Gap(8).Items(ui.Start).Children(func() {
			items := []struct {
				key     string
				nameKey string
				descKey string
			}{
				{core.BotTriggerMention, "aichat.bot.trigger.mention", "aichat.bot.trigger.mentionDesc"},
				{core.BotTriggerKeyword, "aichat.bot.trigger.keyword", "aichat.bot.trigger.keywordDesc"},
				{core.BotTriggerAll, "aichat.bot.trigger.all", "aichat.bot.trigger.allDesc"},
			}
			for i, item := range items {
				itemCC := cc.KeyInt(3600 + i)
				active := botHasTrigger(f.botForm, item.key)
				opt := ui.Column(itemCC).Grow(1).Gap(3).Pad(8).Radius(8).Background(theme.Background).
					Border(1, theme.Border).
					Hit(ui.ID(itemCC), i18n.T(item.nameKey)).
					Hover(ui.Look{}.Background(theme.Hover))
				if active {
					opt = opt.Border(1, theme.Primary).Background(theme.Secondary)
					if item.key == core.BotTriggerAll {
						opt = opt.Border(1, theme.Warning)
					}
				}
				if opt.Clicked() {
					f.botForm.Triggers = toggleTrigger(f.botForm.Triggers, item.key, !active)
					f.invalidate()
				}
				opt.Children(func() {
					ui.Row(itemCC).Gap(4).Items(ui.Center).Children(func() {
						mark := "○"
						markColor := theme.MutedForeground
						if active {
							mark = "●"
							markColor = theme.Primary
							if item.key == core.BotTriggerAll {
								markColor = theme.Warning
							}
						}
						ui.Text(itemCC, mark).FontSize(9).Color(markColor)
						ui.Text(itemCC, i18n.T(item.nameKey)).FontSize(11).Bold().Ellipsis()
					})
					ui.Wrap(itemCC, i18n.T(item.descKey)).FontSize(9).Muted()
				})
			}
		})

		if botHasTrigger(f.botForm, core.BotTriggerKeyword) {
			ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.keywordLabel")).FontSize(10).Muted()
				ui.Text(cc, i18n.Tf("aichat.bot.keywordCount", "n", strconv.Itoa(len(f.botForm.Keywords)), "max", "20")).
					FontSize(10).Muted()
			})
			if len(f.botForm.Keywords) > 0 {
				ui.Flow(cc).FillWidth().Gap(6).LineGap(6).Children(func() {
					for _, keyword := range f.botForm.Keywords {
						kwCC := cc.Key("aichat.bot.kw." + keyword)
						ui.Row(kwCC).Gap(2).Items(ui.Center).PadX(7).PadY(3).Radius(6).
							Background(theme.Muted).Children(func() {
							ui.Text(kwCC, keyword).FontSize(10)
							label := i18n.T("aichat.bot.removeKeyword")
							if ui.Button(kwCC, "×").Ghost().XSmall().Tooltip(label).Clicked() {
								f.botForm.Keywords = removePick(f.botForm.Keywords, keyword)
								f.invalidate()
							}
						})
					}
				})
			}
			ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.TextField(cc, &f.botForm.KeywordDraft, i18n.T("aichat.bot.keywordLabel"),
					i18n.T("aichat.bot.keywordPlaceholder")).FillWidth().Grow(1)
				if ui.Button(cc, i18n.T("aichat.bot.addKeyword")).Small().Icon(kit.IconActionPlus).Clicked() {
					f.addBotKeyword()
				}
			})
			if len(f.botForm.Keywords) == 0 {
				ui.Text(cc, i18n.T("aichat.bot.keywordEmpty")).FontSize(10).Muted()
			}
		}
		if botHasTrigger(f.botForm, core.BotTriggerAll) {
			ui.Text(cc, i18n.T("aichat.bot.triggerAllHint")).FontSize(10).Color(theme.Warning)
		}
		if len(f.botForm.Triggers) == 0 {
			ui.Text(cc, i18n.T("aichat.bot.triggerNone")).FontSize(10).Color(theme.Danger)
		}
	})
}

// botPolicyCard 是回复节奏卡：上下文 / 冷却 / 每分钟上限三列。
func (f *Feature) botPolicyCard(c ui.C) {
	i18n := f.deps.I18n
	cc := c.Key("aichat.bot.card.policy")
	card := botCard(cc)
	card.Children(func() {
		botCardTitle(cc, kit.IconNavSettings, i18n.T("aichat.bot.policy"), i18n.T("aichat.bot.policySub"))
		ui.Row(cc).FillWidth().Gap(12).Items(ui.Start).Children(func() {
			ui.Column(cc).Grow(1).Gap(3).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.context")).FontSize(10).Muted()
				ui.Select(cc, &f.botForm.ContextTurns, []int{4, 8, 12, 20, 30, 50, 100, 200, 500}, func(v int) string {
					return i18n.Tf("aichat.bot.contextN", "n", strconv.Itoa(v))
				})
				ui.Text(cc, i18n.T("aichat.bot.contextHint")).FontSize(9).Muted()
			})
			ui.Column(cc).Grow(1).Gap(3).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.cooldown")).FontSize(10).Muted()
				ui.Select(cc, &f.botForm.CooldownS, []int{0, 3, 5, 10, 30, 60}, func(v int) string {
					if v == 0 {
						return i18n.T("aichat.bot.noLimit")
					}
					return i18n.Tf("aichat.bot.seconds", "n", strconv.Itoa(v))
				})
				ui.Text(cc, i18n.T("aichat.bot.cooldownHint")).FontSize(9).Muted()
			})
			ui.Column(cc).Grow(1).Gap(3).Children(func() {
				ui.Text(cc, i18n.T("aichat.bot.perMinute")).FontSize(10).Muted()
				ui.Select(cc, &f.botForm.PerMinute, []int{1, 3, 6, 12, 20}, func(v int) string {
					return i18n.Tf("aichat.bot.replies", "n", strconv.Itoa(v))
				})
				ui.Text(cc, i18n.T("aichat.bot.perMinuteHint")).FontSize(9).Muted()
			})
		})
	})
}

// botPromptCard 是人设与提示词卡：性格胶囊 + 示例菜单 + 提示词。
func (f *Feature) botPromptCard(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("aichat.bot.card.prompt")
	card := botCard(cc)
	card.Children(func() {
		ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Icon(cc, kit.IconActionFile).Size(13, 13).Color(theme.Primary)
			ui.Text(cc, i18n.T("aichat.bot.promptCard")).FontSize(12).Bold()
			ui.Spacer(cc).Grow(1)
			sampleBtn := ui.Button(cc, i18n.T("aichat.bot.promptSample")).Small().Outline().Icon(kit.IconChevronDown)
			if sampleBtn.Clicked() {
				f.botSampleOpen = !f.botSampleOpen
				f.invalidate()
			}
			if f.botSampleOpen {
				ui.Menu(cc, sampleBtn, &f.botSampleOpen, func(menu *ui.MenuItems) {
					for _, sample := range aiagent.BotPromptSamples() {
						label := i18n.T("aichat.bot.sample." + sample.ID)
						if label == "aichat.bot.sample."+sample.ID {
							label = sample.Name
						}
						if menu.Item(label).Clicked() {
							f.fillBotPromptSampleByID(sample.ID)
						}
					}
				})
			}
		})
		ui.Text(cc, i18n.T("aichat.bot.persona")).FontSize(10).Muted()
		ui.Flow(cc).FillWidth().Gap(6).LineGap(6).Children(func() {
			type personaItem struct {
				id    string
				label string
			}
			items := []personaItem{{"", i18n.T("aichat.bot.persona.custom")}}
			for _, persona := range aiagent.BotPersonas() {
				label := i18n.T("aichat.bot.persona." + persona.ID)
				if label == "aichat.bot.persona."+persona.ID {
					label = persona.Name
				}
				items = append(items, personaItem{persona.ID, label})
			}
			for i, item := range items {
				chipCC := cc.KeyInt(3700 + i)
				active := f.botForm.Persona == item.id
				chip := ui.Row(chipCC).PadX(10).PadY(4).Radius(12).
					Hit(ui.ID(chipCC), item.label).
					Hover(ui.Look{}.Background(theme.Hover))
				if active {
					chip = chip.Background(theme.Secondary).Border(1, theme.Primary)
				}
				if chip.Clicked() {
					f.botForm.Persona = item.id
					f.invalidate()
				}
				chip.Children(func() {
					ui.Text(chipCC, item.label).FontSize(11)
				})
			}
		})
		ui.Text(cc, i18n.T("aichat.bot.personaHint")).FontSize(9).Muted()
		ui.Text(cc, i18n.T("aichat.bot.prompt")).FontSize(10).Muted()
		ui.TextArea(cc, &f.botForm.SystemPrompt, i18n.T("aichat.bot.prompt"), i18n.T("aichat.bot.promptPlaceholder")).
			FillWidth().Height(100)
		ui.Text(cc, i18n.T("aichat.bot.promptHint")).FontSize(9).Muted()
	})
}

// botMCPCard 是 MCP 工具卡：开关 + 工具摘要 + 风险提示。
func (f *Feature) botMCPCard(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("aichat.bot.card.mcp")
	card := botCard(cc)
	card.Children(func() {
		ui.Row(cc).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Icon(cc, kit.IconNavMCP).Size(13, 13).Color(theme.Primary)
			ui.Text(cc, i18n.T("aichat.bot.mcpCard")).FontSize(12).Bold()
			ui.Spacer(cc).Grow(1)
			if status := f.agentStatus(); status != "" && f.botForm.UseMCP {
				ui.Text(cc, status).FontSize(10).Muted().Ellipsis()
			}
		})
		ui.Switch(cc, &f.botForm.UseMCP, i18n.T("aichat.bot.useMCP"))
		ui.Text(cc, i18n.T("aichat.bot.useMCPHint")).FontSize(9).Muted()
		if f.botForm.UseMCP {
			ui.Wrap(cc, i18n.T("aichat.bot.useMCPRisk")).FontSize(10).Color(theme.Warning)
		}
	})
}

// botFooterActions 是底部：复制 ID（左） + 删除（右）。
func (f *Feature) botFooterActions(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("aichat.bot.copyID")).Ghost().Small().Icon(kit.IconActionCopy).Clicked() {
			if err := clip.SetClipboardText(f.botForm.ID); err == nil {
				f.toaster.Show(i18n.T("aichat.bot.idCopied"), "", ui.ToastSuccess)
			}
		}
		ui.Text(c, i18n.Tf("aichat.bot.idText", "id", f.botForm.ID)).FontSize(9).Muted().Ellipsis().Grow(1)
		if ui.Button(c, i18n.T("aichat.bot.delete")).DestructiveOutline().Small().Icon(kit.IconActionDelete).Clicked() {
			f.botDeleteID = f.botSelID
			f.botDeleteOpen = true
			f.invalidate()
		}
	})
}

// fillBotPromptSample 用默认示例（群聊伙伴）替换提示词正文。
//
// 覆盖而不是追加：示例是「从哪里开始写」的起点，追加会让两份规矩叠在一起。
func (f *Feature) fillBotPromptSample() {
	f.fillBotPromptSampleByID("")
}

// fillBotPromptSampleByID 用指定示例替换提示词正文（未知 id 回落第一套）。
func (f *Feature) fillBotPromptSampleByID(id string) {
	sample := aiagent.BotPromptSampleByID(id)
	f.botForm.SystemPrompt = sample.Prompt
	label := f.deps.I18n.T("aichat.bot.sample." + sample.ID)
	if label == "aichat.bot.sample."+sample.ID {
		label = sample.Name
	}
	f.toaster.Show(f.deps.I18n.Tf("aichat.bot.promptSampleDoneNamed", "name", label), "", ui.ToastSuccess)
	f.invalidate()
}

// botHasTrigger 报告草稿里有没有某触发项。
func botHasTrigger(form botForm, key string) bool {
	for _, item := range form.Triggers {
		if item == key {
			return true
		}
	}
	return false
}

// toggleTrigger 增删一个触发项，保持固定顺序（all→mention→keyword）。
func toggleTrigger(list []string, key string, on bool) []string {
	out := make([]string, 0, len(list)+1)
	for _, item := range list {
		if item != key {
			out = append(out, item)
		}
	}
	if on {
		out = append(out, key)
	}
	// 排序交给配置层同一套规则：这里只做「去重 + 固定顺序」的最小版。
	ordered := make([]string, 0, len(out))
	for _, candidate := range []string{core.BotTriggerAll, core.BotTriggerMention, core.BotTriggerKeyword} {
		for _, item := range out {
			if item == candidate {
				ordered = append(ordered, item)
				break
			}
		}
	}
	return ordered
}

// addBotKeyword 把输入框里的关键词加进草稿。
func (f *Feature) addBotKeyword() {
	keyword := strings.TrimSpace(f.botForm.KeywordDraft)
	f.botForm.KeywordDraft = ""
	if keyword == "" {
		return
	}
	if len([]rune(keyword)) > 32 {
		keyword = string([]rune(keyword)[:32])
	}
	for _, existing := range f.botForm.Keywords {
		if existing == keyword {
			f.invalidate()
			return
		}
	}
	if len(f.botForm.Keywords) >= 20 {
		f.failText(f.deps.I18n.T("aichat.bot.keywordTooMany"))
		return
	}
	f.botForm.Keywords = append(f.botForm.Keywords, keyword)
	f.invalidate()
}

// syncBotForm 从选中的机器人刷新草稿。
func (f *Feature) syncBotForm() {
	cfg := f.deps.Cfg
	idx := findBot(cfg, f.botSelID)
	if cfg == nil || idx < 0 {
		f.botForm = botForm{Triggers: []string{core.BotTriggerMention}, ContextTurns: 12, CooldownS: 5, PerMinute: 6}
		return
	}
	bot := cfg.AIChat.Bots[idx]
	syncForm := botForm{
		ID:           bot.ID,
		Name:         bot.Name,
		Avatar:       botAvatar(bot),
		Enabled:      bot.Enabled,
		ProviderID:   bot.ProviderID,
		ModelID:      bot.ModelID,
		SystemPrompt: bot.SystemPrompt,
		Persona:      bot.Persona,
		Triggers:     append([]string(nil), bot.Triggers...),
		Keywords:     append([]string(nil), bot.Keywords...),
		ContextTurns: bot.ContextTurns,
		CooldownS:    bot.CooldownS,
		PerMinute:    bot.PerMinute,
		UseMCP:       bot.UseMCP,
	}
	// 供应商被删/停用时，草稿仍要显示原值，但下拉框里得有个能落地的选项。
	if findProvider(cfg, syncForm.ProviderID) < 0 {
		if _, ids := providerLabels(cfg.AIChat.Providers); len(ids) > 0 {
			syncForm.ProviderID = ids[0]
		}
	}
	f.botForm = syncForm
	f.syncBotModel()
}

// syncBotModel 保证草稿里的模型属于当前供应商。
func (f *Feature) syncBotModel() {
	p := f.botProvider()
	if _, ok := findModel(p, f.botForm.ModelID); ok {
		return
	}
	if m, ok := firstModel(p); ok {
		f.botForm.ModelID = m.ID
	} else {
		f.botForm.ModelID = ""
	}
}

// botProvider 返回草稿里选中的供应商。
func (f *Feature) botProvider() core.AIProvider {
	cfg := f.deps.Cfg
	if cfg == nil {
		return core.AIProvider{}
	}
	if idx := findProvider(cfg, f.botForm.ProviderID); idx >= 0 {
		return cfg.AIChat.Providers[idx]
	}
	return core.AIProvider{}
}

// botUsable 报告机器人能不能真的说话（供应商与模型都还在、开关打开）。
func botUsable(cfg *core.Config, bot core.AIBot) bool {
	if cfg == nil || !bot.Enabled {
		return false
	}
	idx := findProvider(cfg, bot.ProviderID)
	if idx < 0 || !cfg.AIChat.Providers[idx].Enabled {
		return false
	}
	_, ok := findModel(cfg.AIChat.Providers[idx], bot.ModelID)
	return ok
}

// addBot 追加一个默认机器人并立即选中。
func (f *Feature) addBot() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	bot := core.AIBot{
		ID:            newID("bot"),
		Name:          f.deps.I18n.T("aichat.bot.newName"),
		Avatar:        "🤖",
		Enabled:       true,
		Persona:       aiagent.PersonaGentle,
		SystemPrompt:  aiagent.BotPromptSample(),
		Triggers:      []string{core.BotTriggerMention},
		ContextTurns:  12,
		CooldownS:     5,
		PerMinute:     6,
		ReplyMaxRunes: 400,
		CreatedAt:     time.Now(),
	}
	if _, ids := providerLabels(cfg.AIChat.Providers); len(ids) > 0 {
		bot.ProviderID = ids[0]
		if m, ok := firstModel(cfg.AIChat.Providers[findProvider(cfg, ids[0])]); ok {
			bot.ModelID = m.ID
		}
	}
	cfg.AIChat.Bots = append(cfg.AIChat.Bots, bot)
	f.botSelID = bot.ID
	f.syncBotForm()
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.syncBots()
	f.botList.Select(len(cfg.AIChat.Bots) - 1)
	f.toaster.Show(f.deps.I18n.T("aichat.bot.added"), "", ui.ToastSuccess)
	f.invalidate()
}

// saveBot 校验草稿并落盘。
func (f *Feature) saveBot() {
	cfg := f.deps.Cfg
	idx := findBot(cfg, f.botSelID)
	if cfg == nil || idx < 0 {
		return
	}
	i18n := f.deps.I18n
	name := strings.TrimSpace(f.botForm.Name)
	if name == "" {
		f.failText(i18n.T("aichat.bot.needName"))
		return
	}
	if len(f.botForm.Triggers) == 0 {
		f.failText(i18n.T("aichat.bot.needTrigger"))
		return
	}
	if botHasTrigger(f.botForm, core.BotTriggerKeyword) && len(f.botForm.Keywords) == 0 {
		f.failText(i18n.T("aichat.bot.needKeyword"))
		return
	}
	if _, ok := findModel(f.botProvider(), f.botForm.ModelID); !ok {
		f.failText(i18n.T("aichat.chat.noModel"))
		return
	}

	bot := cfg.AIChat.Bots[idx]
	bot.Name = name
	bot.Avatar = strings.TrimSpace(f.botForm.Avatar)
	bot.Enabled = f.botForm.Enabled
	bot.ProviderID = f.botForm.ProviderID
	bot.ModelID = f.botForm.ModelID
	bot.SystemPrompt = f.botForm.SystemPrompt
	bot.Persona = strings.TrimSpace(f.botForm.Persona)
	// 温度不再从界面写入；旧字段保留原值（不参与请求）。
	bot.Triggers = append([]string(nil), f.botForm.Triggers...)
	bot.Keywords = append([]string(nil), f.botForm.Keywords...)
	bot.ContextTurns = f.botForm.ContextTurns
	bot.CooldownS = f.botForm.CooldownS
	bot.PerMinute = f.botForm.PerMinute
	bot.UseMCP = f.botForm.UseMCP
	bot.UpdatedAt = time.Now()
	cfg.AIChat.Bots[idx] = bot
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.syncBots()
	f.syncBotForm()
	f.toaster.Show(i18n.T("aichat.bot.saved"), "", ui.ToastSuccess)
	f.invalidate()
}

// syncBots 把机器人清单同步给群聊运行时。
//
// 不同步的后果是「改了提示词/换了模型，群里还是按旧配置说话」，而界面上完全看不出。
func (f *Feature) syncBots() {
	if f.deps.BotSync == nil || f.deps.Cfg == nil {
		return
	}
	f.deps.BotSync(append([]core.AIBot(nil), f.deps.Cfg.AIChat.Bots...))
}

// deleteBot 删除机器人。
func (f *Feature) deleteBot(id, name string) {
	cfg := f.deps.Cfg
	idx := findBot(cfg, id)
	if cfg == nil || idx < 0 {
		return
	}
	cfg.AIChat.Bots = append(cfg.AIChat.Bots[:idx], cfg.AIChat.Bots[idx+1:]...)
	if err := f.saveConfig(); err != nil {
		f.fail(err)
		return
	}
	f.syncBots()
	f.botSelID = ""
	f.botForm = botForm{Triggers: []string{core.BotTriggerMention}, ContextTurns: 12, CooldownS: 5, PerMinute: 6}
	if len(cfg.AIChat.Bots) > 0 {
		f.botSelID = cfg.AIChat.Bots[0].ID
		f.syncBotForm()
	}
	f.toaster.Show(f.deps.I18n.Tf("aichat.bot.deleted", "name", name), "", ui.ToastSuccess)
	f.invalidate()
}

// botDialogs 是删除确认与试聊窗口。
func (f *Feature) botDialogs(c ui.C) {
	f.botDeleteDialog(c)
	f.botTestDialog(c)
}

// botDeleteDialog 是删除机器人的二次确认（带头像与后果说明）。
func (f *Feature) botDeleteDialog(c ui.C) {
	if !f.botDeleteOpen {
		return
	}
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	name := f.botDeleteID
	avatar := "🤖"
	if cfg != nil {
		if idx := findBot(cfg, f.botDeleteID); idx >= 0 {
			name = cfg.AIChat.Bots[idx].Name
			avatar = botAvatar(cfg.AIChat.Bots[idx])
		}
	}
	ui.Modal(c, &f.botDeleteOpen, i18n.T("aichat.bot.deleteTitle"), ui.ModalSpec{Width: 460, Height: 200},
		func() {
			ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
				ui.Text(c, avatar).FontSize(22)
				ui.Wrap(c, i18n.Tf("aichat.bot.deleteBody", "name", name)).FontSize(12).Grow(1)
			})
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("common.cancel")).Outline().Clicked() {
					f.botDeleteOpen = false
					f.invalidate()
				}
				if ui.Button(c, i18n.T("aichat.bot.delete")).Destructive().Clicked() {
					f.deleteBot(f.botDeleteID, name)
					f.botDeleteOpen = false
					f.invalidate()
				}
			})
		})
}

// openBotTest 打开试聊窗口。
//
// 试聊只用**当前草稿**（提示词/模型/性格都在草稿里改过但没保存）：
// 「先试再存」才是它的价值，逼用户先保存再试等于要他先污染群里的行为。
func (f *Feature) openBotTest() {
	f.botTestOpen = true
	f.botTestInput = ""
	f.botTestLines = nil
	f.botTestErr = ""
	f.botTestBusy = false
	f.invalidate()
}

// botTestDialog 是试聊窗口：不过群、不落库，直接调模型。
func (f *Feature) botTestDialog(c ui.C) {
	if !f.botTestOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Modal(c, &f.botTestOpen, i18n.Tf("aichat.bot.testTitle", "name", f.botForm.Name),
		ui.ModalSpec{Width: 620, Height: 520},
		func() {
			ui.Text(c, i18n.T("aichat.bot.testHint")).FontSize(10).Muted()
			if len(f.botTestLines) == 0 {
				ui.Column(c).FillWidth().Items(ui.Center).Gap(6).PadY(16).Children(func() {
					ui.Text(c, i18n.T("aichat.bot.testEmpty")).FontSize(11).Muted()
				})
				ui.Flow(c).FillWidth().Gap(6).LineGap(6).Children(func() {
					for i := 1; i <= 3; i++ {
						text := i18n.Tf("aichat.bot.testSuggest"+strconv.Itoa(i), "name", f.botForm.Name)
						if text == "aichat.bot.testSuggest"+strconv.Itoa(i) {
							continue
						}
						sCC := c.KeyInt(9200 + i)
						chip := ui.Row(sCC).PadX(10).PadY(4).Radius(12).Background(theme.Muted).
							Hit(ui.ID(sCC), text).
							Hover(ui.Look{}.Background(theme.Hover))
						if chip.Clicked() {
							f.botTestInput = text
							f.runBotTest()
						}
						chip.Children(func() {
							ui.Text(sCC, text).FontSize(10)
						})
					}
				})
			}
			ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					for index, line := range f.botTestLines {
						cc := c.KeyInt(9100 + index)
						if line.Role == aiagent.RoleUser {
							ui.Row(cc).FillWidth().Children(func() {
								ui.Spacer(cc).Grow(1)
								ui.Column(cc).MaxWidthPercent(80).PadX(9).PadY(6).Radius(9).
									Background(theme.Primary).Children(func() {
									ui.Wrap(cc, line.Text).FontSize(12).Color(theme.PrimaryForeground).
										OverflowWrap(ui.OverflowWrapAnywhere)
								})
							})
							continue
						}
						ui.Row(cc).FillWidth().Children(func() {
							ui.Column(cc).MaxWidthPercent(86).PadX(9).PadY(6).Radius(9).
								Background(theme.Card).Border(1, theme.Border).Children(func() {
								ui.Wrap(cc, line.Text).FontSize(12).OverflowWrap(ui.OverflowWrapAnywhere)
							})
						})
					}
					if f.botTestBusy {
						ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
							ui.Spinner(c)
							ui.Text(c, i18n.T("aichat.bot.testThinking")).FontSize(10).Muted()
						})
					}
					if f.botTestErr != "" {
						ui.Column(c).FillWidth().PadX(9).PadY(6).Radius(8).Background(theme.Card).
							Border(1, theme.Danger).Children(func() {
							ui.Wrap(c, f.botTestErr).FontSize(10).Color(theme.Danger).
								OverflowWrap(ui.OverflowWrapAnywhere)
						})
					}
				})
			})
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.TextField(c, &f.botTestInput, i18n.T("aichat.bot.testPlaceholder"), i18n.T("aichat.bot.testPlaceholder")).
					FillWidth().Grow(1)
				if ui.Button(c, i18n.T("aichat.chat.send")).Icon(kit.IconActionSend).Small().
					Loading(f.botTestBusy).Clicked() {
					f.runBotTest()
				}
			})
		},
		func() {
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("aichat.bot.testHintShort")).FontSize(9).Muted().Grow(1)
				if ui.Button(c, i18n.T("common.close")).Outline().Small().Clicked() {
					if f.botTestCancel != nil {
						f.botTestCancel()
					}
					f.botTestOpen = false
					f.invalidate()
				}
			})
		})
}

// runBotTest 用草稿配置发一次请求（不再传温度，沿用模型思考配置的默认值）。
func (f *Feature) runBotTest() {
	text := strings.TrimSpace(f.botTestInput)
	if text == "" || f.botTestBusy {
		return
	}
	i18n := f.deps.I18n
	p := f.botProvider()
	m, ok := findModel(p, f.botForm.ModelID)
	if !ok {
		f.botTestErr = i18n.T("aichat.chat.noModel")
		f.invalidate()
		return
	}
	key, err := f.loadSecret(p)
	if err != nil {
		f.botTestErr = kit.Humanize(err)
		f.invalidate()
		return
	}
	if strings.TrimSpace(key) == "" && p.KeyRef != "" {
		f.botTestErr = i18n.T("aichat.chat.missingKey")
		f.invalidate()
		return
	}

	f.botTestLines = append(f.botTestLines, botTestLine{Role: aiagent.RoleUser, Text: text})
	f.botTestInput = ""
	history := make([]aiagent.ChatMessage, 0, len(f.botTestLines))
	for _, line := range f.botTestLines {
		history = append(history, aiagent.ChatMessage{Role: line.Role, Content: line.Text})
	}
	f.botTestBusy = true
	f.botTestErr = ""
	f.botTestRun++
	run := f.botTestRun
	ctx, cancel := context.WithCancel(context.Background())
	f.botTestCancel = cancel
	f.invalidate()

	// 与群聊完全同一条拼装路径：名字 + 角色性格 + 提示词 + 长度约束。
	// 试聊要是少了性格，用户就会以为「性格没生效」。
	system := aiagent.BotSystemPrompt(core.AIBot{
		Name:          f.botForm.Name,
		Persona:       f.botForm.Persona,
		SystemPrompt:  f.botForm.SystemPrompt,
		ReplyMaxRunes: f.botReplyMaxRunes(),
	})
	effort, budget, summary := aiagent.DefaultThinkingRequest(m)
	go func() {
		reply, chatErr := aiagent.Chat(ctx, f.client(), aiagent.ChatRequest{
			Provider:         p,
			APIKey:           key,
			Model:            m.ID,
			Messages:         history,
			System:           system,
			Stream:           false,
			ReasoningEffort:  effort,
			ThinkingBudget:   budget,
			ReasoningSummary: summary,
		}, nil)
		f.post(func() {
			if run != f.botTestRun {
				return
			}
			f.botTestBusy = false
			if chatErr != nil {
				f.botTestErr = kit.Humanize(chatErr)
			} else {
				f.botTestLines = append(f.botTestLines, botTestLine{Role: aiagent.RoleAssistant, Text: strings.TrimSpace(reply)})
			}
			f.invalidate()
		})
	}()
}

// botReplyMaxRunes 返回当前机器人配置里的回复字数上限（草稿没有这个字段）。
func (f *Feature) botReplyMaxRunes() int {
	cfg := f.deps.Cfg
	if cfg == nil {
		return 400
	}
	if idx := findBot(cfg, f.botForm.ID); idx >= 0 {
		if limit := cfg.AIChat.Bots[idx].ReplyMaxRunes; limit > 0 {
			return limit
		}
	}
	return 400
}

// agentStatus 是「MCP 工具开关 + 可用工具数」的一行摘要，列表与详情共用。
func (f *Feature) agentStatus() string {
	cfg := f.deps.Cfg
	if cfg == nil {
		return ""
	}
	if cfg.AIChat.MCPDisabled {
		return f.deps.I18n.T("aichat.tool.hintDisabled")
	}
	return f.deps.I18n.Tf("aichat.chat.toolsOn", "n", strconv.Itoa(aiagent.CountTools(cfg.MCP.Servers, f.deps.Catalog)))
}
