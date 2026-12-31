package proxy

import (
	"errors"
	"net"
	"path/filepath"
	"strconv"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// 左栏两个 tab。
const (
	listTabAll = iota
	listTabHosts
)

// Deps 是抓包代理页的依赖，全部由装配层注入，便于测试替换。
type Deps struct {
	I18n       *kit.I18n
	Cfg        *core.Config
	SaveConfig func() error
	Invalidate func()
	// Post 把回调投递到窗口线程（抓包记录变化后的合并重绘）；为 nil 时直接调用。
	Post func(func()) bool
	// DataDir 是抓包数据目录（<数据目录>/proxy）：系统代理接管快照与根证书。
	DataDir string
	Log     *core.Logger
	// Version 是应用版本（导出 HAR 时写进 creator）。
	Version string
	// 平台能力，测试可替换；为 nil 时用 platform 下的实现。
	ReadSysProxy    func() (platform.SystemProxy, error)
	WriteSysProxy   func(string) error
	RestoreSysProxy func(platform.SystemProxy) error
	// 根证书信任读写与局域网地址（连接设备弹窗用）；为 nil 时用 platform 下的实现。
	RootCASupported func() bool
	RootCATrusted   func(thumbSHA1 string) (bool, error)
	InstallRootCA   func(certPath string) error
	UninstallRootCA func(thumbSHA1 string) error
	LanIPs          func() []string
}

// Feature 是抓包代理页。字段只在窗口线程读写；抓包引擎在后台 goroutine 里只碰 Store。
type Feature struct {
	deps  Deps
	store *Store

	running bool
	addr    string // 127.0.0.1:<port>
	engine  *Engine
	errText string

	// 系统代理手动开关（不落盘）：takeover 为真表示已接管。
	takeover  bool
	origProxy platform.SystemProxy
	residual  *proxySession

	// HTTPS 解密开关（落配置 disableHttps 的相反值）与根 CA。
	httpsOn bool
	ca      *CA
	caErr   string

	// 连接设备弹窗状态。
	deviceOpen bool
	deviceLAN  bool
	caState    int // caState* 常量
	caBusy     bool
	qrURL      string
	qrBitmap   *gfx.Bitmap

	// 左栏筛选与选中。
	listTab      int
	search       string
	typeFilter   int
	statusFilter int
	hostFilter   string
	selectedID   uint64
	detailTab    int
	moreOpen     bool

	list    ui.ListState
	hosts   ui.ListState
	split   ui.SplitterState
	toaster ui.Toaster

	// 设置弹窗表单（字符串绑定，保存时再校验）。
	settingsOpen bool
	formPort     string
	formMax      string
	formBody     string
	formPass     string
	formStrict   bool
	formErr      string

	// detailText 是当前详情正文的展示文本（每帧按选中记录与 tab 重算）。
	detailText string

	loaded bool
}

// New 构造抓包代理页。
func New(d Deps) *Feature {
	if d.ReadSysProxy == nil {
		d.ReadSysProxy = platform.ReadSystemProxy
	}
	if d.WriteSysProxy == nil {
		d.WriteSysProxy = platform.WriteSystemProxy
	}
	if d.RestoreSysProxy == nil {
		d.RestoreSysProxy = platform.RestoreSystemProxy
	}
	if d.RootCASupported == nil {
		d.RootCASupported = platform.RootCASupported
	}
	if d.RootCATrusted == nil {
		d.RootCATrusted = platform.RootCATrusted
	}
	if d.InstallRootCA == nil {
		d.InstallRootCA = platform.InstallRootCA
	}
	if d.UninstallRootCA == nil {
		d.UninstallRootCA = platform.UninstallRootCA
	}
	if d.LanIPs == nil {
		d.LanIPs = platform.LanIPv4s
	}
	f := &Feature{
		deps:     d,
		list:     ui.ListState{NoTypeahead: true},
		hosts:    ui.ListState{NoTypeahead: true},
		split:    ui.SplitterState{Pos: 340},
		formPort: strconv.Itoa(core.DefaultProxyPort),
		formMax:  strconv.Itoa(core.DefaultProxyMaxRecords),
		formBody: strconv.Itoa(core.DefaultProxyBodyLimitKB),
	}
	cfg := f.cfg()
	f.httpsOn = !cfg.DisableHTTPS
	f.store = NewStore(cfg.MaxRecords, cfg.BodyLimitKB)
	return f
}

// ensureCA 懒加载或生成根证书（存 <DataDir>/ca）；失败时记到 caErr。
func (f *Feature) ensureCA() error {
	if f.ca != nil {
		return nil
	}
	ca, err := LoadOrCreateCA(filepath.Join(f.deps.DataDir, "ca"))
	if err != nil {
		f.caErr = err.Error()
		return err
	}
	f.ca = ca
	f.caErr = ""
	return nil
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "proxy" }

// Title 返回页面标题（已按当前语言）。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.proxy") }

// OnShow 进入页面时检查上次异常退出留下的系统代理接管快照。
func (f *Feature) OnShow() { f.loadResidual() }

// OnHide 切走页面不停止抓包：抓包会话独立于页面显示，停止按钮在工具条上。
func (f *Feature) OnHide() {}

// Close 应用退出时收尾：停监听并还原系统代理（由 boot 的 defer 调用）。
func (f *Feature) Close() {
	if f.engine != nil {
		f.engine.Stop()
		f.engine = nil
	}
	f.running = false
	if f.takeover {
		if err := f.restoreSystemProxy(); err != nil && f.deps.Log != nil {
			f.deps.Log.Warn("退出时还原系统代理失败", "err", err)
		}
	}
}

// cfg 返回归一化后的抓包偏好（配置缺失时用默认值）。
func (f *Feature) cfg() core.ProxyConfig {
	if f.deps.Cfg == nil {
		return core.ProxyConfig{}.WithDefaults()
	}
	return f.deps.Cfg.Proxy.WithDefaults()
}

// loadResidual 读取上次异常退出残留的接管快照（只提示，不自动改动系统代理）。
func (f *Feature) loadResidual() {
	if f.loaded {
		return
	}
	f.loaded = true
	f.residual = f.readSession()
}

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

// notify 由抓包引擎的合并节拍调用：经 Post 回到窗口线程再重绘。
func (f *Feature) notify() {
	if f.deps.Post != nil {
		f.deps.Post(func() { f.invalidate() })
		return
	}
	f.invalidate()
}

// View 声明整页：工具条 + 残留/错误提示 + 左列表右详情（未启动且无记录时为空态）。
func (f *Feature) View(c ui.C) {
	f.loadResidual()
	// Delete：移除当前选中的记录（输入框里按 Delete 仍删除文字，不会走到这里）。
	if f.selectedID != 0 && ui.Shortcut(c, 0, "delete") {
		f.removeSelected()
	}
	ui.Column(c).Fill().Pad(kit.PagePad).Gap(8).Children(func() {
		f.toolbar(c)
		if f.residual != nil {
			f.residualBar(c)
		}
		if f.errText != "" {
			f.errorBarView(c)
		}
		f.content(c)
	})
	f.settingsModal(c)
	f.deviceModal(c)
	ui.Toasts(c, &f.toaster)
}

// toolbar 是页面顶栏：开始/停止、状态、清空、系统代理开关、设置。
func (f *Feature) toolbar(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if f.running {
			if ui.Button(c, i18n.T("proxy.stop")).Outline().Clicked() {
				f.stopCapture()
			}
		} else if ui.Button(c, i18n.T("proxy.start")).Clicked() {
			f.startCapture()
		}
		ui.Text(c, i18n.T("proxy.title")).FontSize(15).Bold()

		label := i18n.T("proxy.status.idle")
		dot := theme.MutedForeground
		if f.running {
			label = i18n.Tf("proxy.status.listening", "addr", f.addr)
			dot = theme.Success
		}
		ui.Row(c).Shrink(0).Gap(6).PadX(9).PadY(3).Radius(11).
			Background(theme.Card).Border(1, theme.Border).Items(ui.Center).Children(func() {
			ui.Row(c).Size(6, 6).Radius(3).Background(dot)
			ui.Text(c, label).FontSize(11).Muted()
		})
		ui.Spacer(c)

		if ui.Button(c, i18n.T("proxy.clear")).Ghost().
			Disabled(f.store.Count() == 0).Clicked() {
			f.clearFlows()
		}
		// HTTPS 解密开关：立即对之后的 CONNECT 生效并写配置（P2）。
		httpsBefore := f.httpsOn
		hs := ui.Switch(c, &f.httpsOn, i18n.T("proxy.https"))
		if hs.Changed() && f.httpsOn != httpsBefore {
			f.onHTTPSSwitch(f.httpsOn)
		}
		// 系统代理是手动开关：只有抓包运行中才能打开；点开接管、点关还原（审阅结论 Q2）。
		before := f.takeover
		sw := ui.Switch(c, &f.takeover, i18n.T("proxy.systemProxy")).Disabled(!f.running)
		if sw.Changed() && f.takeover != before {
			f.onSystemProxySwitch(f.takeover)
		}
		if ui.Button(c, i18n.T("proxy.settings")).Ghost().Clicked() {
			f.openSettings()
		}
		if ui.Button(c, i18n.T("proxy.device")).Outline().Clicked() {
			f.openDevice()
		}
	})
}

// startCapture 启动监听。不自动接管系统代理：系统代理只由工具条开关控制。
func (f *Feature) startCapture() {
	if f.running {
		return
	}
	i18n := f.deps.I18n
	f.errText = ""
	if f.residual != nil {
		if err := f.restoreResidual(); err != nil {
			f.errText = i18n.Tf("proxy.error.restoreResidual", "err", err.Error())
			f.invalidate()
			return
		}
	}
	cfg := f.cfg()
	// 开启 HTTPS 解密时先准备好根证书（首次会现场生成，约百毫秒）。
	if f.httpsOn {
		if err := f.ensureCA(); err != nil {
			f.errText = i18n.Tf("proxy.error.ca", "err", err.Error())
			f.invalidate()
			return
		}
	}
	if err := f.beginEngine(cfg); err != nil {
		f.invalidate()
		return
	}
	f.takeover = false
	f.invalidate()
}

// beginEngine 按当前配置起监听并接上根证书/解密开关/透传规则；失败写入 errText。
func (f *Feature) beginEngine(cfg core.ProxyConfig) error {
	i18n := f.deps.I18n
	bind := "127.0.0.1"
	if cfg.LANAccess {
		bind = "0.0.0.0"
	}
	engine := NewEngine(f.store, cfg.Port, cfg.BodyLimitKB, f.notify)
	engine.SetCA(f.ca)
	engine.SetHTTPS(f.httpsOn)
	engine.SetStrictUpstream(cfg.StrictUpstream)
	engine.SetPassthrough(cfg.Passthrough)
	// 监听 0.0.0.0 时给出的是通配地址，对外展示与系统代理统一写 127.0.0.1:<port>。
	if _, err := engine.Start(bind); err != nil {
		if errors.Is(err, ErrPortInUse) {
			f.errText = i18n.Tf("proxy.error.portInUse", "port", strconv.Itoa(cfg.Port))
		} else {
			f.errText = i18n.Tf("proxy.error.listen", "err", err.Error())
		}
		return err
	}
	f.engine = engine
	f.addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port))
	f.running = true
	return nil
}

// onHTTPSSwitch 处理工具条「HTTPS 解密」开关：写配置并让运行中的引擎立即生效。
func (f *Feature) onHTTPSSwitch(on bool) {
	f.httpsOn = on
	if f.deps.Cfg != nil {
		cfg := f.deps.Cfg.Proxy.WithDefaults()
		cfg.DisableHTTPS = !on
		f.deps.Cfg.Proxy = cfg
		if f.deps.SaveConfig != nil {
			_ = f.deps.SaveConfig()
		}
	}
	if on {
		if err := f.ensureCA(); err != nil {
			f.toaster.Show(f.deps.I18n.Tf("proxy.error.ca", "err", err.Error()), "", ui.ToastError)
			f.invalidate()
			return
		}
	}
	if f.engine != nil {
		f.engine.SetHTTPS(on)
	}
	f.invalidate()
}

// stopCapture 停止监听；若系统代理已接管则自动还原并把开关复位。
func (f *Feature) stopCapture() {
	if f.engine != nil {
		f.engine.Stop()
		f.engine = nil
	}
	f.running = false
	if f.takeover {
		if err := f.restoreSystemProxy(); err != nil {
			// 还原失败：把开关复位并亮出警告条，让用户可重试（快照文件保留）。
			if f.deps.Log != nil {
				f.deps.Log.Warn("停止抓包时还原系统代理失败", "err", err)
			}
			f.residual = &proxySession{Snapshot: f.origProxy}
			f.takeover = false
			f.toaster.Show(f.deps.I18n.Tf("proxy.error.restore", "err", err.Error()), "", ui.ToastError)
		}
	}
	f.refreshQR()
	f.invalidate()
}

// onSystemProxySwitch 处理工具条开关的切换结果；失败时把开关状态拨回去。
func (f *Feature) onSystemProxySwitch(on bool) {
	i18n := f.deps.I18n
	if on {
		if err := f.takeoverSystemProxy(); err != nil {
			f.takeover = false
			if errors.Is(err, errSysProxyUnsupported) {
				f.toaster.Show(i18n.Tf("proxy.error.takeoverUnsupported", "addr", f.addr), "", ui.ToastWarning)
			} else {
				f.toaster.Show(i18n.Tf("proxy.error.takeover", "err", err.Error()), "", ui.ToastError)
			}
			f.invalidate()
			return
		}
		f.toaster.Show(i18n.Tf("proxy.systemProxyOn", "addr", f.addr), "", ui.ToastSuccess)
		f.invalidate()
		return
	}
	if err := f.restoreSystemProxy(); err != nil {
		f.takeover = true
		f.toaster.Show(i18n.Tf("proxy.error.restore", "err", err.Error()), "", ui.ToastError)
		f.invalidate()
	}
}

// clearFlows 清空内存里的全部记录。
func (f *Feature) clearFlows() {
	n := f.store.Count()
	if n == 0 {
		return
	}
	f.store.Clear()
	f.selectedID = 0
	f.toaster.Show(f.deps.I18n.Tf("proxy.cleared", "n", strconv.Itoa(n)), "", ui.ToastSuccess)
	f.invalidate()
}

// residualBar 显示上次异常退出残留的接管提示与还原按钮。
func (f *Feature) residualBar(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Row(c).FillWidth().PadX(10).PadY(8).Radius(8).Gap(8).Items(ui.Center).
		Background(theme.Card).Border(1, theme.Warning).Children(func() {
		ui.Text(c, i18n.T("proxy.residual.title")).FontSize(12).Grow(1)
		if ui.Button(c, i18n.T("proxy.residual.restore")).Outline().Small().Clicked() {
			if err := f.restoreResidual(); err != nil {
				f.toaster.Show(i18n.Tf("proxy.error.restore", "err", err.Error()), "", ui.ToastError)
			} else {
				f.toaster.Show(i18n.T("proxy.residual.restored"), "", ui.ToastSuccess)
			}
			f.invalidate()
		}
	})
}

// errorBarView 显示启动失败等页内错误。
func (f *Feature) errorBarView(c ui.C) {
	theme := c.Theme()
	ui.Row(c).FillWidth().PadX(10).PadY(7).Radius(8).Background(theme.Card).
		Border(1, theme.Danger).Children(func() {
		ui.Text(c, f.errText).FontSize(12).Color(theme.Danger).Grow(1)
	})
}

// content 是工具条下方的主体：空态或左右分栏。
func (f *Feature) content(c ui.C) {
	flows := f.store.Snapshot()
	if !f.running && len(flows) == 0 {
		f.emptyView(c)
		return
	}
	ui.Row(c).FillWidth().Grow(1).Basis(0).Children(func() {
		ui.Column(c).Width(f.split.Pos).Shrink(0).FillHeight().Children(func() {
			f.listPane(c, flows)
		})
		ui.Splitter(c, &f.split).Mins(minListWidth, minDetailWidth).SplitterThickness(1)
		ui.Column(c).Grow(1).Basis(0).FillHeight().PadLeft(12).Children(func() {
			f.detailPane(c)
		})
	})
}

// emptyView 是未启动且无记录时的引导空态。
func (f *Feature) emptyView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).FillWidth().Grow(1).Center().Gap(10).Children(func() {
		ui.Row(c).Size(52, 52).Radius(14).Items(ui.Center).Justify(ui.Center).
			Background(theme.Secondary).Children(func() {
			ui.Icon(c, kit.IconNavProxy).Size(24, 24).Color(theme.Primary)
		})
		ui.Text(c, i18n.T("proxy.empty.title")).FontSize(16).Bold()
		ui.Paragraph(c, i18n.Tf("proxy.empty.desc", "port", strconv.Itoa(f.cfg().Port)), 4).
			FontSize(12).Muted().Width(520)
		ui.Text(c, i18n.T("proxy.empty.systemProxyHint")).FontSize(11).Muted()
	})
}
