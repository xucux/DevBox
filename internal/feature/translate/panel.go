package translate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 面板内输入框的焦点标识。每次唤出加一个序号，强制把焦点抢回输入框。
const focusPanelInput = "panel.input"

// 面板预填的长度上限：再长就该去主页面翻，别把一句话的工具当成文档翻译器。
const panelPrefillMaxRunes = 2000

// PanelDeps 是迷你翻译面板的依赖。
type PanelDeps struct {
	I18n *kit.I18n
	Svc  *Service
	Cfg  *core.Config
	// Opacity 是「纸面」透明度（0.5~1.0）。
	Opacity float32
	// SaveConfig 落盘配置（切引擎/语种时用）。
	SaveConfig func() error
	// OnClose 收起面板（隐藏窗口，不是退出应用）。
	OnClose func()
	// OnOpenMain 把主窗口带出来并切到翻译页。
	OnOpenMain func()
	// OnSaved 在面板写历史/改配置后回调，让主窗口重绘。
	OnSaved func()
	// Invalidate 触发面板自身重绘。
	Invalidate func()
	// Post 把后台结果送回窗口线程。
	Post func(func()) bool
	// ReadClipboard / WriteClipboard 供测试替换；为空时用系统剪贴板。
	ReadClipboard  func() (string, error)
	WriteClipboard func(string) error
}

// Panel 是常驻的快速翻译面板。字段只在窗口线程读写。
type Panel struct {
	deps PanelDeps

	src, dst string
	// resultFor 记录当前译文是哪段原文的产物：原文改过之后再按 Enter 应该重译，
	// 而不是把旧译文复制走。
	resultFor   string
	translating bool
	run         int
	cancel      context.CancelFunc
	errText     string
	meta        string
	progress    string

	// 下拉绑定值与同下标的码表（与主页面同一套规则）。
	engineChoice string
	engineLabels []string
	engineIDs    []string
	dstChoice    string
	dstLabels    []string
	dstCodes     []LangCode

	// focus / focusValue 是一对：每次唤出换一个新值并「要求」聚焦到它，
	// 这样即使上一次焦点在别处（比如点了复制按钮），也能把光标抢回输入框。
	focus      string
	focusValue string
	seq        int

	// 预填状态：用于「同一份剪贴板不重复填」「不把上次译文当原文」。
	autoFilled string
	lastResult string
	userEdited bool

	toaster ui.Toaster
}

// NewPanel 构造面板。
func NewPanel(d PanelDeps) *Panel {
	p := &Panel{deps: d}
	p.bumpFocus()
	p.toaster.Timeout = 3 * time.Second
	return p
}

// ID 返回稳定标识（面板不是导航项，这里只用于日志与测试）。
func (p *Panel) ID() string { return "translate.panel" }

// Prepare 在每次唤出面板前调用：读剪贴板预填、把焦点抢回输入框。
//
// 必须在窗口线程调用（全局快捷键的回调已经 Post 回来）。
func (p *Panel) Prepare() {
	p.bumpFocus()
	p.userEdited = false
	if p.deps.Cfg == nil {
		return
	}
	if !p.deps.Cfg.Translate.Panel.PasteClipboard {
		return
	}
	text, err := p.clipboardText()
	if err != nil {
		return
	}
	state := prefillState{autoFilled: p.autoFilled, lastResult: p.lastResult, userEdited: p.userEdited}
	if !shouldPrefill(state, text) {
		return
	}
	p.src = text
	p.autoFilled = strings.TrimSpace(text)
	p.dst = ""
	p.resultFor = ""
	p.meta = ""
	p.errText = ""
	p.progress = ""
}

// bumpFocus 生成下一个焦点值并要求聚焦输入框。
func (p *Panel) bumpFocus() {
	p.seq++
	p.focusValue = fmt.Sprintf("%s#%d", focusPanelInput, p.seq)
	p.focus = p.focusValue
}

// prefillState 是预填判定的输入。
type prefillState struct {
	autoFilled string
	lastResult string
	userEdited bool
}

// shouldPrefill 判断唤出时要不要用剪贴板内容替换输入框。
//
// 六条「不填」：空内容、太长、与上次自动填的相同、正好是上次译文（防止把译文再翻回去）、
// 用户手动改过、以及只剩不可见字符。任一条命中都不动输入框。
func shouldPrefill(s prefillState, clipText string) bool {
	text := strings.TrimSpace(stripInvisible(clipText))
	if text == "" {
		return false
	}
	if len([]rune(text)) > panelPrefillMaxRunes {
		return false
	}
	if text == strings.TrimSpace(s.autoFilled) || text == strings.TrimSpace(s.lastResult) {
		return false
	}
	if s.userEdited {
		return false
	}
	return true
}

// stripInvisible 去掉零宽字符与 BOM：从网页复制的内容常带这些，看起来是空的。
func stripInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff', '\u2060':
			return -1
		}
		return r
	}, s)
}

// View 声明面板界面。
func (p *Panel) View(c ui.C) {
	if p.deps.Cfg == nil {
		ui.Text(c, p.deps.I18n.T("translate.err.noConfig")).FontSize(11).Muted().Pad(12)
		return
	}
	p.syncChoices()
	theme := c.Theme()

	paper := theme.Card
	paper.Alpha = clampAlpha(p.deps.Opacity)

	// 窗口逐像素透明，根容器必须自带底色（fixdoc/2026-12-06-迷你面板透明度无法到100）。
	ui.Column(c).Fill().Pad(10).Gap(7).Radius(10).Background(paper).Children(func() {
		p.titleRow(c)
		p.inputRow(c)
		p.resultArea(c)
		p.footer(c)
	})
	ui.Toasts(c, &p.toaster)
}

// titleRow 是「可拖动的标题行」：标记 + 标题 + 快捷键提示 + （展开、关闭）两颗图标。
//
// 提示从底部挪到这里：底部那一行省下来给译文区。展开与关闭用图标并排放在右端，
// 不再一个在标题行、一个在底部动作行。
func (p *Panel) titleRow(c ui.C) {
	i18n := p.deps.I18n
	ui.Row(c).FillWidth().Gap(6).Items(ui.Center).MovesWindow().Children(func() {
		ui.Row(c).Size(18, 18).Radius(4).Background(c.Theme().Secondary).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("translate.panel.mark")).FontSize(8).Muted()
		})
		ui.Text(c, i18n.T("translate.title")).FontSize(12).Bold()
		ui.Text(c, i18n.T("translate.panel.hint")).FontSize(9).Muted().Ellipsis().Grow(1)
		switch {
		case p.progress != "":
			ui.Text(c, p.progress).FontSize(9).Muted()
		case p.meta != "":
			ui.Text(c, p.meta).FontSize(9).Muted()
		}
		if p.deps.OnOpenMain != nil {
			if ui.Button(c, i18n.T("translate.panel.expand")).Icon(kit.IconActionExpand).Ghost().Small().IconOnly().
				Tooltip(i18n.T("translate.panel.expand")).Clicked() {
				p.deps.OnOpenMain()
			}
		}
		if ui.Button(c, i18n.T("common.close")).Icon(kit.IconActionClose).Ghost().Small().IconOnly().
			Tooltip(i18n.T("common.close")).Clicked() {
			if p.deps.OnClose != nil {
				p.deps.OnClose()
			}
		}
	})
}

// inputRow 是单行输入：Enter 翻译 / 再按 Enter 复制；右端的图标 = 立刻翻一次。
func (p *Panel) inputRow(c ui.C) {
	i18n := p.deps.I18n
	field := ui.TextField(c, &p.src, i18n.T("translate.label.source"),
		i18n.T("translate.panel.placeholder")).FillWidth()
	// 输入框自带的 Action 在框内右端：比在框外挂一个按钮更贴「在这里翻」的直觉。
	translateClicked := field.Action(kit.IconNavTranslate, i18n.T("translate.btn.translate")).ActionClicked()
	if p.focusValue == "" {
		p.bumpFocus()
	}
	ui.FocusBind(field, &p.focus, p.focusValue)
	if field.Changed() {
		p.userEdited = true
	}
	if field.Submitted() {
		p.onEnter()
	}
	if translateClicked {
		// 图标只负责「翻一次」，不复用 Enter 的第二段（复制并收起）。
		p.translate()
	}
}

// resultArea 是译文区（只读但可选中复制）。
func (p *Panel) resultArea(c ui.C) {
	i18n := p.deps.I18n
	theme := c.Theme()
	ui.Column(c).Grow(1).FillWidth().Children(func() {
		ui.TextArea(c, &p.dst, i18n.T("translate.label.result"),
			i18n.T("translate.panel.resultHint")).
			FillWidth().Grow(1).ReadOnly(true).Background(theme.Muted)
		if p.errText != "" {
			ui.Text(c, p.errText).FontSize(10).Color(theme.Danger).Ellipsis()
		}
	})
}

// footer 是引擎、目标语种与复制（展开在标题行）。
func (p *Panel) footer(c ui.C) {
	i18n := p.deps.I18n
	ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
		if ui.Select(c, &p.engineChoice, p.engineLabels, nil).Width(112).Changed() {
			p.selectEngine(p.engineChoice)
		}
		if ui.Select(c, &p.dstChoice, p.dstLabels, nil).Width(128).Changed() {
			if idx := indexOf(p.dstLabels, p.dstChoice); idx >= 0 {
				p.deps.Cfg.Translate.TargetLang = string(p.dstCodes[idx])
				p.saveConfig()
			}
		}
		ui.Spacer(c)
		if strings.TrimSpace(p.dst) != "" {
			if ui.Button(c, i18n.T("translate.btn.copy")).Outline().Small().Clicked() {
				p.copyResult(false)
			}
		}
	})
}

// syncChoices 对齐引擎与目标语种下拉（与主页面同一套规则）。
func (p *Panel) syncChoices() {
	cfg := p.deps.Cfg
	if cfg == nil {
		return
	}
	i18n := p.deps.I18n

	labels := make([]string, 0, len(cfg.Translate.Engines)+1)
	ids := make([]string, 0, len(cfg.Translate.Engines)+1)
	for _, e := range cfg.Translate.Engines {
		if !e.Enabled {
			continue
		}
		labels = append(labels, EngineLabel(i18n, EngineID(e.ID)))
		ids = append(ids, e.ID)
	}
	if len(labels) == 0 {
		labels = append(labels, i18n.T("translate.engine.notReady"))
		ids = append(ids, "")
	}
	p.engineLabels, p.engineIDs = labels, ids
	cur := NormalizeEngineID(cfg.Translate.Engine)
	if contains(ids, string(cur)) {
		p.engineChoice = EngineLabel(i18n, cur)
	} else {
		p.engineChoice = labels[0]
	}

	// 目标语种：只列当前引擎支持的（面板不给「自动」）。
	dstLabels := make([]string, 0, len(LangCodes()))
	dstCodes := make([]LangCode, 0, len(LangCodes()))
	for _, code := range LangCodes() {
		if code == LangAuto || !LangSupported(cur, code) {
			continue
		}
		dstLabels = append(dstLabels, i18n.T(code.LabelKey()))
		dstCodes = append(dstCodes, code)
	}
	p.dstLabels, p.dstCodes = dstLabels, dstCodes

	dst := ParseLangCode(cfg.Translate.TargetLang)
	if idx := indexOf(dstCodes, dst); idx >= 0 {
		p.dstChoice = dstLabels[idx]
	} else {
		p.dstChoice = dstLabels[0]
	}
}

// selectEngine 切引擎并落盘。
func (p *Panel) selectEngine(choice string) {
	idx := indexOf(p.engineLabels, choice)
	if idx < 0 || idx >= len(p.engineIDs) || p.engineIDs[idx] == "" {
		return
	}
	if p.deps.Cfg == nil {
		return
	}
	id := NormalizeEngineID(p.engineIDs[idx])
	p.deps.Cfg.Translate.Engine = string(id)
	// 新引擎不支持原目标语种时静默回落到它的第一个支持项（面板没有空间解释）。
	p.syncChoices()
	if err := p.saveConfig(); err != nil {
		p.toast(err.Error(), ui.ToastError)
	}
	p.invalidate()
}

// onEnter 是 Enter 的两段式：没译文就翻译；已有译文且原文没改过就复制并收起。
func (p *Panel) onEnter() {
	if p.translating {
		return
	}
	text := strings.TrimSpace(p.src)
	if text == "" {
		p.toast(p.deps.I18n.T("translate.err.empty"), ui.ToastWarning)
		return
	}
	if strings.TrimSpace(p.dst) != "" && p.resultFor == p.src {
		p.copyResult(true)
		return
	}
	p.translate()
}

// translate 发起一次面板翻译。
func (p *Panel) translate() {
	if p.translating || p.deps.Cfg == nil {
		return
	}
	text := strings.TrimSpace(p.src)
	if text == "" {
		return
	}
	id := NormalizeEngineID(p.deps.Cfg.Translate.Engine)
	if _, err := p.deps.Svc.Engine(string(id)); err != nil {
		p.setError(err)
		return
	}
	req := Request{
		Text:   text,
		Source: ParseLangCode(p.deps.Cfg.Translate.SourceLang),
		Target: ParseLangCode(p.deps.Cfg.Translate.TargetLang),
	}
	// 目标语种必须在引擎支持范围内；配置被手改成不支持的码值时回落英语。
	if !LangSupported(id, req.Target) || req.Target == LangAuto {
		req.Target = LangEN
	}

	p.translating = true
	p.run++
	run := p.run
	p.errText, p.meta = "", ""
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.invalidate()

	go func() {
		res, err := p.deps.Svc.Translate(ctx, string(id), req, func(pr Progress) {
			p.post(func() {
				if run != p.run {
					return
				}
				p.progress = p.deps.I18n.Tf("translate.progress.chunk",
					"index", fmt.Sprintf("%d", pr.Index), "total", fmt.Sprintf("%d", pr.Total))
				p.invalidate()
			})
		})
		p.post(func() {
			if run != p.run {
				return
			}
			p.translating = false
			p.progress = ""
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					p.setError(err)
				}
				p.invalidate()
				return
			}
			p.dst = res.Text
			p.resultFor = p.src
			p.meta = fmt.Sprintf("%dms", res.Elapsed.Milliseconds())
			p.recordHistory(id, req, res)
			if p.deps.OnSaved != nil {
				p.deps.OnSaved()
			}
			p.invalidate()
		})
	}()
}

// copyResult 复制译文；close 为真时顺手收起面板。
func (p *Panel) copyResult(closePanel bool) {
	text := strings.TrimSpace(p.dst)
	if text == "" {
		p.toast(p.deps.I18n.T("translate.toast.nothingToCopy"), ui.ToastWarning)
		return
	}
	if err := p.setClipboard(p.dst); err != nil {
		p.toast(err.Error(), ui.ToastError)
		return
	}
	// 记住这份译文：下次唤出时剪贴板多是它，预填规则据此跳过，避免把译文再翻回去。
	p.lastResult = strings.TrimSpace(p.dst)
	p.toast(p.deps.I18n.T("translate.toast.copied"), ui.ToastSuccess)
	if closePanel && p.deps.OnClose != nil {
		p.deps.OnClose()
	}
}

// clipboardText 读剪贴板（测试可替换）。
func (p *Panel) clipboardText() (string, error) {
	if p.deps.ReadClipboard != nil {
		return p.deps.ReadClipboard()
	}
	return clip.ClipboardText()
}

// setClipboard 写剪贴板（测试可替换）。
func (p *Panel) setClipboard(text string) error {
	if p.deps.WriteClipboard != nil {
		return p.deps.WriteClipboard(text)
	}
	return clip.SetClipboardText(text)
}

// setError 记录错误。
func (p *Panel) setError(err error) {
	p.errText = ErrorText(p.deps.I18n, err)
	p.invalidate()
}

// recordHistory 把面板翻译写进同一份历史。
func (p *Panel) recordHistory(id EngineID, req Request, res Result) {
	if p.deps.Svc.History() == nil {
		return
	}
	entry := Entry{
		At:     time.Now(),
		Engine: string(id),
		Source: string(req.Source),
		Target: string(req.Target),
		Text:   req.Text,
		Out:    res.Text,
		MS:     res.Elapsed.Milliseconds(),
	}
	max := 200
	if p.deps.Cfg != nil {
		max = p.deps.Cfg.Translate.HistoryMax
	}
	_ = p.deps.Svc.History().Add(entry, max)
}

// saveConfig 落盘配置。
func (p *Panel) saveConfig() error {
	if p.deps.Cfg != nil {
		p.deps.Cfg.Translate = p.deps.Cfg.Translate.WithDefaults()
	}
	if p.deps.SaveConfig == nil {
		return nil
	}
	return p.deps.SaveConfig()
}

func (p *Panel) toast(text string, kind ui.ToastKind) {
	p.toaster.Show(text, "", kind)
	p.invalidate()
}

func (p *Panel) invalidate() {
	if p.deps.Invalidate != nil {
		p.deps.Invalidate()
	}
}

func (p *Panel) post(fn func()) {
	if p.deps.Post != nil {
		p.deps.Post(fn)
		return
	}
	fn()
}

// clampAlpha 把透明度夹到 0.5~1.0（窗口是逐像素透明的，太低会看不清字）。
func clampAlpha(v float32) float32 {
	if v < 0.5 {
		return 0.5
	}
	if v > 1 {
		return 1
	}
	return v
}
