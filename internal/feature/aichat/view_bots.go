package aichat

import (
	"context"
	"strconv"
	"strings"
	"time"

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
	Temperature  string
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
		ui.Column(c).Width(280).FillHeight().Children(func() {
			ui.Row(c).FillWidth().PadX(10).PadY(8).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("aichat.bot.list")).FontSize(12).Bold()
				if n := len(bots); n > 0 {
					ui.Text(c, strconv.Itoa(n)).FontSize(10).Muted()
				}
				ui.Spacer(c).Grow(1)
				if ui.Button(c, i18n.T("aichat.bot.add")).Small().Clicked() {
					f.addBot()
				}
			})
			ui.Divider(c)
			if len(bots) == 0 {
				// 与 MCP/供应商列表同一套空态写法：Wrap 折行，避免长句撑出左栏。
				ui.Column(c).Grow(1).FillWidth().Pad(16).Children(func() {
					ui.Wrap(c, i18n.T("aichat.bot.empty")).FontSize(12).Muted().TextCenter()
				})
				return
			}
			ui.List(c, &f.botList, len(bots), func(row ui.ListRow) {
				f.botRow(row)
			}).Grow(1).FillWidth()
			if idx := f.botList.Selected(); idx >= 0 && idx < len(bots) && bots[idx].ID != f.botSelID {
				f.botSelID = bots[idx].ID
				f.syncBotForm()
				f.invalidate()
			}
		})
		ui.Divider(c)
		f.botDetail(c)
	})
	f.botDialogs(c)
}

// botRow 是左列表的一行：头像 + 名字 + 模型/触发摘要 + 状态。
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
		ui.Text(row.C, botAvatar(bot)).FontSize(16)
		ui.Column(row.C).Grow(1).Gap(2).Children(func() {
			ui.Text(row.C, bot.Name).FontSize(12).Bold().Ellipsis()
			meta := i18n.T("aichat.bot.status.off")
			if bot.Enabled {
				meta = botModelLabel(cfg, bot)
				if triggers := botTriggerSummary(bot); len(triggers) > 0 {
					meta += " · " + strings.Join(triggers, "、")
				}
			}
			ui.Text(row.C, meta).FontSize(10).Muted().Ellipsis()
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

// botRuntimeError 显示机器人最近一次生成失败的原因。
//
// 生成失败不在群里发消息（会把群刷屏），用户只能在这里看到「为什么它不说话」。
// 保存配置或重新试聊成功后由运行时清掉。
func (f *Feature) botRuntimeError(c ui.C) {
	if f.deps.BotError == nil {
		return
	}
	text := strings.TrimSpace(f.deps.BotError(f.botForm.ID))
	if text == "" {
		return
	}
	ui.Text(c, f.deps.I18n.Tf("aichat.bot.lastError", "err", text)).
		FontSize(10).Color(c.Theme().Danger).OverflowWrap(ui.OverflowWrapAnywhere)
}

// botDetail 是右侧详情。
func (f *Feature) botDetail(c ui.C) {
	i18n := f.deps.I18n
	if f.botSelID == "" {
		ui.Column(c).Grow(1).FillHeight().Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.pickHint")).FontSize(12).Muted()
		})
		return
	}
	cfg := f.deps.Cfg
	ui.Column(c).Grow(1).FillHeight().Children(func() {
		ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.detail")).FontSize(12).Bold()
			if idx := findBot(cfg, f.botSelID); idx >= 0 && !botUsable(cfg, cfg.AIChat.Bots[idx]) {
				ui.Badge(c, i18n.T("aichat.bot.unusable")).Secondary()
			}
			ui.Spacer(c).Grow(1)
			if ui.Button(c, i18n.T("aichat.bot.test")).Outline().Small().Clicked() {
				f.openBotTest()
			}
			if ui.Button(c, i18n.T("aichat.bot.save")).Small().Clicked() {
				f.saveBot()
			}
		})
		ui.Divider(c)
		ui.Scroll(c).Grow(1).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadX(kit.PagePad).PadY(10).Gap(8).Children(func() {
				f.botBasicFields(c, cfg)
				f.botRuntimeError(c)
				f.botTriggerFields(c)
				f.botPolicyFields(c)
				f.botPromptField(c)
				f.botMCPFields(c)
				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					if ui.Button(c, i18n.T("aichat.bot.copyID")).Ghost().Small().Clicked() {
						if err := clip.SetClipboardText(f.botForm.ID); err == nil {
							f.toaster.Show(i18n.T("aichat.bot.idCopied"), "", ui.ToastSuccess)
						}
					}
					ui.Spacer(c).Grow(1)
					if ui.Button(c, i18n.T("aichat.bot.delete")).DestructiveOutline().Small().Clicked() {
						f.botDeleteID = f.botSelID
						f.botDeleteOpen = true
						f.invalidate()
					}
				})
			})
		})
	})
}

// botBasicFields 是名称/头像/模型/温度。
func (f *Feature) botBasicFields(c ui.C, cfg *core.Config) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(10).Items(ui.End).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.name")).FontSize(11).Muted()
			ui.TextField(c, &f.botForm.Name, "", i18n.T("aichat.bot.namePlaceholder"))
		})
		ui.Column(c).Width(320).Gap(2).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.avatar")).FontSize(11).Muted()
			f.botAvatarPicker(c)
		})
		ui.Column(c).Width(120).Gap(2).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.enabled")).FontSize(11).Muted()
			ui.Switch(c, &f.botForm.Enabled, "")
		})
	})

	providers, providerIDs := providerLabels(cfg.AIChat.Providers)
	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.provider")).FontSize(11).Muted()
			if picker := ui.Select(c, &f.botForm.ProviderID, providerIDs, func(v string) string {
				if idx := indexOf(providerIDs, v); idx >= 0 && idx < len(providers) {
					return providers[idx]
				}
				return v
			}); picker.Changed() {
				f.syncBotModel()
			}
		})
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.model")).FontSize(11).Muted()
			p := f.botProvider()
			labels, modelIDs := modelLabels(p)
			if len(modelIDs) == 0 {
				ui.Text(c, i18n.T("aichat.chat.noModelShort")).FontSize(10).Muted()
				return
			}
			if _, ok := findModel(p, f.botForm.ModelID); !ok {
				f.botForm.ModelID = modelIDs[0]
			}
			ui.Select(c, &f.botForm.ModelID, modelIDs, func(v string) string {
				if idx := indexOf(modelIDs, v); idx >= 0 && idx < len(labels) {
					return labels[idx]
				}
				return v
			})
		})
		ui.Column(c).Width(96).Gap(2).Children(func() {
			ui.Text(c, i18n.T("aichat.bot.temperature")).FontSize(11).Muted()
			ui.TextField(c, &f.botForm.Temperature, "", "0.7")
		})
	})
}

// botAvatarPicker 是一排 emoji 头像按钮。
//
// 不用下拉框：emoji 塞进 Select 的选中值里，有的平台会画成一个色块（字体回退不可控），
// 一排按钮既看得出全部候选，也不需要额外解释当前选的是哪个。
func (f *Feature) botAvatarPicker(c ui.C) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Gap(4).Items(ui.Center).Children(func() {
		for _, emoji := range botAvatars {
			cc := c.Key("aichat.bot.avatar." + emoji)
			selected := f.botForm.Avatar == emoji
			cell := ui.Row(cc).Size(30, 26).Radius(6).Items(ui.Center).Justify(ui.Center).
				Hit(ui.ID(cc), emoji).Hover(ui.Look{}.Background(theme.Hover))
			if selected {
				cell = cell.Background(theme.Secondary)
			}
			clicked := cell.Clicked()
			cell.Children(func() {
				ui.Text(cc, emoji).FontSize(14)
			})
			if clicked {
				f.botForm.Avatar = emoji
				f.invalidate()
			}
		}
		// 选中态的背景色在深色主题下很淡，再给一句文字确认，避免「到底选了哪个」。
		ui.Text(c, f.deps.I18n.Tf("aichat.bot.avatarCurrent", "avatar", botAvatar(core.AIBot{Avatar: f.botForm.Avatar}))).
			FontSize(10).Muted()
	})
}

// botTriggerFields 是「什么时候回复」的多选组。
func (f *Feature) botTriggerFields(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("aichat.bot.triggers")).FontSize(11).Muted()
	ui.Row(c).FillWidth().Gap(14).Items(ui.Center).Children(func() {
		for _, item := range []struct {
			key   string
			label string
		}{
			{core.BotTriggerMention, i18n.T("aichat.bot.trigger.mention")},
			{core.BotTriggerKeyword, i18n.T("aichat.bot.trigger.keyword")},
			{core.BotTriggerAll, i18n.T("aichat.bot.trigger.all")},
		} {
			key := item.key
			cc := c.Key("aichat.bot.trigger." + key)
			checked := botHasTrigger(f.botForm, key)
			if ui.Checkbox(cc, &checked, item.label).Clicked() {
				f.botForm.Triggers = toggleTrigger(f.botForm.Triggers, key, checked)
				f.invalidate()
			}
		}
	})

	if botHasTrigger(f.botForm, core.BotTriggerKeyword) {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(c, &f.botForm.KeywordDraft, "", i18n.T("aichat.bot.keywordPlaceholder")).FillWidth()
			if ui.Button(c, i18n.T("aichat.bot.addKeyword")).Small().Clicked() {
				f.addBotKeyword()
			}
		})
		if len(f.botForm.Keywords) == 0 {
			ui.Text(c, i18n.T("aichat.bot.keywordEmpty")).FontSize(10).Muted()
		} else {
			theme := c.Theme()
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				for _, keyword := range f.botForm.Keywords {
					cc := c.Key("aichat.bot.kw." + keyword)
					ui.Row(cc).Gap(4).Items(ui.Center).PadX(6).PadY(2).Radius(4).
						Background(theme.Secondary).Children(func() {
						ui.Text(cc, keyword).FontSize(10)
						if ui.Button(cc, "×").Ghost().XSmall().Tooltip(i18n.T("aichat.bot.removeKeyword")).Clicked() {
							f.botForm.Keywords = removePick(f.botForm.Keywords, keyword)
							f.invalidate()
						}
					})
				}
			})
		}
	}
	if botHasTrigger(f.botForm, core.BotTriggerAll) {
		ui.Text(c, i18n.T("aichat.bot.triggerAllHint")).FontSize(10).Muted()
	}
	if len(f.botForm.Triggers) == 0 {
		ui.Text(c, i18n.T("aichat.bot.triggerNone")).FontSize(10).Color(c.Theme().Danger)
	}
}

// botPolicyFields 是上下文/冷却/每分钟上限。
func (f *Feature) botPolicyFields(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("aichat.bot.context")).FontSize(11).Muted()
		// 上限 500：群聊回放动辄几百条，条数上限只是「往前看多远」，
		// 真正的上下文体积仍由 aiagent 的总字数预算兜底（见 lanchat 的 trimContextRunes）。
		ui.Select(c, &f.botForm.ContextTurns, []int{4, 8, 12, 20, 30, 50, 100, 200, 500}, func(v int) string {
			return i18n.Tf("aichat.bot.contextN", "n", strconv.Itoa(v))
		})
		ui.Text(c, i18n.T("aichat.bot.cooldown")).FontSize(11).Muted()
		ui.Select(c, &f.botForm.CooldownS, []int{0, 3, 5, 10, 30, 60}, func(v int) string {
			if v == 0 {
				return i18n.T("aichat.bot.noLimit")
			}
			return i18n.Tf("aichat.bot.seconds", "n", strconv.Itoa(v))
		})
		ui.Text(c, i18n.T("aichat.bot.perMinute")).FontSize(11).Muted()
		ui.Select(c, &f.botForm.PerMinute, []int{1, 3, 6, 12, 20}, func(v int) string {
			return i18n.Tf("aichat.bot.replies", "n", strconv.Itoa(v))
		})
	})
}

// personaSelect 是角色性格下拉框：空值 = 自定义（不注入人设）。
func (f *Feature) personaSelect(c ui.C) {
	i18n := f.deps.I18n
	ids := make([]string, 0, len(aiagent.BotPersonas())+1)
	labels := map[string]string{"": i18n.T("aichat.bot.persona.custom")}
	ids = append(ids, "")
	for _, persona := range aiagent.BotPersonas() {
		ids = append(ids, persona.ID)
		// 预设名走 i18n（英文界面也能看懂）；缺词条时回落预置里写死的中文名。
		label := i18n.T("aichat.bot.persona." + persona.ID)
		if label == "aichat.bot.persona."+persona.ID {
			label = persona.Name
		}
		labels[persona.ID] = label
	}
	ui.Select(c, &f.botForm.Persona, ids, func(v string) string { return labels[v] }).Width(160)
}

// botPromptField 是角色性格 + 系统提示词。
func (f *Feature) botPromptField(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("aichat.bot.persona")).FontSize(11).Muted()
		f.personaSelect(c)
		ui.Text(c, i18n.T("aichat.bot.personaHint")).FontSize(10).Muted().Grow(1).Ellipsis()
		if ui.Button(c, i18n.T("aichat.bot.promptSample")).Small().Outline().
			Tooltip(i18n.T("aichat.bot.promptSampleHint")).Clicked() {
			f.fillBotPromptSample()
		}
	})
	ui.Text(c, i18n.T("aichat.bot.prompt")).FontSize(11).Muted()
	ui.TextArea(c, &f.botForm.SystemPrompt, "", i18n.T("aichat.bot.promptPlaceholder")).
		FillWidth().Height(110)
	ui.Text(c, i18n.T("aichat.bot.promptHint")).FontSize(10).Muted()
}

// fillBotPromptSample 用一份拟人化的群聊示例替换提示词正文。
//
// 覆盖而不是追加：示例是「从哪里开始写」的起点，追加会让两份规矩叠在一起。
func (f *Feature) fillBotPromptSample() {
	f.botForm.SystemPrompt = aiagent.BotPromptSample()
	f.toaster.Show(f.deps.I18n.T("aichat.bot.promptSampleDone"), "", ui.ToastSuccess)
	f.invalidate()
}

// botMCPFields 是工具开关与警示。
func (f *Feature) botMCPFields(c ui.C) {
	i18n := f.deps.I18n
	ui.Switch(c, &f.botForm.UseMCP, i18n.T("aichat.bot.useMCP"))
	ui.Text(c, i18n.T("aichat.bot.useMCPHint")).FontSize(10).Muted()
	if f.botForm.UseMCP {
		ui.Text(c, i18n.T("aichat.bot.useMCPRisk")).FontSize(10).Color(c.Theme().Warning)
		if status := f.agentStatus(); status != "" {
			ui.Text(c, status).FontSize(10).Muted()
		}
	}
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
		Temperature:  formatFloat(bot.Temperature),
		Triggers:     append([]string(nil), bot.Triggers...),
		Keywords:     append([]string(nil), bot.Keywords...),
		ContextTurns: bot.ContextTurns,
		CooldownS:    bot.CooldownS,
		PerMinute:    bot.PerMinute,
		UseMCP:       bot.UseMCP,
	}
	// 供应商被删/停用时，草稿仍要显示原值，但下拉框里得有个能落地的选项。
	if findProvider(cfg, syncForm.ProviderID) < 0 {
		if labels, ids := providerLabels(cfg.AIChat.Providers); len(ids) > 0 {
			syncForm.ProviderID = ids[0]
			_ = labels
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
		Temperature:   0.7,
		CreatedAt:     time.Now(),
	}
	if labels, ids := providerLabels(cfg.AIChat.Providers); len(ids) > 0 {
		_ = labels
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
	temp, err := strconv.ParseFloat(strings.TrimSpace(f.botForm.Temperature), 64)
	if err != nil || temp < 0 || temp > 2 {
		f.failText(i18n.T("aichat.chat.badTemperature"))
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
	bot.Temperature = temp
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

// botDeleteDialog 是删除机器人的二次确认。
func (f *Feature) botDeleteDialog(c ui.C) {
	if !f.botDeleteOpen {
		return
	}
	i18n := f.deps.I18n
	cfg := f.deps.Cfg
	name := f.botDeleteID
	if cfg != nil {
		if idx := findBot(cfg, f.botDeleteID); idx >= 0 {
			name = cfg.AIChat.Bots[idx].Name
		}
	}
	ui.Modal(c, &f.botDeleteOpen, i18n.T("aichat.bot.deleteTitle"), ui.ModalSpec{Width: 460, Height: 200},
		func() {
			ui.Text(c, i18n.Tf("aichat.bot.deleteBody", "name", name)).FontSize(12)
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
// 试聊只用**当前草稿**（提示词/模型/温度都在草稿里改过但没保存）：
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
	ui.Modal(c, &f.botTestOpen, i18n.Tf("aichat.bot.testTitle", "name", f.botForm.Name),
		ui.ModalSpec{Width: 620, Height: 520},
		func() {
			ui.Text(c, i18n.T("aichat.bot.testHint")).FontSize(10).Muted()
			if len(f.botTestLines) == 0 {
				ui.Text(c, i18n.T("aichat.bot.testEmpty")).FontSize(11).Muted()
			}
			ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for index, line := range f.botTestLines {
						cc := c.KeyInt(9100 + index)
						role := i18n.T("aichat.chat.role.assistant")
						if line.Role == aiagent.RoleUser {
							role = i18n.T("aichat.chat.role.user")
						}
						ui.Column(cc).FillWidth().Gap(2).Pad(8).Radius(6).
							Background(c.Theme().Card).Children(func() {
							ui.Text(cc, role).FontSize(9).Muted()
							ui.Text(cc, line.Text).FontSize(12)
						})
					}
					if f.botTestBusy {
						ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
							ui.Spinner(c)
							ui.Text(c, i18n.T("aichat.bot.testThinking")).FontSize(10).Muted()
						})
					}
					if f.botTestErr != "" {
						ui.Text(c, f.botTestErr).FontSize(10).Color(c.Theme().Danger)
					}
				})
			})
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.TextField(c, &f.botTestInput, "", i18n.T("aichat.bot.testPlaceholder")).FillWidth()
				if ui.Button(c, i18n.T("aichat.chat.send")).Small().
					Loading(f.botTestBusy).Clicked() {
					f.runBotTest()
				}
			})
		},
		func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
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

// runBotTest 用草稿配置发一次请求。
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
	temp, err := strconv.ParseFloat(strings.TrimSpace(f.botForm.Temperature), 64)
	if err != nil || temp < 0 || temp > 2 {
		f.botTestErr = i18n.T("aichat.chat.badTemperature")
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
	go func() {
		reply, chatErr := aiagent.Chat(ctx, f.client(), aiagent.ChatRequest{
			Provider:    p,
			APIKey:      key,
			Model:       m.ID,
			Messages:    history,
			System:      system,
			Temperature: temp,
			Stream:      false,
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
