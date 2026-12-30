package net

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// 路由增删的界面状态与流程。
//
// 增删都需要管理员/root 权限：非管理员时只读，顶部常驻提权入口，
// 管理员操作一律放 goroutine + Post 回窗口线程（窗口线程不阻塞）。

// routeForm 是新增 IPv4 路由弹窗里的输入。
type routeForm struct {
	Dest    string
	Mask    string
	Gateway string
	Metric  string
	Iface   int
}

// routeFormError 是表单校验结果：Key 非空表示失败（i18n 键），Net 仅主机位错误时给出建议网络地址。
type routeFormError struct {
	Key string
	Net string
}

// routeAdminBanner 在非管理员时提示权限并给出「以管理员身份重启」入口。
func (f *Feature) routeAdminBanner(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().PadX(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		msg := i18n.T("net.routesNeedAdmin")
		if f.deps.RelaunchElevated == nil {
			msg = i18n.T("net.routesNeedRoot")
		}
		ui.Text(c, msg).FontSize(11).Color(c.Theme().Warning)
		ui.Spacer(c)
		if f.deps.RelaunchElevated != nil {
			if ui.Button(c, i18n.T("net.relaunchElevated")).Outline().Small().Clicked() {
				f.deps.RelaunchElevated()
			}
		}
	})
}

// openRouteAdd 打开新增路由弹窗并异步读取网卡列表。
func (f *Feature) openRouteAdd() {
	if !f.deps.Elevated {
		f.toaster.Show(f.deps.I18n.T("net.routesNeedAdmin"), "", ui.ToastWarning)
		f.invalidate()
		return
	}
	f.routeAddErr = ""
	f.routeForm = routeForm{Mask: "24", Metric: "1"}
	f.routeAddOpen = true
	f.loadRouteInterfaces()
	f.invalidate()
}

// loadRouteInterfaces 读取可用网卡；默认选中默认路由所在接口。
func (f *Feature) loadRouteInterfaces() {
	if f.routeIfacesBusy {
		return
	}
	f.routeIfacesBusy = true
	f.routeIfacesErr = ""
	f.routeIfaces = nil
	f.invalidate()

	apply := func(ifs []platform.RouteInterface, err error) {
		f.routeIfacesBusy = false
		if err != nil {
			f.routeIfacesErr = kit.Humanize(err)
			f.invalidate()
			return
		}
		f.routeIfaces = ifs
		f.routeForm.Iface = f.defaultRouteInterface()
		f.invalidate()
	}
	if f.app == nil {
		apply(platform.ListRouteInterfaces())
		return
	}
	go func() {
		ifs, err := platform.ListRouteInterfaces()
		f.post(func() { apply(ifs, err) })
	}()
}

// defaultRouteInterface 选一个默认出口接口：优先默认路由（0.0.0.0/0）所在网卡。
func (f *Feature) defaultRouteInterface() int {
	has := func(idx int) bool {
		for _, it := range f.routeIfaces {
			if it.Index == idx {
				return true
			}
		}
		return false
	}
	for _, r := range f.routes {
		if r.Destination == "0.0.0.0" && r.PrefixLen == 0 && r.InterfaceIndex > 0 && has(r.InterfaceIndex) {
			return r.InterfaceIndex
		}
	}
	if len(f.routeIfaces) > 0 {
		return f.routeIfaces[0].Index
	}
	return 0
}

// routeAddDialog 是新增 IPv4 路由的表单弹窗。
func (f *Feature) routeAddDialog(c ui.C) {
	if !f.routeAddOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Modal(c, &f.routeAddOpen, i18n.T("net.route.addTitle"),
		ui.ModalSpec{Width: 520, Height: 340},
		func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					ui.Column(c).Grow(1).Gap(3).Children(func() {
						ui.Text(c, i18n.T("net.route.dest")).FontSize(10).Muted()
						ui.TextField(c, &f.routeForm.Dest, i18n.T("net.route.dest"),
							i18n.T("net.route.destPlaceholder")).FillWidth()
					})
					ui.Column(c).Width(170).Gap(3).Children(func() {
						ui.Text(c, i18n.T("net.route.mask")).FontSize(10).Muted()
						ui.TextField(c, &f.routeForm.Mask, i18n.T("net.route.mask"),
							i18n.T("net.route.maskPlaceholder")).FillWidth()
					})
				})
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					ui.Text(c, i18n.T("net.route.gateway")).FontSize(10).Muted()
					ui.TextField(c, &f.routeForm.Gateway, i18n.T("net.route.gateway"),
						i18n.T("net.route.gatewayPlaceholder")).FillWidth()
				})
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					ui.Column(c).Grow(1).Gap(3).Children(func() {
						ui.Text(c, i18n.T("net.route.interface")).FontSize(10).Muted()
						f.routeInterfaceSelect(c)
					})
					ui.Column(c).Width(110).Gap(3).Children(func() {
						ui.Text(c, i18n.T("net.route.metric")).FontSize(10).Muted()
						ui.TextField(c, &f.routeForm.Metric, i18n.T("net.route.metric"), "1").FillWidth()
					})
				})
				ui.Text(c, i18n.T("net.route.hint")).FontSize(10).Muted()
				if f.routeAddErr != "" {
					ui.Text(c, f.routeAddErr).FontSize(11).Color(theme.Danger)
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("net.route.submit")).Loading(f.routeOpBusy.Load()).Clicked() {
				f.submitRouteAdd()
			}
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.routeAddOpen = false
			}
		},
	)
}

// routeInterfaceSelect 是出口接口下拉；网卡还没读完或没有网卡时用文字占位。
func (f *Feature) routeInterfaceSelect(c ui.C) {
	i18n := f.deps.I18n
	if f.routeIfacesBusy {
		ui.Row(c).Items(ui.Center).Gap(6).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.T("net.route.loadingIfaces")).FontSize(11).Muted()
		})
		return
	}
	if len(f.routeIfaces) == 0 {
		msg := i18n.T("net.route.noIfaces")
		if f.routeIfacesErr != "" {
			msg = f.routeIfacesErr
		}
		ui.Text(c, msg).FontSize(11).Muted()
		return
	}
	ids := make([]int, 0, len(f.routeIfaces))
	for _, it := range f.routeIfaces {
		ids = append(ids, it.Index)
	}
	ui.Select(c, &f.routeForm.Iface, ids, func(v int) string {
		for _, it := range f.routeIfaces {
			if it.Index == v {
				return fmt.Sprintf("%s (%d)", it.Name, it.Index)
			}
		}
		return strconv.Itoa(v)
	}).FillWidth()
}

// submitRouteAdd 校验表单并后台新增路由。
func (f *Feature) submitRouteAdd() {
	i18n := f.deps.I18n
	spec, ferr := parseRouteForm(f.routeForm)
	if ferr.Key != "" {
		f.routeAddErr = i18n.Tf(ferr.Key, "net", ferr.Net)
		f.invalidate()
		return
	}
	if !f.routeOpBusy.CompareAndSwap(false, true) {
		return
	}
	f.routeAddErr = ""
	f.invalidate()

	apply := func(err error) {
		f.routeOpBusy.Store(false)
		if err != nil {
			switch {
			case errors.Is(err, platform.ErrPermission):
				f.routeAddErr = i18n.T("net.routesNeedAdmin")
			case errors.Is(err, platform.ErrExists):
				f.routeAddErr = i18n.T("net.route.exists")
			default:
				f.routeAddErr = kit.Humanize(err)
			}
			f.invalidate()
			return
		}
		f.routeAddOpen = false
		f.routeAddErr = ""
		f.toaster.Show(i18n.T("net.route.added"), "", ui.ToastSuccess)
		f.refreshRoutes()
		f.invalidate()
	}
	if f.app == nil {
		apply(platform.AddRoute(spec))
		return
	}
	go func() {
		err := platform.AddRoute(spec)
		f.post(func() { apply(err) })
	}()
}

// askDeleteRoute 点击路由行后弹删除确认；非管理员只提示权限。
func (f *Feature) askDeleteRoute(entry platform.RouteEntry) {
	if !f.deps.Elevated {
		f.toaster.Show(f.deps.I18n.T("net.routesNeedAdmin"), "", ui.ToastWarning)
		f.invalidate()
		return
	}
	f.routeDeleteTarget = entry
	f.routeDeleteOpen = true
	f.routeActionErr = ""
	f.invalidate()
}

// routeDeleteDialog 是删除路由的二次确认：展示完整条目，避免删错。
func (f *Feature) routeDeleteDialog(c ui.C) {
	if !f.routeDeleteOpen {
		return
	}
	i18n := f.deps.I18n
	t := f.routeDeleteTarget

	ui.Modal(c, &f.routeDeleteOpen, i18n.T("net.route.deleteTitle"),
		ui.ModalSpec{Width: 480, Height: 300},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.T("net.route.deleteBody")).FontSize(12)
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					f.routeDetailRow(c, i18n.T("net.col.destination"), fmt.Sprintf("%s/%d", t.Destination, t.PrefixLen))
					f.routeDetailRow(c, i18n.T("net.col.mask"), maskOf(t.PrefixLen))
					f.routeDetailRow(c, i18n.T("net.col.gateway"), t.Gateway)
					f.routeDetailRow(c, i18n.T("net.col.interface"), t.Interface)
					f.routeDetailRow(c, i18n.T("net.col.metric"), strconv.Itoa(t.Metric))
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.delete")).Destructive().Loading(f.routeOpBusy.Load()).Clicked() {
				f.submitRouteDelete()
			}
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.routeDeleteOpen = false
			}
		},
	)
}

// routeDetailRow 是删除确认框里的一行「标签 + 值」。
func (f *Feature) routeDetailRow(c ui.C, label, value string) {
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(11).Muted().Width(72)
		ui.Text(c, value).FontSize(12)
	})
}

// submitRouteDelete 后台删除确认框里选中的路由。
func (f *Feature) submitRouteDelete() {
	if !f.routeOpBusy.CompareAndSwap(false, true) {
		return
	}
	target := f.routeDeleteTarget
	f.routeDeleteOpen = false
	f.invalidate()

	apply := func(err error) {
		f.routeOpBusy.Store(false)
		if err != nil {
			if errors.Is(err, platform.ErrPermission) {
				f.routeActionErr = f.deps.I18n.T("net.routesNeedAdmin")
			} else {
				f.routeActionErr = kit.Humanize(err)
			}
			f.invalidate()
			return
		}
		f.toaster.Show(f.deps.I18n.T("net.route.deleted"), "", ui.ToastSuccess)
		f.refreshRoutes()
		f.invalidate()
	}
	if f.app == nil {
		apply(platform.DeleteRoute(target))
		return
	}
	go func() {
		err := platform.DeleteRoute(target)
		f.post(func() { apply(err) })
	}()
}

// parseRouteMask 解析掩码：接受前缀长度（24、/24）或点分掩码（255.255.255.0）。
func parseRouteMask(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "/")
	if s == "" {
		return 0, false
	}
	if v, err := strconv.Atoi(s); err == nil {
		if v >= 0 && v <= 32 {
			return v, true
		}
		return 0, false
	}
	ip := net.ParseIP(s)
	if ip == nil || ip.To4() == nil || strings.Contains(s, ":") {
		return 0, false
	}
	ones, bits := net.IPMask(ip.To4()).Size()
	if bits != 32 {
		return 0, false
	}
	return ones, true
}

// parseRouteForm 校验弹窗输入并转成平台参数；失败时返回 i18n 键。
func parseRouteForm(form routeForm) (platform.RouteSpec, routeFormError) {
	var out platform.RouteSpec

	destRaw := strings.TrimSpace(form.Dest)
	destIP := net.ParseIP(destRaw)
	if destIP == nil || destIP.To4() == nil || strings.Contains(destRaw, ":") {
		return out, routeFormError{Key: "net.route.errDest"}
	}
	dest := destIP.To4()

	prefix, ok := parseRouteMask(form.Mask)
	if !ok {
		return out, routeFormError{Key: "net.route.errMask"}
	}
	network := dest.Mask(net.CIDRMask(prefix, 32))
	if !network.Equal(dest) {
		return out, routeFormError{Key: "net.route.errDestNetwork", Net: network.String()}
	}

	gwRaw := strings.TrimSpace(form.Gateway)
	gwIP := net.ParseIP(gwRaw)
	if gwIP == nil || gwIP.To4() == nil || strings.Contains(gwRaw, ":") {
		return out, routeFormError{Key: "net.route.errGateway"}
	}

	metric := 1
	if text := strings.TrimSpace(form.Metric); text != "" {
		v, err := strconv.Atoi(text)
		if err != nil || v < 0 || v > 9999 {
			return out, routeFormError{Key: "net.route.errMetric"}
		}
		metric = v
	}
	if form.Iface <= 0 {
		return out, routeFormError{Key: "net.route.errInterface"}
	}

	return platform.RouteSpec{
		Destination:    dest.String(),
		PrefixLen:      prefix,
		Gateway:        gwIP.To4().String(),
		InterfaceIndex: form.Iface,
		Metric:         metric,
	}, routeFormError{}
}
