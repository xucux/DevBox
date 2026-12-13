package translate

import (
	"fmt"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// namingPage 是变量取名子页：中文描述 → 英文短语 → 五种候选标识符。
//
// 候选完全由本地规则生成（BuildNames），引擎只负责「中文 → 英文短语」这一步；
// 改用途/布尔开关不花请求。
func (f *Feature) namingPage(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Scroll(c).Grow(1).Basis(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().PadX(kit.PagePad).PadTop(10).PadBottom(8).Gap(8).Children(func() {
			// 描述 + 取名
			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("translate.naming.descLabel")).FontSize(11).Muted()
				desc := ui.TextField(c, &f.namingSrc, i18n.T("translate.naming.descLabel"),
					i18n.T("translate.naming.descHint")).Grow(1)
				if desc.Submitted() {
					f.startNaming()
				}
				if ui.Button(c, i18n.T("translate.naming.run")).Loading(f.namingBusy).Clicked() {
					f.startNaming()
				}
			})

			// 用途 + 布尔开关
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("translate.naming.purpose")).FontSize(11).Muted()
				for _, p := range Purposes() {
					f.purposeChip(c, p)
				}
				sw := ui.Switch(c, &f.namingBool, i18n.T("translate.naming.boolean"))
				// Switch 的值在 Clicked/Changed 被读取时才写回：先读一次，
				// 本帧后面的候选才用得上新值（AGENTS 铁律 14）。
				_ = sw.Changed()
			})

			// 英文短语（可手动改：引擎给的词不对时直接修）
			ui.Column(c).FillWidth().Pad(10).Gap(6).Radius(8).Background(theme.Card).Children(func() {
				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, i18n.T("translate.naming.phrase")).FontSize(11).Muted()
					ui.Spacer(c)
					if f.namingMeta != "" {
						ui.Text(c, f.namingMeta).FontSize(10).Muted()
					}
					if ui.Button(c, i18n.T("translate.naming.otherPhrase")).Ghost().Small().Clicked() {
						f.startNaming()
					}
				})
				ui.TextField(c, &f.namingPhrase, i18n.T("translate.naming.phrase"),
					i18n.T("translate.naming.phraseHint")).FillWidth()
				if f.namingErr != "" {
					ui.Text(c, f.namingErr).FontSize(10).Color(theme.Danger)
				}
			})

			// 结果 + 校验
			res := BuildNames(f.namingPhrase, f.namingPurpose, f.namingBool)
			ui.Column(c).FillWidth().Pad(10).Gap(0).Radius(8).Background(theme.Card).Children(func() {
				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, i18n.T("translate.naming.styleCol")).FontSize(10).Muted().Width(118)
					ui.Text(c, i18n.T("translate.naming.valueCol")).FontSize(10).Muted()
					ui.Spacer(c)
					ui.Text(c, i18n.T("translate.naming.actionCol")).FontSize(10).Muted()
				})
				ui.Divider(c)
				if res.Empty() {
					ui.Text(c, f.namingEmptyHint(res)).FontSize(11).Muted().PadY(14)
				} else {
					for _, it := range res.Items {
						f.nameRow(c, it)
					}
				}
				ui.Divider(c)
				f.namingSummaryRow(c, res)
			})

			ui.Text(c, i18n.T("translate.naming.hint")).FontSize(10).Muted()
		})
	})
}

// purposeChip 画一个用途胶囊（自绘：Choice 是下拉，而这里要的是分段）。
func (f *Feature) purposeChip(c ui.C, p Purpose) {
	theme := c.Theme()
	label := f.deps.I18n.T("translate.naming.purpose." + string(p))
	selected := f.namingPurpose == p
	cc := c.Key(string(p))

	row := ui.Row(cc).Height(26).PadX(10).Radius(6).Items(ui.Center).
		Hit(ui.ID(cc), label).
		Hover(ui.Look{}.Background(theme.Hover))
	if selected {
		row = row.Background(theme.Secondary)
	}
	if row.Clicked() {
		f.namingPurpose = p
		f.invalidate()
	}
	row.Children(func() {
		text := ui.Text(cc, label).FontSize(12)
		if selected {
			text.Bold()
		}
	})
}

// nameRow 是一行候选：风格、名字、问题、推荐标记、复制。
func (f *Feature) nameRow(c ui.C, it NamingItem) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key(it.Style)

	ink := theme.Foreground
	switch worstSeverity(it.Issues) {
	case SeverityError:
		ink = theme.Danger
	case SeverityWarn:
		ink = theme.Warning
	}

	ui.Row(cc).FillWidth().PadY(5).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(cc, it.Style).FontSize(11).Muted().Width(118)
		ui.Column(cc).Grow(1).Gap(1).Children(func() {
			ui.Text(cc, it.Value).FontSize(13).Color(ink).Ellipsis()
			if len(it.Issues) > 0 {
				ui.Text(cc, f.issueText(it.Issues[0])).FontSize(10).Color(ink).Ellipsis()
			}
		})
		if it.Recommended {
			ui.Text(cc, i18n.T("translate.naming.recommended")).FontSize(9).Muted()
		}
		if ui.Button(cc, i18n.T("translate.naming.copy")).Ghost().Small().Clicked() {
			f.copyName(it.Value)
		}
	})
}

// namingSummaryRow 是结果卡底部的校验行。
func (f *Feature) namingSummaryRow(c ui.C, res NamingResult) {
	i18n := f.deps.I18n
	theme := c.Theme()
	text, sev := f.namingSummary(res)

	ink := theme.Success
	switch sev {
	case SeverityError:
		ink = theme.Danger
	case SeverityWarn:
		ink = theme.Warning
	}
	if res.Empty() && len(res.Warnings) == 0 {
		ink = theme.MutedForeground
	}

	ui.Row(c).FillWidth().PadY(8).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, text).FontSize(11).Color(ink).Ellipsis().Grow(1)
		if !res.Empty() {
			if ui.Button(c, i18n.T("translate.naming.copyAll")).Ghost().Small().Clicked() {
				f.copyAllNames(res)
			}
		}
	})
}

// namingSummary 决定校验行的文案与级别：错误 > 警告 > 通过。
func (f *Feature) namingSummary(res NamingResult) (string, Severity) {
	i18n := f.deps.I18n
	if res.Empty() {
		for _, w := range res.Warnings {
			if w.Severity == SeverityError {
				return f.issueText(w), SeverityError
			}
		}
		return i18n.T("translate.naming.err.emptyPhrase"), ""
	}

	// 1) 推荐项里的错误
	rec, _ := res.Recommended()
	for _, issue := range rec.Issues {
		if issue.Severity == SeverityError {
			return f.issueText(issue), SeverityError
		}
	}
	// 2) 与具体名字无关的提示（方法建议动词开头）
	for _, w := range res.Warnings {
		return f.issueText(w), SeverityWarn
	}
	// 3) 推荐项里的警告（JDK 同名、超长）
	for _, issue := range rec.Issues {
		return f.issueText(issue), SeverityWarn
	}
	// 4) 通过
	words, chars := phraseStats(res.Phrase)
	return i18n.Tf("translate.naming.ok", "chars", fmt.Sprintf("%d", chars), "words", fmt.Sprintf("%d", words)), ""
}

// namingEmptyHint 是「还没有候选」时的说明。
func (f *Feature) namingEmptyHint(res NamingResult) string {
	i18n := f.deps.I18n
	for _, w := range res.Warnings {
		if w.Key == "translate.naming.err.notEnglish" {
			return f.issueText(w)
		}
	}
	return i18n.T("translate.naming.emptyPhrase")
}

// worstSeverity 返回一组问题的最高级别。
func worstSeverity(issues []NamingIssue) Severity {
	worst := Severity("")
	for _, issue := range issues {
		if issue.Severity == SeverityError {
			return SeverityError
		}
		if issue.Severity == SeverityWarn {
			worst = SeverityWarn
		}
	}
	return worst
}
