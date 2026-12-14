package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/mcpkit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// Deps 是 MCP 测试台的依赖。
type Deps struct {
	I18n *kit.I18n
	// Cfg 是全局配置：最近服务器、传输选择、超时都存在这里。
	Cfg *core.Config
	// Paths 用于把日志 / 图片块导出成文件；为零值时退回系统临时目录。
	Paths core.Paths
	// SaveConfig 落盘；为 nil 时（测试）不落盘。
	SaveConfig func() error
	Invalidate func()
	// StoreSecret / LoadSecret / DeleteSecret 供测试注入；为空时用系统密钥链。
	StoreSecret  func(service, account string, secret []byte) error
	LoadSecret   func(service, account string) ([]byte, error)
	DeleteSecret func(service, account string) error
	// AppVersion 进 clientInfo，server 侧日志里能看出是谁连的。
	AppVersion string
}

// Feature 是 MCP 测试台页。
//
// 线程约定：所有字段只在窗口线程读写；网络在 goroutine，结果经 post 回写。
// 例外是 logs（日志由 transport 的 goroutine 写入），它由 logMu 保护。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	loaded bool

	url         string
	transport   mcpkit.TransportKind
	headersText string
	timeoutS    int

	client     *mcpkit.Client
	session    mcpkit.Session
	connected  bool
	connecting bool
	// gen 每次连接/断开自增：后台回来的旧结果一律丢弃，避免串会话。
	gen     int
	errText string

	tools    []mcpkit.Tool
	query    string
	toolList ui.ListState
	selected string
	// schemaOpen 控制右侧 schema 只读框的展开；schemaText/structuredText 是只读控件
	// 的稳定绑定值（控件要的是稳定地址，不能每次绘制新建）。
	schemaOpen     bool
	schemaText     string
	structuredText string

	// 参数：表单视图与原始 JSON 视图是同一份数据的两个视图。
	argsView argsView
	form     toolForm
	argsErr  string

	// 参数与结果。
	argsText  string
	calling   bool
	callStop  context.CancelFunc
	result    *mcpkit.CallResult
	resultBMP map[int]*gfx.Bitmap
	resultErr string
	// structuredContent 的树视图：折叠状态按「下标路径」记，结果变了就清空。
	structTree      *treeNode
	structRows      []treeRow
	structCollapsed map[string]bool
	structList      ui.ListState

	// 资源与提示词（P3）。
	sideTab      sideTab
	resources    []mcpkit.Resource
	resList      ui.ListState
	selectedR    string
	resResult    *mcpkit.ResourceContent
	resBMP       *gfx.Bitmap
	resErr       string
	resLoading   bool
	prompts      []mcpkit.Prompt
	promptList   ui.ListState
	selectedP    string
	promptArgs   []promptArg
	promptResult *mcpkit.PromptResult
	promptErr    string
	promptLoad   bool

	logs     *logRing
	logMu    sync.Mutex
	logOpen  bool
	logFull  bool
	logList  ui.ListState
	logCount int
	lastLog  atomic.Int64
	// logFlush 保证节流窗口内的最后一条日志还会触发一次重绘。
	logFlush atomic.Bool

	historyOpen  bool
	settingsOpen bool

	toaster ui.Toaster
}

// New 构造 MCP 测试台。
func New(d Deps) *Feature {
	f := &Feature{
		deps:      d,
		transport: mcpkit.TransportAuto,
		timeoutS:  30,
		logs:      newLogRing(),
		logOpen:   true,
		resultBMP: map[int]*gfx.Bitmap{},
	}
	if d.Cfg != nil {
		if d.Cfg.MCP.TimeoutS > 0 {
			f.timeoutS = d.Cfg.MCP.TimeoutS
		}
		if d.Cfg.MCP.Transport != "" {
			f.transport = mcpkit.TransportKind(d.Cfg.MCP.Transport)
		}
		f.url = d.Cfg.MCP.URL
	}
	return f
}

// ID 返回稳定标识（与侧栏导航一致）。
func (f *Feature) ID() string { return "mcp" }

// Title 返回页面标题（已按当前语言）。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.mcp") }

// TopBar 隐藏外壳顶栏：页面自带连接条（地址、传输、连接状态都在这一行）。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

// Close 断开连接并释放 SSE 流；由 boot 在退出时调用。
func (f *Feature) Close() {
	f.gen++
	if f.client != nil {
		f.client.Close()
		f.client = nil
	}
}

// ---------- 连接 ----------

// connect 在后台完成「检测 + 握手 + 拉工具列表」，完成后一次性回写界面。
func (f *Feature) connect() {
	if f.connecting {
		return
	}
	url := strings.TrimSpace(f.url)
	switch {
	case url == "":
		f.errText = f.deps.I18n.T("mcp.error.emptyUrl")
		return
	case !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://"):
		f.errText = f.deps.I18n.T("mcp.error.badUrl")
		return
	}
	cfg := mcpkit.Config{
		URL:       url,
		Transport: f.transport,
		Headers:   f.resolveHeaders(url, f.headersText),
		Timeout:   f.timeoutS,
	}
	client := mcpkit.NewClient(cfg, f.deps.AppVersion, f.addLog)

	f.gen++
	gen := f.gen
	f.connecting = true
	f.errText = ""
	if f.client != nil {
		f.client.Close()
		f.client = nil
	}
	f.connected = false
	f.session = mcpkit.Session{}
	f.tools = nil
	f.selected = ""
	f.result = nil
	f.resultErr = ""
	f.resultBMP = map[int]*gfx.Bitmap{}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Timeout)*time.Second)
		defer cancel()
		sess, err := client.Connect(ctx)

		var tools []mcpkit.Tool
		var resources []mcpkit.Resource
		var prompts []mcpkit.Prompt
		var toolsErr error
		if err == nil {
			toolsCtx, toolsCancel := context.WithTimeout(context.Background(), time.Duration(cfg.Timeout)*time.Second)
			tools, toolsErr = client.Tools(toolsCtx)
			toolsCancel()
			// 未声明 tools 能力的服务器回 -32601：这不是连接失败，按「没有工具」处理。
			if mcpkit.IsMethodMissing(toolsErr) {
				tools, toolsErr = nil, nil
			}
			// 资源与提示词是按能力声明的，没声明就不发请求。
			if sess.Has("resources") {
				sideCtx, sideCancel := context.WithTimeout(context.Background(), time.Duration(cfg.Timeout)*time.Second)
				resources, _ = client.Resources(sideCtx)
				sideCancel()
			}
			if sess.Has("prompts") {
				sideCtx, sideCancel := context.WithTimeout(context.Background(), time.Duration(cfg.Timeout)*time.Second)
				prompts, _ = client.Prompts(sideCtx)
				sideCancel()
			}
		}

		f.post(func() {
			if gen != f.gen {
				client.Close()
				return
			}
			f.connecting = false
			if err != nil {
				f.errText = mcpkit.HumanizeError(f.deps.I18n, err)
				f.invalidate()
				return
			}
			f.client = client
			f.session = sess
			f.connected = true
			f.tools = tools
			f.resources = resources
			f.prompts = prompts
			f.selectedR = ""
			f.selectedP = ""
			f.resResult = nil
			f.promptResult = nil
			if toolsErr != nil {
				f.errText = mcpkit.HumanizeError(f.deps.I18n, toolsErr)
			}
			if len(tools) > 0 {
				f.selected = tools[0].Name
				// 上一个服务器/工具的参数不能带过来：从空对象开始，default 由表单补。
				f.argsText = "{}"
				f.resetForm()
			}
			f.rememberEntry(cfg, sess)
			f.invalidate()
		})
	}()
}

// disconnect 主动断开。
func (f *Feature) disconnect() {
	f.gen++
	f.connecting = false
	if f.callStop != nil {
		f.callStop()
		f.callStop = nil
	}
	f.calling = false
	if f.client != nil {
		f.client.Close()
		f.client = nil
	}
	f.connected = false
	f.session = mcpkit.Session{}
	f.tools = nil
	f.resources = nil
	f.prompts = nil
	f.selected = ""
	f.selectedR = ""
	f.selectedP = ""
	f.resResult = nil
	f.promptResult = nil
	f.clearResult()
	f.invalidate()
}

// rememberEntry 把这次连接写进「最近服务器」并落盘（窗口线程）。
func (f *Feature) rememberEntry(cfg mcpkit.Config, sess mcpkit.Session) {
	if f.deps.Cfg == nil {
		return
	}
	entry := core.MCPEntry{
		URL:       cfg.URL,
		Transport: string(cfg.Transport),
		TimeoutS:  cfg.Timeout,
		Detected:  string(sess.Era),
		Server:    strings.TrimSpace(sess.ServerName + " " + sess.ServerVersion),
		LastUsed:  time.Now(),
	}
	for _, h := range cfg.Headers {
		// 凭据头的明文不落 config.json：值留空，界面回填时显示 ••••••。
		entry.Headers = append(entry.Headers, core.MCPHeader{Name: h.Name, Value: maskedHeaderValue(h.Name, h.Value)})
	}
	kept := []core.MCPEntry{entry}
	for _, old := range f.deps.Cfg.MCP.Entries {
		if old.URL == entry.URL && old.Transport == entry.Transport {
			continue
		}
		kept = append(kept, old)
	}
	if len(kept) > 8 {
		kept = kept[:8]
	}
	f.deps.Cfg.MCP.Entries = kept
	f.deps.Cfg.MCP.URL = cfg.URL
	f.deps.Cfg.MCP.Transport = string(cfg.Transport)
	f.deps.Cfg.MCP.TimeoutS = cfg.Timeout
	if f.deps.SaveConfig == nil {
		return
	}
	if err := f.deps.SaveConfig(); err != nil {
		f.errText = f.deps.I18n.T("mcp.error.saveConfig") + ": " + err.Error()
	}
}

// pickEntry 回填一个最近服务器。
// pickServer 把一个已配置的服务器回填到连接条。
//
// 服务器注册表在 AI 助手「MCP 服务」页维护；测试台只读，避免两个页面各存一份配置。
func (f *Feature) pickServer(server core.MCPServer) {
	f.url = server.URL
	if server.Transport != "" {
		f.transport = mcpkit.TransportKind(server.Transport)
	}
	if server.TimeoutS > 0 {
		f.timeoutS = server.TimeoutS
	}
	f.headersText = formatHeaderLines(server.Headers)
	f.historyOpen = false
	f.errText = ""
	f.invalidate()
}

func (f *Feature) pickEntry(entry core.MCPEntry) {
	f.url = entry.URL
	if entry.Transport != "" {
		f.transport = mcpkit.TransportKind(entry.Transport)
	}
	if entry.TimeoutS > 0 {
		f.timeoutS = entry.TimeoutS
	}
	f.headersText = formatHeaderLines(entry.Headers)
	f.historyOpen = false
	f.errText = ""
	f.invalidate()
}

// ---------- 工具选择与调用 ----------

// selectTool 切换选中的工具；参数框属于工具，必须一起换掉。
func (f *Feature) selectTool(name string) {
	if f.selected == name {
		return
	}
	f.selected = name
	f.schemaText = prettyJSON(f.toolByName(name).InputSchema)
	// 参数属于工具：切换工具时从空对象重建，避免把 A 的参数发给 B。
	f.argsText = "{}"
	f.resetForm()
	f.clearResult()
	f.invalidate()
}

// clearResult 清掉上一次调用的结果与树视图状态。
func (f *Feature) clearResult() {
	f.result = nil
	f.resultErr = ""
	f.resultBMP = map[int]*gfx.Bitmap{}
	f.structTree = nil
	f.structRows = nil
	f.structCollapsed = nil
}

// toolByName 查找工具。
func (f *Feature) toolByName(name string) mcpkit.Tool {
	for _, tool := range f.tools {
		if tool.Name == name {
			return tool
		}
	}
	return mcpkit.Tool{}
}

// visibleTools 按搜索词过滤（名称 + 描述，忽略大小写）。
func (f *Feature) visibleTools() []mcpkit.Tool {
	query := strings.ToLower(strings.TrimSpace(f.query))
	if query == "" {
		return f.tools
	}
	out := make([]mcpkit.Tool, 0, len(f.tools))
	for _, tool := range f.tools {
		if strings.Contains(strings.ToLower(tool.Name), query) ||
			strings.Contains(strings.ToLower(tool.Display()), query) ||
			strings.Contains(strings.ToLower(tool.Description), query) {
			out = append(out, tool)
		}
	}
	return out
}

// callTool 在后台跑一次 tools/call。参数取自表单或原始 JSON（两者已同步）。
func (f *Feature) callTool() {
	if f.client == nil || f.selected == "" || f.calling {
		return
	}
	args := strings.TrimSpace(f.argsText)
	var raw json.RawMessage
	if args != "" {
		if !json.Valid([]byte(args)) {
			f.resultErr = f.deps.I18n.T("mcp.detail.badJson")
			f.invalidate()
			return
		}
		raw = json.RawMessage(args)
	}
	client := f.client
	name := f.selected
	timeout := f.timeoutS
	gen := f.gen

	f.calling = true
	f.argsErr = ""
	f.resultErr = ""
	f.result = nil
	f.resultBMP = map[int]*gfx.Bitmap{}
	f.structTree = nil
	f.structRows = nil

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	f.callStop = cancel

	go func() {
		defer cancel()
		res, err := client.CallTool(ctx, name, raw)
		f.post(func() {
			if gen != f.gen {
				return
			}
			f.calling = false
			f.callStop = nil
			if err != nil {
				f.resultErr = mcpkit.HumanizeError(f.deps.I18n, err)
				f.invalidate()
				return
			}
			f.result = &res
			f.structuredText = prettyJSON(res.Structured)
			f.setStructure(res.Structured)
			f.decodeImages(&res)
			f.invalidate()
		})
	}()
}

// cancelCall 取消正在跑的调用：取消 context 即关闭响应流（现代/握手代同一条 HTTP 请求）。
func (f *Feature) cancelCall() {
	if !f.calling {
		return
	}
	if f.callStop != nil {
		f.callStop()
		f.callStop = nil
	}
	f.calling = false
	f.resultErr = f.deps.I18n.T("mcp.detail.cancelled")
	f.addLog(mcpkit.LogEntry{At: time.Now(), Dir: mcpkit.DirNotify, Method: "notifications/cancelled",
		Payload: `{"reason":"user"}`})
	f.invalidate()
}

// setStructure 把 structuredContent 解析成树视图（解析失败时静默放弃，原文仍可看）。
func (f *Feature) setStructure(raw json.RawMessage) {
	tree, err := parseTree(raw)
	if err != nil || tree == nil {
		f.structTree = nil
		f.structRows = nil
		return
	}
	f.structTree = tree
	f.structCollapsed = map[string]bool{}
	f.structRows = flattenTree(tree, f.structCollapsed, structRowBudget)
}

// structRowBudget 是树视图最多摊平的行数：structuredContent 可能很大，
// 超出部分用一行「已省略」收尾，保证一次绘制不会造出几万个行对象。
const structRowBudget = 400

// toggleStructure 折叠/展开树里的一行。
func (f *Feature) toggleStructure(path string) {
	if f.structCollapsed == nil {
		f.structCollapsed = map[string]bool{}
	}
	f.structCollapsed[path] = !f.structCollapsed[path]
	if f.structTree != nil {
		f.structRows = flattenTree(f.structTree, f.structCollapsed, structRowBudget)
	}
	f.invalidate()
}

// ---------- 资源与提示词 ----------

// readResource 在后台读一个资源（P3）。
func (f *Feature) readResource(uri string) {
	if f.client == nil || uri == "" {
		return
	}
	client := f.client
	gen := f.gen
	timeout := f.timeoutS
	f.selectedR = uri
	f.resResult = nil
	f.resBMP = nil
	f.resErr = ""
	f.resLoading = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
		defer cancel()
		res, err := client.ReadResource(ctx, uri)
		f.post(func() {
			if gen != f.gen {
				return
			}
			f.resLoading = false
			if err != nil {
				f.resErr = mcpkit.HumanizeError(f.deps.I18n, err)
				f.invalidate()
				return
			}
			f.resResult = &res
			f.resBMP = decodeImageBlock(res.Blob, res.MIMEType, 220)
			f.invalidate()
		})
	}()
}

// selectPrompt 选中一个提示词：重建参数表单，清掉上一次的展开结果。
func (f *Feature) selectPrompt(prompt mcpkit.Prompt) {
	f.selectedP = prompt.Name
	f.promptResult = nil
	f.promptErr = ""
	f.promptArgs = make([]promptArg, 0, len(prompt.Arguments))
	for _, arg := range prompt.Arguments {
		f.promptArgs = append(f.promptArgs, promptArg{
			Name:        arg.Name,
			Description: arg.Description,
			Required:    arg.Required,
		})
	}
	f.invalidate()
}

// getPrompt 在后台展开提示词。
func (f *Feature) getPrompt() {
	if f.client == nil || f.selectedP == "" || f.promptLoad {
		return
	}
	args := map[string]string{}
	for _, arg := range f.promptArgs {
		value := strings.TrimSpace(arg.Text)
		if value == "" && arg.Required {
			f.promptErr = f.deps.I18n.Tf("mcp.prompt.required", "name", arg.Name)
			f.invalidate()
			return
		}
		if value != "" {
			args[arg.Name] = value
		}
	}
	client := f.client
	name := f.selectedP
	gen := f.gen
	timeout := f.timeoutS
	f.promptLoad = true
	f.promptErr = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
		defer cancel()
		result, err := client.GetPrompt(ctx, name, args)
		f.post(func() {
			if gen != f.gen {
				return
			}
			f.promptLoad = false
			if err != nil {
				f.promptErr = mcpkit.HumanizeError(f.deps.I18n, err)
				f.invalidate()
				return
			}
			f.promptResult = &result
			f.invalidate()
		})
	}()
}

// ping 发一次 ping（2025 代有；现代代已移除，返回 -32601 会照实提示）。
func (f *Feature) ping() {
	if f.client == nil {
		return
	}
	client := f.client
	gen := f.gen
	started := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := client.Ping(ctx)
		f.post(func() {
			if gen != f.gen {
				return
			}
			if err != nil {
				f.errText = mcpkit.HumanizeError(f.deps.I18n, err)
				f.invalidate()
				return
			}
			f.toaster.Show(f.deps.I18n.Tf("mcp.ping.ok", "ms", strconv.FormatInt(time.Since(started).Milliseconds(), 10)),
				"", ui.ToastSuccess)
			f.invalidate()
		})
	}()
}

// decodeImages 把结果里的 image 块解成位图（上限 220px）。
func (f *Feature) decodeImages(res *mcpkit.CallResult) {
	f.resultBMP = map[int]*gfx.Bitmap{}
	for index, block := range res.Content {
		if block.Type != "image" {
			continue
		}
		if bitmap := decodeImageBlock(block.Data, block.MIMEType, 220); bitmap != nil {
			f.resultBMP[index] = bitmap
		}
	}
}

// decodeImageBlock 解一个 base64 图片块并缩成缩略图；失败返回 nil（调用方退回只显示 MIME）。
func decodeImageBlock(data, mime string, maxDim int) *gfx.Bitmap {
	if data == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	_ = mime
	return bitmapFromImage(img, maxDim)
}

// ---------- 日志 ----------

// addLog 由 transport（可能在不同 goroutine）调用：只写环形缓冲，刷新做节流。
//
// 节流期间被吞掉的那次不丢：置一个「稍后再刷」标记，保证最后一条日志一定会上屏。
func (f *Feature) addLog(entry mcpkit.LogEntry) {
	f.logMu.Lock()
	f.logs.add(entry)
	f.logMu.Unlock()
	now := time.Now().UnixMilli()
	last := f.lastLog.Load()
	if now-last >= 100 && f.lastLog.CompareAndSwap(last, now) {
		f.post(f.invalidate)
		return
	}
	if f.logFlush.CompareAndSwap(false, true) {
		time.AfterFunc(150*time.Millisecond, func() {
			f.logFlush.Store(false)
			f.post(f.invalidate)
		})
	}
}

// logEntries 返回日志快照（窗口线程）。
func (f *Feature) logEntries() []mcpkit.LogEntry {
	f.logMu.Lock()
	defer f.logMu.Unlock()
	return f.logs.entries()
}

// clearLogs 清空日志。
func (f *Feature) clearLogs() {
	f.logMu.Lock()
	f.logs.clear()
	f.logMu.Unlock()
	f.invalidate()
}

// copyText 复制文本并提示。
func (f *Feature) copyText(text string) {
	if text == "" {
		return
	}
	if err := clip.SetClipboardText(text); err != nil {
		f.errText = err.Error()
		f.invalidate()
		return
	}
	f.toaster.Show(f.deps.I18n.T("mcp.copied"), "", ui.ToastSuccess)
	f.invalidate()
}

// ---------- 线程工具 ----------

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

func (f *Feature) post(fn func()) {
	if f.app != nil {
		f.app.Post(fn)
		return
	}
	fn()
}

// ---------- 解析辅助 ----------

// parseHeaderLines 把界面上的「Name: Value」文本解析成请求头（实现共用 mcpkit）。
func parseHeaderLines(text string) []mcpkit.Header {
	return mcpkit.ParseHeaderLines(text)
}

// formatHeaderLines 是 parseHeaderLines 的逆操作（回填最近服务器用）。
//
// 凭据头的值在配置里是空的，回填时显示打码占位：既提示「这里有一份凭据」，
// 又不会把明文重新摆到屏幕上。
func formatHeaderLines(headers []core.MCPHeader) string {
	var lines []string
	for _, h := range headers {
		value := h.Value
		if value == "" && mcpkit.IsSecretName(h.Name) {
			value = maskedValue
		}
		lines = append(lines, h.Name+": "+value)
	}
	return strings.Join(lines, "\n")
}

// eraLabel 是界面上显示的协议代际。
func eraLabel(era mcpkit.Era) string {
	switch era {
	case mcpkit.EraModern:
		return "modern"
	case mcpkit.EraHandshake:
		return "handshake"
	case mcpkit.EraSSE:
		return "sse"
	default:
		return string(era)
	}
}

// summary 是一行连接摘要，例如「modern · 2026-07-28 · 12 个工具」。
func (f *Feature) summary() string {
	if !f.connected {
		return ""
	}
	parts := []string{eraLabel(f.session.Era)}
	if f.session.ProtocolVersion != "" {
		parts = append(parts, f.session.ProtocolVersion)
	}
	if name := f.session.ServerName; name != "" {
		parts = append(parts, fmt.Sprintf("%s %s", name, f.session.ServerVersion))
	}
	return strings.Join(parts, " · ")
}

// bitmapFromImage 把解码后的图片缩到 maxDim 以内（最近邻，够做缩略图）。
func bitmapFromImage(img image.Image, maxDim int) *gfx.Bitmap {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil
	}
	step := 1
	if maxDim > 0 && (width > maxDim || height > maxDim) {
		if width >= height {
			step = (width + maxDim - 1) / maxDim
		} else {
			step = (height + maxDim - 1) / maxDim
		}
	}
	outWidth, outHeight := width/step, height/step
	if outWidth <= 0 || outHeight <= 0 {
		return nil
	}
	pix := make([]byte, outWidth*outHeight*4)
	for y := 0; y < outHeight; y++ {
		for x := 0; x < outWidth; x++ {
			r, g, b, a := img.At(bounds.Min.X+x*step, bounds.Min.Y+y*step).RGBA()
			i := (y*outWidth + x) * 4
			pix[i+0] = byte(b >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(r >> 8)
			pix[i+3] = byte(a >> 8)
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: outWidth, Height: outHeight, Stride: outWidth * 4}
}

// prettyJSON 把原始 JSON 缩进重排；解析失败时原样返回（只读框不该因为格式显示空）。
func prettyJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	formatted, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return string(raw)
	}
	return string(formatted)
}
