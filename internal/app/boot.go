// Package app 负责应用外壳与装配：窗口、托盘、单实例、生命周期。
//
// 业务逻辑不在这里——它只把 core / kit / platform / feature 拼起来。
package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/aiagent"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	corestore "github.com/xucux/devbox/internal/core/store"
	updatecore "github.com/xucux/devbox/internal/core/update"
	"github.com/xucux/devbox/internal/feature/aichat"
	backupfeature "github.com/xucux/devbox/internal/feature/backup"
	"github.com/xucux/devbox/internal/feature/clipboard"
	envfeature "github.com/xucux/devbox/internal/feature/env"
	gitfeature "github.com/xucux/devbox/internal/feature/git"
	"github.com/xucux/devbox/internal/feature/lanchat"
	"github.com/xucux/devbox/internal/feature/manual"
	"github.com/xucux/devbox/internal/feature/mcp"
	"github.com/xucux/devbox/internal/feature/net"
	"github.com/xucux/devbox/internal/feature/notes"
	"github.com/xucux/devbox/internal/feature/power"
	"github.com/xucux/devbox/internal/feature/process"
	"github.com/xucux/devbox/internal/feature/proxy"
	"github.com/xucux/devbox/internal/feature/recommend"
	"github.com/xucux/devbox/internal/feature/sticky"
	"github.com/xucux/devbox/internal/feature/tools"
	translatefeature "github.com/xucux/devbox/internal/feature/translate"
	"github.com/xucux/devbox/internal/kit"
	kitbackup "github.com/xucux/devbox/internal/kit/backup"
	"github.com/xucux/devbox/internal/platform"
	"github.com/xucux/devbox/internal/platform/caps"
	"github.com/xucux/devbox/internal/platform/elevate"
	"github.com/xucux/devbox/internal/shell"
)

// Options 是启动所需的全部依赖，由 main 组装好传入。
type Options struct {
	Paths    core.Paths
	Config   *core.Config
	Logger   *core.Logger
	Caps     caps.Caps
	Version  string
	Instance *Instance
	// StartHidden 为真时窗口创建后立即隐藏，只留托盘（开机自启）。
	StartHidden bool
	// StartPage 是启动后直接打开的功能页（如 "net.routes"），空表示默认首页。
	// 目前由「以管理员身份重启」携带 -page 传入，让提权副本回到原页面。
	StartPage string
}

// Boot 打开主窗口、迷你面板与托盘，进入事件循环，直到用户从托盘退出。
//
// 关窗不等于退出：OnCloseRequest 只把窗口藏起来，进程留在托盘里（D-05 的配套行为）。
func Boot(o Options) error {
	i18n, err := kit.NewI18n(kit.Lang(o.Config.UI.Lang))
	if err != nil {
		return err
	}

	saveConfig := func() error { return core.Save(o.Paths, o.Config) }

	// 页面的重绘句柄：系统外观变化、后台保存完成都靠它唤醒窗口。
	var invalidator vivaapp.Invalidator
	var win, panelWin, translatePanelWin *vivaapp.Window
	// windowActive 跟踪主窗口是否在前台；聊天提醒与自动已读都依赖它。
	var windowActive atomic.Bool

	// 提权重启：requestElevate 是界面能调用的入口，quitApp 在事件循环就绪后
	// 才赋值（UAC 同意后要结束当前实例，把运行权交给管理员副本）。
	// elevating 防重复点击：系统确认框可能要等好几秒。
	var elevating atomic.Bool
	var quitApp func()
	// requestElevate 的 args 会原样传给管理员副本（如 "-page net.routes"）。
	var requestElevate func(args ...string)

	kit.SetFilePickerInvalidator(func() { invalidator.Invalidate() })
	kit.SetFilePickerLabels(kit.FilePickerLabels{
		Title:        i18n.T("filepicker.title"),
		Up:           i18n.T("filepicker.up"),
		Home:         i18n.T("filepicker.home"),
		Desktop:      i18n.T("filepicker.desktop"),
		Downloads:    i18n.T("filepicker.downloads"),
		Computer:     i18n.T("filepicker.computer"),
		Open:         i18n.T("filepicker.open"),
		Cancel:       i18n.T("filepicker.cancel"),
		Select:       i18n.T("filepicker.select"),
		SelectFolder: i18n.T("filepicker.selectFolder"),
		Empty:        i18n.T("filepicker.empty"),
		Loading:      i18n.T("filepicker.loading"),
		Error:        i18n.T("filepicker.error"),

		EmptyImages: i18n.T("filepicker.emptyImages"),
		NotImage:    i18n.T("filepicker.notImage"),

		Preview:            i18n.T("filepicker.preview"),
		ClosePreview:       i18n.T("filepicker.closePreview"),
		Selected:           i18n.T("filepicker.selected"),
		MaxReached:         i18n.T("filepicker.maxReached"),
		PreviewFailed:      i18n.T("filepicker.previewFailed"),
		PreviewUnsupported: i18n.T("filepicker.previewUnsupported"),
		PreviewTruncated:   i18n.T("filepicker.previewTruncated"),
		Thumbnails:         i18n.T("filepicker.thumbnails"),
		ThumbnailsInline:   i18n.T("filepicker.thumbnailsInline"),

		Back:       i18n.T("filepicker.back"),
		Forward:    i18n.T("filepicker.forward"),
		Documents:  i18n.T("filepicker.documents"),
		Pictures:   i18n.T("filepicker.pictures"),
		Filter:     i18n.T("filepicker.filter"),
		All:        i18n.T("filepicker.all"),
		Docs:       i18n.T("filepicker.docs"),
		Code:       i18n.T("filepicker.code"),
		Grid:       i18n.T("filepicker.grid"),
		List:       i18n.T("filepicker.list"),
		Name:       i18n.T("filepicker.name"),
		Modified:   i18n.T("filepicker.modified"),
		Size:       i18n.T("filepicker.size"),
		Type:       i18n.T("filepicker.type"),
		Details:    i18n.T("filepicker.details"),
		Dimensions: i18n.T("filepicker.dimensions"),
		OpenMany:   i18n.T("filepicker.openMany"),
		Remove:     i18n.T("filepicker.remove"),
		Count:      i18n.T("filepicker.count"),
		Save:       i18n.T("filepicker.save"),
		FileName:   i18n.T("filepicker.fileName"),
		Overwrite:  i18n.T("filepicker.overwrite"),
		EmptyName:  i18n.T("filepicker.emptyName"),
	})
	// 图片选择器是独立组件：只覆盖标题/空态/拒绝提示，其余沿用文件选择器文案。
	kit.SetImagePickerLabels(
		i18n.T("filepicker.imageTitle"),
		i18n.T("filepicker.emptyImages"),
		i18n.T("filepicker.notImage"),
	)

	// 已实现的页面在这里注册；没注册的仍然是「建设中」占位。
	views := make(map[string]shell.View, 4)
	// notesStore 留在外层：聊天页的「发送笔记」需要只读地列目录/读正文。
	var notesStore *notes.Store
	if store, storeErr := notes.NewStore(o.Paths.Notes); storeErr != nil {
		if o.Logger != nil {
			o.Logger.Warn("笔记目录不可用", "err", storeErr)
		}
	} else {
		notesStore = store
		notesFeature := notes.New(notes.Deps{
			Store:      store,
			I18n:       i18n,
			Cfg:        o.Config,
			SaveConfig: saveConfig,
		})
		views["notes"] = notesFeature
		handoff.Register("notes", notesFeature)
	}

	// 便签文件损坏时 Open 仍返回空库，这里只记日志，不阻断启动。
	stickyStore, stickyErr := sticky.Open(filepath.Join(o.Paths.Root, "stickies.json"))
	if stickyErr != nil && o.Logger != nil {
		o.Logger.Warn("便签文件读取异常，已回落空库", "err", stickyErr)
	}
	stickyFeature := sticky.New(sticky.Deps{Store: stickyStore, I18n: i18n})
	views["sticky"] = stickyFeature

	// 剪贴板历史落 data.db（D-08）。打不开就降级为「仅内存」，不阻断启动：
	// 页面顶部会提示历史不落盘（Store.MemoryOnly）。
	db, dbErr := corestore.Open(filepath.Join(o.Paths.Root, "data.db"))
	if dbErr != nil && o.Logger != nil {
		o.Logger.Warn("剪贴板数据库不可用，历史仅存内存", "err", dbErr)
	}
	defer func() {
		if db != nil {
			_ = db.Close()
		}
	}()
	clipStore, clipErr := clipboard.Open(db, o.Config.Clipboard.MaxEntries)
	if clipErr != nil {
		if o.Logger != nil {
			o.Logger.Warn("剪贴板历史读取异常，已回落空库", "err", clipErr)
		}
		clipStore, _ = clipboard.Open(nil, o.Config.Clipboard.MaxEntries)
	}
	// 清理无主图片缓存。只在真正读到了库的时候做：回落「仅内存」时库是空的，
	// 这时候清缓存会把用户全部图片删掉。
	if !clipStore.MemoryOnly() {
		removed, pruneErr := clipStore.PruneImages(filepath.Join(o.Paths.Cache, "clipboard"))
		if pruneErr != nil && o.Logger != nil {
			o.Logger.Warn("清理剪贴板图片缓存失败", "err", pruneErr)
		} else if removed > 0 && o.Logger != nil {
			o.Logger.Info("已清理无主的剪贴板图片缓存", "removed", removed)
		}
	}
	clipFeature := clipboard.New(clipboard.Deps{
		Store:        clipStore,
		I18n:         i18n,
		CacheDir:     o.Paths.Cache,
		MaxTextBytes: o.Config.Clipboard.MaxTextKB * 1024,
		Config:       o.Config.Clipboard,
		Invalidate:   func() { invalidator.Invalidate() },
	})
	views["clipboard"] = clipFeature

	// 局域网聊天：配置和聊天库独立放 lanchat/，不进 WebDAV 备份（D-24）。
	// 数据库打不开时仍注册页面，由页面提示不可用，不阻断启动。
	lanchatDir := filepath.Join(o.Paths.Root, "lanchat")
	if mkErr := os.MkdirAll(lanchatDir, 0o755); mkErr != nil && o.Logger != nil {
		o.Logger.Warn("创建局域网聊天目录失败", "err", mkErr)
	}
	lanchatDB, lanchatDBErr := corestore.Open(filepath.Join(lanchatDir, "lanchat.db"))
	if lanchatDBErr != nil && o.Logger != nil {
		o.Logger.Warn("局域网聊天数据库不可用", "err", lanchatDBErr)
	}
	defer func() {
		if lanchatDB != nil {
			_ = lanchatDB.Close()
		}
	}()
	// 聊天页只读笔记库：写入统一走 handoff（笔记页的 Receive 会建好新笔记）。
	var noteSource lanchat.NoteSource
	if notesStore != nil {
		noteSource = lanchatNotesSource{store: notesStore}
	}
	// 工具目录（mcp/catalog.json）放在数据根下：它是缓存不是真相，删掉只是重连一次，
	// 所以不进 WebDAV 备份白名单。aichat 与机器人运行时共用同一份（工具清单只有一份真相）。
	mcpCatalog := aiagent.OpenCatalog(filepath.Join(o.Paths.Root, "mcp", "catalog.json"))
	// 机器人运行时：群聊里「让机器人说话」的能力。
	// 它只读配置与密钥链，不反向依赖任何 feature（AGENTS §3）。
	botRunner := aiagent.NewBotRunner(aiagent.BotRunnerDeps{
		Config:     func() *core.Config { return o.Config },
		LoadSecret: vivaapp.LoadSecret,
		Catalog:    mcpCatalog,
		AppVersion: o.Version,
		Log: func(msg string, args ...any) {
			if o.Logger != nil {
				o.Logger.Info(msg, args...)
			}
		},
	})
	botRunner.Sync(o.Config.AIChat.Bots)
	// 更新缓存与局域网共享索引：shell（下载编排/设置）与 lanchat（协议收发）共用同一份。
	updateDir := filepath.Join(o.Paths.Cache, "update")
	updateShare := updatecore.OpenShareStore(updateDir, func() { invalidator.Invalidate() })
	go updateShare.ScanLegacy()
	lanchatFeature := lanchat.New(lanchat.Deps{
		I18n:         i18n,
		Notes:        noteSource,
		Bots:         func() []core.AIBot { return append([]core.AIBot(nil), o.Config.AIChat.Bots...) },
		BotRunner:    botRunner,
		AppVersion:   o.Version,
		Paths:        o.Paths,
		DB:           lanchatDB,
		UpdateShare:  updateShare,
		LANShare:     o.Config.Update.LANShare,
		Log:          o.Logger,
		Invalidate:   func() { invalidator.Invalidate() },
		Post:         func(fn func()) bool { return invalidator.Post(fn) },
		WindowHidden: func() bool { return win == nil || win.Hidden() },
		WindowFocused: func() bool {
			return windowActive.Load() && win != nil && !win.Hidden() && !win.Minimized()
		},
		RequestAttention: func() {
			if win != nil {
				_ = win.RequestAttention()
			}
		},
	})
	views["lanchat"] = lanchatFeature
	defer lanchatFeature.Close()

	// 工具箱以 "tools.base64" 作为剪贴板「带入」的接收方注册（D-14）；
	// 带入后直接进入编码工具箱的 Base64 标签并完成编码。
	// 标题栏固定状态属于外壳，先留函数变量、sh 建好后再赋值（与 togglePanel 同套路）。
	var titlebarToolPinned func(string) bool
	var toggleTitlebarTool func(string)
	// navToPage 是「工具箱里的入口卡片 / 手册页返回」用的页面跳转，sh 建好后再赋值。
	var navToPage func(string)
	toolsFeature := tools.New(tools.Deps{
		I18n:       i18n,
		Invalidate: func() { invalidator.Invalidate() },
		DB:         db,
		Pinned: func(id string) bool {
			return titlebarToolPinned != nil && titlebarToolPinned(id)
		},
		TogglePin: func(id string) {
			if toggleTitlebarTool != nil {
				toggleTitlebarTool(id)
			}
		},
		OpenPage: func(pageID string) {
			if navToPage != nil {
				navToPage(pageID)
			}
		},
	})
	views["tools"] = toolsFeature
	handoff.RegisterNamed("tools", toolsFeature, "tools.base64")

	// MCP 测试台：纯 Go 的 MCP 客户端（不依赖 node/python），连远端 server 看工具与原始帧。
	mcpFeature := mcp.New(mcp.Deps{
		I18n:       i18n,
		Cfg:        o.Config,
		Paths:      o.Paths,
		SaveConfig: saveConfig,
		Invalidate: func() { invalidator.Invalidate() },
		AppVersion: o.Version,
	})
	views["mcp"] = mcpFeature
	defer mcpFeature.Close()

	// 进程页：列表 + 文件占用。文件占用接收剪贴板「带入」的路径（AGENTS §6）。
	// 站内提权入口只在平台支持且当前未提权时注入；已在管理员身份下（或平台不支持）
	// 就不给了——提权副本点了也还是同一个身份，只会白重启一次。
	canRelaunchElevated := o.Caps.ElevatedLaunch && !elevate.Running()
	var relaunchProcessElevated, relaunchEnvElevated func()
	if canRelaunchElevated {
		relaunchProcessElevated = func() {
			if requestElevate != nil {
				requestElevate()
			}
		}
		relaunchEnvElevated = func() {
			if requestElevate != nil {
				requestElevate("-page", "env.hosts")
			}
		}
	}
	processFeature := process.New(process.Deps{
		I18n:             i18n,
		Invalidate:       func() { invalidator.Invalidate() },
		RelaunchElevated: relaunchProcessElevated,
	})
	views["process"] = processFeature
	handoff.RegisterNamed("process", processFeature, "process.tab.fileLock")

	// 端口与路由：端口只读；路由增删需要管理员权限，非管理员给站内提权入口。
	netDeps := net.Deps{
		I18n:       i18n,
		Invalidate: func() { invalidator.Invalidate() },
		Elevated:   platform.IsElevated(),
		RelaunchElevated: func() {
			if requestElevate != nil {
				requestElevate("-page", "net.routes")
			}
		},
	}
	if o.StartPage == "net.routes" {
		netDeps.StartTab = net.TabRoutes
	}
	netFeature := net.New(netDeps)
	views["net"] = netFeature

	// 抓包代理：本地 HTTP 代理，记录只内存；系统代理只在工具条开关手动接管，退出时还原。
	proxyFeature := proxy.New(proxy.Deps{
		I18n:       i18n,
		Cfg:        o.Config,
		SaveConfig: saveConfig,
		Invalidate: func() { invalidator.Invalidate() },
		Post:       func(fn func()) bool { return invalidator.Post(fn) },
		DataDir:    filepath.Join(o.Paths.Root, "proxy"),
		Log:        o.Logger,
		Version:    o.Version,
	})
	views["proxy"] = proxyFeature
	defer proxyFeature.Close()

	// 环境变量：用户级读写 + 写前快照。系统 Path 只读（D-18）。
	// Hosts 页写不了系统 hosts 时给站内提权入口，提权重启带 `-page env.hosts` 回到该页。
	envDeps := envfeature.Deps{
		I18n:             i18n,
		Backups:          envfeature.OpenBackups(filepath.Join(o.Paths.Backups, "env")),
		Cfg:              o.Config,
		SaveConfig:       saveConfig,
		Invalidate:       func() { invalidator.Invalidate() },
		RelaunchElevated: relaunchEnvElevated,
	}
	if o.StartPage == "env.hosts" {
		envDeps.StartTab = envfeature.TabHosts
	}
	envFeature := envfeature.New(envDeps)
	views["env"] = envFeature

	// Git 与 SSH：用户级配置读写，文件写前快照（D-19）。
	views["git"] = gitfeature.New(gitfeature.Deps{
		I18n:       i18n,
		Backups:    kitbackup.Open(o.Paths.Backups),
		Invalidate: func() { invalidator.Invalidate() },
	})

	// 定时关机：只调系统 shutdown 命令，计划不持久化。
	views["power"] = power.New(power.Deps{
		I18n:       i18n,
		Invalidate: func() { invalidator.Invalidate() },
	})

	// WebDAV 备份：固定清单打包；密码存系统密钥链（D-21）。
	backupFeature := backupfeature.New(backupfeature.Deps{
		I18n:       i18n,
		Paths:      o.Paths,
		Cfg:        o.Config,
		SaveConfig: saveConfig,
		Invalidate: func() { invalidator.Invalidate() },
	})
	views["backup"] = backupFeature

	// 推荐软件：内嵌 + 缓存 + ETag 远程更新。
	views["recommend"] = recommend.New(recommend.Deps{
		I18n:       i18n,
		CacheDir:   o.Paths.Cache,
		Cfg:        o.Config,
		SaveConfig: saveConfig,
		Invalidate: func() { invalidator.Invalidate() },
	})

	// 速查手册：只复制不执行；数据目录同名 JSON 优先（D-20）。
	// 已收进工具箱（卡片进入），页内「返回工具箱」经 navToPage 回到 tools。
	views["manual"] = manual.New(manual.Deps{
		I18n:       i18n,
		DataDir:    o.Paths.Root,
		Cfg:        o.Config,
		SaveConfig: saveConfig,
		Invalidate: func() { invalidator.Invalidate() },
		Back: func() {
			if navToPage != nil {
				navToPage("tools")
			}
		},
	})

	// AI 助手：供应商配置 + 聊天 + 翻译 + MCP 服务 + 机器人；密钥进系统密钥链。
	//
	// 工具目录与机器人运行时在上面已经建好（lanchat 也要用），这里直接复用。
	aichatFeature := aichat.New(aichat.Deps{
		I18n:       i18n,
		Cfg:        o.Config,
		SaveConfig: saveConfig,
		Invalidate: func() { invalidator.Invalidate() },
		Catalog:    mcpCatalog,
		Paths:      o.Paths,
		AppVersion: o.Version,
		BotSync:    botRunner.Sync,
		BotError:   botRunner.LastError,
	})
	views["aichat"] = aichatFeature
	handoff.RegisterNamed("aichat", aichatFeature, "aichat.insert.translate")

	// 翻译：三个云引擎 + 迷你面板（面板在 P3 接）。历史落 translate/history.json，
	// 不进 WebDAV 备份（原文可能含公司代码）。
	translateDir := filepath.Join(o.Paths.Root, "translate")
	if mkErr := os.MkdirAll(translateDir, 0o755); mkErr != nil && o.Logger != nil {
		o.Logger.Warn("创建翻译目录失败", "err", mkErr)
	}
	translateFeature := translatefeature.New(translatefeature.Deps{
		I18n:       i18n,
		Cfg:        o.Config,
		SaveConfig: saveConfig,
		Invalidate: func() { invalidator.Invalidate() },
		Post:       func(fn func()) bool { return invalidator.Post(fn) },
		DataDir:    translateDir,
		Log:        o.Logger,
	})
	views["translate"] = translateFeature

	// 迷你翻译面板与主页共用同一个 Service（配置/引擎/历史只有一份）。
	// 主窗口回调要等 sh 建好才有，先留变量。
	var openTranslateMain func()
	var toggleTranslate func()
	translateMini := o.Config.Translate.Panel.WithDefaults()
	translatePanel := translatefeature.NewPanel(translatefeature.PanelDeps{
		I18n:       i18n,
		Svc:        translateFeature.Service(),
		Cfg:        o.Config,
		Opacity:    translateMini.Opacity,
		SaveConfig: saveConfig,
		OnClose: func() {
			if translatePanelWin != nil {
				saveTranslatePanelFrame(o, translatePanelWin)
				translatePanelWin.Hide()
			}
		},
		OnOpenMain: func() {
			if openTranslateMain != nil {
				openTranslateMain()
			}
		},
		OnSaved:    invalidator.Invalidate,
		Invalidate: invalidator.Invalidate,
		Post:       func(fn func()) bool { return invalidator.Post(fn) },
	})

	// 迷你面板与便签页共用同一个 Store：改哪边都落同一个 stickies.json。
	mini := o.Config.UI.MiniPanel.WithDefaults()
	panel := sticky.NewPanel(sticky.PanelDeps{
		Store:   stickyStore,
		I18n:    i18n,
		Opacity: mini.Opacity,
		OnOpacity: func(v float32) {
			o.Config.UI.MiniPanel.Opacity = v
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存面板透明度失败", "err", err)
			}
		},
		OnClose: func() {
			if panelWin != nil {
				savePanelFrame(o, panelWin)
				panelWin.Hide()
			}
		},
		OnOpenMain: func() {
			if win != nil {
				win.Show()
				_ = win.RequestAttention()
			}
		},
		OnSaved: invalidator.Invalidate,
	})

	// 版本历史内嵌在二进制里：解析失败只记日志，「关于」页降级为不显示历史。
	versionHistory, historyErr := core.LoadVersionHistory()
	if historyErr != nil && o.Logger != nil {
		o.Logger.Warn("版本历史读取失败", "err", historyErr)
	}

	// 开机自启状态以系统为准；读失败时设置页会显示原因，但不阻断启动。
	autoStart, autoStartErr := platform.AutoStartEnabled()
	autoStartErrText := ""
	if autoStartErr != nil {
		autoStartErrText = autoStartErr.Error()
		if o.Logger != nil {
			o.Logger.Warn("读取开机自启状态失败", "err", autoStartErr)
		}
	}

	// togglePanel 显示/收起迷你便签面板：先声明再赋实现，因为外壳的标题栏按钮
	// 要引用它（Deps.ToggleMiniPanel），而面板窗口在 sh 之后才创建。
	var togglePanel func()
	// onShortcuts 是设置页保存全局快捷键后的回调，实现要等窗口与面板就绪才可用。
	var onShortcuts func(core.ShortcutSettings) string

	sh := shell.New(shell.Deps{
		I18n:           i18n,
		ThemeID:        kit.NormalizeThemeID(o.Config.UI.Theme),
		Mode:           kit.NormalizeMode(o.Config.UI.Mode),
		SystemDark:     systemDark(),
		Caps:           o.Caps,
		Version:        o.Version,
		VersionHistory: versionHistory,
		OS:             runtime.GOOS,
		Views:          views,
		Invalidate:     invalidator.Invalidate,
		AutoStart:      autoStart,
		AutoStartErr:   autoStartErrText,
		// 已提权时不再显示「以管理员身份重启」；提权入口由 requestElevate 实现。
		Elevated: o.Caps.ElevatedLaunch && elevate.Running(),
		RelaunchElevated: func() {
			if requestElevate != nil {
				requestElevate()
			}
		},
		ToggleMiniPanel: func() {
			// 面板没建出来（平台不支持/创建失败）时保持空操作。
			if togglePanel != nil {
				togglePanel()
			}
		},
		SetAutoStart: func(enabled bool) error {
			if err := platform.SetAutoStart(enabled); err != nil {
				if o.Logger != nil {
					o.Logger.Warn("修改开机自启失败", "enabled", enabled, "err", err)
				}
				return err
			}
			return nil
		},
		BetaUpdates:    o.Config.Update.Beta,
		SkippedVersion: o.Config.Update.SkippedVersion,
		OnBetaUpdates: func(beta bool) {
			o.Config.Update.Beta = beta
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存更新通道失败", "err", err)
			}
		},
		OnSkipVersion: func(version string) {
			o.Config.Update.SkippedVersion = version
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存跳过版本失败", "err", err)
			}
		},
		UpdateSource: o.Config.Update.Source,
		OnUpdateSource: func(source string) {
			o.Config.Update.Source = source
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存更新源失败", "err", err)
			}
		},
		UpdateMirror: o.Config.Update.Mirror,
		OnUpdateMirror: func(mirror string) {
			o.Config.Update.Mirror = mirror
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存镜像地址失败", "err", err)
			}
		},
		UpdateProxy: o.Config.Update.Proxy,
		OnUpdateProxy: func(proxy string) {
			o.Config.Update.Proxy = proxy
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存更新代理失败", "err", err)
			}
		},
		UpdateDir:   updateDir,
		UpdateShare: updateShare,
		LanFetch:    lanchatFeature,
		LANShare:    o.Config.Update.LANShare,
		OnLANShare: func(enabled bool) {
			o.Config.Update.LANShare = enabled
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存局域网共享更新包开关失败", "err", err)
			}
			lanchatFeature.SetLANShare(enabled)
		},
		// 静默检查更新的失败只写日志（启动 3 秒后一次、网络不通隔 30 秒最多重试 3 次、
		// 之后每 3 小时一次，走镜像通道）。
		Log:  o.Logger,
		Post: func(fn func()) bool { return invalidator.Post(fn) },
		Unread: func(id string) int {
			if id == "lanchat" {
				return lanchatFeature.UnreadCount()
			}
			return 0
		},
		TitlebarTools: o.Config.UI.TitlebarTools,
		OnTitlebarTools: func(ids []string) {
			o.Config.UI.TitlebarTools = core.NormalizeTitlebarTools(ids)
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存标题栏工具失败", "err", err)
			}
		},
		Clipboard: o.Config.Clipboard,
		OnClipboard: func(cfg core.ClipboardConfig) {
			o.Config.Clipboard = cfg
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存剪贴板偏好失败", "err", err)
			}
			clipFeature.Apply(cfg)
		},
		Shortcuts: core.ShortcutSettings{
			MiniPanel: core.ShortcutBinding{
				Keys:    o.Config.UI.MiniPanel.Hotkey,
				Enabled: o.Config.UI.MiniPanel.HotkeyEnabled,
			},
			Translate: core.ShortcutBinding{
				Keys:    o.Config.Translate.Hotkey,
				Enabled: o.Config.Translate.HotkeyEnabled,
			},
		},
		OnShortcuts: func(s core.ShortcutSettings) string {
			if onShortcuts == nil {
				return ""
			}
			return onShortcuts(s)
		},
		OnPrefs: func(themeID kit.ThemeID, mode kit.Mode, lang kit.Lang) {
			// 窗口线程上的回调不做重活：config 只有几百字节，一次原子写是微秒级。
			// 若将来配置变大，改为「标脏 + 合并保存」的后台任务。
			o.Config.UI.Theme = string(themeID)
			o.Config.UI.Mode = string(mode)
			o.Config.UI.Lang = string(lang)
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存界面偏好失败", "err", err)
			}
		},
	})

	titlebarToolPinned = sh.IsTitlebarToolPinned
	toggleTitlebarTool = sh.ToggleTitlebarTool
	navToPage = sh.Navigate
	handoff.SetNavigate(sh.Activate)
	openTranslateMain = func() {
		if win == nil {
			return
		}
		win.Show()
		sh.Navigate("translate")
		_ = win.RequestAttention()
	}

	// requestElevate 在后台线程里要 UAC 并拉起提权副本：
	//   - 先释放单实例端口，否则副本启动时会把自己当成第二实例直接退出；
	//   - 用户拒绝（ErrElevationDeclined）时抢回端口，界面照常可用；
	//   - 副本起来了就结束自己：两个进程同时写配置与数据库会互相锁死。
	requestElevate = func(args ...string) {
		if !elevate.Supported() || elevate.Running() {
			return
		}
		if !elevating.CompareAndSwap(false, true) {
			return
		}
		go func() {
			_ = o.Instance.Close()
			err := elevate.Restart(args...)
			if err != nil {
				elevating.Store(false)
				_ = o.Instance.Reacquire()
				if o.Logger != nil {
					o.Logger.Warn("以管理员身份重启失败", "err", err)
				}
				invalidator.Post(func() { sh.SetElevateError(err) })
				return
			}
			if o.Logger != nil {
				o.Logger.Info("已启动管理员副本，当前实例退出")
			}
			if quitApp != nil {
				quitApp()
			}
		}()
	}

	// togglePanel 在窗口线程上跑：隐藏前记下位置（D-06），显示时恢复置顶。
	togglePanel = func() {
		if panelWin == nil {
			return
		}
		if panelWin.Hidden() {
			panelWin.Show()
			_ = panelWin.SetAlwaysOnTop(o.Config.UI.MiniPanel.AlwaysOnTop)
			return
		}
		savePanelFrame(o, panelWin)
		panelWin.Hide()
	}

	// 退出前停掉静默检查更新的定时器：窗口销毁后不该还有 goroutine 往界面投递。
	defer sh.StopAutoCheckUpdate()
	return vivaapp.RunApplication(func(application *vivaapp.Application) error {
		// 提权副本起来后由它接管：Quit 会关掉所有窗口并让 RunApplication 返回，
		// 各 defer 负责关数据库、释放单实例端口。
		quitApp = application.Quit
		cfg := windowConfig(sh, i18n)
		cfg.Invalidator = &invalidator
		cfg.OnActivate = func() {
			windowActive.Store(true)
			// 切回来时让聊天页把当前会话标记已读、停掉托盘闪烁。
			invalidator.Invalidate()
		}
		cfg.OnDeactivate = func() gfx.EventResult {
			windowActive.Store(false)
			return gfx.EventResult{}
		}
		cfg.OnCloseRequest = func(func()) {
			// 不调用 allow：窗口保持打开，只隐藏到托盘。
			if win != nil {
				win.Hide()
			}
		}

		opened, openErr := ui.OpenWindow(application, cfg, ui.PageConfig{
			View:     sh.View,
			Theme:    sh.Theme(),
			EditMenu: editMenuLabels(i18n),
		})
		if openErr != nil {
			return openErr
		}
		win = opened
		if o.StartPage != "" {
			// 只看功能 ID（"net.routes" → "net"）；子 tab 由各 feature 的装配项决定。
			featureID := o.StartPage
			if idx := strings.IndexByte(featureID, '.'); idx > 0 {
				featureID = featureID[:idx]
			}
			sh.Activate(featureID)
		}
		if o.StartHidden {
			// 开机自启：不闪主窗口，直接留在托盘。
			win.Hide()
		}

		openPanel(application, panel, sh, i18n, mini, &panelWin, o)
		// 唤出：先 Prepare（读剪贴板 + 抢焦点）再显示；收起时记位置。
		toggleTranslate = func() {
			if translatePanelWin == nil {
				return
			}
			if translatePanelWin.Hidden() {
				translatePanel.Prepare()
				translatePanelWin.Show()
				_ = translatePanelWin.SetAlwaysOnTop(o.Config.Translate.Panel.AlwaysOnTop)
				invalidator.Invalidate()
				return
			}
			saveTranslatePanelFrame(o, translatePanelWin)
			translatePanelWin.Hide()
		}
		openTranslatePanel(application, translatePanel, sh, i18n, translateMini,
			&translatePanelWin, o)

		// 两个面板窗口就绪后注册系统级热键；设置页改键时走同一条 applyHotkeys。
		miniHotkey := &globalHotkey{}
		translateHotkey := &globalHotkey{}
		applyHotkeys := func() string {
			problems := make([]string, 0, 2)
			if err := miniHotkey.bind(o.Config.UI.MiniPanel.Hotkey, o.Config.UI.MiniPanel.HotkeyEnabled, func() {
				invalidator.Post(togglePanel)
			}); err != nil {
				problems = append(problems, err.Error())
				if o.Logger != nil {
					o.Logger.Warn("迷你便签全局快捷键注册失败",
						"hotkey", o.Config.UI.MiniPanel.Hotkey, "err", err)
				}
			}
			if err := translateHotkey.bind(o.Config.Translate.Hotkey, o.Config.Translate.HotkeyEnabled, func() {
				invalidator.Post(toggleTranslate)
			}); err != nil {
				problems = append(problems, err.Error())
				if o.Logger != nil {
					o.Logger.Warn("快速翻译全局快捷键注册失败",
						"hotkey", o.Config.Translate.Hotkey, "err", err)
				}
			}
			return strings.Join(problems, "；")
		}
		onShortcuts = func(s core.ShortcutSettings) string {
			o.Config.UI.MiniPanel.Hotkey = s.MiniPanel.Keys
			o.Config.UI.MiniPanel.HotkeyEnabled = s.MiniPanel.Enabled
			o.Config.Translate.Hotkey = s.Translate.Keys
			o.Config.Translate.HotkeyEnabled = s.Translate.Enabled
			if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
				o.Logger.Warn("保存快捷键配置失败", "err", err)
			}
			return applyHotkeys()
		}
		if problem := applyHotkeys(); problem != "" {
			if o.Logger != nil {
				o.Logger.Info("全局快捷键未全部生效", "problems", problem)
			}
		} else if o.Logger != nil {
			o.Logger.Info("全局快捷键就绪",
				"miniPanel", o.Config.UI.MiniPanel.Hotkey,
				"translate", o.Config.Translate.Hotkey)
		}

		// 窗口就绪后再接管剪贴板：先收录当前内容，再订阅变化（回调线程未定义，
		// 内部会 Post 回窗口线程）。
		clipFeature.Attach(application)
		backupFeature.Attach(application)

		openChat := func(convID string) {
			win.Show()
			sh.Navigate("lanchat")
			// 通知里带上了会话 ID：直接选中并滚到最新消息，而不是停在旧位置。
			lanchatFeature.OpenConversation(convID)
			_ = win.RequestAttention()
		}
		lanchatFeature.SetNotifier(func(title, body, convID string) {
			application.Post(func() {
				_, _ = application.ShowNotification(
					vivaapp.Notification{Title: title, Body: body},
					vivaapp.NotificationEvents{OnActivate: func() { openChat(convID) }},
				)
			})
		})
		trayUnread := addTray(application, trayDeps{
			I18n:        i18n,
			Win:         win,
			Log:         o.Logger,
			TogglePanel: togglePanel,
			ToggleTranslate: func() {
				if toggleTranslate != nil {
					invalidator.Post(toggleTranslate)
				}
			},
			Unread:   lanchatFeature.UnreadCount,
			OpenChat: func() { openChat("") },
			// 托盘菜单的「检查更新」：主窗口带出来并直接打开更新弹窗开始拉取
			// （auto=false 的语义就是「用户主动检查」，结果留在弹窗里）。
			// OnSelect 跑在事件循环线程上，与 show/openChat 同一条通路，可直接改界面状态。
			CheckUpdate: func() {
				win.Show()
				_ = win.RequestAttention()
				sh.CheckUpdate(false)
			},
			OpenRepo: sh.OpenProjectRepo,
		})
		// 未读变化时驱动托盘红点与闪烁；托盘不可用时 SetCount 自身是空操作。
		lanchatFeature.SetUnreadChanged(trayUnread.SetCount)
		// 局域网聊天默认启用（D-27）：引擎在这里起，不等用户打开页面，
		// 否则托盘未读、后台收消息都要「先点一次页面」才生效。
		lanchatFeature.Start()
		// 启动后静默检查更新；命中时弹通知 Toast 并点亮顶栏图标。
		sh.AutoCheckUpdate()
		if o.Logger != nil {
			o.Logger.Info("界面就绪",
				"mode", string(sh.Mode()),
				"systemDark", systemDark(),
				"dark", sh.Dark(),
				"miniPanel", panelWin != nil,
			)
		}

		// 跟随系统：把当前外观喂给外壳，并订阅后续切换。
		if sh.Mode() == kit.ModeSystem {
			sh.SetSystemDark(systemDark())
			vivaapp.WatchSystemAppearance(func() {
				dark := systemDark()
				invalidator.Post(func() { sh.SetSystemDark(dark) })
			})
		}

		if o.Instance != nil {
			o.Instance.Serve(func() {
				// 唤醒请求来自监听 goroutine，切回窗口线程再动窗口。
				application.Post(func() {
					win.Show()
					_ = win.RequestAttention()
				})
			})
		}
		return nil
	})
}

// lanchatNotesSource 把笔记库只读地接给聊天页。
//
// 只做「列目录 / 读正文」：写入由聊天页 handoff 到笔记页完成（新建 + 打开），
// 这样两个 feature 之间不需要互相 import。
type lanchatNotesSource struct{ store *notes.Store }

func (s lanchatNotesSource) ListNotes() ([]lanchat.NoteRef, error) {
	items, err := s.store.List()
	if err != nil {
		return nil, err
	}
	out := make([]lanchat.NoteRef, 0, len(items))
	for _, item := range items {
		out = append(out, lanchat.NoteRef{Rel: item.Rel, Title: item.Title, Group: item.Group})
	}
	return out, nil
}

func (s lanchatNotesSource) ReadNote(rel string) (string, error) {
	body, _, err := s.store.Read(rel)
	return body, err
}

// openPanel 创建迷你面板窗口；全局快捷键由调用方在窗口就绪后统一注册
// （默认 Ctrl+Alt+N，可在设置里改）。
//
// 面板是「逐像素透明 + 无系统标题栏」的窗口：纸面透明度由页面自己画，
// 关闭只隐藏，位置在隐藏时写回配置。
func openPanel(
	application *vivaapp.Application,
	panel *sticky.Panel,
	sh *shell.Shell,
	i18n *kit.I18n,
	mini core.MiniPanelConfig,
	target **vivaapp.Window,
	o Options,
) {
	transparent := gfx.Color{}
	panelCfg := panelWindowConfig(mini)
	panelCfg.OnTransparentChange = func(active bool) {
		if !active && o.Logger != nil {
			o.Logger.Warn("面板透明度不被系统接受，已按不透明渲染")
		}
	}
	panelCfg.OnCloseRequest = func(func()) {
		if *target != nil {
			savePanelFrame(o, *target)
			(*target).Hide()
		}
	}
	if mini.HasPos {
		panelCfg.Origin = &gfx.Point{X: float32(mini.X), Y: float32(mini.Y)}
	}

	win, err := ui.OpenWindow(application, panelCfg, ui.PageConfig{
		View:       panel.View,
		Theme:      sh.Theme(),
		Background: &transparent,
		EditMenu:   editMenuLabels(i18n),
	})
	if err != nil {
		if o.Logger != nil {
			o.Logger.Warn("迷你面板创建失败", "err", err)
		}
		return
	}
	*target = win
	_ = win.SetAlwaysOnTop(mini.AlwaysOnTop)
	win.Hide()
}

// panelWindowConfig 是迷你面板的窗口配置。
//
// 面板要「无系统标题栏、可拖动、不要右上角三颗按钮」：
// WindowFrameless 能去掉按钮，但 Windows 后端只在自定义标题栏模式下处理移动区域，
// 窗口就拖不动了；所以保留自定义标题栏，把按钮压没：
// 它们的高度取自 TitlebarHeight（<=0 会被当成默认 28），压到 1px 即不可见。
func panelWindowConfig(mini core.MiniPanelConfig) vivaapp.Config {
	cfg := vivaapp.Config{
		Title:       "DevBox · 便签",
		Width:       mini.Width,
		Height:      mini.Height,
		WindowMode:  vivaapp.WindowCustomTitlebar,
		Transparent: true,
		// app.ClearColor 是线性浮点色，零值即「全透明」，不是 gfx.Color。
		ClearColor: vivaapp.Color{},
		// 1px：三颗按钮的字形与悬停底色都被裁在这一条里。
		TitlebarHeight: 1,
	}
	// 颜色再全透明一层：窗口按钮样式里「零值」会被填成默认色，
	// 所以必须给一个非零但几乎不可见的 alpha，否则会退回默认的深/浅字形。
	cfg.WindowControls = func() vivaapp.WindowControlsStyle {
		ghost := gfx.RGBA(0, 0, 0, 0.001)
		return vivaapp.WindowControlsStyle{
			Foreground: ghost, Hover: ghost, Pressed: ghost, Close: ghost, CloseForeground: ghost,
		}
	}
	return cfg
}

// savePanelFrame 把面板当前的位置与尺寸写回配置。
func savePanelFrame(o Options, w *vivaapp.Window) {
	rect, ok := w.Frame()
	if !ok {
		return
	}
	o.Config.UI.MiniPanel.X = int(rect.X)
	o.Config.UI.MiniPanel.Y = int(rect.Y)
	o.Config.UI.MiniPanel.Width = int(rect.Width)
	o.Config.UI.MiniPanel.Height = int(rect.Height)
	o.Config.UI.MiniPanel.HasPos = true
	if err := core.Save(o.Paths, o.Config); err != nil && o.Logger != nil {
		o.Logger.Warn("保存面板位置失败", "err", err)
	}
}

// windowConfig 是主窗口配置：自绘标题栏让窗口栏颜色随主题变化，
// 窗口按钮的配色与无障碍名也每帧从当前主题读取。
// editMenuLabels 是文本框与「可选中文本」区域右键菜单的词。
//
// 不配就是框架的英文默认词（Cut / Copy / Paste / Select All），
// 而聊天消息区的文本选择区正是靠这份词表出右键菜单。
func editMenuLabels(i18n *kit.I18n) *ui.EditMenuLabels {
	if i18n == nil {
		return nil
	}
	return &ui.EditMenuLabels{
		Cut:       i18n.T("common.cut"),
		Copy:      i18n.T("common.copy"),
		Paste:     i18n.T("common.paste"),
		SelectAll: i18n.T("common.selectAll"),
	}
}

func windowConfig(sh *shell.Shell, i18n *kit.I18n) vivaapp.Config {
	theme := *sh.Theme()
	return vivaapp.Config{
		Title:          "DevBox",
		Width:          1180,
		Height:         760,
		MinWidth:       900,
		MinHeight:      560,
		WindowMode:     vivaapp.WindowCustomTitlebar,
		TitlebarHeight: shell.TitlebarHeight,
		ClearColor:     vivaAppColor(theme.Background),
		WindowBorderColor: func() vivaapp.Color {
			return vivaAppColor(sh.Theme().Card)
		},
		WindowControls: func() vivaapp.WindowControlsStyle {
			current := *sh.Theme()
			return vivaapp.WindowControlsStyle{
				Foreground:      current.CardForeground,
				Hover:           current.Muted,
				Pressed:         current.Secondary,
				Close:           current.Danger,
				CloseForeground: current.DangerForeground,
				Minimize:        i18n.T("window.minimize"),
				Maximize:        i18n.T("window.maximize"),
				Restore:         i18n.T("window.restore"),
				CloseName:       i18n.T("window.close"),
			}
		},
	}
}

// vivaAppColor 把界面主题色转成窗口配置用的 RGBA。
func vivaAppColor(c gfx.Color) vivaapp.Color {
	return vivaapp.Color{
		Red: float64(c.Red), Green: float64(c.Green), Blue: float64(c.Blue), Alpha: float64(c.Alpha),
	}
}

// systemDark 读系统外观；平台不告诉时按深色处理（与默认配置一致）。
func systemDark() bool {
	return vivaapp.SystemAppearance() == vivaapp.AppearanceDark
}
