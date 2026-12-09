package env

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"
	"github.com/vivaui/viva/ui/tag"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 页面 tab 索引。
const (
	tabJDK = iota
	tabNode
	tabRuntimes
	tabPath
	tabHosts
	tabBackups
)

// Deps 是环境变量页的依赖。
type Deps struct {
	I18n *kit.I18n
	// Store 是环境变量存储；为 nil 时用 PlatformStore。
	Store Store
	// Backups 是快照目录；为 nil 时快照功能不可用。
	Backups *BackupStore
	// HomeDir 是 .npmrc 与用户级扫描的根；为空时用 os.UserHomeDir。
	HomeDir string
	// Cfg 用于持久化手动添加的 JDK；可为 nil（测试）。
	Cfg *core.Config
	// SaveConfig 落盘配置；为 nil 时手动添加只在本次运行有效。
	SaveConfig func() error
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
}

// Feature 是环境变量页。字段只在窗口线程读写。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	tab    int
	loaded bool
	busy   atomic.Bool

	// 环境快照。
	elevated   bool
	vars       map[string]string
	javaHome   platform.EnvVar
	pathUser   platform.EnvVar
	pathSystem platform.EnvVar
	pnpmHome   platform.EnvVar

	// Hosts。
	hostsPath     string
	hostsText     string
	hostsOriginal string
	hostsWritable bool
	hostsLoaded   bool

	// JDK。
	jdks          []JDK
	jdkRoots      []jdkRoot // 仅测试注入；nil 时按平台约定扫描
	activeJDK     string    // 当前实际使用的 JDK 根目录
	activeJDKFrom string    // path / javaHome
	jdkList       ui.ListState
	addJDKOpen    bool
	addJDKText    string
	addJDKErr     string
	switchOpen    bool
	switchJDK     JDK

	// Python / Go / Maven 的版本与路径信息。
	runtimes []runtimeInfo

	// Node。
	npmrc              *Npmrc
	npmPrefix          string
	npmCache           string
	pnpmEdit           string
	nodeSaveOpen       bool
	nodeNextNpmContent string
	nodeNextPnpm       string
	nodeNextPath       string
	nodeNpmChanged     bool
	nodePnpmChanged    bool
	nodePathChanged    bool
	nodePathExpandable bool

	// Path。
	pathScope    platform.EnvScope
	pathEntries  []string
	pathOriginal []string
	pathList     ui.ListState
	newEntry     string
	pathSaveOpen bool

	// 备份。
	backups       []Snapshot
	backupList    ui.ListState
	restoreOpen   bool
	restoreTarget Snapshot

	// 错误与反馈。
	err     string
	toaster ui.Toaster
	notice  *alert.Alert
	// needReload 标记动作成功后需要刷新缓存。
	needReload bool
}

// New 构造环境变量页。
func New(d Deps) *Feature {
	return &Feature{deps: d, notice: alert.New(), vars: map[string]string{}}
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "env" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.env") }

// OnShow 在页面被切到时刷新一次。
//
// 首次显示时 View 还没跑、拿不到 Application，交给 View 触发异步加载，
// 避免在窗口线程上同步扫目录。
func (f *Feature) OnShow() {
	if f.loaded {
		f.reload()
	}
}

// OnHide 在页面被切走时什么也不做：本页没有后台轮询。
func (f *Feature) OnHide() {}

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.reload()
	}
	i18n := f.deps.I18n

	f.errorBar(c)

	tabs := []int{tabJDK, tabNode, tabRuntimes, tabPath, tabHosts, tabBackups}
	ui.Tabs(c, &f.tab, tabs, func(v int) string {
		switch v {
		case tabNode:
			return i18n.T("env.tab.node")
		case tabRuntimes:
			return i18n.T("env.tab.runtimes")
		case tabPath:
			return i18n.T("env.tab.path")
		case tabHosts:
			return i18n.T("env.tab.hosts")
		case tabBackups:
			return i18n.T("env.tab.backups")
		}
		return i18n.T("env.tab.jdk")
	}).Line()

	switch f.tab {
	case tabNode:
		f.nodeView(c)
	case tabRuntimes:
		f.runtimesView(c)
	case tabPath:
		f.pathView(c)
	case tabHosts:
		f.hostsView(c)
	case tabBackups:
		f.backupView(c)
	default:
		f.jdkView(c)
	}

	// 弹窗与 Toast 声明在最后：它们自带层级。
	f.addJDKDialog(c)
	f.switchJDKDialog(c)
	f.nodeSaveDialog(c)
	f.pathSaveDialog(c)
	f.restoreDialog(c)
	ui.Toasts(c, &f.toaster)

	if f.needReload {
		f.needReload = false
		f.reload()
	}
}

// store 返回环境变量存储；测试注入的优先。
func (f *Feature) store() Store {
	if f.deps.Store != nil {
		return f.deps.Store
	}
	return PlatformStore{}
}

func (f *Feature) homeDir() string {
	if f.deps.HomeDir != "" {
		return f.deps.HomeDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// reload 读取全部环境状态。有窗口时走 goroutine + Post；没有窗口（测试）时同步。
func (f *Feature) reload() {
	if !f.busy.CompareAndSwap(false, true) {
		return
	}
	if f.app == nil {
		f.applyLoaded(f.collect())
		return
	}
	go func() {
		st := f.collect()
		f.post(func() { f.applyLoaded(st) })
	}()
}

// loadState 是一次读取的结果。
type loadState struct {
	elevated      bool
	vars          map[string]string
	javaHome      platform.EnvVar
	pathUser      platform.EnvVar
	pathSystem    platform.EnvVar
	pnpmHome      platform.EnvVar
	hostsPath     string
	hostsText     string
	hostsWritable bool
	jdks          []JDK
	activeJDK     string
	activeJDKFrom string
	runtimes      []runtimeInfo
	npm           *Npmrc
	backups       []Snapshot
	errs          []string
}

// collect 读取环境变量、JDK、.npmrc 与快照。
func (f *Feature) collect() loadState {
	store := f.store()
	st := loadState{
		elevated: store.Elevated(),
		vars:     collectVars(store),
	}
	read := func(scope platform.EnvScope, name string) platform.EnvVar {
		v, err := store.Read(scope, name)
		if err != nil {
			st.errs = append(st.errs, kit.Humanize(err))
		}
		return v
	}
	st.javaHome = read(platform.EnvUser, "JAVA_HOME")
	st.pnpmHome = read(platform.EnvUser, "PNPM_HOME")
	st.pathUser = read(platform.EnvUser, pathVariableName())
	st.pathSystem = read(platform.EnvSystem, pathVariableName())
	roots := f.jdkRoots
	if roots == nil {
		roots = jdkRoots(runtime.GOOS, f.homeDir())
	}
	st.jdks = scanJDKsWithRoots(runtime.GOOS, st.javaHome.Value, f.manualJDKs(), roots)
	javaHome := st.javaHome.Value
	if !st.javaHome.Missing && javaHome != "" {
		javaHome = store.Expand(javaHome, st.vars)
	}
	st.activeJDK, st.activeJDKFrom = detectActiveJDK(javaHome)
	st.hostsPath = hostsFilePath()
	if raw, err := os.ReadFile(st.hostsPath); err == nil {
		st.hostsText = string(raw)
	} else if !os.IsNotExist(err) {
		st.errs = append(st.errs, kit.Humanize(err))
	}
	st.hostsWritable = probeHostsWritable(st.hostsPath)
	st.runtimes = collectRuntimes()

	npm, err := loadNpmrc(filepath.Join(f.homeDir(), ".npmrc"))
	if err != nil {
		st.errs = append(st.errs, kit.Humanize(err))
	}
	st.npm = npm

	if f.deps.Backups != nil {
		list, err := f.deps.Backups.List()
		if err != nil {
			st.errs = append(st.errs, kit.Humanize(err))
		}
		st.backups = list
	}
	return st
}

// applyLoaded 把读取结果写回 model（窗口线程）。
func (f *Feature) applyLoaded(st loadState) {
	f.busy.Store(false)
	f.loaded = true
	f.elevated = st.elevated
	f.vars = st.vars
	f.javaHome = st.javaHome
	f.pathUser = st.pathUser
	f.pathSystem = st.pathSystem
	f.pnpmHome = st.pnpmHome
	f.hostsPath = st.hostsPath
	f.hostsWritable = st.hostsWritable
	// 有未保存修改时不要用磁盘内容覆盖编辑区。
	if !f.hostsLoaded || !f.hostsEdited() {
		f.hostsText = st.hostsText
		f.hostsOriginal = st.hostsText
	}
	f.hostsLoaded = true
	f.jdks = st.jdks
	f.activeJDK = st.activeJDK
	f.activeJDKFrom = st.activeJDKFrom
	f.runtimes = st.runtimes
	f.npmrc = st.npm
	f.npmPrefix = st.npm.Prefix
	f.npmCache = st.npm.Cache
	f.pnpmEdit = st.pnpmHome.Value
	f.backups = st.backups
	f.err = strings.Join(st.errs, " · ")
	f.resetPathDraft()
	f.invalidate()
}

// resetPathDraft 把当前作用域的 Path 原文拆成可编辑草稿。
func (f *Feature) resetPathDraft() {
	raw := f.rawPathFor(f.pathScope)
	sep := f.store().Separator()
	// 载入即去重：重复条目本来就不会改变语义，留着只会让列表变长。
	entries := dedupePathList(splitPathList(raw, sep), runtime.GOOS == "windows")
	f.pathOriginal = entries
	f.pathEntries = append([]string(nil), entries...)
}

// manualJDKs 返回配置里持久化的手动 JDK 目录。
func (f *Feature) manualJDKs() []string {
	if f.deps.Cfg == nil {
		return nil
	}
	return f.deps.Cfg.Env.ManualJDKs
}

func (f *Feature) rawPathFor(scope platform.EnvScope) string {
	if scope == platform.EnvSystem {
		return f.pathSystem.Value
	}
	return f.pathUser.Value
}

func (f *Feature) pathVarFor(scope platform.EnvScope) platform.EnvVar {
	if scope == platform.EnvSystem {
		return f.pathSystem
	}
	return f.pathUser
}

func dashText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// pathVariableName 返回平台上的 Path 变量名（Windows 注册表为 Path）。
func pathVariableName() string {
	if runtime.GOOS == "windows" {
		return "Path"
	}
	return "PATH"
}

// invalidate 请求重绘。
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

// fail 记录一条人话错误。
func (f *Feature) fail(err error) {
	if err == nil {
		return
	}
	f.err = kit.Humanize(err)
	f.invalidate()
}

// failMsg 记录一条已经本地化好的错误。
func (f *Feature) failMsg(msg string) {
	f.err = msg
	f.invalidate()
}

// errorBar 是页面顶部的错误条，带「复制详情」。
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

// saveSnapshot 写一份快照；没有配置快照目录时返回错误（宁可拒绝写入）。
func (f *Feature) saveSnapshot(s Snapshot) error {
	if f.deps.Backups == nil {
		return fmt.Errorf("快照目录未配置")
	}
	_, err := f.deps.Backups.Save(s)
	return err
}

// snapshotForEnv 构造环境变量快照。
func (f *Feature) snapshotForEnv(scope platform.EnvScope, name string, old platform.EnvVar, newValue string, expandable bool, note string) Snapshot {
	return Snapshot{
		Scope:      scope.String(),
		Variable:   name,
		OldValue:   old.Value,
		OldMissing: old.Missing,
		Expandable: expandable,
		NewValue:   newValue,
		Note:       note,
	}
}

// pathExpandable 决定快照里旧值的类型：旧值有类型就沿用，否则 Windows 用可展开类型。
func pathExpandable(old platform.EnvVar) bool {
	if old.Missing {
		return runtime.GOOS == "windows"
	}
	return old.Expandable
}

// writePathExpandable 决定写回 Path 的类型。
//
// 新值里带 %VAR% 时必须写 REG_EXPAND_SZ，否则变量不会被展开；
// 不带变量时沿用旧类型，别把用户的普通字符串悄悄改成可展开类型。
func writePathExpandable(old platform.EnvVar, newRaw string) bool {
	if runtime.GOOS == "windows" {
		if strings.Contains(newRaw, "%") {
			return true
		}
		return pathExpandable(old)
	}
	return false
}

// ---------------------------------------------------------------------------
// JDK
// ---------------------------------------------------------------------------

// jdkView 是 JDK 候选列表。
func (f *Feature) jdkView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		label := i18n.Tf("env.jdk.current", "path", dashText(f.javaHome.Value, i18n.T("env.jdk.none")))
		if f.activeJDKFrom == "path" && f.activeJDK != "" {
			label = i18n.Tf("env.jdk.activeJava", "path", f.activeJDK)
			if f.javaHome.Value != "" {
				label += " · " + i18n.Tf("env.jdk.current", "path", f.javaHome.Value)
			}
		} else if f.activeJDK != "" {
			label = i18n.Tf("env.jdk.current", "path", f.activeJDK)
		}
		ui.Text(c, label).FontSize(11).Muted().Ellipsis().Grow(1)
		if ui.Button(c, i18n.T("env.jdk.rescan")).Outline().Clicked() {
			f.reload()
		}
		if ui.Button(c, i18n.T("env.jdk.add")).Outline().Clicked() {
			f.addJDKOpen = true
			f.addJDKText = ""
			f.addJDKErr = ""
		}
	})

	if f.busy.Load() && len(f.jdks) == 0 {
		ui.Row(c).Grow(1).FillWidth().Center().Gap(10).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.T("env.jdk.scanning")).FontSize(12).Muted()
		})
		return
	}
	if len(f.jdks) == 0 {
		empty.View(c, empty.Spec{
			Icon:        kit.IconEmptyInbox,
			Boxed:       true,
			Title:       i18n.T("env.jdk.empty"),
			Description: i18n.T("env.jdk.emptyHint"),
		}, nil).Grow(1).FillWidth()
		return
	}

	ui.List(c, &f.jdkList, len(f.jdks), func(row ui.ListRow) {
		f.jdkRow(row)
	}).Grow(1).FillWidth()
}

// runtimesView 展示 Python / Go / Maven 的版本与安装路径。
func (f *Feature) runtimesView(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("env.runtime.hint")).FontSize(10).Muted().Grow(1)
		if ui.Button(c, i18n.T("env.runtime.rescan")).Outline().Clicked() {
			f.reload()
		}
	})
	ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(10).Children(func() {
			if f.busy.Load() && len(f.runtimes) == 0 {
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Spinner(c)
					ui.Text(c, i18n.T("env.jdk.scanning")).FontSize(11).Muted()
				})
				return
			}
			for _, rt := range f.runtimes {
				f.runtimeCard(c, rt)
			}
		})
	})
}

func (f *Feature) runtimeCard(c ui.C, rt runtimeInfo) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("env.runtime." + rt.Name)
	ui.Column(cc).FillWidth().Pad(12).Radius(8).Gap(4).Background(theme.Card).Children(func() {
		ui.Row(cc).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(cc, rt.Name).FontSize(13).Bold()
			if rt.Found && rt.Version != "" {
				ui.Text(cc, rt.Version).FontSize(11).Muted().Grow(1).Ellipsis()
			} else {
				ui.Text(cc, i18n.T("env.runtime.missing")).FontSize(11).Muted().Grow(1)
			}
		})
		if rt.Path != "" {
			ui.Text(cc, i18n.T("env.runtime.path")+"："+rt.Path).FontSize(10).Muted().Ellipsis()
		}
		if details := runtimeDetails(rt.Output, rt.Version); details != "" {
			ui.Wrap(cc, details).FontSize(10).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
		} else if !rt.Found {
			ui.Text(cc, i18n.T("env.runtime.missingHint")).FontSize(10).Muted()
		}
	})
}

// jdkRow 是候选 JDK 的一行。
func (f *Feature) jdkRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.jdks) {
		return
	}
	jdk := f.jdks[row.Index]
	i18n := f.deps.I18n
	current := f.isCurrentJDK(jdk)
	active := f.isActiveJDK(jdk)

	row.Element.PadX(10).PadY(9).Gap(10).Items(ui.Center)
	if current || active {
		row.Element.Background(row.C.Theme().Secondary)
	}
	row.Element.Children(func() {
		ui.Column(row.C).Grow(1).Gap(3).Children(func() {
			ui.Row(row.C).Gap(8).Items(ui.Center).Children(func() {
				version := jdk.Version
				if version == "" {
					version = i18n.T("env.jdk.unknownVersion")
				}
				ui.Text(row.C, version).FontSize(13).Bold()
				if active {
					ui.Badge(row.C, i18n.T("env.jdk.currentBadge")).Width(48)
				} else if current {
					ui.Badge(row.C, i18n.T("env.jdk.homeBadge")).Width(86)
				}
				ui.Text(row.C, jdk.Source).FontSize(10).Muted()
			})
			ui.Text(row.C, jdk.Home).FontSize(11).Muted().Ellipsis()
			if output := strings.TrimSpace(jdk.VersionOutput); output != "" {
				ui.Wrap(row.C, output).FontSize(10).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
			}
		})
		btn := ui.Button(row.C, i18n.T("env.jdk.switch")).Outline().Small()
		if current {
			btn = btn.Disabled(true)
		}
		if btn.Clicked() && !current {
			f.switchJDK = jdk
			f.switchOpen = true
		}
	})
}

// isActiveJDK 判断候选是否为系统当前实际使用的 JDK（PATH 中的 java）。
func (f *Feature) isActiveJDK(jdk JDK) bool {
	if f.activeJDK == "" {
		return false
	}
	return normalizePathKey(f.activeJDK, runtime.GOOS) == normalizePathKey(jdk.Home, runtime.GOOS)
}

// isCurrentJDK 判断候选是否为当前 JAVA_HOME。
func (f *Feature) isCurrentJDK(jdk JDK) bool {
	if f.javaHome.Missing || f.javaHome.Value == "" {
		return false
	}
	expanded := f.store().Expand(f.javaHome.Value, f.vars)
	return normalizePathKey(expanded, runtime.GOOS) == normalizePathKey(jdk.Home, runtime.GOOS)
}

// addJDKDialog 是手动添加 JDK 的弹窗。
func (f *Feature) addJDKDialog(c ui.C) {
	if !f.addJDKOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.addJDKOpen, i18n.T("env.jdk.addTitle"), ui.ModalSpec{Width: 560},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.T("env.jdk.addHint")).FontSize(11).Muted()
				ui.TextField(c, &f.addJDKText, "", i18n.T("env.jdk.addPlaceholder")).FillWidth()
				if f.addJDKErr != "" {
					ui.Text(c, f.addJDKErr).FontSize(11).Muted()
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.addJDKOpen = false
			}
			if ui.Button(c, i18n.T("env.jdk.add")).Outline().Clicked() {
				f.addJDK()
			}
		})
}

// addJDK 校验并加入候选列表（不立即切换）。
func (f *Feature) addJDK() {
	jdk, ok := inspectJDK(f.addJDKText, runtime.GOOS)
	if !ok {
		f.addJDKErr = f.deps.I18n.T("env.jdk.notJDK")
		return
	}
	jdk.VersionOutput = versionOutput(jdk, runtime.GOOS)
	key := normalizePathKey(jdk.Home, runtime.GOOS)
	for _, existing := range f.jdks {
		if normalizePathKey(existing.Home, runtime.GOOS) == key {
			f.addJDKOpen = false
			return
		}
	}
	jdk.Source = "manual"
	f.jdks = append(f.jdks, jdk)
	f.addJDKOpen = false
	// 手动添加要能跨重启保留，否则下次扫描又消失了。
	if f.deps.Cfg != nil {
		f.deps.Cfg.Env.ManualJDKs = append(f.deps.Cfg.Env.ManualJDKs, jdk.Home)
		f.deps.Cfg.Env = f.deps.Cfg.Env.WithDefaults()
		if f.deps.SaveConfig != nil {
			if err := f.deps.SaveConfig(); err != nil {
				f.fail(err)
			}
		}
	}
	f.toaster.Show(f.deps.I18n.T("env.jdk.added"), "", ui.ToastSuccess)
	f.invalidate()
}

// switchJDKDialog 是切换 JDK 的确认框：展示 JAVA_HOME 的旧值 → 新值。
func (f *Feature) switchJDKDialog(c ui.C) {
	if !f.switchOpen {
		return
	}
	i18n := f.deps.I18n
	oldValue := f.javaHome.Value
	if oldValue == "" {
		oldValue = i18n.T("env.diff.none")
	}
	ui.Modal(c, &f.switchOpen, i18n.T("env.jdk.switchTitle"), ui.ModalSpec{Width: 680},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.T("env.jdk.switchBody")).FontSize(12)
				f.diffLine(c, "JAVA_HOME", oldValue, f.switchJDK.Home)
				f.diffLine(c, i18n.T("env.jdk.pathEntry"), f.currentPathHead(), javaBinEntry(f.switchJDK.Home))
				ui.Text(c, i18n.T("env.jdk.useAdminHint")).FontSize(11).Muted()
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.switchOpen = false
			}
			if ui.Button(c, i18n.T("env.jdk.confirm")).Outline().Clicked() {
				f.applySwitchJDK()
			}
		})
}

// currentPathHead 返回用户 Path 的第一条，仅用于 diff 展示。
func (f *Feature) currentPathHead() string {
	entries := splitPathList(f.pathUser.Value, f.store().Separator())
	if len(entries) == 0 {
		return f.deps.I18n.T("env.diff.none")
	}
	return entries[0]
}

// javaBinEntry 返回 JDK 的 bin 在 Path 里的写法。
//
// Windows 用 %JAVA_HOME%\bin：切换 JDK 只需要改 JAVA_HOME，Path 条目不必跟着变。
func javaBinEntry(home string) string {
	if runtime.GOOS == "windows" {
		return `%JAVA_HOME%\bin`
	}
	return filepath.Join(home, "bin")
}

// applySwitchJDK 写快照并切换 JAVA_HOME / Path。
func (f *Feature) applySwitchJDK() {
	store := f.store()
	jdk := f.switchJDK
	sep := store.Separator()
	caseInsensitive := runtime.GOOS == "windows"

	oldJava := f.javaHome
	oldPath := f.pathUser
	binEntry := javaBinEntry(jdk.Home)

	entries := splitPathList(oldPath.Value, sep)
	oldBin := ""
	if !oldJava.Missing && oldJava.Value != "" {
		oldBin = filepath.Join(store.Expand(oldJava.Value, f.vars), "bin")
	}
	kept := make([]string, 0, len(entries)+1)
	for _, entry := range entries {
		if containsEntry([]string{entry}, binEntry, caseInsensitive) {
			continue
		}
		if oldBin != "" {
			expanded := filepath.Clean(store.Expand(entry, f.vars))
			same := expanded == filepath.Clean(oldBin)
			if runtime.GOOS == "windows" {
				same = strings.EqualFold(expanded, filepath.Clean(oldBin))
			}
			if same {
				continue
			}
		}
		kept = append(kept, entry)
	}
	newEntries := append([]string{binEntry}, kept...)
	newPath := joinPathList(newEntries, sep)

	if err := f.saveSnapshot(f.snapshotForEnv(platform.EnvUser, "JAVA_HOME", oldJava, jdk.Home, false, "switch jdk")); err != nil {
		f.fail(err)
		return
	}
	if err := f.saveSnapshot(f.snapshotForEnv(platform.EnvUser, pathVariableName(), oldPath, newPath, pathExpandable(oldPath), "switch jdk path")); err != nil {
		f.fail(err)
		return
	}

	if err := store.Write(platform.EnvUser, "JAVA_HOME", jdk.Home, false); err != nil {
		f.switchOpen = false
		f.fail(err)
		return
	}
	writeExpand := writePathExpandable(oldPath, newPath)
	if err := store.Write(platform.EnvUser, pathVariableName(), newPath, writeExpand); err != nil {
		// 第二笔失败时把 JAVA_HOME 恢复，别留下「JAVA_HOME 指向新 JDK、Path 却没变」的半截状态。
		_ = restoreEnv(store, platform.EnvUser, "JAVA_HOME", oldJava)
		f.switchOpen = false
		f.fail(err)
		return
	}

	f.switchOpen = false
	f.toaster.Show(f.deps.I18n.Tf("env.jdk.switched", "version", jdk.Version), "", ui.ToastSuccess)
	f.needReload = true
	f.invalidate()
}

// restoreEnv 把旧值写回（旧值不存在则删除）。
func restoreEnv(store Store, scope platform.EnvScope, name string, old platform.EnvVar) error {
	if old.Missing {
		return store.Delete(scope, name)
	}
	return store.Write(scope, name, old.Value, old.Expandable)
}

// ---------------------------------------------------------------------------
// Node
// ---------------------------------------------------------------------------

// nodeView 是 .npmrc 与 PNPM_HOME 的表单。
func (f *Feature) nodeView(c ui.C) {
	i18n := f.deps.I18n

	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(14).Children(func() {
			ui.Text(c, i18n.T("env.node.npmrcHint")).FontSize(11).Muted()
			f.labeledField(c, i18n.T("env.node.prefix"), &f.npmPrefix, i18n.T("env.node.pathPlaceholder"))
			f.labeledField(c, i18n.T("env.node.cache"), &f.npmCache, i18n.T("env.node.pathPlaceholder"))

			ui.Divider(c)

			ui.Text(c, i18n.T("env.node.pnpmTitle")).FontSize(13).Bold()
			f.labeledField(c, i18n.T("env.node.pnpmHome"), &f.pnpmEdit, i18n.T("env.node.pathPlaceholder"))
			ui.Text(c, i18n.T("env.node.pnpmHomeHint")).FontSize(11).Muted()

			bin := strings.TrimSpace(f.pnpmEdit)
			if bin == "" {
				bin = strings.TrimSpace(f.npmPrefix)
			}
			if bin == "" {
				bin = i18n.T("env.node.pnpmBinUnset")
			}
			ui.Text(c, i18n.Tf("env.node.pnpmBin", "path", bin)).FontSize(11).Muted()

			ui.Row(c).FillWidth().Gap(8).Children(func() {
				if ui.Button(c, i18n.T("env.node.save")).Outline().Clicked() {
					f.askSaveNode()
				}
			})
		})
	})
}

// labeledField 是「标签 + 输入框」的一组。
func (f *Feature) labeledField(c ui.C, label string, value *string, placeholder string) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		ui.TextField(c, value, "", placeholder).FillWidth()
	})
}

// askSaveNode 计算改动，没变化就提示，有变化则弹 diff 确认。
func (f *Feature) askSaveNode() {
	if f.npmrc == nil {
		return
	}
	next := *f.npmrc
	next.Lines = append([]string(nil), f.npmrc.Lines...)
	next.Set("prefix", f.npmPrefix)
	next.Set("cache", f.npmCache)

	oldContent := f.npmrc.Content()
	newContent := next.Content()
	pnpm := strings.TrimSpace(f.pnpmEdit)

	pathRaw, pathChanged, pathExpand := f.nextPathWithPnpm(pnpm)

	changed := newContent != oldContent || pnpm != f.pnpmHome.Value || pathChanged
	if !changed {
		f.toaster.Show(f.deps.I18n.T("env.noChanges"), "", ui.ToastInfo)
		return
	}

	f.nodeNextNpmContent = newContent
	f.nodeNextPnpm = pnpm
	f.nodeNextPath = pathRaw
	f.nodeNpmChanged = newContent != oldContent
	f.nodePnpmChanged = pnpm != f.pnpmHome.Value
	f.nodePathChanged = pathChanged
	f.nodePathExpandable = pathExpand
	f.nodeSaveOpen = true
}

// nextPathWithPnpm 在 PNPM_HOME 非空且 Path 还没有该目录时返回新 Path。
func (f *Feature) nextPathWithPnpm(pnpm string) (string, bool, bool) {
	raw := f.pathUser.Value
	if pnpm == "" {
		return raw, false, pathExpandable(f.pathUser)
	}
	entry := pnpmPathEntry()
	entries := splitPathList(raw, f.store().Separator())
	if containsEntry(entries, entry, runtime.GOOS == "windows") {
		return raw, false, pathExpandable(f.pathUser)
	}
	entries = append([]string{entry}, entries...)
	raw = joinPathList(entries, f.store().Separator())
	return raw, true, writePathExpandable(f.pathUser, raw)
}

// pnpmPathEntry 是 PNPM_HOME 在 Path 里的写法。
func pnpmPathEntry() string {
	if runtime.GOOS == "windows" {
		return `%PNPM_HOME%`
	}
	return "$PNPM_HOME"
}

// nodeSaveDialog 是 Node 改动的 diff 确认。
func (f *Feature) nodeSaveDialog(c ui.C) {
	if !f.nodeSaveOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.nodeSaveOpen, i18n.T("env.node.saveTitle"), ui.ModalSpec{Width: 720, Height: 420},
		func() {
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					if f.nodeNpmChanged {
						ui.Text(c, i18n.T("env.node.npmrcChanged")).FontSize(12)
						f.diffLine(c, "prefix", f.npmrc.Prefix, f.npmPrefix)
						f.diffLine(c, "cache", f.npmrc.Cache, f.npmCache)
					}
					if f.nodePnpmChanged {
						f.diffLine(c, "PNPM_HOME", f.pnpmHome.Value, f.nodeNextPnpm)
					}
					if f.nodePathChanged {
						f.diffLine(c, pathVariableName(), f.pathUser.Value, f.nodeNextPath)
					}
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.nodeSaveOpen = false
			}
			if ui.Button(c, i18n.T("env.node.save")).Outline().Clicked() {
				f.applyNode()
			}
		})
}

// applyNode 按「文件 → PNPM_HOME → Path」的顺序写快照与值。
func (f *Feature) applyNode() {
	store := f.store()
	if f.nodeNpmChanged {
		if err := f.saveSnapshot(Snapshot{
			Scope: "npmrc", Variable: "npmrc", FilePath: f.npmrc.Path,
			OldValue: f.npmrc.Content(), OldMissing: !f.npmrc.Exists,
			NewValue: f.nodeNextNpmContent, Note: "npmrc prefix/cache",
		}); err != nil {
			f.fail(err)
			return
		}
		if err := writeNpmrc(f.npmrc.Path, f.nodeNextNpmContent); err != nil {
			f.nodeSaveOpen = false
			f.fail(err)
			return
		}
	}
	if f.nodePnpmChanged {
		if err := f.saveSnapshot(f.snapshotForEnv(platform.EnvUser, "PNPM_HOME", f.pnpmHome, f.nodeNextPnpm, pathExpandable(f.pnpmHome), "pnpm home")); err != nil {
			f.fail(err)
			return
		}
		if err := store.Write(platform.EnvUser, "PNPM_HOME", f.nodeNextPnpm, false); err != nil {
			f.nodeSaveOpen = false
			f.fail(err)
			return
		}
	}
	if f.nodePathChanged {
		if err := f.saveSnapshot(f.snapshotForEnv(platform.EnvUser, pathVariableName(), f.pathUser, f.nodeNextPath, f.nodePathExpandable, "pnpm path")); err != nil {
			f.fail(err)
			return
		}
		if err := store.Write(platform.EnvUser, pathVariableName(), f.nodeNextPath, f.nodePathExpandable); err != nil {
			f.nodeSaveOpen = false
			f.fail(err)
			return
		}
	}

	f.nodeSaveOpen = false
	f.toaster.Show(f.deps.I18n.T("env.node.saved"), "", ui.ToastSuccess)
	f.needReload = true
	f.invalidate()
}

// ---------------------------------------------------------------------------
// Path
// ---------------------------------------------------------------------------

// pathView 是用户/系统 Path 编辑器。
func (f *Feature) pathView(c ui.C) {
	i18n := f.deps.I18n
	readOnly := f.pathScope == platform.EnvSystem && !f.elevated

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(6).Gap(10).Items(ui.Center).Children(func() {
		scope := f.pathScope.String()
		choices := []string{platform.EnvUser.String(), platform.EnvSystem.String()}
		if ui.Choice(c, &scope, choices, func(v string) string {
			if v == platform.EnvSystem.String() {
				return i18n.T("env.path.scopeSystem")
			}
			return i18n.T("env.path.scopeUser")
		}).Changed() {
			if scope == platform.EnvSystem.String() {
				f.setPathScope(platform.EnvSystem)
			} else {
				f.setPathScope(platform.EnvUser)
			}
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("env.path.refresh")).Outline().Small().Clicked() {
			f.reload()
		}
		save := ui.Button(c, i18n.T("env.path.save")).Outline().Small()
		if readOnly || !f.pathDirty() {
			save = save.Disabled(true)
		}
		if save.Clicked() && !readOnly {
			f.pathSaveOpen = true
		}
	})

	if readOnly {
		ui.Text(c, i18n.T("env.path.readOnly")).FontSize(11).Muted().PadX(kit.PagePad).PadBottom(6)
	}

	ui.Row(c).FillWidth().PadX(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		field := ui.TextField(c, &f.newEntry, "", i18n.T("env.path.addPlaceholder")).FillWidth().Grow(1)
		add := ui.Button(c, i18n.T("env.path.add")).Outline().Small()
		submitted := field.Submitted()
		if readOnly {
			add = add.Disabled(true)
		}
		if (submitted || add.Clicked()) && !readOnly {
			f.addPathEntry()
		}
	})

	if len(f.pathEntries) == 0 {
		empty.View(c, empty.Spec{
			Icon:  kit.IconEmptyInbox,
			Boxed: true,
			Title: i18n.T("env.path.empty"),
		}, nil).Grow(1).FillWidth().PadX(kit.PagePad)
		return
	}

	ui.List(c, &f.pathList, len(f.pathEntries), func(row ui.ListRow) {
		f.pathRow(row, readOnly)
	}).Grow(1).FillWidth()
}

// setPathScope 切换作用域并重置草稿。
func (f *Feature) setPathScope(scope platform.EnvScope) {
	if f.pathScope == scope {
		return
	}
	f.pathScope = scope
	f.newEntry = ""
	f.resetPathDraft()
	f.invalidate()
}

// pathDirty 报告草稿是否与已保存的值不同。
func (f *Feature) pathDirty() bool {
	sep := f.store().Separator()
	return joinPathList(f.pathEntries, sep) != joinPathList(f.pathOriginal, sep)
}

// addPathEntry 把输入框内容追加到草稿。
func (f *Feature) addPathEntry() {
	entry := cleanPathEntry(f.newEntry)
	if entry == "" {
		return
	}
	if containsEntry(f.pathEntries, entry, runtime.GOOS == "windows") {
		f.toaster.Show(f.deps.I18n.T("env.path.duplicate"), "", ui.ToastInfo)
		return
	}
	f.pathEntries = append(f.pathEntries, entry)
	f.newEntry = ""
	f.invalidate()
}

// pathRow 是 Path 的一条目。
func (f *Feature) pathRow(row ui.ListRow, readOnly bool) {
	if row.Index < 0 || row.Index >= len(f.pathEntries) {
		return
	}
	idx := row.Index
	value := f.pathEntries[idx]
	expanded := f.store().Expand(value, f.vars)
	exists := pathEntryExists(expanded)
	i18n := f.deps.I18n

	row.Element.PadX(10).PadY(7).Gap(8).Items(ui.Center)
	row.Element.Children(func() {
		ui.Text(row.C, fmt.Sprintf("%d", idx+1)).FontSize(11).Muted().Width(24)
		ui.Column(row.C).Grow(1).Gap(3).Children(func() {
			field := ui.TextField(row.C, &f.pathEntries[idx], "", "")
			if readOnly {
				field = field.ReadOnly(true)
			}
			field.FillWidth()
			ui.Row(row.C).Gap(6).Items(ui.Center).Children(func() {
				if !exists {
					tag.View(row.C, i18n.T("env.path.invalid"), tag.Spec{
						Status: ui.StatusDanger, Outlined: true, Size: tag.Small,
					})
				}
				if expanded != cleanPathEntry(value) {
					ui.Text(row.C, expanded).FontSize(10).Muted().Ellipsis()
				}
			})
		})

		up := ui.Button(row.C, i18n.T("env.path.up")).Icon(kit.IconActionUp).Ghost().Small().IconOnly()
		if readOnly || idx == 0 {
			up = up.Disabled(true)
		}
		if up.Tooltip(i18n.T("env.path.up")).Clicked() {
			f.movePathEntry(idx, -1)
		}

		down := ui.Button(row.C, i18n.T("env.path.down")).Icon(kit.IconActionDown).Ghost().Small().IconOnly()
		if readOnly || idx == len(f.pathEntries)-1 {
			down = down.Disabled(true)
		}
		if down.Tooltip(i18n.T("env.path.down")).Clicked() {
			f.movePathEntry(idx, 1)
		}

		del := ui.Button(row.C, i18n.T("env.path.delete")).Icon(kit.IconActionDelete).Ghost().Small().IconOnly()
		if readOnly {
			del = del.Disabled(true)
		}
		if del.Tooltip(i18n.T("env.path.delete")).Clicked() {
			f.removePathEntry(idx)
		}
	})
}

// movePathEntry 上移/下移一条。
func (f *Feature) movePathEntry(idx, delta int) {
	next := idx + delta
	if next < 0 || next >= len(f.pathEntries) {
		return
	}
	f.pathEntries[idx], f.pathEntries[next] = f.pathEntries[next], f.pathEntries[idx]
	f.invalidate()
}

// removePathEntry 删除一条。
func (f *Feature) removePathEntry(idx int) {
	if idx < 0 || idx >= len(f.pathEntries) {
		return
	}
	f.pathEntries = append(f.pathEntries[:idx], f.pathEntries[idx+1:]...)
	f.invalidate()
}

// pathSaveDialog 是 Path 改动的 diff 确认。
func (f *Feature) pathSaveDialog(c ui.C) {
	if !f.pathSaveOpen {
		return
	}
	i18n := f.deps.I18n
	sep := f.store().Separator()
	oldRaw := f.rawPathFor(f.pathScope)
	newRaw := joinPathList(f.pathEntries, sep)
	added, removed := diffEntries(splitPathList(oldRaw, sep), f.pathEntries, runtime.GOOS == "windows")

	ui.Modal(c, &f.pathSaveOpen, i18n.T("env.path.saveTitle"), ui.ModalSpec{Width: 760, Height: 420},
		func() {
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					if len(added) == 0 && len(removed) == 0 {
						ui.Text(c, i18n.T("env.path.reordered")).FontSize(12)
					}
					for _, entry := range added {
						ui.Text(c, "+ "+entry).FontSize(11)
					}
					for _, entry := range removed {
						ui.Text(c, "- "+entry).FontSize(11)
					}
					ui.Divider(c)
					ui.Text(c, i18n.T("env.diff.new")).FontSize(11).Muted()
					ui.Text(c, newRaw).FontSize(11)
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.pathSaveOpen = false
			}
			if ui.Button(c, i18n.T("env.path.save")).Outline().Clicked() {
				f.applyPath()
			}
		})
}

// applyPath 写快照并保存 Path。
func (f *Feature) applyPath() {
	if f.pathScope == platform.EnvSystem && !f.elevated {
		f.pathSaveOpen = false
		f.failMsg(f.deps.I18n.T("env.path.needAdmin"))
		return
	}
	old := f.pathVarFor(f.pathScope)
	sep := f.store().Separator()
	newRaw := joinPathList(f.pathEntries, sep)
	if newRaw == joinPathList(f.pathOriginal, sep) {
		f.pathSaveOpen = false
		return
	}
	if err := f.saveSnapshot(f.snapshotForEnv(f.pathScope, pathVariableName(), old, newRaw, pathExpandable(old), "edit path")); err != nil {
		f.fail(err)
		return
	}
	if err := f.store().Write(f.pathScope, pathVariableName(), newRaw, writePathExpandable(old, newRaw)); err != nil {
		f.pathSaveOpen = false
		f.fail(err)
		return
	}
	f.pathSaveOpen = false
	f.toaster.Show(f.deps.I18n.T("env.path.saved"), "", ui.ToastSuccess)
	f.needReload = true
	f.invalidate()
}

// ---------------------------------------------------------------------------
// 备份
// ---------------------------------------------------------------------------

// backupView 是快照列表。
func (f *Feature) backupView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		dir := ""
		if f.deps.Backups != nil {
			dir = f.deps.Backups.Dir()
		}
		ui.Text(c, dir).FontSize(11).Muted().Ellipsis().Grow(1)
		if ui.Button(c, i18n.T("env.backup.refresh")).Outline().Clicked() {
			f.reload()
		}
	})

	if len(f.backups) == 0 {
		empty.View(c, empty.Spec{
			Icon:        kit.IconEmptyInbox,
			Boxed:       true,
			Title:       i18n.T("env.backup.empty"),
			Description: i18n.T("env.backup.emptyHint"),
		}, nil).Grow(1).FillWidth()
		return
	}

	ui.List(c, &f.backupList, len(f.backups), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(f.backups) {
			return
		}
		s := f.backups[row.Index]
		row.Element.PadX(10).PadY(8).Gap(10).Items(ui.Center)
		row.Element.Children(func() {
			ui.Column(row.C).Grow(1).Gap(3).Children(func() {
				ui.Row(row.C).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(row.C, s.Time.Local().Format("2006-01-02 15:04:05")).FontSize(12)
					ui.Badge(row.C, f.scopeLabel(s.Scope)).Width(52)
					ui.Text(row.C, s.Variable).FontSize(12).Bold()
				})
				ui.Text(row.C, f.snapshotPreview(s)).FontSize(10).Muted().Ellipsis()
			})
			if ui.Button(row.C, i18n.T("env.backup.restore")).Outline().Small().Clicked() {
				f.restoreTarget = s
				f.restoreOpen = true
			}
		})
	}).Grow(1).FillWidth()
}

func (f *Feature) scopeLabel(scope string) string {
	switch scope {
	case "system":
		return f.deps.I18n.T("env.path.scopeSystem")
	case "user":
		return f.deps.I18n.T("env.path.scopeUser")
	case "hosts":
		return f.deps.I18n.T("env.hosts.scope")
	}
	return scope
}

func (f *Feature) snapshotPreview(s Snapshot) string {
	oldText := s.OldValue
	if s.OldMissing || oldText == "" {
		oldText = f.deps.I18n.T("env.backup.missing")
	}
	oldText = strings.ReplaceAll(oldText, "\n", " ")
	newText := strings.ReplaceAll(s.NewValue, "\n", " ")
	if len([]rune(oldText)) > 90 {
		oldText = string([]rune(oldText)[:90]) + "…"
	}
	if len([]rune(newText)) > 90 {
		newText = string([]rune(newText)[:90]) + "…"
	}
	return oldText + " → " + newText
}

// restoreDialog 是回滚确认。
func (f *Feature) restoreDialog(c ui.C) {
	if !f.restoreOpen {
		return
	}
	i18n := f.deps.I18n
	s := f.restoreTarget
	ui.Modal(c, &f.restoreOpen, i18n.T("env.backup.restoreTitle"), ui.ModalSpec{Width: 640},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("env.backup.restoreBody",
					"variable", s.Variable,
					"time", s.Time.Local().Format("2006-01-02 15:04:05"),
				)).FontSize(12)
				f.diffLine(c, s.Variable, s.NewValue, s.OldValue)
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.restoreOpen = false
			}
			if ui.Button(c, i18n.T("env.backup.restore")).Destructive().Clicked() {
				f.applyRestore()
			}
		})
}

// applyRestore 回滚一份快照。
func (f *Feature) applyRestore() {
	s := f.restoreTarget
	if err := ApplySnapshot(s, f.store()); err != nil {
		f.restoreOpen = false
		f.fail(err)
		return
	}
	f.restoreOpen = false
	f.toaster.Show(f.deps.I18n.Tf("env.backup.restored", "variable", s.Variable), "", ui.ToastSuccess)
	f.needReload = true
	f.invalidate()
}

// ---------------------------------------------------------------------------
// 共用小件
// ---------------------------------------------------------------------------

// diffLine 是一行「标签 / 旧值 → 新值」。
func (f *Feature) diffLine(c ui.C, label, oldValue, newValue string) {
	i18n := f.deps.I18n
	if oldValue == "" {
		oldValue = i18n.T("env.diff.none")
	}
	if newValue == "" {
		newValue = i18n.T("env.diff.none")
	}
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		ui.Text(c, oldValue).FontSize(11).Ellipsis()
		ui.Text(c, newValue).FontSize(11).Ellipsis()
	})
}

// loadNow 供无头截图同步加载（生产路径永远走 goroutine + Post）。
func (f *Feature) loadNow() { f.applyLoaded(f.collect()) }
