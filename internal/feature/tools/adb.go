package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// ADB 子页签。
const (
	adbTabCommands = iota
	adbTabCheckup
)

// adbDefaultTimeout 是普通 adb 命令的超时；安装 APK 单独放宽。
const adbDefaultTimeout = 15 * time.Second

// adbState 是 ADB 工具的状态。字段只在窗口线程读写。
type adbState struct {
	loaded    bool
	busy      bool
	tab       int
	adbPath   string
	lookupErr string

	devices []adbDevice
	device  string

	output    string
	outputCmd string
	err       string

	customCmd  string
	apkPath    string
	rebootOpen bool
	helpOpen   bool

	// 上报组件体检。
	brand        string
	checkRows    []adbCheckRow
	checkOut     string
	checkErr     string
	checkDevice  string // 体检结果对应的设备；切换设备后失效
	checkScanned bool
}

// adbDevice 是 `adb devices -l` 解析出的一台设备。
type adbDevice struct {
	Serial  string
	State   string
	Model   string
	Product string
}

// adbCommand 是常用命令表里的一项。
type adbCommand struct {
	id       string
	labelKey string
	args     []string
	timeout  time.Duration
}

// adbCommands 只放只读或低风险的常用命令；安装与重启单独处理。
var adbCommands = []adbCommand{
	{"info", "tools.adb.cmd.info", []string{"shell", "getprop ro.product.brand; getprop ro.product.model; getprop ro.build.version.release; getprop ro.build.version.sdk; getprop ro.product.cpu.abi"}, adbDefaultTimeout},
	{"battery", "tools.adb.cmd.battery", []string{"shell", "dumpsys battery"}, adbDefaultTimeout},
	{"screen", "tools.adb.cmd.screen", []string{"shell", "wm size; wm density"}, adbDefaultTimeout},
	{"apps3", "tools.adb.cmd.apps3", []string{"shell", "pm list packages -3"}, adbDefaultTimeout},
	{"apps", "tools.adb.cmd.apps", []string{"shell", "pm list packages"}, adbDefaultTimeout},
	{"storage", "tools.adb.cmd.storage", []string{"shell", "df -h /data"}, adbDefaultTimeout},
	{"ip", "tools.adb.cmd.ip", []string{"shell", "ip -f inet addr show wlan0"}, adbDefaultTimeout},
}

// 包状态与推荐动作。
const (
	adbStateActive      = "active"
	adbStateDisabled    = "disabled"
	adbStateUninstalled = "uninstalled"
	adbStateMissing     = "missing"

	adbActionNone      = ""
	adbActionUninstall = "uninstall"
	adbActionDisable   = "disable"
	adbActionInstall   = "install"
	adbActionEnable    = "enable"
)

// adbCheckPackage 是运营商上报组件清单的一项。
type adbCheckPackage struct {
	pkg           string
	nameKey       string
	scopeKey      string
	defaultAction string
}

// adbCheckRow 是体检结果的一行。
type adbCheckRow struct {
	adbCheckPackage
	state  string
	action string
}

// adbCheckCatalog 是固定清单；体检只认这里出现的包名。
var adbCheckCatalog = []adbCheckPackage{
	{"com.mobiletools.systemhelper", "tools.adb.pkg.systemhelper", "tools.adb.scope.all", adbActionUninstall},
	{"com.miui.dmregservice", "tools.adb.pkg.dmregservice", "tools.adb.scope.xiaomi", adbActionUninstall},
	{"com.xiaomi.registration", "tools.adb.pkg.xiaomiRegistration", "tools.adb.scope.xiaomi", adbActionUninstall},
	{"com.coloros.regservice", "tools.adb.pkg.colorosReg", "tools.adb.scope.oppo", adbActionDisable},
	{"com.oppo.ctautoregist", "tools.adb.pkg.oppoCtauto", "tools.adb.scope.oppo", adbActionDisable},
	{"com.vivo.devicereg", "tools.adb.pkg.vivoDeviceReg", "tools.adb.scope.vivo", adbActionNone},
	{"com.huawei.android.UEInfoCheck", "tools.adb.pkg.huaweiUeInfo", "tools.adb.scope.huawei", adbActionDisable},
	{"com.huawei.android.AutoRegSms", "tools.adb.pkg.huaweiAutoRegSms", "tools.adb.scope.huawei", adbActionDisable},
	{"com.huawei.regservice", "tools.adb.pkg.huaweiReg", "tools.adb.scope.huawei", adbActionDisable},
	{"com.hihonor.android.UEInfoCheck", "tools.adb.pkg.honorUeInfo", "tools.adb.scope.huawei", adbActionDisable},
	{"com.hihonor.android.AutoRegSms", "tools.adb.pkg.honorAutoRegSms", "tools.adb.scope.huawei", adbActionDisable},
	{"com.hihonor.regservice", "tools.adb.pkg.honorReg", "tools.adb.scope.huawei", adbActionDisable},
	{"com.meizu.regservice", "tools.adb.pkg.meizuReg", "tools.adb.scope.meizu", adbActionDisable},
	{"cn.nubia.register", "tools.adb.pkg.nubiaRegister", "tools.adb.scope.nubia", adbActionDisable},
}

// ---------------------------------------------------------------------------
// 执行
// ---------------------------------------------------------------------------

// adbBinary 返回平台上的 adb 可执行文件名。
func adbBinary() string {
	if runtime.GOOS == "windows" {
		return "adb.exe"
	}
	return "adb"
}

// resolveADB 先找 PATH，再找常见 SDK 目录；找不到时给出可操作提示。
func resolveADB() (string, error) {
	if path, err := exec.LookPath("adb"); err == nil {
		return path, nil
	}
	var candidates []string
	for _, name := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if root := strings.TrimSpace(os.Getenv(name)); root != "" {
			candidates = append(candidates, filepath.Join(root, "platform-tools", adbBinary()))
		}
	}
	if runtime.GOOS == "windows" {
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			candidates = append(candidates, filepath.Join(local, "Android", "Sdk", "platform-tools", "adb.exe"))
		}
	} else if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "Android", "Sdk", "platform-tools", "adb"))
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", errors.New("adb not found")
}

// execADB 执行一条 adb 命令，合并 stdout/stderr 并带超时。
func execADB(path, serial string, timeout time.Duration, args ...string) (string, error) {
	if timeout <= 0 {
		timeout = adbDefaultTimeout
	}
	full := args
	if serial != "" {
		full = append([]string{"-s", serial}, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, full...)
	// adb 是控制台程序，GUI 进程直接起它会闪黑框。
	platform.HideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return string(out), fmt.Errorf("命令超时（%s）", timeout)
	}
	return string(out), err
}

// parseADBDevices 解析 `adb devices -l` 的输出。
func parseADBDevices(out string) []adbDevice {
	var devices []adbDevice
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasPrefix(line, "List of devices") ||
			strings.HasPrefix(line, "* daemon") || strings.HasPrefix(line, "adb server") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		device := adbDevice{Serial: fields[0], State: fields[1]}
		for _, field := range fields[2:] {
			if value, ok := strings.CutPrefix(field, "model:"); ok {
				device.Model = strings.ReplaceAll(value, "_", " ")
			}
			if value, ok := strings.CutPrefix(field, "product:"); ok {
				device.Product = value
			}
		}
		devices = append(devices, device)
	}
	return devices
}

// parsePackageList 从 `pm list packages` 输出里提取包名集合。
func parsePackageList(out string) map[string]bool {
	set := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		pkg, ok := strings.CutPrefix(line, "package:")
		if !ok {
			continue
		}
		if pkg = strings.TrimSpace(pkg); pkg != "" {
			set[pkg] = true
		}
	}
	return set
}

// adbErrorLine 优先用系统原话作为人话错误。
func adbErrorLine(err error, out string) string {
	if err == nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return err.Error()
}

// ---------------------------------------------------------------------------
// 体检模型
// ---------------------------------------------------------------------------

// preferredAction 按品牌覆盖默认动作：小米系优先卸载，华为/荣耀优先停用。
func preferredAction(brand string, p adbCheckPackage) string {
	if p.defaultAction == adbActionNone {
		return adbActionNone
	}
	brand = strings.ToLower(brand)
	switch {
	case strings.Contains(brand, "xiaomi"), strings.Contains(brand, "redmi"), strings.Contains(brand, "poco"):
		return adbActionUninstall
	case strings.Contains(brand, "huawei"), strings.Contains(brand, "honor"):
		return adbActionDisable
	}
	return p.defaultAction
}

// buildCheckRows 用三份包名集合算出每个组件当前状态与推荐动作。
func buildCheckRows(brand string, installed, disabled, all map[string]bool) []adbCheckRow {
	rows := make([]adbCheckRow, 0, len(adbCheckCatalog))
	for _, p := range adbCheckCatalog {
		row := adbCheckRow{adbCheckPackage: p}
		switch {
		case installed[p.pkg]:
			if disabled[p.pkg] {
				row.state = adbStateDisabled
				row.action = adbActionEnable
			} else {
				row.state = adbStateActive
				row.action = preferredAction(brand, p)
			}
		case all[p.pkg]:
			row.state = adbStateUninstalled
			row.action = adbActionInstall
		default:
			row.state = adbStateMissing
			row.action = adbActionNone
		}
		rows = append(rows, row)
	}
	return rows
}

// adbCheckPackageKnown 保证动作只作用于清单里的包名。
func adbCheckPackageKnown(pkg string) bool {
	for _, p := range adbCheckCatalog {
		if p.pkg == pkg {
			return true
		}
	}
	return false
}

// adbCheckActionArgs 把动作翻译成 adb 参数；包名只来自清单。
func adbCheckActionArgs(pkg, action string) ([]string, bool) {
	if !adbCheckPackageKnown(pkg) {
		return nil, false
	}
	switch action {
	case adbActionUninstall:
		return []string{"shell", "pm", "uninstall", "-k", "--user", "0", pkg}, true
	case adbActionDisable:
		return []string{"shell", "pm", "disable-user", "--user", "0", pkg}, true
	case adbActionInstall:
		return []string{"shell", "cmd", "package", "install-existing", pkg}, true
	case adbActionEnable:
		return []string{"shell", "pm", "enable", pkg}, true
	}
	return nil, false
}

// adbActionLabelKey 返回动作按钮的 i18n 键。
func adbActionLabelKey(action string) string {
	switch action {
	case adbActionUninstall:
		return "tools.adb.action.uninstall"
	case adbActionDisable:
		return "tools.adb.action.disable"
	case adbActionInstall:
		return "tools.adb.action.install"
	case adbActionEnable:
		return "tools.adb.action.enable"
	}
	return "tools.adb.action.none"
}

// adbStateLabelKey 返回状态徽标的 i18n 键。
func adbStateLabelKey(state string) string {
	switch state {
	case adbStateActive:
		return "tools.adb.state.active"
	case adbStateDisabled:
		return "tools.adb.state.disabled"
	case adbStateUninstalled:
		return "tools.adb.state.uninstalled"
	}
	return "tools.adb.state.missing"
}

// pickADBDevice 在设备列表变化后尽量保留当前选择。
func pickADBDevice(devices []adbDevice, current string) string {
	for _, device := range devices {
		if device.Serial == current {
			return current
		}
	}
	for _, device := range devices {
		if device.State == "device" {
			return device.Serial
		}
	}
	if len(devices) > 0 {
		return devices[0].Serial
	}
	return ""
}

// ---------------------------------------------------------------------------
// 页面
// ---------------------------------------------------------------------------

// adbView 是 ADB 工具页：设备与常用命令 / 上报组件体检。
func (f *Feature) adbView(c ui.C) {
	i18n := f.deps.I18n
	if !f.adb.loaded && !f.adb.busy {
		f.refreshADBDevices()
	}

	if f.adb.lookupErr != "" {
		ui.Text(c, i18n.T("tools.adb.missing")).FontSize(12)
		ui.Text(c, i18n.T("tools.adb.missingHint")).FontSize(10).Muted()
	}

	tabs := []int{adbTabCommands, adbTabCheckup}
	ui.Tabs(c, &f.adb.tab, tabs, func(v int) string {
		if v == adbTabCheckup {
			return i18n.T("tools.adb.tab.checkup")
		}
		return i18n.T("tools.adb.tab.commands")
	})

	f.adbDeviceBar(c)

	switch f.adb.tab {
	case adbTabCheckup:
		f.adbCheckupView(c)
	default:
		f.adbCommandsView(c)
	}

	f.adbRebootDialog(c)
	f.adbHelpDialog(c)
}

// adbDeviceBar 是设备选择与刷新；两个子页共用。
func (f *Feature) adbDeviceBar(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.adb.device")).FontSize(11).Muted()
		if len(f.adb.devices) == 0 {
			ui.Text(c, i18n.T("tools.adb.noDevice")).FontSize(11).Muted()
		} else {
			serials := make([]string, len(f.adb.devices))
			for i, device := range f.adb.devices {
				serials[i] = device.Serial
			}
			ui.Select(c, &f.adb.device, serials, func(serial string) string {
				for _, device := range f.adb.devices {
					if device.Serial == serial && device.Model != "" {
						return serial + " · " + device.Model
					}
				}
				return serial
			})
		}
		if ui.Button(c, i18n.T("tools.adb.refresh")).Outline().Small().Clicked() {
			f.refreshADBDevices()
		}
		if f.adb.busy {
			ui.Spinner(c)
		}
		ui.Spacer(c)
		if f.adb.adbPath != "" {
			ui.Text(c, f.adb.adbPath).FontSize(10).Muted().Ellipsis().Grow(1)
		}
	})
	if hint := f.adbDeviceHint(); hint != "" {
		ui.Text(c, hint).FontSize(10).Muted()
	}
}

// adbDeviceHint 把未授权/离线状态翻成人话。
func (f *Feature) adbDeviceHint() string {
	state := ""
	for _, device := range f.adb.devices {
		if device.Serial == f.adb.device {
			state = device.State
			break
		}
	}
	switch state {
	case "unauthorized":
		return f.deps.I18n.T("tools.adb.unauthorized")
	case "offline", "recovery", "sideload", "bootloader":
		return f.deps.I18n.Tf("tools.adb.offline", "state", state)
	}
	return ""
}

// adbDeviceReady 表示当前设备可以执行命令。
func (f *Feature) adbDeviceReady() bool {
	if f.adb.adbPath == "" || f.adb.device == "" {
		return false
	}
	for _, device := range f.adb.devices {
		if device.Serial == f.adb.device {
			return device.State == "device"
		}
	}
	return false
}

// adbCommandsView 是「设备与命令」子页。
func (f *Feature) adbCommandsView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.adb.err)

	ready := f.adbDeviceReady()
	ui.Text(c, i18n.T("tools.adb.commands")).FontSize(11).Muted()
	ui.Grid(c, 170).FillWidth().Gap(8).Children(func() {
		for _, command := range adbCommands {
			cc := c.Key("adb.cmd." + command.id)
			button := ui.Button(cc, i18n.T(command.labelKey)).Outline().FillWidth()
			if !ready || f.adb.busy {
				button = button.Disabled(true)
			}
			if button.Clicked() {
				f.runADBCommand(command)
			}
		}
	})

	if ready {
		f.adbCustomRow(c)
		f.adbInstallRow(c)
	}

	ui.Text(c, i18n.T("tools.adb.output")).FontSize(11).Muted()
	if f.adb.outputCmd != "" {
		ui.Text(c, f.adb.outputCmd).FontSize(10).Muted().Ellipsis()
	}
	ui.TextArea(c, &f.adb.output, "", i18n.T("tools.adb.emptyOutput")).
		FillWidth().Grow(1).Mono().ReadOnly(true)
}

// adbCustomRow 是自定义 shell 命令与重启入口。
func (f *Feature) adbCustomRow(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		field := ui.TextField(c, &f.adb.customCmd, "", i18n.T("tools.adb.customPlaceholder")).
			FillWidth().Grow(1).Mono()
		run := ui.Button(c, i18n.T("tools.adb.run")).Outline()
		if f.adb.busy || strings.TrimSpace(f.adb.customCmd) == "" {
			run = run.Disabled(true)
		}
		runClicked := run.Clicked()
		if field.Submitted() || runClicked {
			f.runADBCustomCommand()
		}
		reboot := ui.Button(c, i18n.T("tools.adb.reboot")).Outline()
		if f.adb.busy {
			reboot = reboot.Disabled(true)
		}
		if reboot.Clicked() {
			f.adb.rebootOpen = true
		}
	})
}

// adbInstallRow 是 APK 安装入口。
func (f *Feature) adbInstallRow(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &f.adb.apkPath, "", i18n.T("tools.adb.installApk")).
			FillWidth().Grow(1)
		if ui.Button(c, i18n.T("tools.adb.pickApk")).Outline().Clicked() {
			kit.OpenFilePicker(kit.FilePickerOptions{
				Title:    i18n.T("tools.adb.pickApk"),
				Patterns: []string{"*.apk"},
				OnPick: func(path string) {
					f.adb.apkPath = path
					f.invalidate()
				},
			})
		}
		install := ui.Button(c, i18n.T("tools.adb.install")).Outline()
		if f.adb.busy || strings.TrimSpace(f.adb.apkPath) == "" {
			install = install.Disabled(true)
		}
		if install.Clicked() {
			f.installADBAPK()
		}
	})
}

// adbCheckupView 是「上报组件体检」子页。
func (f *Feature) adbCheckupView(c ui.C) {
	i18n := f.deps.I18n
	if f.adb.device == "" {
		f.adb.checkRows = nil
		f.adb.checkDevice = ""
		f.adb.checkScanned = false
		f.adb.brand = ""
	} else if f.adb.checkDevice != f.adb.device && !f.adb.busy {
		// 换设备后旧结果不再可信，清掉再体检。
		f.adb.checkRows = nil
		f.adb.checkOut = ""
		f.adb.brand = ""
		f.scanADBCheckup()
	}
	f.errorBar(c, &f.adb.checkErr)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.adb.check.brand")+"："+dashADB(f.adb.brand)).FontSize(11)
		ui.Text(c, i18n.T("tools.adb.check.hint")).FontSize(10).Muted().Grow(1).Ellipsis()
		if ui.Button(c, i18n.T("tools.adb.check.help")).Ghost().Small().Clicked() {
			f.adb.helpOpen = true
		}
		btn := ui.Button(c, i18n.T("tools.adb.check.scan")).Outline().Small()
		if f.adb.busy || !f.adbDeviceReady() {
			btn = btn.Disabled(true)
		}
		if btn.Clicked() {
			f.scanADBCheckup()
		}
	})

	if f.adb.busy && !f.adb.checkScanned {
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.T("tools.adb.check.scanning")).FontSize(11).Muted()
		})
		return
	}

	rows := 0
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, row := range f.adb.checkRows {
				if row.state == adbStateMissing {
					continue
				}
				rows++
				f.adbCheckRowView(c, row)
			}
			if rows == 0 {
				ui.Text(c, i18n.T("tools.adb.check.empty")).FontSize(11).Muted()
			}
		})
	})

	if f.adb.checkOut != "" {
		ui.Text(c, i18n.T("tools.adb.check.output")).FontSize(10).Muted()
		ui.TextArea(c, &f.adb.checkOut, "", "").FillWidth().Height(96).Mono().ReadOnly(true)
	}
}

// adbCheckRowView 画一个组件的状态与动作。
func (f *Feature) adbCheckRowView(c ui.C, row adbCheckRow) {
	i18n := f.deps.I18n
	theme := c.Theme()
	cc := c.Key("adb.check." + row.pkg)
	ui.Row(cc).FillWidth().Pad(10).Radius(8).Gap(10).Items(ui.Center).
		Background(theme.Card).Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Row(cc).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(cc, i18n.T(row.nameKey)).FontSize(12).Bold()
				ui.Badge(cc, i18n.T(adbStateLabelKey(row.state))).Width(58)
				ui.Text(cc, i18n.T(row.scopeKey)).FontSize(10).Muted()
			})
			ui.Text(cc, row.pkg).FontSize(10).Muted().Ellipsis()
		})
		if row.action == adbActionNone {
			ui.Text(cc, i18n.T("tools.adb.action.none")).FontSize(10).Muted()
			return
		}
		button := ui.Button(cc, i18n.T(adbActionLabelKey(row.action))).Outline().Small()
		if f.adb.busy {
			button = button.Disabled(true)
		}
		if button.Clicked() {
			f.applyADBCheckAction(row)
		}
	})
}

// adbRebootDialog 是重启设备的二次确认。
func (f *Feature) adbRebootDialog(c ui.C) {
	if !f.adb.rebootOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.adb.rebootOpen, i18n.T("tools.adb.rebootTitle"), ui.ModalSpec{Width: 420},
		func() {
			ui.Text(c, i18n.T("tools.adb.rebootBody")).FontSize(12)
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.adb.rebootOpen = false
			}
			if ui.Button(c, i18n.T("tools.adb.confirm")).Outline().Clicked() {
				f.adb.rebootOpen = false
				f.runADB([]string{"reboot"}, adbDefaultTimeout, func(out string, err error) {
					f.adb.output = out
					f.adb.outputCmd = i18n.T("tools.adb.reboot")
					f.adb.err = f.adbCommandError(err, out)
					f.refreshADBDevices()
				})
			}
		})
}

// adbHelpDialog 是「上报组件体检」的使用说明：把前置步骤、动作含义与常见问题讲清楚。
func (f *Feature) adbHelpDialog(c ui.C) {
	if !f.adb.helpOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.adb.helpOpen, i18n.T("tools.adb.help.title"), ui.ModalSpec{Width: 780, Height: 560},
		func() {
			ui.Scroll(c).Grow(1).FillHeight().Children(func() {
				ui.Column(c).Gap(12).Children(func() {
					adbHelpSection(c, i18n.T("tools.adb.help.usbTitle"), i18n.T("tools.adb.help.usbBody"))
					adbHelpSection(c, i18n.T("tools.adb.help.scanTitle"), i18n.T("tools.adb.help.scanBody"))
					adbHelpSection(c, i18n.T("tools.adb.help.actionTitle"), i18n.T("tools.adb.help.actionBody"))
					adbHelpSection(c, i18n.T("tools.adb.help.brandTitle"), i18n.T("tools.adb.help.brandBody"))
					adbHelpSection(c, i18n.T("tools.adb.help.faqTitle"), i18n.T("tools.adb.help.faqBody"))
					adbHelpSection(c, i18n.T("tools.adb.help.safeTitle"), i18n.T("tools.adb.help.safeBody"))
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("tools.adb.help.close")).Clicked() {
				f.adb.helpOpen = false
			}
		})
}

// adbHelpSection 画一段说明：标题 + 可换行正文。
func adbHelpSection(c ui.C, title, body string) {
	ui.Text(c, title).FontSize(12).Bold()
	ui.Wrap(c, body).FontSize(11).Muted()
}

func dashADB(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

// ---------------------------------------------------------------------------
// 动作
// ---------------------------------------------------------------------------

// refreshADBDevices 在后台定位 adb 并刷新设备列表。
func (f *Feature) refreshADBDevices() {
	if f.adb.busy {
		return
	}
	f.adb.busy = true
	f.adb.err = ""
	f.invalidate()
	go func() {
		path, err := resolveADB()
		if err != nil {
			f.post(func() {
				f.adb.loaded = true
				f.adb.busy = false
				f.adb.adbPath = ""
				f.adb.lookupErr = err.Error()
				f.adb.devices = nil
				f.adb.device = ""
				f.invalidate()
			})
			return
		}
		out, runErr := execADB(path, "", adbDefaultTimeout, "devices", "-l")
		devices := parseADBDevices(out)
		f.post(func() {
			f.adb.loaded = true
			f.adb.busy = false
			f.adb.adbPath = path
			f.adb.lookupErr = ""
			f.adb.devices = devices
			f.adb.err = f.adbCommandError(runErr, out)
			f.adb.device = pickADBDevice(devices, f.adb.device)
			f.invalidate()
		})
	}()
}

// runADB 在后台执行一条命令，结果通过 post 回到窗口线程。
func (f *Feature) runADB(args []string, timeout time.Duration, done func(out string, err error)) {
	if f.adb.busy || f.adb.adbPath == "" || f.adb.device == "" {
		return
	}
	path, serial := f.adb.adbPath, f.adb.device
	f.adb.busy = true
	f.adb.err = ""
	f.invalidate()
	go func() {
		out, err := execADB(path, serial, timeout, args...)
		f.post(func() {
			f.adb.busy = false
			if done != nil {
				done(out, err)
			}
			f.invalidate()
		})
	}()
}

// runADBCommand 执行常用命令表里的一项。
func (f *Feature) runADBCommand(command adbCommand) {
	f.runADB(command.args, command.timeout, func(out string, err error) {
		f.adb.output = out
		f.adb.outputCmd = f.deps.I18n.T(command.labelKey)
		f.adb.err = f.adbCommandError(err, out)
	})
}

// runADBCustomCommand 执行用户输入的 shell 命令。
func (f *Feature) runADBCustomCommand() {
	command := strings.TrimSpace(f.adb.customCmd)
	if command == "" {
		return
	}
	f.runADB([]string{"shell", command}, adbDefaultTimeout, func(out string, err error) {
		f.adb.output = out
		f.adb.outputCmd = "adb shell " + command
		f.adb.err = f.adbCommandError(err, out)
	})
}

// installADBAPK 安装用户选择的 APK。
func (f *Feature) installADBAPK() {
	path := strings.TrimSpace(f.adb.apkPath)
	if path == "" {
		f.adb.err = f.deps.I18n.T("tools.adb.pickApkFirst")
		f.invalidate()
		return
	}
	f.runADB([]string{"install", "-r", path}, 2*time.Minute, func(out string, err error) {
		f.adb.output = out
		f.adb.outputCmd = f.deps.I18n.T("tools.adb.installApk")
		f.adb.err = f.adbCommandError(err, out)
		if err == nil {
			f.toaster.Show(f.deps.I18n.T("tools.adb.done"), "", ui.ToastSuccess)
		}
	})
}

// scanADBCheckup 在后台读取品牌与三份包名列表，然后生成体检结果。
func (f *Feature) scanADBCheckup() {
	if f.adb.busy || f.adb.adbPath == "" || f.adb.device == "" {
		return
	}
	path, serial := f.adb.adbPath, f.adb.device
	f.adb.busy = true
	f.adb.checkDevice = serial
	f.adb.checkScanned = false
	f.adb.checkErr = ""
	f.invalidate()
	go func() {
		brandOut, brandErr := execADB(path, serial, adbDefaultTimeout, "shell", "getprop", "ro.product.brand")
		installedOut, installedErr := execADB(path, serial, adbDefaultTimeout, "shell", "pm", "list", "packages")
		disabledOut, disabledErr := execADB(path, serial, adbDefaultTimeout, "shell", "pm", "list", "packages", "-d")
		allOut, allErr := execADB(path, serial, adbDefaultTimeout, "shell", "pm", "list", "packages", "-u")

		brand := strings.TrimSpace(firstADBLine(brandOut))
		rows := buildCheckRows(brand, parsePackageList(installedOut), parsePackageList(disabledOut), parsePackageList(allOut))

		var problems []string
		var raw []string
		for _, item := range []struct {
			err error
			out string
		}{
			{brandErr, brandOut},
			{installedErr, installedOut},
			{disabledErr, disabledOut},
			{allErr, allOut},
		} {
			if line := adbErrorLine(item.err, item.out); line != "" {
				problems = append(problems, line)
			}
			if item.err != nil && strings.TrimSpace(item.out) != "" {
				raw = append(raw, strings.TrimSpace(item.out))
			}
		}

		f.post(func() {
			f.adb.busy = false
			if f.adb.device != serial {
				// 设备已经切换，丢弃旧结果；新设备会触发新的体检。
				f.invalidate()
				return
			}
			f.adb.brand = brand
			f.adb.checkRows = rows
			f.adb.checkScanned = true
			if len(problems) > 0 {
				f.adb.checkErr = f.deps.I18n.Tf("tools.adb.failed", "err", strings.Join(problems, " · "))
			} else {
				f.adb.checkErr = ""
			}
			if len(raw) > 0 {
				f.adb.checkOut = strings.Join(raw, "\n\n")
			}
			f.invalidate()
		})
	}()
}

// applyADBCheckAction 执行体检行上的动作，完成后自动复检。
func (f *Feature) applyADBCheckAction(row adbCheckRow) {
	args, ok := adbCheckActionArgs(row.pkg, row.action)
	if !ok {
		return
	}
	i18n := f.deps.I18n
	f.runADB(args, adbDefaultTimeout, func(out string, err error) {
		f.adb.checkOut = out
		f.adb.output = out
		f.adb.outputCmd = "adb shell " + strings.Join(args[1:], " ")
		if err != nil {
			f.adb.checkErr = i18n.Tf("tools.adb.failed", "err", adbErrorLine(err, out))
			f.invalidate()
		} else {
			f.adb.checkErr = ""
			f.toaster.Show(i18n.Tf("tools.adb.actionDone", "name", i18n.T(row.nameKey)), "", ui.ToastSuccess)
		}
		// 不论成败都复检，按手机实际状态重新渲染。
		f.scanADBCheckup()
	})
}

// adbCommandError 把退出错误翻成带系统原话的人话错误。
func (f *Feature) adbCommandError(err error, out string) string {
	if err == nil {
		return ""
	}
	return f.deps.I18n.Tf("tools.adb.failed", "err", adbErrorLine(err, out))
}

// firstADBLine 返回第一行非空文本。
func firstADBLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(strings.TrimRight(line, "\r")); line != "" {
			return line
		}
	}
	return ""
}
