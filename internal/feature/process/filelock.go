package process

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// 文件/文件夹占用查询（进程页的第二个 tab）。
//
// Windows 走 Restart Manager、Linux 扫 /proc/*/fd，都在 platform 里；
// 这里只做「输入 → 后台查询 → 表格展示」。

// 页面 tab 索引，与 View 里的 tabs 顺序一致。
const (
	tabList = iota
	tabFileLock
)

// lockState 是文件占用查询的状态机。
type lockState int

const (
	lockIdle   lockState = iota // 还没查过
	lockBusy                    // 查询中
	lockDone                    // 查到了结果（可能为空）
	lockFailed                  // 查询失败
)

// fileLockView 是文件占用页：路径输入 + 查询按钮 + 结果表格。
func (f *Feature) fileLockView(c ui.C) {
	i18n := f.deps.I18n

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &f.lockPath, "", i18n.T("process.pathPlaceholder")).FillWidth().Grow(1)
		if ui.Button(c, i18n.T("process.pickPath")).Outline().Clicked() {
			f.pickLockPath()
		}
		if ui.Button(c, i18n.T("process.lookup")).Outline().Disabled(f.lockState == lockBusy).Clicked() {
			f.lookupLocks()
		}
	})

	// 从剪贴板带入的路径会走 Receive；这里给一句说明，别让人以为要手动重查。
	ui.Text(c, i18n.T("process.lockHint")).FontSize(11).Muted().PadX(kit.PagePad)

	kit.DrainErrorToast(&f.toaster, &f.lockErr, ui.ToastError)
	if f.lockPermission {
		f.elevateButton(c)
	}

	switch f.lockState {
	case lockBusy:
		ui.Row(c).Grow(1).FillWidth().Center().Gap(10).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.T("process.looking")).FontSize(12).Muted()
		})
		return
	case lockIdle:
		return
	case lockFailed:
		return
	}

	if len(f.lockUsers) == 0 {
		// 「没查到」和「查不了」是两件事，文案分开（见 lockErr 分支）。
		empty.View(c, empty.Spec{Icon: kit.IconEmptyInbox, Boxed: true, Title: i18n.T("process.noLock")}, nil).
			Grow(1).FillWidth()
		return
	}

	columns := []ui.TableColumn{
		{Title: "PID", Width: 80},
		{Title: i18n.T("process.col.name"), Width: 180},
		{Title: i18n.T("process.col.path")},
	}
	// 同进程表：表格放进 ScrollArea，表头钉住、行随区域滚动。
	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Table(c, &f.lockTable, ui.TableSpec{
			Source:  &lockRows{users: &f.lockUsers},
			Columns: columns,
			Striped: true,
		})
	})
}

// pickLockPath 打开内置选择器挑一个文件或目录；选中后回填路径并立即查询。
func (f *Feature) pickLockPath() {
	kit.OpenFilePicker(kit.FilePickerOptions{
		Title:      f.deps.I18n.T("process.pickTitle"),
		AllowDirs:  true,
		InitialDir: pickerStartDir(f.lockPath),
		OnPick: func(path string) {
			f.lockPath = path
			f.lookupLocks()
			f.invalidate()
		},
	})
}

// pickerStartDir 决定选择器的起始目录：
// 当前输入是存在的目录就从它打开，是文件就从父目录打开，否则交给选择器记忆/默认目录。
func pickerStartDir(raw string) string {
	path := strings.TrimSpace(raw)
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return path
	}
	return filepath.Dir(path)
}

// lookupLocks 在后台查询占用，回窗口线程写 model。
func (f *Feature) lookupLocks() {
	path := strings.TrimSpace(f.lockPath)
	f.lockErr = ""
	f.lockPermission = false
	if path == "" {
		f.lockState = lockIdle
		f.lockUsers = nil
		f.invalidate()
		return
	}
	if f.lockFlag.CompareAndSwap(false, true) {
		f.lockState = lockBusy
		f.invalidate()
		go func() {
			users, err := platform.FileLocks(path)
			f.post(func() {
				f.lockFlag.Store(false)
				if err != nil {
					f.lockState = lockFailed
					// 路径不存在与权限不足要分开说：前者是输入问题，后者要提权。
					if errors.Is(err, platform.ErrNotFound) {
						f.lockErr = f.deps.I18n.Tf("process.pathNotFound", "path", path)
					} else {
						f.lockErr = kit.Humanize(err)
						// Restart Manager 在受限路径上会报「没有权限」，
						// 这类失败换个管理员进程就能查，页面直接给提权入口。
						f.lockPermission = isPermission(err)
					}
				} else {
					f.lockState = lockDone
					f.lockUsers = users
				}
				f.invalidate()
			})
		}()
	}
}

// lockRows 是文件占用结果表的数据源。
type lockRows struct {
	users *[]platform.FileUser
}

// Len 返回行数。
func (l *lockRows) Len() int {
	if l.users == nil {
		return 0
	}
	return len(*l.users)
}

// Cell 返回单元格文本。
func (l *lockRows) Cell(row, col int) string {
	if l.users == nil || row < 0 || row >= len(*l.users) {
		return ""
	}
	user := (*l.users)[row]
	switch col {
	case 0:
		return fmt.Sprintf("%d", user.PID)
	case 1:
		if user.Name == "" {
			return "—"
		}
		return user.Name
	case 2:
		if user.Path == "" {
			return "—"
		}
		return user.Path
	}
	return ""
}
