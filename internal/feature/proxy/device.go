package proxy

import (
	"bytes"
	"errors"
	"image/png"
	"net"
	"os"
	"strconv"

	"github.com/skip2/go-qrcode"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 根证书在本机受信任状态（连接设备弹窗展示）。
const (
	caStateUnknown = iota
	caStateTrusted
	caStateUntrusted
	caStateUnsupported
)

// openDevice 打开「连接设备」弹窗：准备根证书、读信任状态并算二维码地址。
func (f *Feature) openDevice() {
	if err := f.ensureCA(); err != nil {
		f.toaster.Show(f.deps.I18n.Tf("proxy.error.ca", "err", err.Error()), "", ui.ToastError)
	}
	f.deviceLAN = f.cfg().LANAccess
	f.deviceOpen = true
	f.refreshCAState()
	f.refreshQR()
	f.invalidate()
}

// refreshCAState 检查根证书是否已装进本机受信任根存储（不支持的平台给 caStateUnsupported）。
func (f *Feature) refreshCAState() {
	f.caState = caStateUnknown
	if f.ca == nil {
		return
	}
	if !f.deps.RootCASupported() {
		f.caState = caStateUnsupported
		return
	}
	trusted, err := f.deps.RootCATrusted(f.ca.ThumbSHA1())
	if err != nil {
		f.caState = caStateUnsupported
		return
	}
	if trusted {
		f.caState = caStateTrusted
	} else {
		f.caState = caStateUntrusted
	}
}

// setLANAccess 切换「允许局域网设备连接」：写配置；运行中立即在新监听范围上重启监听
// （不动系统代理开关），并刷新二维码。
func (f *Feature) setLANAccess(on bool) {
	cfg := f.cfg()
	cfg.LANAccess = on
	if f.deps.Cfg != nil {
		f.deps.Cfg.Proxy = cfg
		if f.deps.SaveConfig != nil {
			_ = f.deps.SaveConfig()
		}
	}
	f.deviceLAN = on
	if f.running {
		if f.engine != nil {
			f.engine.Stop()
			f.engine = nil
		}
		f.running = false
		if err := f.beginEngine(cfg); err != nil {
			msg := f.errText
			f.errText = ""
			if f.takeover {
				f.takeover = false
				_ = f.restoreSystemProxy()
			}
			f.toaster.Show(msg, "", ui.ToastError)
		}
	}
	f.refreshQR()
	f.invalidate()
}

// refreshQR 按当前状态重算局域网引导地址与二维码（需运行中 + 允许局域网 + 有根证书 + 有网卡地址）。
func (f *Feature) refreshQR() {
	target := ""
	if f.running && f.deviceLAN && f.ca != nil {
		if ips := f.deps.LanIPs(); len(ips) > 0 {
			target = "http://" + net.JoinHostPort(ips[0], strconv.Itoa(f.cfg().Port)) + "/"
		}
	}
	if target == f.qrURL && (target == "" || f.qrBitmap != nil) {
		return
	}
	f.qrURL = target
	f.qrBitmap = nil
	if target == "" {
		return
	}
	if bmp, err := qrBitmap(target, 256); err == nil {
		f.qrBitmap = bmp
	}
}

// installCA 把根证书装到本机用户受信任根存储（后台执行，结果回窗口线程提示）。
func (f *Feature) installCA() {
	if f.ca == nil || f.caBusy {
		return
	}
	f.caBusy = true
	path := f.ca.CertPath()
	i18n := f.deps.I18n
	f.invalidate()
	go func() {
		err := f.deps.InstallRootCA(path)
		finish := func() {
			f.caBusy = false
			if err != nil {
				f.toaster.Show(i18n.Tf("proxy.device.installFailed", "err", err.Error()), "", ui.ToastError)
			} else {
				f.toaster.Show(i18n.T("proxy.device.installed"), "", ui.ToastSuccess)
			}
			f.refreshCAState()
			f.invalidate()
		}
		if f.deps.Post != nil {
			f.deps.Post(finish)
		} else {
			finish()
		}
	}()
}

// uninstallCA 从本机受信任根存储移除根证书（后台执行）。
func (f *Feature) uninstallCA() {
	if f.ca == nil || f.caBusy {
		return
	}
	f.caBusy = true
	thumb := f.ca.ThumbSHA1()
	i18n := f.deps.I18n
	f.invalidate()
	go func() {
		err := f.deps.UninstallRootCA(thumb)
		finish := func() {
			f.caBusy = false
			if err != nil {
				f.toaster.Show(i18n.Tf("proxy.device.uninstallFailed", "err", err.Error()), "", ui.ToastError)
			} else {
				f.toaster.Show(i18n.T("proxy.device.uninstalled"), "", ui.ToastSuccess)
			}
			f.refreshCAState()
			f.invalidate()
		}
		if f.deps.Post != nil {
			f.deps.Post(finish)
		} else {
			finish()
		}
	}()
}

// exportCA 导出根证书（PEM）到用户选择的位置。
func (f *Feature) exportCA() {
	if f.ca == nil {
		return
	}
	i18n := f.deps.I18n
	pemBytes := f.ca.RootPEM()
	kit.OpenSavePicker(kit.SaveFilePickerOptions{
		Title:            i18n.T("proxy.device.exportTitle"),
		SuggestedName:    "devbox-ca.crt",
		DefaultExtension: "crt",
		OnSave: func(path string) {
			if err := os.WriteFile(path, pemBytes, 0o644); err != nil {
				f.toaster.Show(i18n.Tf("proxy.device.exportFailed", "err", err.Error()), "", ui.ToastError)
				f.invalidate()
				return
			}
			f.toaster.Show(i18n.Tf("proxy.device.exported", "path", path), "", ui.ToastSuccess)
			f.invalidate()
		},
	})
}

// deviceModal 是「连接设备」弹窗：本机代理/系统代理状态、局域网开关与地址、根证书装/卸/导出、
// 手机扫码引导页二维码。
func (f *Feature) deviceModal(c ui.C) {
	if !f.deviceOpen {
		return
	}
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Modal(c, &f.deviceOpen, i18n.T("proxy.device.title"), ui.ModalSpec{Width: 580}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			// 本机代理与系统代理状态
			stateText := i18n.T("proxy.device.systemProxyIdle")
			stateDot := theme.MutedForeground
			if f.running {
				stateText = i18n.T("proxy.device.systemProxyOff")
				if f.takeover {
					stateText = i18n.T("proxy.device.systemProxyOn")
					stateDot = theme.Success
				}
			}
			addr := f.addr
			if addr == "" {
				addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(f.cfg().Port))
			}
			ui.Row(c).FillWidth().Gap(8).Items(ui.Start).Children(func() {
				ui.Row(c).Size(7, 7).Radius(3.5).Background(stateDot).MarginTop(6)
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Text(c, i18n.T("proxy.device.local")).FontSize(12.5).Bold()
					ui.Text(c, i18n.Tf("proxy.device.localAddr", "addr", addr)).FontSize(12).Mono()
					ui.Text(c, stateText).FontSize(10.5).Muted()
				})
			})

			// 允许局域网设备连接
			ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Text(c, i18n.T("proxy.device.lan")).FontSize(12.5).Bold()
					ui.Paragraph(c, i18n.T("proxy.device.lanHint"), 2).FontSize(10.5).Muted()
				})
				before := f.deviceLAN
				cc := c.Key("proxy.device.lan")
				sw := ui.Switch(cc, &f.deviceLAN, "").Hit(ui.ID(cc), i18n.T("proxy.device.lan"))
				if sw.Changed() && f.deviceLAN != before {
					want := f.deviceLAN
					c.After(func() { f.setLANAccess(want) })
				}
			})
			if f.deviceLAN {
				if ips := f.deps.LanIPs(); len(ips) > 0 {
					ui.Text(c, i18n.Tf("proxy.device.lanAddr",
						"addr", net.JoinHostPort(ips[0], strconv.Itoa(f.cfg().Port)))).FontSize(11.5).Mono()
				} else {
					ui.Text(c, i18n.T("proxy.device.lanNoIP")).FontSize(11).Muted()
				}
			} else {
				ui.Text(c, i18n.T("proxy.device.lanOff")).FontSize(11).Muted()
			}

			ui.Divider(c)

			// 根证书
			ui.Text(c, i18n.T("proxy.device.ca")).FontSize(11).Bold().Muted()
			if f.ca == nil {
				msg := i18n.T("proxy.device.caMissing")
				if f.caErr != "" {
					msg = i18n.Tf("proxy.error.ca", "err", f.caErr)
				}
				ui.Text(c, msg).FontSize(11.5).Muted()
			} else {
				caText := i18n.T("proxy.device.caUntrusted")
				caDot := theme.Warning
				switch f.caState {
				case caStateTrusted:
					caText = i18n.T("proxy.device.caTrusted")
					caDot = theme.Success
				case caStateUnsupported:
					caText = i18n.T("proxy.device.caUnsupported")
					caDot = theme.MutedForeground
				}
				ui.Row(c).FillWidth().Gap(8).Items(ui.Start).Children(func() {
					ui.Row(c).Size(7, 7).Radius(3.5).Background(caDot).MarginTop(6)
					ui.Text(c, caText).FontSize(12).Grow(1)
				})
				ui.Text(c, i18n.Tf("proxy.device.fingerprint", "fp", f.ca.ThumbSHA256())).
					FontSize(10).Mono().Muted()
				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					switch f.caState {
					case caStateTrusted:
						if ui.Button(c, i18n.T("proxy.device.uninstall")).Ghost().Small().
							Disabled(f.caBusy).Clicked() {
							f.uninstallCA()
						}
					case caStateUnsupported:
						// 只提供导出
					default:
						label := i18n.T("proxy.device.install")
						if f.caBusy {
							label = i18n.T("proxy.device.installBusy")
						}
						if ui.Button(c, label).Small().Disabled(f.caBusy).Clicked() {
							f.installCA()
						}
					}
					if ui.Button(c, i18n.T("proxy.device.export")).Small().Outline().Clicked() {
						f.exportCA()
					}
				})
				ui.Text(c, i18n.T("proxy.device.caHint")).FontSize(10.5).Muted()
			}

			// 手机接入
			ui.Divider(c)
			ui.Text(c, i18n.T("proxy.device.qr")).FontSize(11).Bold().Muted()
			if f.qrBitmap != nil {
				ui.Row(c).FillWidth().Gap(12).Items(ui.Start).Children(func() {
					ui.Image(c, *f.qrBitmap).Size(128, 128)
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, i18n.T("proxy.device.qrTitle")).FontSize(12.5).Bold()
						ui.Text(c, f.qrURL).FontSize(11).Mono().Color(theme.Primary)
						ui.Paragraph(c, i18n.T("proxy.device.qrHint"), 3).FontSize(10.5).Muted()
					})
				})
			} else {
				ui.Text(c, i18n.T("proxy.device.qrNeedLAN")).FontSize(11).Muted()
			}
			ui.Paragraph(c, i18n.T("proxy.device.stepAndroid"), 2).FontSize(10.5).Muted()
			ui.Paragraph(c, i18n.T("proxy.device.stepIOS"), 2).FontSize(10.5).Muted()
		})
	}, func() {
		if ui.Button(c, i18n.T("proxy.device.close")).Clicked() {
			f.deviceOpen = false
		}
	})
}

// qrBitmap 用 go-qrcode 生成 PNG 并转成位图（与工具箱二维码同一做法，纯函数留在这里）。
func qrBitmap(text string, size int) (*gfx.Bitmap, error) {
	data, err := qrcode.Encode(text, qrcode.Medium, size)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("二维码位图生成失败")
	}
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			i := (y*w + x) * 4
			pix[i+0] = byte(b >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(r >> 8)
			pix[i+3] = byte(a >> 8)
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: w, Height: h, Stride: w * 4}, nil
}
