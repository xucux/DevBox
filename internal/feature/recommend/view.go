// Package recommend 是推荐软件页：内嵌 Markdown + 远程更新（ETag 缓存 + 离线回退）。
package recommend

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	mdview "github.com/vivaui/viva/ui/markdown"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// Deps 是推荐软件页的依赖。
type Deps struct {
	I18n       *kit.I18n
	CacheDir   string
	Cfg        *core.Config
	SaveConfig func() error
	// Client 供测试注入；为空时用默认 15s 超时的 http.Client。
	Client     *http.Client
	Invalidate func()
}

// Feature 是推荐软件页。字段只在窗口线程读写。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	loaded  bool
	content string
	source  string
	meta    cacheMeta
	urlEdit string

	updating bool
	err      string
	md       mdview.State

	notice  *alert.Alert
	toaster ui.Toaster
}

// New 构造推荐软件页。
func New(d Deps) *Feature { return &Feature{deps: d, notice: alert.New()} }

// ID 返回稳定标识。
func (f *Feature) ID() string { return "recommend" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.recommend") }

// OnShow / OnHide：内容在首次显示时加载，无后台轮询。
func (f *Feature) OnShow() {}
func (f *Feature) OnHide() {}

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

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &f.urlEdit, "", i18n.T("recommend.url")).FillWidth().Grow(1)
		if f.updating {
			ui.Spinner(c)
		}
		if ui.Button(c, i18n.T("recommend.update")).Outline().Clicked() {
			f.update()
		}
	})

	ui.Row(c).FillWidth().PadX(kit.PagePad).PadBottom(6).Gap(8).Items(ui.Center).Children(func() {
		source := i18n.T("recommend.source.embedded")
		if f.source == "cache" {
			source = i18n.T("recommend.source.cache")
		}
		ui.Text(c, source).FontSize(10).Muted()
		if !f.meta.FetchedAt.IsZero() {
			ui.Text(c, i18n.Tf("recommend.fetchedAt", "time", f.meta.FetchedAt.Local().Format("2006-01-02 15:04"))).
				FontSize(10).Muted()
		}
		ui.Text(c, i18n.T("recommend.hint")).FontSize(10).Muted().Ellipsis().Grow(1)
	})

	f.contentView(c)
	ui.Toasts(c, &f.toaster)
}

// load 读取本地缓存或内嵌版本。
func (f *Feature) load() {
	if f.deps.Cfg != nil && strings.TrimSpace(f.deps.Cfg.Recommend.URL) != "" {
		f.urlEdit = f.deps.Cfg.Recommend.URL
	} else {
		f.urlEdit = core.DefaultRecommendURL
	}
	l := loadContent(f.deps.CacheDir)
	f.content = l.Content
	f.source = l.Source
	f.meta = l.Meta
}

// update 拉取远程版本；失败时保留本地内容。
func (f *Feature) update() {
	url := strings.TrimSpace(f.urlEdit)
	if url == "" {
		f.err = f.deps.I18n.T("recommend.emptyURL")
		f.invalidate()
		return
	}
	if f.deps.Cfg != nil && f.deps.Cfg.Recommend.URL != url {
		f.deps.Cfg.Recommend.URL = url
		if f.deps.SaveConfig != nil {
			_ = f.deps.SaveConfig()
		}
	}
	etag := ""
	if f.meta.URL == url {
		etag = f.meta.ETag
	}
	client := f.deps.Client
	f.updating = true
	f.err = ""
	f.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		result, err := fetchRecommend(ctx, client, url, etag)
		f.post(func() {
			f.updating = false
			if err != nil {
				f.err = f.deps.I18n.Tf("recommend.updateFailed", "err", kit.Humanize(err))
				f.invalidate()
				return
			}
			if result.NotModified {
				f.toaster.Show(f.deps.I18n.T("recommend.notModified"), "", ui.ToastInfo)
				f.invalidate()
				return
			}
			meta := cacheMeta{URL: url, ETag: result.ETag, FetchedAt: time.Now()}
			if err := saveContent(f.deps.CacheDir, result.Content, meta); err != nil {
				f.err = kit.Humanize(err)
				f.invalidate()
				return
			}
			f.content = result.Content
			f.source = "cache"
			f.meta = meta
			f.toaster.Show(f.deps.I18n.T("recommend.updated"), "", ui.ToastSuccess)
			f.invalidate()
		})
	}()
}

// contentView 用框架的 Markdown 渲染器显示正文。
func (f *Feature) contentView(c ui.C) {
	theme := c.Theme()
	f.md.Source = f.content
	f.md.Pointer = f.mdPointer
	f.md.Style = mdview.Style{
		Size:       theme.Metrics.FontSizeM,
		LineHeight: 22,
		Highlight:  kit.HighlightCode,
	}
	f.md.Look = kit.MarkdownLook(*theme)

	area := ui.Scroll(c).Grow(1).FillWidth().Pad(20).Scrollbars()
	state := area.ScrollState()
	height := max(f.md.Height(), state.Content, state.Viewport, 600)
	state.Content = max(state.Content, height)
	area.Children(func() {
		mdview.View(c, f.deps.I18n.T("recommend.title"), &f.md).FillWidth().Height(height)
	})
	c.After(func() {
		// 首次排版后才知道真实高度：内容变高就再要一帧，直到稳定。
		if f.md.Height() > height {
			f.invalidate()
		}
	})
}

// mdPointer 处理正文区的点击：落在链接命中区上就用系统默认程序打开它。
//
// 链接的命中区是渲染器单独的控件，事件目标不指向正文控件本身，
// LinkIndex 把链接目标换回序号，再由 Link 取出地址。
func (f *Feature) mdPointer(event gfx.PointerEvent) gfx.EventResult {
	if event.Kind != gfx.PointerUp || event.Button != gfx.PointerButtonPrimary {
		return gfx.EventResult{}
	}
	if index, ok := f.md.LinkIndex(event.Target); ok {
		f.openLink(f.md.Link(index))
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

// openLink 用系统默认程序打开链接；失败时提示并保留原文，不打断浏览。
func (f *Feature) openLink(link string) {
	if link == "" {
		return
	}
	if err := vivaapp.OpenURL(link); err != nil {
		f.err = kit.Humanize(fmt.Errorf("%s: %w", f.deps.I18n.T("recommend.openLinkFailed"), err))
		f.invalidate()
	}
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
