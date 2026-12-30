package env

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// hostsFilePath 返回系统 hosts 路径。
func hostsFilePath() string {
	if runtime.GOOS == "windows" {
		root := strings.TrimSpace(os.Getenv("SystemRoot"))
		if root == "" {
			root = `C:\Windows`
		}
		return filepath.Join(root, "System32", "drivers", "etc", "hosts")
	}
	return "/etc/hosts"
}

// probeHostsWritable 只探测能否写入，不修改文件内容。
//
// 以只写方式打开后立刻关闭：有权限则成功，没权限返回错误。
// 比 IsElevated 更贴近真实结果（ACL 允许时普通用户也能写）。
func probeHostsWritable(path string) bool {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_ = file.Close()
	return true
}

// hostsEdited 判断编辑区是否与磁盘内容不同。
func (f *Feature) hostsEdited() bool {
	return f.hostsText != f.hostsOriginal
}

// hostsView 是 Hosts 编辑页。
func (f *Feature) hostsView(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).Fill().Pad(kit.PagePad).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("env.hosts.path")+"："+dashText(f.hostsPath, i18n.T("env.jdk.none"))).
				FontSize(10).Muted().Ellipsis().Grow(1)
			revert := ui.Button(c, i18n.T("env.hosts.revert")).Outline().Small()
			if !f.hostsEdited() {
				revert = revert.Disabled(true)
			}
			if revert.Clicked() {
				f.hostsText = f.hostsOriginal
				f.invalidate()
			}
			save := ui.Button(c, i18n.T("env.hosts.save"))
			if !f.hostsWritable || !f.hostsEdited() {
				save = save.Disabled(true)
			}
			if save.Clicked() {
				f.saveHosts()
			}
		})

		switch {
		case !f.hostsWritable:
			f.hostsReadonlyBanner(c)
		case f.hostsEdited():
			ui.Text(c, i18n.T("env.hosts.dirty")).FontSize(10).Muted()
		default:
			ui.Text(c, i18n.T("env.hosts.clean")).FontSize(10).Muted()
		}

		ui.TextArea(c, &f.hostsText, "", i18n.T("env.hosts.placeholder")).
			FillWidth().Grow(1).Mono()
	})
}

// hostsReadonlyBanner 在当前进程写不了 hosts 时提示权限，并在平台支持时给出
// 「以管理员身份重启」入口——和路由页同一套做法，不让用户自己去关掉程序重开。
//
// 已提权或 Linux/macOS（需要 root 启动）时 RelaunchElevated 为 nil，只保留提示文案。
func (f *Feature) hostsReadonlyBanner(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("env.hosts.readonly")).FontSize(10).Color(c.Theme().Warning).Grow(1)
		if f.deps.RelaunchElevated != nil {
			if ui.Button(c, i18n.T("env.relaunchElevated")).Outline().Small().Clicked() {
				f.deps.RelaunchElevated()
			}
		}
	})
}

// saveHosts 先落快照，再原子替换 hosts 文件。
func (f *Feature) saveHosts() {
	i18n := f.deps.I18n
	if !f.hostsWritable {
		f.failMsg(i18n.T("env.hosts.readonly"))
		return
	}
	if !f.hostsEdited() {
		f.toaster.Show(i18n.T("env.hosts.noChange"), "", ui.ToastInfo)
		return
	}
	if err := f.saveSnapshot(Snapshot{
		Scope: "hosts", Variable: "hosts", FilePath: f.hostsPath,
		OldValue: f.hostsOriginal, NewValue: f.hostsText, Note: "edit hosts",
	}); err != nil {
		f.fail(err)
		return
	}
	if err := writeFileAtomic(f.hostsPath, []byte(f.hostsText)); err != nil {
		f.fail(err)
		return
	}
	f.hostsOriginal = f.hostsText
	f.toaster.Show(i18n.T("env.hosts.saved"), "", ui.ToastSuccess)
	f.invalidate()
}
