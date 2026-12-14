package aichat

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// Deps 是 AI 助手页的依赖。
type Deps struct {
	I18n       *kit.I18n
	Cfg        *core.Config
	SaveConfig func() error
	// StoreSecret / LoadSecret / DeleteSecret 供测试注入；为空时用 Viva 的系统密钥链。
	StoreSecret  func(service, account string, secret []byte) error
	LoadSecret   func(service, account string) ([]byte, error)
	DeleteSecret func(service, account string) error
	// Client 供测试注入；为空时用默认 http.Client。
	Client     *http.Client
	Invalidate func()
	// Catalog 是 MCP 工具目录（与 MCP 测试台共用一份），为 nil 时「MCP 服务」页只读配置不拉工具。
	Catalog *aiagent.Catalog
	// Paths 用于把导出文件落到数据目录；为零值时退回系统临时目录。
	Paths core.Paths
	// AppVersion 进 MCP clientInfo，server 侧日志能看出是谁连的。
	AppVersion string
	// BotSync 把最新的机器人清单同步给群聊运行时（aiagent.BotRunner）。
	// 为 nil 时机器人只能配置、不会在群里说话（测试）。
	BotSync func([]core.AIBot)
	// BotError 返回某个机器人最近一次生成失败的原因；空表示没有错误。
	// 生成失败不在群里发（会很吵），只能在这里显式告知。
	BotError func(botID string) string
}

// Feature 是 AI 助手页。字段只在窗口线程读写。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	tab    int
	loaded bool

	err     string
	notice  *alert.Alert
	toaster ui.Toaster

	// 聊天。
	providerID string
	modelID    string
	mode       string
	tempText   string
	messages   []Message
	msgList    ui.ListState
	input      string
	sending    bool
	runID      int64
	cancel     context.CancelFunc
	mdStates   map[string]*mdview.State
	// reasonOpen 记录哪条消息的「思考过程」被展开；缺省即折叠（不落盘）。
	reasonOpen map[string]bool
	// 会话记录：sessions 是全部会话（最近更新在前），messages 是当前会话的工作副本。
	sessions       []*ChatSession
	sessionID      string
	sessList       ui.ListState
	sessDeleteOpen bool
	sessDeleteID   string

	// 快速翻译。
	src              string
	dst              string
	targetChoice     string
	customTarget     string
	translating      bool
	translateRun     int64
	translateCancel  context.CancelFunc
	pendingTranslate bool
	promptOpen       bool
	promptDraft      string

	// 供应商。
	selID string
	form  providerForm
	// keyField 是密钥输入框的编辑器状态（而不是 *string）：
	// 只有绑 ui.Field 才能在运行时切 Secure（显示/隐藏明文）。
	keyField   ui.Field
	keyVisible bool // 是否显示明文；切换供应商/保存后复位为 false
	keyState   map[string]bool
	keyChecked map[string]bool
	checking   bool
	providerL  ui.ListState
	modelL     ui.ListState
	deleteOpen bool
	deleteID   string
	testing    bool

	// 模型拉取（远端清单）：只进草稿，保存供应商时才落盘。
	remoteOpen   bool
	remoteBusy   bool
	remoteErr    string
	remoteModels []core.AIModel
	remotePick   map[string]bool
	remoteQuery  string
	remoteL      ui.ListState
	remoteRun    int64

	// 模型弹窗。
	modelOpen  bool
	modelEdit  bool
	modelIndex int
	modelForm  modelForm

	// 机器人。
	botSelID      string
	botForm       botForm
	botList       ui.ListState
	botDeleteOpen bool
	botDeleteID   string
	botTestOpen   bool
	botTestInput  string
	botTestLines  []botTestLine
	botTestBusy   bool
	botTestErr    string
	botTestRun    int64
	botTestCancel context.CancelFunc

	// 工具选择与调用确认。
	toolPickOpen       bool
	toolPickHeight     float32
	toolQuery          string
	toolDraft          map[string]bool
	toolConfirmOpen    *toolConfirm
	toolConfirmShown   bool
	toolConfirmArgs    string
	toolAllowedSession map[string]bool

	// MCP 服务页。
	mcpSelID      string
	mcpForm       mcpServerForm
	mcpList       ui.ListState
	mcpBusy       bool
	mcpToolList   ui.ListState
	mcpToolQuery  string
	mcpDeleteOpen bool
	mcpDeleteID   string
	mcpImportOpen bool
	mcpImportText string
	mcpImportErr  string

	// 导入 / 导出。
	importOpen    bool
	importText    string
	importErr     string
	importPreview *ImportPreview
	exportOpen    bool
	exportSecrets bool
	exportText    string
	exportErr     string
}

// providerForm 是供应商详情表单的草稿。
type providerForm struct {
	ID      string
	Slug    string
	Name    string
	Type    string
	BaseURL string
	RawURL  bool
	Enabled bool
	Remark  string
	Headers string
	Body    string
	Models  []core.AIModel
}

// modelForm 是新增/编辑模型的草稿。
type modelForm struct {
	ID          string
	Name        string
	Context     string
	Output      string
	Stream      bool
	Temperature string
}

// New 构造 AI 助手页。
func New(d Deps) *Feature {
	return &Feature{
		deps:       d,
		notice:     alert.New(),
		mdStates:   map[string]*mdview.State{},
		reasonOpen: map[string]bool{},
		keyState:   map[string]bool{},
		keyChecked: map[string]bool{},
	}
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "aichat" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.aichat") }

// TopBar 隐藏外壳顶栏：AI 助手自带会话标题。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

// OnShow 在页面被切到时按需检查密钥。
func (f *Feature) OnShow() { f.checkKeys() }

// OnHide 在页面切走时什么也不做：聊天与翻译没有后台轮询。
func (f *Feature) OnHide() {}

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.loaded = true
		f.load()
	}
	// 从剪贴板「带入翻译」发生在页面还没显示时：等窗口就绪后再发请求。
	if f.pendingTranslate && f.app != nil {
		f.pendingTranslate = false
		f.startTranslate()
	}
	i18n := f.deps.I18n

	f.errorBar(c)
	tabs := []int{tabChat, tabTranslate, tabProviders, tabMCP, tabBots}
	ui.Tabs(c, &f.tab, tabs, func(v int) string {
		switch v {
		case tabTranslate:
			return i18n.T("aichat.tab.translate")
		case tabProviders:
			return i18n.T("aichat.tab.providers")
		case tabMCP:
			return i18n.T("aichat.tab.mcp")
		case tabBots:
			return i18n.T("aichat.tab.bots")
		}
		return i18n.T("aichat.tab.chat")
	}).Line()

	switch f.tab {
	case tabTranslate:
		f.translateView(c)
	case tabProviders:
		f.providerView(c)
	case tabMCP:
		f.mcpView(c)
	case tabBots:
		f.botView(c)
	default:
		f.chatView(c)
	}

	f.dialogs(c)
	f.toolPickerDialog(c)
	f.toolConfirmDialog(c)
	ui.Toasts(c, &f.toaster)
}

// Receive 接收剪贴板「带入翻译」。
func (f *Feature) Receive(p handoff.Payload) error {
	f.tab = tabTranslate
	f.src = p.Text
	f.dst = ""
	f.pendingTranslate = true
	f.invalidate()
	return nil
}

// load 从配置恢复上次的供应商、模型与偏好。
func (f *Feature) load() {
	cfg := f.deps.Cfg
	if cfg == nil {
		f.tempText = "0.7"
		f.mode = core.AIChatModeSSE
		f.targetChoice = "中文"
		return
	}
	cfg.AIChat = cfg.AIChat.WithDefaults()
	f.tempText = formatFloat(cfg.AIChat.Temperature)
	f.mode = cfg.AIChat.Mode
	f.targetChoice = cfg.AIChat.TranslateTarget
	f.customTarget = ""
	if f.targetChoice == "" {
		f.targetChoice = "中文"
	}
	isPreset := false
	for _, t := range defaultTargets() {
		if t == f.targetChoice {
			isPreset = true
			break
		}
	}
	if !isPreset {
		f.customTarget = f.targetChoice
		f.targetChoice = "自定义"
	}
	f.loaded = true

	f.providerID = cfg.AIChat.LastProviderID
	f.modelID = cfg.AIChat.LastModelID
	f.ensureChatSelection()
	if f.selID == "" && len(cfg.AIChat.Providers) > 0 {
		f.selID = cfg.AIChat.Providers[0].ID
	}
	f.syncForm()
	f.resetProviderList()
	f.resetMCPList()
	f.resetBotList()
	f.resetMessageList()
	f.resetSessionList()
	f.loadSessionList()
	f.checkKeys()
}

// resetMessageList 重建消息列表状态，避免沿用旧的选中行与滚动位置。
func (f *Feature) resetMessageList() {
	f.msgList = ui.ListState{
		Key:         func(i int) int { return i + 1 },
		NoTypeahead: true,
		Label: func(i int) string {
			if i < 0 || i >= len(f.messages) {
				return ""
			}
			return f.messages[i].Role
		},
	}
}

// resetProviderList 重建供应商列表状态。
func (f *Feature) resetProviderList() {
	f.providerL = ui.ListState{
		NoTypeahead: true,
		Label:       func(i int) string { return f.providerAt(i).Name },
	}
}

// resetMCPList 重建 MCP 服务器列表状态。
func (f *Feature) resetMCPList() {
	f.mcpList = ui.ListState{
		NoTypeahead: true,
		Label:       func(i int) string { return f.mcpServerNameAt(i) },
	}
	f.resetMCPToolList()
}

// resetBotList 重建机器人列表状态。
func (f *Feature) resetBotList() {
	f.botList = ui.ListState{
		NoTypeahead: true,
		Label:       func(i int) string { return f.botNameAt(i) },
	}
}

// botNameAt 返回机器人列表第 i 项的名字。
func (f *Feature) botNameAt(i int) string {
	cfg := f.deps.Cfg
	if cfg == nil || i < 0 || i >= len(cfg.AIChat.Bots) {
		return ""
	}
	return cfg.AIChat.Bots[i].Name
}

// mcpServerNameAt 返回列表第 i 项的显示名。
func (f *Feature) mcpServerNameAt(i int) string {
	cfg := f.deps.Cfg
	if cfg == nil || i < 0 || i >= len(cfg.MCP.Servers) {
		return ""
	}
	name := strings.TrimSpace(cfg.MCP.Servers[i].Name)
	if name == "" {
		return cfg.MCP.Servers[i].URL
	}
	return name
}

// ensureChatSelection 保证当前供应商/模型仍在配置里。
func (f *Feature) ensureChatSelection() {
	cfg := f.deps.Cfg
	if cfg == nil {
		return
	}
	providers := cfg.AIChat.Providers
	if len(providers) == 0 {
		f.providerID, f.modelID = "", ""
		return
	}
	idx := findProvider(cfg, f.providerID)
	if idx < 0 || !providers[idx].Enabled {
		idx = -1
		for i, p := range providers {
			if p.Enabled {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		f.providerID, f.modelID = "", ""
		return
	}
	p := providers[idx]
	f.providerID = p.ID
	if _, ok := findModel(p, f.modelID); !ok {
		if m, ok := firstModel(p); ok {
			f.modelID = m.ID
		} else {
			f.modelID = ""
		}
	}
}

// selected 返回当前供应商与模型。
func (f *Feature) selected() (core.AIProvider, core.AIModel, bool) {
	cfg := f.deps.Cfg
	if cfg == nil {
		return core.AIProvider{}, core.AIModel{}, false
	}
	idx := findProvider(cfg, f.providerID)
	if idx < 0 {
		return core.AIProvider{}, core.AIModel{}, false
	}
	p := cfg.AIChat.Providers[idx]
	m, ok := findModel(p, f.modelID)
	if !ok {
		return p, core.AIModel{}, false
	}
	return p, m, true
}

// providerAt 返回供应商列表第 i 项；越界时返回零值。
func (f *Feature) providerAt(i int) core.AIProvider {
	cfg := f.deps.Cfg
	if cfg == nil || i < 0 || i >= len(cfg.AIChat.Providers) {
		return core.AIProvider{}
	}
	return cfg.AIChat.Providers[i]
}

// checkKeys 后台检查一次密钥是否存在，结果只用于列表角标。
func (f *Feature) checkKeys() {
	cfg := f.deps.Cfg
	if cfg == nil || f.app == nil || f.checking {
		return
	}
	providers := append([]core.AIProvider(nil), cfg.AIChat.Providers...)
	need := false
	for _, p := range providers {
		if !f.keyChecked[p.ID] {
			need = true
			break
		}
	}
	if !need {
		return
	}
	f.checking = true
	go func() {
		state := make(map[string]bool, len(providers))
		for _, p := range providers {
			key, err := f.loadSecret(p)
			state[p.ID] = err == nil && strings.TrimSpace(key) != ""
		}
		f.post(func() {
			for id, has := range state {
				f.keyState[id] = has
				f.keyChecked[id] = true
			}
			f.checking = false
			f.invalidate()
		})
	}()
}

// markKey 记录某个供应商的密钥状态。
func (f *Feature) markKey(id string, has bool) {
	f.keyState[id] = has
	f.keyChecked[id] = true
}

// errorBar 在页面顶部展示最近一次错误，可复制详情。
func (f *Feature) errorBar(c ui.C) {
	if f.err == "" {
		return
	}
	f.notice.Reopen()
	f.notice.View(c, alert.Spec{
		Status:      ui.StatusDanger,
		Description: f.err,
		Action:      f.deps.I18n.T("common.copyDetails"),
		Closable:    true,
	}).FillWidth().PadX(kit.PagePad).PadTop(kit.PagePad)
	if f.notice.ActionClicked() {
		_ = clip.SetClipboardText(f.err)
	}
	if f.notice.Closed() {
		f.err = ""
	}
}

// fail 记录错误并请求重绘。
func (f *Feature) fail(err error) {
	if err == nil {
		return
	}
	f.err = kit.Humanize(err)
	f.invalidate()
}

// invalidate 请求重绘；测试里为 nil。
func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

// post 把回调送回窗口线程；没有 Application（测试）时直接执行。
func (f *Feature) post(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	f.app.Post(fn)
}

// saveConfig 落盘配置。
func (f *Feature) saveConfig() error {
	if f.deps.SaveConfig == nil {
		return nil
	}
	if f.deps.Cfg != nil {
		f.deps.Cfg.AIChat = f.deps.Cfg.AIChat.WithDefaults()
	}
	return f.deps.SaveConfig()
}

// client 返回 HTTP 客户端。
func (f *Feature) client() *http.Client {
	if f.deps.Client != nil {
		return f.deps.Client
	}
	return &http.Client{}
}

// effectiveTarget 返回翻译目标语言。
func (f *Feature) effectiveTarget() string {
	if f.targetChoice == "自定义" {
		if strings.TrimSpace(f.customTarget) != "" {
			return strings.TrimSpace(f.customTarget)
		}
		return "中文"
	}
	if strings.TrimSpace(f.targetChoice) == "" {
		return "中文"
	}
	return f.targetChoice
}

// emptyView 是页面级空态。
func (f *Feature) emptyView(c ui.C, title, action string, onClick func()) {
	ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
		empty.View(c, empty.Spec{
			Icon:  kit.IconEmptyInbox,
			Boxed: true,
			Title: title,
		}, nil).Width(360)
		if action != "" {
			if ui.Button(c, action).Outline().Clicked() && onClick != nil {
				onClick()
			}
		}
	})
}

// formatFloat 用最短形式展示温度。
func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
