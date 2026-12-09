// Package power 是定时关机页：预设/自定义时间、取消与剩余时间显示。
//
// 关机计划由操作系统执行；关闭 DevBox 不会取消计划，应用重启后也不续期。
package power

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
	"github.com/xucux/devbox/internal/platform/clip"
)

// Controller 是关机命令的抽象，测试可注入不真正执行命令的实现。
type Controller interface {
	Schedule(seconds int) error
	Cancel() error
}

type platformController struct{}

func (platformController) Schedule(seconds int) error { return platform.ScheduleShutdown(seconds) }
func (platformController) Cancel() error              { return platform.CancelShutdown() }

// Deps 是定时关机页的依赖。
type Deps struct {
	I18n *kit.I18n
	// Controller 为空时用平台实现；测试注入假实现。
	Controller Controller
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
}

// Feature 是定时关机页。字段只在窗口线程读写。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	preset  int
	custom  string
	pending bool
	at      time.Time
	tickGen int
	err     string

	notice  *alert.Alert
	toaster ui.Toaster
}

// New 构造定时关机页，默认 30 分钟。
func New(d Deps) *Feature {
	return &Feature{deps: d, preset: 30, notice: alert.New()}
}

// ID 返回稳定标识。
func (f *Feature) ID() string { return "power" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.power") }

// OnShow / OnHide：没有后台轮询，倒计时由 AfterFunc 自行驱动。
func (f *Feature) OnShow() {}
func (f *Feature) OnHide() {}

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	i18n := f.deps.I18n
	f.errorBar(c)

	ui.Column(c).FillWidth().FillHeight().Pad(kit.PagePad).Gap(14).Children(func() {
		ui.Text(c, i18n.T("power.hint")).FontSize(11).Muted()

		ui.Text(c, i18n.T("power.preset")).FontSize(13).Bold()
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			for idx, minutes := range []int{15, 30, 60, 120} {
				btn := ui.Button(c.KeyInt(idx), fmt.Sprintf("%d %s", minutes, i18n.T("power.minutesShort")))
				if f.preset == minutes {
					btn = btn.Outline()
				} else {
					btn = btn.Ghost()
				}
				if btn.Clicked() {
					f.preset = minutes
					f.custom = ""
					f.invalidate()
				}
			}
		})

		ui.Text(c, i18n.T("power.custom")).FontSize(13).Bold()
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(c, &f.custom, "", i18n.T("power.minutesPlaceholder")).Width(180)
			if ui.Button(c, i18n.T("power.schedule")).Outline().Clicked() {
				f.schedule()
			}
		})

		ui.Divider(c)

		if f.pending {
			ui.Text(c, i18n.Tf("power.remaining", "time", formatRemaining(time.Until(f.at)))).FontSize(20).Bold()
			ui.Text(c, i18n.Tf("power.at", "time", f.at.Local().Format("15:04:05"))).FontSize(11).Muted()
			if ui.Button(c, i18n.T("power.cancel")).Destructive().Clicked() {
				f.cancel()
			}
		} else {
			ui.Text(c, i18n.T("power.none")).FontSize(14).Muted()
		}

		ui.Text(c, i18n.T("power.systemHint")).FontSize(11).Muted()
		if runtime.GOOS != "windows" {
			ui.Text(c, i18n.T("power.systemHintLinux")).FontSize(11).Muted()
		}
	})

	ui.Toasts(c, &f.toaster)
}

// schedule 按当前选择（自定义优先）安排关机。
func (f *Feature) schedule() {
	minutes, err := f.selectedMinutes()
	if err != nil {
		f.err = f.deps.I18n.T("power.invalidMinutes")
		f.invalidate()
		return
	}
	seconds := minutes * 60
	controller := f.controller()
	at := time.Now().Add(time.Duration(seconds) * time.Second)
	f.async(func() {
		err := controller.Schedule(seconds)
		f.post(func() {
			if err != nil {
				f.err = kit.Humanize(err)
				f.invalidate()
				return
			}
			f.err = ""
			f.pending = true
			f.at = at
			f.toaster.Show(f.deps.I18n.Tf("power.scheduled", "minutes", strconv.Itoa(minutes)), "", ui.ToastSuccess)
			f.startTick()
			f.invalidate()
		})
	})
}

// cancel 取消系统计划。
func (f *Feature) cancel() {
	controller := f.controller()
	f.async(func() {
		err := controller.Cancel()
		f.post(func() {
			if err != nil {
				f.err = kit.Humanize(err)
				f.invalidate()
				return
			}
			f.pending = false
			f.tickGen++ // 让旧的倒计时链失效
			f.toaster.Show(f.deps.I18n.T("power.cancelled"), "", ui.ToastSuccess)
			f.invalidate()
		})
	})
}

// selectedMinutes 返回自定义分钟数；自定义为空时取预设。
func (f *Feature) selectedMinutes() (int, error) {
	raw := strings.TrimSpace(f.custom)
	if raw == "" {
		return f.preset, nil
	}
	minutes, err := strconv.Atoi(raw)
	if err != nil || minutes <= 0 || minutes > 1440 {
		return 0, fmt.Errorf("分钟数需在 1–1440 之间")
	}
	return minutes, nil
}

// startTick 启动每秒重绘；generation 防止取消后旧链继续。
func (f *Feature) startTick() {
	f.tickGen++
	gen := f.tickGen
	f.tick(gen)
}

func (f *Feature) tick(gen int) {
	time.AfterFunc(time.Second, func() {
		f.post(func() {
			if gen != f.tickGen || !f.pending {
				return
			}
			if time.Now().After(f.at) {
				f.pending = false
			}
			f.invalidate()
			if f.pending {
				f.tick(gen)
			}
		})
	})
}

func (f *Feature) controller() Controller {
	if f.deps.Controller != nil {
		return f.deps.Controller
	}
	return platformController{}
}

func (f *Feature) post(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	f.app.Post(fn)
}

func (f *Feature) async(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	go fn()
}

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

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

// formatRemaining 把剩余时间格式化为 mm:ss 或 h:mm:ss。
func formatRemaining(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
