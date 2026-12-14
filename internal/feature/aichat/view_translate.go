package aichat

import (
	"context"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// translateView 声明快速翻译子页。
func (f *Feature) translateView(c ui.C) {
	i18n := f.deps.I18n
	targets := append(defaultTargets(), "自定义")

	ui.Row(c).FillWidth().PadX(kit.PagePad).PadTop(kit.PagePad).PadBottom(6).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("aichat.translate.target")).FontSize(12)
		if ui.Choice(c, &f.targetChoice, targets, nil).Changed() {
			f.persistTranslatePrefs()
		}
		if f.targetChoice == "自定义" {
			if ui.TextField(c, &f.customTarget, i18n.T("aichat.translate.custom"), "").Changed() {
				f.persistTranslatePrefs()
			}
		}
		ui.Spacer(c).Grow(1)
		if ui.Button(c, i18n.T("aichat.translate.editPrompt")).Ghost().Small().Clicked() {
			f.promptDraft = strings.TrimSpace(f.prompt())
			if f.promptDraft == "" {
				f.promptDraft = core.DefaultTranslatePrompt
			}
			f.promptOpen = true
		}
	})

	ui.TextArea(c, &f.src, i18n.T("aichat.translate.source"), i18n.T("aichat.translate.sourceHint")).
		FillWidth().Height(150).PadX(kit.PagePad)
	if f.src == "" {
		ui.Text(c, i18n.T("aichat.translate.emptySource")).FontSize(11).Muted().PadX(kit.PagePad).PadTop(4)
	}

	ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("aichat.translate.translate")).Loading(f.translating).Clicked() {
			f.startTranslate()
		}
		if f.translating {
			ui.Spinner(c)
			if ui.Button(c, i18n.T("aichat.translate.stop")).DestructiveOutline().Clicked() {
				f.stopTranslate()
			}
		}
		ui.Spacer(c).Grow(1)
		if f.dst != "" {
			if ui.Button(c, i18n.T("aichat.translate.copy")).Outline().Icon(kit.IconActionCopy).Clicked() {
				f.copyTranslation()
			}
		}
	})

	ui.TextArea(c, &f.dst, i18n.T("aichat.translate.result"), "").
		FillWidth().Height(150).PadX(kit.PagePad).ReadOnly(true)
	if f.dst == "" && !f.translating {
		ui.Text(c, i18n.T("aichat.translate.resultHint")).FontSize(11).Muted().PadX(kit.PagePad).PadTop(4)
	}

	ui.Row(c).FillWidth().PadX(kit.PagePad).PadBottom(kit.PagePad).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.Tf("aichat.translate.promptPreview", "prompt", oneLine(f.prompt()))).
			FontSize(10).Muted().Ellipsis().Grow(1)
	})

	if ui.Shortcut(c, ui.Primary, "enter") && !f.translating {
		f.startTranslate()
	}
}

// prompt 返回当前翻译提示词。
func (f *Feature) prompt() string {
	if f.deps.Cfg == nil {
		return core.DefaultTranslatePrompt
	}
	if strings.TrimSpace(f.deps.Cfg.AIChat.TranslatePrompt) == "" {
		return core.DefaultTranslatePrompt
	}
	return f.deps.Cfg.AIChat.TranslatePrompt
}

// persistTranslatePrefs 记住目标语言。
func (f *Feature) persistTranslatePrefs() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	cfg.AIChat.TranslateTarget = f.effectiveTarget()
	if err := f.saveConfig(); err != nil {
		f.fail(err)
	}
	f.invalidate()
}

// startTranslate 发起一次非流式翻译。
func (f *Feature) startTranslate() {
	text := strings.TrimSpace(f.src)
	if text == "" || f.translating {
		return
	}
	p, m, ok := f.selected()
	if !ok {
		f.failText(f.deps.I18n.T("aichat.translate.noProvider"))
		return
	}
	key, err := f.loadSecret(p)
	if err != nil {
		f.fail(err)
		return
	}
	if strings.TrimSpace(key) == "" && p.KeyRef != "" {
		f.failText(f.deps.I18n.T("aichat.translate.missingKey"))
		return
	}

	prompt := fillPrompt(f.prompt(), f.effectiveTarget(), text)
	f.translating = true
	f.translateRun++
	run := f.translateRun
	ctx, cancel := context.WithCancel(context.Background())
	f.translateCancel = cancel
	f.invalidate()

	req := aiagent.ChatRequest{
		Provider: p,
		APIKey:   key,
		Model:    m.ID,
		Messages: []aiagent.ChatMessage{{Role: roleUser, Content: prompt}},
		Stream:   false,
	}
	go func() {
		result, chatErr := aiagent.Chat(ctx, f.client(), req, nil)
		f.post(func() {
			if run != f.translateRun {
				return
			}
			f.translating = false
			if chatErr != nil {
				if ctx.Err() == context.Canceled {
					f.dst = ""
				} else {
					f.err = kit.Humanize(chatErr)
				}
			} else {
				f.dst = strings.TrimSpace(result)
			}
			f.invalidate()
		})
	}()
	// 非流式请求也要有兜底超时，避免网络挂起时按钮永远转圈。
	time.AfterFunc(90*time.Second, func() {
		f.post(func() {
			if run == f.translateRun && f.translating {
				cancel()
			}
		})
	})
}

// stopTranslate 取消翻译。
func (f *Feature) stopTranslate() {
	if f.translateCancel != nil {
		f.translateCancel()
	}
}

// copyTranslation 把译文放进剪贴板。
func (f *Feature) copyTranslation() {
	if strings.TrimSpace(f.dst) == "" {
		return
	}
	if err := clip.SetClipboardText(f.dst); err != nil {
		f.fail(err)
		return
	}
	f.toaster.Show(f.deps.I18n.T("aichat.translate.copied"), "", ui.ToastSuccess)
	f.invalidate()
}

// oneLine 把多行提示词压成一行用于预览。
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
