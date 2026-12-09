package backup

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

const (
	tabUpload = iota
	tabRestore
	// secretService 是系统密钥链里的服务名。
	secretService = "DevBox WebDAV"
)

// Deps 是备份页的依赖。
type Deps struct {
	I18n       *kit.I18n
	Paths      core.Paths
	Cfg        *core.Config
	SaveConfig func() error
	// Client 供测试注入；为空时用默认 60s 超时的 http.Client。
	Client *http.Client
	// StoreSecret / LoadSecret 供测试注入；为空时用 Viva 的系统密钥链。
	StoreSecret func(service, account string, secret []byte) error
	LoadSecret  func(service, account string) ([]byte, error)
	Invalidate  func()
}

// Feature 是备份页。字段只在窗口线程读写。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	tab    int
	loaded bool

	// 设置。
	url              string
	username         string
	password         string
	remoteDir        string
	includeClipboard bool
	autoHours        string
	lastUpload       time.Time

	// 上传。
	uploading bool

	// 恢复。
	remotes        []RemoteFile
	remoteList     ui.ListState
	listing        bool
	downloading    bool
	preview        []Preview
	previewList    ui.ListState
	previewOpen    bool
	previewZip     string
	overwriteNewer bool
	restoring      bool

	autoStarted bool
	err         string
	notice      *alert.Alert
	toaster     ui.Toaster
}

// New 构造备份页。
func New(d Deps) *Feature { return &Feature{deps: d, notice: alert.New()} }

// ID 返回稳定标识。
func (f *Feature) ID() string { return "backup" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.backup") }

// OnShow / OnHide：自动上传由 Attach 启动的 goroutine 驱动。
func (f *Feature) OnShow() {}
func (f *Feature) OnHide() {}

// Attach 绑定 Application 并启动自动上传检查（每分钟一次，读取配置在窗口线程）。
func (f *Feature) Attach(app *vivaapp.Application) {
	f.app = app
	if f.autoStarted {
		return
	}
	f.autoStarted = true
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			f.post(func() { f.maybeAutoUpload() })
		}
	}()
}

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.loaded = true
		f.load()
	}
	i18n := f.deps.I18n
	f.errorBar(c)

	tabs := []int{tabUpload, tabRestore}
	ui.Tabs(c, &f.tab, tabs, func(v int) string {
		if v == tabRestore {
			return i18n.T("backup.tab.restore")
		}
		return i18n.T("backup.tab.upload")
	}).Line()

	if f.tab == tabRestore {
		f.restoreView(c)
	} else {
		f.uploadView(c)
	}
	f.previewDialog(c)
	if !f.previewOpen && f.previewZip != "" {
		f.closePreview()
	}
	ui.Toasts(c, &f.toaster)
}

func (f *Feature) load() {
	if f.deps.Cfg == nil {
		return
	}
	b := f.deps.Cfg.Backup.WithDefaults()
	f.url = b.WebDAV.URL
	f.username = b.WebDAV.Username
	f.remoteDir = b.WebDAV.RemoteDir
	f.includeClipboard = b.IncludeClipboard
	if b.AutoHours > 0 {
		f.autoHours = strconv.Itoa(b.AutoHours)
	}
	f.lastUpload = b.LastUpload
}

// uploadView 是设置与上传。
func (f *Feature) uploadView(c ui.C) {
	i18n := f.deps.I18n
	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(12).Children(func() {
			ui.Text(c, i18n.T("backup.settings")).FontSize(13).Bold()
			f.field(c, i18n.T("backup.url"), &f.url, "https://dav.example.com/remote.php/dav/files/user")
			f.field(c, i18n.T("backup.username"), &f.username, "")
			f.field(c, i18n.T("backup.password"), &f.password, i18n.T("backup.passwordHint"))
			f.field(c, i18n.T("backup.remoteDir"), &f.remoteDir, "/DevBox")
			f.field(c, i18n.T("backup.autoHours"), &f.autoHours, "0")

			ui.Row(c).Items(ui.Center).Children(func() {
				ui.Checkbox(c, &f.includeClipboard, i18n.T("backup.includeClipboard"))
			})
			ui.Text(c, i18n.T("backup.includeClipboardHint")).FontSize(10).Muted()
			ui.Text(c, i18n.T("backup.hint")).FontSize(10).Muted()
			ui.Text(c, i18n.T("backup.lanchatExcluded")).FontSize(10).Muted()

			ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				if ui.Button(c, i18n.T("backup.saveSettings")).Outline().Clicked() {
					f.saveSettings()
				}
				if f.uploading {
					ui.Spinner(c)
				}
				upload := ui.Button(c, i18n.T("backup.upload")).Outline()
				if f.uploading {
					upload = upload.Disabled(true)
				}
				if upload.Clicked() {
					f.upload()
				}
			})

			ui.Divider(c)
			last := i18n.T("backup.never")
			if !f.lastUpload.IsZero() {
				last = f.lastUpload.Local().Format("2006-01-02 15:04:05")
			}
			ui.Text(c, i18n.Tf("backup.lastUpload", "time", last)).FontSize(11).Muted()
		})
	})
}

func (f *Feature) field(c ui.C, label string, value *string, placeholder string) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		ui.TextField(c, value, "", placeholder).FillWidth()
	})
}

// saveSettings 写配置并保存密码到系统密钥链。
func (f *Feature) saveSettings() {
	hours := 0
	if strings.TrimSpace(f.autoHours) != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(f.autoHours))
		if err != nil || parsed < 0 || parsed > 168 {
			f.failMsg(f.deps.I18n.T("backup.err.autoHours"))
			return
		}
		hours = parsed
	}
	if f.deps.Cfg != nil {
		f.deps.Cfg.Backup.WebDAV = core.WebDAVConfig{
			URL: strings.TrimSpace(f.url), Username: strings.TrimSpace(f.username),
			RemoteDir: strings.TrimSpace(f.remoteDir),
		}
		f.deps.Cfg.Backup.IncludeClipboard = f.includeClipboard
		f.deps.Cfg.Backup.AutoHours = hours
		f.deps.Cfg.Backup = f.deps.Cfg.Backup.WithDefaults()
		if f.deps.SaveConfig != nil {
			if err := f.deps.SaveConfig(); err != nil {
				f.fail(err)
				return
			}
		}
	}
	if f.password != "" {
		if err := f.storePassword(f.password); err != nil {
			f.failMsg(f.deps.I18n.Tf("backup.err.secret", "err", kit.Humanize(err)))
			return
		}
		f.password = ""
	}
	f.toaster.Show(f.deps.I18n.T("backup.saved"), "", ui.ToastSuccess)
}

// upload 打包并上传。
func (f *Feature) upload() {
	if f.uploading {
		return
	}
	url := strings.TrimSpace(f.url)
	if url == "" {
		f.failMsg(f.deps.I18n.T("backup.err.urlMissing"))
		return
	}
	username := strings.TrimSpace(f.username)
	remoteDir := strings.TrimSpace(f.remoteDir)
	includeClip := f.includeClipboard
	password := f.password
	paths := f.deps.Paths
	client := f.deps.Client

	f.uploading = true
	f.err = ""
	f.invalidate()
	go func() {
		if password == "" {
			saved, err := f.loadPassword()
			if err != nil {
				f.post(func() {
					f.uploading = false
					f.failMsg(f.deps.I18n.Tf("backup.err.secret", "err", kit.Humanize(err)))
					f.invalidate()
				})
				return
			}
			password = saved
		}
		tmpDir := filepath.Join(paths.Cache, "webdav")
		if err := os.MkdirAll(tmpDir, 0o700); err != nil {
			f.post(func() { f.uploading = false; f.fail(err); f.invalidate() })
			return
		}
		name := "devbox-" + time.Now().Format("20060102-150405") + ".zip"
		zipPath := filepath.Join(tmpDir, name)
		defer os.Remove(zipPath)

		files, err := collectFiles(paths, includeClip)
		if err != nil {
			f.post(func() { f.uploading = false; f.fail(err); f.invalidate() })
			return
		}
		manifest := Manifest{Version: 1, CreatedAt: time.Now(), Files: files}
		if err := CreateArchive(zipPath, manifest, paths.Root); err != nil {
			f.post(func() { f.uploading = false; f.fail(err); f.invalidate() })
			return
		}
		file, err := os.Open(zipPath)
		if err != nil {
			f.post(func() { f.uploading = false; f.fail(err); f.invalidate() })
			return
		}
		defer file.Close()
		info, _ := file.Stat()

		dav := &Client{BaseURL: url, Username: username, Password: password, HTTP: client}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := dav.Mkcol(ctx, remoteDir); err != nil {
			f.post(func() { f.uploading = false; f.fail(err); f.invalidate() })
			return
		}
		remote := remoteDir + "/" + name
		if err := dav.Upload(ctx, remote, file, info.Size()); err != nil {
			f.post(func() { f.uploading = false; f.fail(err); f.invalidate() })
			return
		}
		f.post(func() {
			f.uploading = false
			f.lastUpload = time.Now()
			if f.deps.Cfg != nil {
				f.deps.Cfg.Backup.LastUpload = f.lastUpload
				if f.deps.SaveConfig != nil {
					_ = f.deps.SaveConfig()
				}
			}
			f.toaster.Show(f.deps.I18n.T("backup.uploadDone"), name, ui.ToastSuccess)
			f.invalidate()
		})
	}()
}

// maybeAutoUpload 在窗口线程检查是否到了自动上传时间。
func (f *Feature) maybeAutoUpload() {
	if f.deps.Cfg == nil || f.uploading {
		return
	}
	b := f.deps.Cfg.Backup
	if b.AutoHours <= 0 || strings.TrimSpace(b.WebDAV.URL) == "" {
		return
	}
	if time.Since(b.LastUpload) < time.Duration(b.AutoHours)*time.Hour {
		return
	}
	f.url = b.WebDAV.URL
	f.username = b.WebDAV.Username
	f.remoteDir = b.WebDAV.RemoteDir
	f.includeClipboard = b.IncludeClipboard
	f.upload()
}

// restoreView 是远程备份列表。
func (f *Feature) restoreView(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("backup.restore.hint")).FontSize(11).Muted().Grow(1)
		if f.listing || f.downloading {
			ui.Spinner(c)
		}
		if ui.Button(c, i18n.T("backup.restore.refresh")).Outline().Clicked() {
			f.listRemote()
		}
	})

	if len(f.remotes) == 0 {
		empty.View(c, empty.Spec{
			Icon: kit.IconEmptyInbox, Boxed: true, Title: i18n.T("backup.restore.empty"),
		}, nil).Grow(1).FillWidth().PadX(kit.PagePad)
		return
	}
	ui.List(c, &f.remoteList, len(f.remotes), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(f.remotes) {
			return
		}
		item := f.remotes[row.Index]
		row.Element.PadX(10).PadY(9).Gap(10).Items(ui.Center)
		row.Element.Children(func() {
			ui.Column(row.C).Grow(1).Gap(3).Children(func() {
				ui.Text(row.C, item.Name).FontSize(13).Bold().Ellipsis()
				ui.Text(row.C, fmt.Sprintf("%s · %s", humanSize(item.Size), item.ModTime.Local().Format("2006-01-02 15:04"))).
					FontSize(10).Muted()
			})
			preview := ui.Button(row.C, i18n.T("backup.restore.preview")).Outline().Small()
			if f.downloading {
				preview = preview.Disabled(true)
			}
			if preview.Clicked() {
				f.downloadPreview(item)
			}
		})
	}).Grow(1).FillWidth()
}

// listRemote 拉取远程目录。
func (f *Feature) listRemote() {
	if f.listing {
		return
	}
	url, user, dir := f.webdavSettings()
	if url == "" {
		f.failMsg(f.deps.I18n.T("backup.err.urlMissing"))
		return
	}
	password, err := f.loadPassword()
	if err != nil {
		f.failMsg(f.deps.I18n.Tf("backup.err.secret", "err", kit.Humanize(err)))
		return
	}
	client := f.deps.Client
	f.listing = true
	f.err = ""
	f.invalidate()
	go func() {
		dav := &Client{BaseURL: url, Username: user, Password: password, HTTP: client}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		list, err := dav.List(ctx, dir)
		f.post(func() {
			f.listing = false
			if err != nil {
				f.fail(err)
				f.invalidate()
				return
			}
			filtered := list[:0]
			for _, item := range list {
				if strings.HasSuffix(strings.ToLower(item.Name), ".zip") {
					filtered = append(filtered, item)
				}
			}
			f.remotes = filtered
			f.invalidate()
		})
	}()
}

// downloadPreview 下载到缓存并生成冲突预览。
func (f *Feature) downloadPreview(item RemoteFile) {
	url, user, dir := f.webdavSettings()
	if url == "" {
		f.failMsg(f.deps.I18n.T("backup.err.urlMissing"))
		return
	}
	password, err := f.loadPassword()
	if err != nil {
		f.failMsg(f.deps.I18n.Tf("backup.err.secret", "err", kit.Humanize(err)))
		return
	}
	client := f.deps.Client
	paths := f.deps.Paths
	f.downloading = true
	f.err = ""
	f.invalidate()
	go func() {
		tmpDir := filepath.Join(paths.Cache, "webdav")
		if err := os.MkdirAll(tmpDir, 0o700); err != nil {
			f.post(func() { f.downloading = false; f.fail(err); f.invalidate() })
			return
		}
		zipPath := filepath.Join(tmpDir, "preview.zip")
		_ = os.Remove(zipPath)
		file, err := os.Create(zipPath)
		if err != nil {
			f.post(func() { f.downloading = false; f.fail(err); f.invalidate() })
			return
		}
		dav := &Client{BaseURL: url, Username: user, Password: password, HTTP: client}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err = dav.Download(ctx, dir+"/"+item.Name, file)
		file.Close()
		if err != nil {
			_ = os.Remove(zipPath)
			f.post(func() { f.downloading = false; f.fail(err); f.invalidate() })
			return
		}
		preview, err := PreviewArchive(zipPath, paths.Root)
		f.post(func() {
			f.downloading = false
			if err != nil {
				_ = os.Remove(zipPath)
				f.fail(err)
				f.invalidate()
				return
			}
			f.preview = preview
			f.previewZip = zipPath
			f.overwriteNewer = false
			f.previewOpen = true
			f.invalidate()
		})
	}()
}

// previewDialog 是恢复前的清单与冲突确认。
func (f *Feature) previewDialog(c ui.C) {
	if !f.previewOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.previewOpen, i18n.T("backup.restore.previewTitle"), ui.ModalSpec{Width: 820, Height: 520},
		func() {
			ui.List(c, &f.previewList, len(f.preview), func(row ui.ListRow) {
				if row.Index < 0 || row.Index >= len(f.preview) {
					return
				}
				p := f.preview[row.Index]
				status := i18n.T("backup.restore.status.new")
				if p.Path == "data.db" {
					status = i18n.T("backup.restore.status.db")
				} else if p.LocalExists {
					status = i18n.T("backup.restore.status.overwrite")
					if p.LocalNewer {
						status = i18n.T("backup.restore.status.skip")
					}
				}
				row.Element.PadX(10).PadY(6).Gap(8).Items(ui.Center)
				row.Element.Children(func() {
					ui.Column(row.C).Grow(1).Gap(2).Children(func() {
						ui.Text(row.C, p.Path).FontSize(12).Ellipsis()
						ui.Text(row.C, fmt.Sprintf("%s · %s", humanSize(p.Size), p.MTime.Local().Format("2006-01-02 15:04"))).
							FontSize(10).Muted()
					})
					ui.Text(row.C, status).FontSize(10).Muted()
				})
			}).Grow(1).FillWidth()
			if f.restoring {
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Spinner(c)
					ui.Text(c, i18n.T("backup.restore.running")).FontSize(11).Muted()
				})
			}
			ui.Row(c).Items(ui.Center).Children(func() {
				ui.Checkbox(c, &f.overwriteNewer, i18n.T("backup.restore.overwriteNewer"))
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.closePreview()
			}
			restore := ui.Button(c, i18n.T("backup.restore.restore")).Outline()
			if f.restoring {
				restore = restore.Disabled(true)
			}
			if restore.Clicked() {
				f.applyRestore()
			}
		})
}

func (f *Feature) applyRestore() {
	if f.previewZip == "" {
		return
	}
	zipPath := f.previewZip
	dataDir := f.deps.Paths.Root
	overwrite := f.overwriteNewer
	hasConfig := false
	for _, item := range f.preview {
		if item.Path == "config.json" {
			hasConfig = true
			break
		}
	}
	f.restoring = true
	f.invalidate()
	go func() {
		restored, skipped, err := Extract(zipPath, dataDir, overwrite)
		f.post(func() {
			f.restoring = false
			if err != nil {
				f.fail(err)
				f.invalidate()
				return
			}
			f.closePreview()
			detail := ""
			if hasConfig {
				detail = f.deps.I18n.T("backup.restore.restart")
			}
			f.toaster.Show(f.deps.I18n.Tf("backup.restore.done", "restored", strconv.Itoa(restored), "skipped", strconv.Itoa(skipped)), detail, ui.ToastSuccess)
			f.invalidate()
		})
	}()
}

func (f *Feature) closePreview() {
	if f.previewZip != "" {
		_ = os.Remove(f.previewZip)
		f.previewZip = ""
	}
	f.preview = nil
	f.previewOpen = false
}

func (f *Feature) webdavSettings() (url, username, dir string) {
	return strings.TrimSpace(f.url), strings.TrimSpace(f.username), strings.TrimSpace(f.remoteDir)
}

func (f *Feature) account() string {
	_, user, _ := f.webdavSettings()
	if user == "" {
		return "default"
	}
	return user
}

func (f *Feature) storePassword(password string) error {
	if f.deps.StoreSecret != nil {
		return f.deps.StoreSecret(secretService, f.account(), []byte(password))
	}
	return vivaapp.StoreSecret(secretService, f.account(), []byte(password))
}

func (f *Feature) loadPassword() (string, error) {
	if f.password != "" {
		return f.password, nil
	}
	if strings.TrimSpace(f.username) == "" {
		// 匿名 WebDAV：不要求密钥链里有密码。
		return "", nil
	}
	if f.deps.LoadSecret != nil {
		raw, err := f.deps.LoadSecret(secretService, f.account())
		return string(raw), err
	}
	raw, err := vivaapp.LoadSecret(secretService, f.account())
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (f *Feature) post(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	f.app.Post(fn)
}

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

func (f *Feature) fail(err error) {
	if err != nil {
		f.err = kit.Humanize(err)
	}
}

func (f *Feature) failMsg(msg string) {
	f.err = msg
	f.invalidate()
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

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 5; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
