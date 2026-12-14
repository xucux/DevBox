// Package translate 是「翻译」功能：云翻译引擎、文本翻译页与快捷迷你面板。
//
// 引擎协议在 engine_*.go，页面状态与动作在本文件，界面只在 view*.go 里声明。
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

// 页面的两个子页（分段控件的值）。
const (
	pageText   = "text"
	pageNaming = "naming"
)

// Deps 是翻译页的依赖，由 app.Boot 注入。
type Deps struct {
	I18n       *kit.I18n
	Cfg        *core.Config
	SaveConfig func() error
	// Invalidate 请求重绘；测试里为 nil。
	Invalidate func()
	// Post 把回调送回窗口线程（后台翻译结果）。为 nil 时直接执行。
	Post func(func()) bool
	// DataDir 是历史与后续缓存的目录；为空则不落历史。
	DataDir string
	// Secrets 供测试替换密钥链；为空用系统密钥链。
	Secrets SecretStore
	// Log 可为 nil。
	Log *core.Logger
	// ReadClipboard / WriteClipboard 供测试替换；为空时用系统剪贴板。
	ReadClipboard  func() (string, error)
	WriteClipboard func(string) error
}

// Feature 是翻译页。字段只在窗口线程读写。
type Feature struct {
	deps Deps
	svc  *Service

	// page 是当前子页：pageText / pageNaming。
	page string

	src, dst string

	srcLang, dstLang LangCode
	translating      bool
	run              int
	cancel           context.CancelFunc
	// errText 是给人看的一句话；errDetail 是厂商原始码与响应片段（「复制详情」）。
	errText          string
	errDetail        string
	errNotConfigured bool
	// meta 是结果卡片右上角的元信息（引擎 · 耗时 · 字符数）。
	meta     string
	detected LangCode // 源语种自动识别的结果；LangAuto 表示引擎没回报
	// progress 是分片进度（"第 2/5 片"）；空串表示没有分片或已结束。
	progress string

	// 下拉框绑定的值（标签文本）；engineIDs 与 engineLabels 同下标。
	engineChoice string
	engineLabels []string
	engineIDs    []string
	srcChoice    string
	srcLabels    []string
	srcCodes     []LangCode
	dstChoice    string
	dstLabels    []string
	dstCodes     []LangCode

	clearOpen   bool
	historyOpen bool

	// 变量取名子页。
	namingSrc     string
	namingPhrase  string
	namingMeta    string
	namingErr     string
	namingBusy    bool
	namingRun     int
	namingCancel  context.CancelFunc
	namingPurpose Purpose
	namingBool    bool

	// 引擎列表弹窗（三个服务商都能从这里配）。
	engineOpen bool
	// 凭证弹窗。
	credOpen     bool
	credEngine   EngineID
	credForm     credentialForm
	credBusy     bool
	credErr      string
	credInfo     string
	// credVisible 控制密钥字段是否显示明文；打开弹窗/保存后复位为 false。
	credVisible  bool
	regionChoice string

	toaster ui.Toaster
}

// New 构造翻译页。
func New(d Deps) *Feature {
	f := &Feature{deps: d, page: pageText, detected: LangAuto, namingPurpose: PurposeField}
	f.toaster.Timeout = 4 * time.Second

	if d.Cfg != nil {
		d.Cfg.Translate = d.Cfg.Translate.WithDefaults()
		f.srcLang = ParseLangCode(d.Cfg.Translate.SourceLang)
		f.dstLang = ParseLangCode(d.Cfg.Translate.TargetLang)
		if f.dstLang == LangAuto {
			f.dstLang = LangZH
		}
	} else {
		f.srcLang, f.dstLang = LangAuto, LangZH
	}

	// 历史落盘失败不阻断页面：页面历史为空，日志里留原因。
	histPath := ""
	if strings.TrimSpace(d.DataDir) != "" {
		histPath = d.DataDir + "/history.json"
	}
	hist, histErr := OpenHistory(histPath)
	if histErr != nil && d.Log != nil {
		d.Log.Warn("翻译历史读取异常，已回落空历史", "err", histErr)
	}
	f.svc = NewService(d.Cfg, d.SaveConfig, d.I18n, d.Secrets, hist)
	return f
}

// Service 返回共享服务：迷你面板与主页面共用同一份配置、引擎与历史。
func (f *Feature) Service() *Service { return f.svc }

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "translate" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.translate") }

// TopBar 隐藏外壳顶栏：翻译页自带标题与引擎状态。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

// OnShow 切成当前页时对齐语种与引擎列表。
func (f *Feature) OnShow() { f.invalidate() }

// OnHide 页面切走时不断任何东西：翻译没有后台轮询。
func (f *Feature) OnHide() {}

// engineID 返回当前选中的引擎（以配置为准）。
func (f *Feature) engineID() EngineID {
	if f.deps.Cfg == nil {
		return EngineAliyun
	}
	return NormalizeEngineID(f.deps.Cfg.Translate.Engine)
}

// engineConfigured 报告某个引擎是否已保存过可用凭证（配置里的 enabled）。
func (f *Feature) engineConfigured(id EngineID) bool {
	if f.deps.Cfg == nil {
		return false
	}
	entry, ok := f.deps.Cfg.Translate.TranslateEngineByID(string(id))
	return ok && entry.Enabled
}

// syncChoices 按当前配置重建三个下拉框的选项，并对齐绑定值。
//
// 每帧调用：只有 3 个引擎与 21 个语种，比缓存失效逻辑更不容易出错
// （框架里 TextField/Select 绑定的是字符串，选项变了必须当帧跟着变）。
func (f *Feature) syncChoices() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	i18n := f.deps.I18n

	// 引擎：只列已启用的；一个都没有时给一个不可选的占位项，最后一项永远是「配置引擎…」。
	labels := make([]string, 0, len(cfg.Translate.Engines)+2)
	ids := make([]string, 0, len(cfg.Translate.Engines)+2)
	for _, e := range cfg.Translate.Engines {
		if !e.Enabled {
			continue
		}
		labels = append(labels, EngineLabel(i18n, EngineID(e.ID)))
		ids = append(ids, e.ID)
	}
	notReady := i18n.T("translate.engine.notReady")
	configure := i18n.T("translate.engine.configure")
	if len(labels) == 0 {
		labels = append(labels, notReady)
		ids = append(ids, "")
	}
	labels = append(labels, configure)
	ids = append(ids, "")

	f.engineLabels, f.engineIDs = labels, ids
	cur := f.engineID()
	curLabel := EngineLabel(i18n, cur)
	switch {
	case contains(ids, string(cur)):
		f.engineChoice = curLabel
	case f.engineChoice != configure && f.engineChoice != notReady:
		// 配置里选中的引擎没启用：下拉显示占位，别显示一个不存在的名字。
		f.engineChoice = labels[0]
	}

	// 语向：源语言含「自动检测」，目标语言去掉它并只留当前引擎支持的语种。
	f.normalizeLangs(cur)
	srcLabels := make([]string, 0, len(LangCodes()))
	srcCodes := make([]LangCode, 0, len(LangCodes()))
	for _, code := range LangCodes() {
		srcLabels = append(srcLabels, i18n.T(code.LabelKey()))
		srcCodes = append(srcCodes, code)
	}
	dstLabels := make([]string, 0, len(LangCodes()))
	dstCodes := make([]LangCode, 0, len(LangCodes()))
	for _, code := range LangCodes() {
		if code == LangAuto || !LangSupported(cur, code) {
			continue
		}
		dstLabels = append(dstLabels, i18n.T(code.LabelKey()))
		dstCodes = append(dstCodes, code)
	}
	f.srcLabels, f.srcCodes = srcLabels, srcCodes
	f.dstLabels, f.dstCodes = dstLabels, dstCodes
	if idx := indexOf(f.srcCodes, f.srcLang); idx >= 0 {
		f.srcChoice = srcLabels[idx]
	} else {
		f.srcLang = LangAuto
		f.srcChoice = srcLabels[0]
	}
	if idx := indexOf(f.dstCodes, f.dstLang); idx >= 0 {
		f.dstChoice = dstLabels[idx]
	} else {
		f.dstChoice = dstLabels[0]
	}
}

// normalizeLangs 保证目标语种在当前引擎上可用；不可用时回落到英语（或第一个支持的）。
func (f *Feature) normalizeLangs(id EngineID) {
	if f.srcLang == "" {
		f.srcLang = LangAuto
	}
	if f.dstLang != LangAuto && LangSupported(id, f.dstLang) {
		return
	}
	fallback := LangEN
	if !LangSupported(id, fallback) {
		for _, code := range LangCodes() {
			if code != LangAuto && LangSupported(id, code) {
				fallback = code
				break
			}
		}
	}
	f.dstLang = fallback
}

// persistLangs 把语向写回配置（不改其他字段）。
func (f *Feature) persistLangs() {
	if f.deps.Cfg == nil {
		return
	}
	f.deps.Cfg.Translate.SourceLang = string(f.srcLang)
	f.deps.Cfg.Translate.TargetLang = string(f.dstLang)
	if err := f.saveConfig(); err != nil {
		f.toast(err.Error(), ui.ToastError)
	}
}

// startTranslate 发起一次翻译。
//
// 引擎与请求在窗口线程先取好快照，后台只用快照；结果 Post 回来再按代次写入。
func (f *Feature) startTranslate() {
	if f.translating {
		return
	}
	text := strings.TrimSpace(f.src)
	if text == "" {
		f.toast(f.deps.I18n.T("translate.err.empty"), ui.ToastWarning)
		return
	}
	id := f.engineID()
	// 先取一次引擎：未配置/密钥缺失在窗口线程就暴露出来，别等后台 goroutine 再报。
	if _, err := f.svc.Engine(string(id)); err != nil {
		f.setError(err)
		return
	}

	req := Request{Text: text, Source: f.srcLang, Target: f.dstLang}
	f.translating = true
	f.run++
	run := f.run
	f.errText, f.errDetail, f.errNotConfigured = "", "", false
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.invalidate()

	go func() {
		res, err := f.svc.Translate(ctx, string(id), req, func(p Progress) {
			// 每片一回投：进度要跟着走，但代次不等就丢弃（用户可能已经重新点了翻译）。
			f.post(func() {
				if run != f.run {
					return
				}
				f.progress = f.deps.I18n.Tf("translate.progress.chunk",
					"index", fmt.Sprintf("%d", p.Index), "total", fmt.Sprintf("%d", p.Total))
				f.invalidate()
			})
		})
		f.post(func() {
			// 代次不等：用户又点了翻译，旧结果直接丢弃。
			if run != f.run {
				return
			}
			f.translating = false
			f.progress = ""
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					f.setError(err)
				}
				f.invalidate()
				return
			}
			f.dst = res.Text
			f.detected = res.Detected
			f.meta = f.metaLine(id, res)
			f.errText, f.errDetail, f.errNotConfigured = "", "", false
			f.recordHistory(id, req, res)
			f.invalidate()
		})
	}()
}

// cancelTranslate 取消正在进行的翻译（Esc）。
func (f *Feature) cancelTranslate() {
	if !f.translating {
		return
	}
	if f.cancel != nil {
		f.cancel()
	}
	f.translating = false
	f.run++
	f.progress = ""
	f.invalidate()
}

// setError 记录一次失败。
func (f *Feature) setError(err error) {
	f.errText = ErrorText(f.deps.I18n, err)
	f.errDetail = detailOf(err)
	f.errNotConfigured = IsNotConfigured(err)
	f.invalidate()
}

// copyResult 把译文放进剪贴板。空译文给提示，不静默复制空串。
func (f *Feature) copyResult() {
	text := strings.TrimSpace(f.dst)
	if text == "" {
		f.toast(f.deps.I18n.T("translate.toast.nothingToCopy"), ui.ToastWarning)
		return
	}
	if err := f.setClipboard(f.dst); err != nil {
		f.toast(err.Error(), ui.ToastError)
		return
	}
	f.toast(f.deps.I18n.T("translate.toast.copied"), ui.ToastSuccess)
}

// pasteSource 用剪贴板文本替换原文。
func (f *Feature) pasteSource() {
	text, err := f.clipboardText()
	if err != nil {
		f.toast(err.Error(), ui.ToastError)
		return
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	f.src = text
	f.invalidate()
}

// useAsSource 把译文移到原文，并交换语向（便于 zh→en→ja 链式翻）。
func (f *Feature) useAsSource() {
	if strings.TrimSpace(f.dst) == "" {
		return
	}
	f.src = f.dst
	f.dst = ""
	f.meta = ""
	f.detected = LangAuto
	f.swapLangs()
}

// swapLangs 交换语向。
//
// 源语言是「自动检测」时不能直接交换（目标语言没有自动）：
// 取原目标作新源，新目标落到英语（若原目标就是英语则用中文）。
func (f *Feature) swapLangs() {
	src, dst := f.srcLang, f.dstLang
	if src == LangAuto {
		next := LangEN
		if dst == LangEN {
			next = LangZH
		}
		src, dst = dst, next
	} else {
		src, dst = dst, src
	}
	id := f.engineID()
	if !LangSupported(id, src) || src == LangAuto {
		src = LangAuto
	}
	if !LangSupported(id, dst) || dst == LangAuto {
		dst = LangEN
		if !LangSupported(id, dst) {
			dst = LangZH
		}
	}
	f.srcLang, f.dstLang = src, dst
	f.persistLangs()
	f.syncChoices()
	f.invalidate()
}

// recordHistory 把成功的翻译写进历史；失败只记日志，不打断用户。
func (f *Feature) recordHistory(id EngineID, req Request, res Result) {
	if f.svc.History() == nil {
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
	if f.deps.Cfg != nil {
		max = f.deps.Cfg.Translate.HistoryMax
	}
	if err := f.svc.History().Add(entry, max); err != nil && f.deps.Log != nil {
		f.deps.Log.Warn("写入翻译历史失败", "err", err)
	}
}

// fillFromHistory 用一条历史回填原文与译文。
func (f *Feature) fillFromHistory(e Entry) {
	f.src = e.Text
	f.dst = e.Out
	f.meta = fmt.Sprintf("%s · %dms", EngineLabel(f.deps.I18n, NormalizeEngineID(e.Engine)), e.MS)
	f.errText, f.errDetail, f.errNotConfigured = "", "", false
	f.srcLang = ParseLangCode(e.Source)
	f.dstLang = ParseLangCode(e.Target)
	if id := NormalizeEngineID(e.Engine); f.engineConfigured(id) {
		if f.deps.Cfg != nil {
			f.deps.Cfg.Translate.Engine = string(id)
		}
	}
	f.persistLangs()
	f.syncChoices()
	f.invalidate()
}

// startNaming 把描述变成英文短语，再交给本地规则生成候选。
//
// 纯英文描述直接进本地规则（不花一次请求）；中文才调引擎。
func (f *Feature) startNaming() {
	if f.namingBusy {
		return
	}
	i18n := f.deps.I18n
	text := strings.TrimSpace(f.namingSrc)
	if text == "" {
		f.toast(i18n.T("translate.naming.empty"), ui.ToastWarning)
		return
	}
	if !hasHan(text) {
		f.namingPhrase = CleanPhrase(text)
		f.namingMeta = i18n.T("translate.naming.phraseLocal")
		f.namingErr = ""
		f.invalidate()
		return
	}

	id := f.engineID()
	if _, err := f.svc.Engine(string(id)); err != nil {
		f.namingErr = ErrorText(i18n, err)
		f.invalidate()
		return
	}
	req := Request{Text: text, Source: LangAuto, Target: LangEN}
	f.namingBusy = true
	f.namingRun++
	run := f.namingRun
	f.namingErr = ""
	ctx, cancel := context.WithCancel(context.Background())
	f.namingCancel = cancel
	f.invalidate()

	go func() {
		res, err := f.svc.Translate(ctx, string(id), req, nil)
		f.post(func() {
			if run != f.namingRun {
				return
			}
			f.namingBusy = false
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					f.namingErr = ErrorText(i18n, err)
				}
				f.invalidate()
				return
			}
			f.namingPhrase = CleanPhrase(res.Text)
			f.namingMeta = fmt.Sprintf("%s · %dms",
				EngineLabel(i18n, id), res.Elapsed.Milliseconds())
			f.invalidate()
		})
	}()
}

// copyName 复制一个候选名字。
func (f *Feature) copyName(value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	if err := f.setClipboard(value); err != nil {
		f.toast(err.Error(), ui.ToastError)
		return
	}
	f.toast(f.deps.I18n.T("translate.toast.nameCopied"), ui.ToastSuccess)
}

// copyAllNames 把五个候选按行复制。
func (f *Feature) copyAllNames(res NamingResult) {
	values := make([]string, 0, len(res.Items))
	for _, it := range res.Items {
		values = append(values, it.Value)
	}
	if len(values) == 0 {
		return
	}
	if err := f.setClipboard(strings.Join(values, "\n")); err != nil {
		f.toast(err.Error(), ui.ToastError)
		return
	}
	f.toast(f.deps.I18n.T("translate.toast.nameCopied"), ui.ToastSuccess)
}

// issueText 把一条校验结果翻成一句话。
func (f *Feature) issueText(issue NamingIssue) string {
	return f.deps.I18n.Tf(issue.Key, "word", issue.Word)
}

// metaLine 拼结果卡片右上角的元信息。
func (f *Feature) metaLine(id EngineID, res Result) string {
	line := fmt.Sprintf("%s · %dms · %d 字符",
		EngineLabel(f.deps.I18n, id), res.Elapsed.Milliseconds(), res.Chars)
	if res.Chunks > 1 {
		line += fmt.Sprintf(" · %d 片", res.Chunks)
	}
	if res.Detected != LangAuto {
		line += " · 识别为" + f.deps.I18n.T(res.Detected.LabelKey())
	}
	return line
}

// clipboardText 读剪贴板（测试可替换）。
func (f *Feature) clipboardText() (string, error) {
	if f.deps.ReadClipboard != nil {
		return f.deps.ReadClipboard()
	}
	return clip.ClipboardText()
}

// setClipboard 写剪贴板（测试可替换）。
func (f *Feature) setClipboard(text string) error {
	if f.deps.WriteClipboard != nil {
		return f.deps.WriteClipboard(text)
	}
	return clip.SetClipboardText(text)
}

// detailOf 把错误拆成可复制的详情（厂商码 + HTTP 状态 + 响应片段）。
func detailOf(err error) string {
	if err == nil {
		return ""
	}
	var ee *EngineError
	if errors.As(err, &ee) {
		var b strings.Builder
		if ee.Status != 0 {
			fmt.Fprintf(&b, "http: %d\n", ee.Status)
		}
		if ee.Code != "" {
			fmt.Fprintf(&b, "code: %s\n", ee.Code)
		}
		if ee.Detail != "" {
			b.WriteString(ee.Detail)
		}
		return strings.TrimSpace(b.String())
	}
	return err.Error()
}

// toast 弹一条提示。
func (f *Feature) toast(text string, kind ui.ToastKind) {
	f.toaster.Show(text, "", kind)
	f.invalidate()
}

// invalidate 请求重绘；测试里为 nil。
func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

// post 把回调送回窗口线程。
func (f *Feature) post(fn func()) {
	if f.deps.Post != nil {
		f.deps.Post(fn)
		return
	}
	fn()
}

// saveConfig 落盘配置（顺带归一化，避免把越界值写回去）。
func (f *Feature) saveConfig() error {
	if f.deps.Cfg != nil {
		f.deps.Cfg.Translate = f.deps.Cfg.Translate.WithDefaults()
	}
	if f.deps.SaveConfig == nil {
		return nil
	}
	return f.deps.SaveConfig()
}

// contains 判断字符串切片里是否有该值。
func contains(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

// indexOf 返回下标；找不到 -1。
func indexOf[T comparable](list []T, value T) int {
	for i, v := range list {
		if v == value {
			return i
		}
	}
	return -1
}

// oneLine 把多行文本压成一行（历史条目与提示用）。
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
