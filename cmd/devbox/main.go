// Command devbox 是 DevBox 的入口，只做装配：
// 解析目录 → 载入配置 → 建日志 → 抢单实例 → 探测平台能力 → 交给 app.Boot。
//
// 这里不写任何业务逻辑，也不直接碰 UI。
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"

	devapp "github.com/xucux/devbox/internal/app"
	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/platform/caps"
)

// version 是程序版本，必须与 viva.toml 的 [app] version 一致（scripts/build.sh 会校验）。
//
// 声明成变量而不是常量，开发版构建用 -ldflags "-X main.version=…" 注入
// 「0.1.1-dev.<sha>」这类字符串；发行版保持与清单一致。
var version = "0.2.14"

// memoryLimitBytes 是进程软内存上限（GOMEMLIMIT）。
//
// 聊天图片/GIF 位图与文本光栅化会制造瞬时峰值，默认 GOGC=100 时堆目标 = 2× 存活量，
// RSS 峰值后长期停在高位。300MB 相对空载基线（约 88MB）有 3 倍余量，
// 只让 GC 在接近上限时更积极，不改变任何业务行为。
const memoryLimitBytes = 300 << 20

// applyMemoryLimit 设置进程软内存上限；用户显式设了 GOMEMLIMIT 环境变量时尊重它。
//
// debug.SetMemoryLimit 会覆盖环境变量，所以这里先判断环境变量是否存在。
func applyMemoryLimit() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	debug.SetMemoryLimit(memoryLimitBytes)
}

func main() {
	applyMemoryLimit()
	// -version 在启动界面之前返回：构建脚本与排查都靠它确认版本真的进了二进制。
	showVersion := flag.Bool("version", false, "打印版本后退出")
	// -autostart 由开机自启项传入：启动后隐藏主窗口，只留在托盘。
	startHidden := flag.Bool("autostart", false, "开机自启：启动后隐藏到托盘")
	// -page 指定启动后直接打开的功能页（如 net.routes）；由「以管理员身份重启」传入。
	startPage := flag.String("page", "", "启动后直接打开的功能页（如 net.routes）")
	flag.Parse()
	if *showVersion {
		fmt.Printf("devbox %s\n", version)
		return
	}

	paths, err := core.Resolve()
	if err != nil {
		fmt.Fprintln(os.Stderr, "初始化数据目录失败:", err)
		os.Exit(1)
	}

	cfg, loadErr := core.Load(paths)
	logger := core.NewLogger(paths, cfg.Log.Level)
	defer logger.Close()

	if loadErr != nil {
		logger.Warn("配置载入异常，已回落默认值", "err", loadErr)
	}

	instance, err := devapp.AcquireInstance()
	if err != nil {
		logger.Warn("单实例检测失败，按独立进程继续", "err", err)
	}
	if instance.Secondary() {
		// 开机自启遇到已有实例：不唤醒窗口，安静退出即可。
		if !*startHidden {
			if wakeErr := instance.Wake(); wakeErr != nil {
				logger.Warn("唤醒已有实例失败", "err", wakeErr)
			}
		}
		logger.Info("已有实例在运行，本次启动退出")
		return
	}
	defer instance.Close()

	caps := caps.Detect()
	logger.Info("启动",
		"version", version,
		"os", runtime.GOOS,
		"data", paths.Root,
		"caps.multiWindow", caps.MultiWindow,
		"caps.transparent", caps.TransparentWindow,
	)

	if err := devapp.Boot(devapp.Options{
		Paths:       paths,
		Config:      cfg,
		Logger:      logger,
		Caps:        caps,
		Version:     version,
		Instance:    instance,
		StartHidden: *startHidden,
		StartPage:   *startPage,
	}); err != nil {
		logger.Error("界面退出", "err", err)
		os.Exit(1)
	}
	logger.Info("正常退出")
}
