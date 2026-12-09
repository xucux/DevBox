package clipboard

import (
	"fmt"
	"image/png"
	"os"
	"strings"
	"sync/atomic"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"
	"github.com/vivaui/viva/ui/imagepreview"
	"github.com/vivaui/viva/ui/textview"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 自身回写的抑制窗口：点「复制」后系统会立刻报一次剪贴板变化，
// 这段时间内同 hash 的变更不收录，否则列表会莫名重排。
const ownWriteWindow = 3 * time.Second

// 监听不可用时的轮询间隔：Linux/GTK 没有剪贴板事件，只能定期读一次。
// 900ms 是「够快认出」与「别空转」的折中；有事件监听的平台不会启动轮询。
const pollInterval = 900 * time.Millisecond

// 缩略图缓存上限：屏幕上一屏最多十几张，32 张足够覆盖滚动来回。
const thumbCacheLimit = 32

// thumbHeight 是列表里缩略图的高度（逻辑像素）。
// 48 高在行内已经能看出「是不是那张图」，再大就会把行撑得比文本行高一倍。
const thumbHeight = 48

// Deps 是剪贴板页的依赖。
type Deps struct {
	Store *Store
	I18n  *kit.I18n
	// CacheDir 是图片落盘目录（core.Paths.Cache）。
	CacheDir string
	// MaxTextBytes 是单条文本文本的截断上限（来自配置）。
	MaxTextBytes int
	// Config 是剪贴板偏好；改设置后由 app 调 Apply 热更新，不需要重建页面。
	Config core.ClipboardConfig
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
}

// Feature 是剪贴板页。所有字段只在窗口线程读写。
type Feature struct {
	deps Deps

	app    *vivaapp.Application
	loaded bool

	query  string
	rows   []*Item
	list   ui.ListState
	keys   map[string]int
	keySeq int

	// menuFor 是正在「带入」的条目 ID；insertOpen 是带入弹窗的开合状态。
	// 弹窗状态放字段而不是局部变量：切页后发送方不再声明弹窗，局部指针会被回收，
	// 弹窗可能残留到目标页上。
	menuFor      string
	insertOpen   bool
	confirmClear bool

	err      string
	watchErr string

	// toaster 是操作反馈（已复制、已清空…）；notice 是错误条的开关状态。
	toaster ui.Toaster
	notice  *alert.Alert

	// ownHash/ownAt 记一次自身回写，用于抑制回环。
	ownHash string
	ownAt   time.Time
	// initial 表示这次读的是「启动时的当前剪贴板」：已在历史里的内容只按原位置保留，
	// 不要因为启动一次就把它顶到最前（用户会以为历史顺序被打乱了）。
	initial bool

	// 偏好（Apply 热更新）：暂停收录、忽略来源应用、跳过疑似敏感文本。
	paused      bool
	skipSecrets bool
	ignoreApps  map[string]bool
	// capturing 防轮询兜底重入：上一轮还没读完剪贴板就跳过这一轮。
	capturing atomic.Bool

	thumbs     map[string]*gfx.Bitmap
	thumbOrder []string
	thumbSeq   uint64

	// 预览状态（同一时刻最多一个条目），详见 preview.go。
	previewFor   string
	previewOpen  bool
	previewBusy  bool
	previewLines textview.Strings
	previewView  *textview.View
	previewRev   uint64
	previewBMP   *gfx.Bitmap
	previewSeq   uint64
	previewStat  previewStats
	previewImage *imagepreview.Preview
}

// New 构造剪贴板页。
func New(d Deps) *Feature {
	f := &Feature{
		deps:         d,
		keys:         make(map[string]int),
		thumbs:       make(map[string]*gfx.Bitmap),
		previewImage: imagepreview.New(),
		notice:       alert.New(),
	}
	f.setPrefs(d.Config)
	// Key 只在这里赋值一次：每帧新建方法值会分配，且列表要求 Key 稳定。
	f.list.Key = f.rowKey
	f.list.NoTypeahead = true
	return f
}

// Attach 在窗口就绪后接管系统剪贴板：先收录当前内容，再订阅后续变化。
//
// 注册监听失败（GTK/Wayland 等）不是致命错误：页面提示一句，并保留手动读取。
func (f *Feature) Attach(application *vivaapp.Application) {
	f.app = application
	if err := clip.WatchClipboard(f.captureAsync); err != nil {
		// 事件监听不可用（GTK/Wayland 等）：退化为轮询，别让用户以为功能坏了。
		f.watchErr = err.Error()
		f.startPolling()
		f.invalidate()
	}
	f.initial = true
	f.captureAsync()
}

// TopBar 隐藏外壳顶栏：剪贴板页自带工具条。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

// View 声明整页：工具条 + 历史列表 + 两个弹窗。
func (f *Feature) View(c ui.C) {
	if !f.loaded {
		f.loaded = true
		f.assignKeys()
	}
	i18n := f.deps.I18n
	theme := c.Theme()

	ui.Column(c).Fill().Pad(kit.PagePad).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(c, &f.query, "", i18n.T("clipboard.search")).FillWidth().Grow(1)
			ui.Text(c, i18n.Tf("clipboard.count", "n", fmt.Sprintf("%d", f.deps.Store.Count()))).FontSize(11).Muted()
			if ui.Button(c, i18n.T("clipboard.readNow")).Outline().Clicked() {
				f.captureAsync()
			}
			if ui.Button(c, i18n.T("clipboard.clear")).Outline().Clicked() {
				f.confirmClear = true
			}
		})

		f.notices(c)
		f.body(c, theme)
	})

	f.clearDialog(c)
	f.insertDialog(c)
	f.previewDialog(c)
	// Toast 声明在页面最后：它自带层级，压在内容之上。
	ui.Toasts(c, &f.toaster)
}

// notices 是常驻提示（暂停记录、监听降级、仅内存）与错误。
//
// 操作结果（已复制、已清空）不再堆在这里：它们是「做完了」的反馈，走 Toast。
func (f *Feature) notices(c ui.C) {
	i18n := f.deps.I18n
	if f.paused {
		ui.Text(c, i18n.T("clipboard.paused")).FontSize(11).Muted()
	}
	if f.watchErr != "" {
		ui.Text(c, i18n.T("clipboard.watchUnavailable")).FontSize(11).Muted()
	}
	if f.deps.Store.MemoryOnly() {
		ui.Text(c, i18n.T("clipboard.memoryOnly")).FontSize(11).Muted()
	}
	if f.err != "" {
		// 错误要给人话 + 「复制详情」：原始错误可能很长，报给开发者时需要原文。
		f.notice.Reopen()
		f.notice.View(c, alert.Spec{
			Status:      ui.StatusDanger,
			Description: f.err,
			Action:      i18n.T("common.copyDetails"),
			Closable:    true,
		}).FillWidth()
		if f.notice.ActionClicked() {
			_ = clip.SetClipboardText(f.err)
		}
		if f.notice.Closed() {
			f.err = ""
		}
	}
}

// body 是列表或多行空态。
func (f *Feature) body(c ui.C, theme *gfx.Theme) {
	i18n := f.deps.I18n
	f.rows = f.deps.Store.Search(f.query)

	if len(f.rows) == 0 {
		text := i18n.T("clipboard.empty")
		if strings.TrimSpace(f.query) != "" {
			text = i18n.T("clipboard.noMatch")
		}
		empty.View(c, empty.Spec{
			Icon:        kit.IconEmptyInbox,
			Boxed:       true,
			Title:       text,
			Description: i18n.T("clipboard.emptyHint"),
		}, nil).Grow(1).FillWidth()
		return
	}

	ui.List(c, &f.list, len(f.rows), func(row ui.ListRow) {
		f.row(c, row, theme)
	}).Grow(1).FillWidth()

	// 双击/回车 = 打开预览（列表自带 Submitted，不用自己判双击）。
	// 复制仍是一等按钮：双击改成「看内容」更符合列表的直觉（D-15）。
	if idx, ok := f.list.Submitted(); ok && idx >= 0 && idx < len(f.rows) {
		f.openPreview(f.rows[idx])
	}
}

// row 声明一条历史。
func (f *Feature) row(page ui.C, row ui.ListRow, theme *gfx.Theme) {
	if row.Index < 0 || row.Index >= len(f.rows) {
		return
	}
	it := f.rows[row.Index]
	i18n := f.deps.I18n

	row.Element.PadX(8).PadY(8).Gap(10).Items(ui.Center)
	if row.Selected() {
		row.Element.Background(theme.Secondary)
	}
	row.Element.Children(func() {
		if it.Kind == KindImage {
			if bmp := f.thumbnail(it); bmp != nil {
				ui.Image(row.C, *bmp)
			}
		}

		ui.Column(row.C).Grow(1).Gap(2).Children(func() {
			// 徽标在最左且定宽：各行预览文字才能对齐成一列，扫读时不跳。
			ui.Row(row.C).Gap(8).Items(ui.Center).Children(func() {
				ui.Badge(row.C, i18n.T("clipboard.kind."+it.Kind)).Width(52)
				ui.Text(row.C, it.Preview).FontSize(13).Grow(1).Ellipsis()
			})
			ui.Text(row.C, f.metaLine(it)).FontSize(10).Muted()
		})

		f.actions(row.C, it)
	})
}

// metaLine 是时间 · 来源 · 大小（+ 截断标记）。
func (f *Feature) metaLine(it *Item) string {
	parts := make([]string, 0, 5)
	if it.Pinned {
		parts = append(parts, f.deps.I18n.T("clipboard.pinnedMark"))
	}
	parts = append(parts, ageText(f.deps.I18n, it.CreatedAt, time.Now()))
	if it.Source != "" {
		parts = append(parts, it.Source)
	}
	if it.Size > 0 {
		parts = append(parts, sizeText(it.Size))
	}
	if it.Truncated {
		parts = append(parts, f.deps.I18n.T("clipboard.truncated"))
	}
	return strings.Join(parts, " · ")
}

// actions 是行内动作：全部是图标按钮，名称挂在 Tooltip 与无障碍名上。
//
// 类型之间按钮个数不同会让各行的按钮对不齐（图片/文件没有「带入」），
// 所以「带入」对不能带入的类型**置灰保留**：位置固定，扫读时按钮始终在同一列。
func (f *Feature) actions(c ui.C, it *Item) {
	i18n := f.deps.I18n
	canInsert := it.IsText() && handoff.HasTargets()

	if ui.Button(c, i18n.T("clipboard.preview")).Icon(kit.IconActionPreview).Ghost().Small().IconOnly().
		Tooltip(i18n.T("clipboard.preview")).Clicked() {
		f.openPreview(it)
	}
	if ui.Button(c, i18n.T("clipboard.copy")).Icon(kit.IconActionCopy).Ghost().Small().IconOnly().
		Tooltip(i18n.T("clipboard.copy")).Clicked() {
		f.copyItem(it)
	}
	// 只有文本能「带入」：图片/文件没有可投递给工具的字符串。
	if ui.Button(c, i18n.T("clipboard.insert")).Icon(kit.IconActionInsert).Ghost().Small().IconOnly().
		Tooltip(i18n.T("clipboard.insert")).Disabled(!canInsert).Clicked() {
		if f.menuFor == it.ID {
			f.menuFor, f.insertOpen = "", false
		} else {
			f.menuFor, f.insertOpen = it.ID, true
		}
	}
	pinLabel := i18n.T("clipboard.pin")
	if it.Pinned {
		pinLabel = i18n.T("clipboard.unpin")
	}
	if ui.Button(c, pinLabel).Icon(kit.IconActionPin).Ghost().Small().IconOnly().
		Tooltip(pinLabel).Clicked() {
		if err := f.deps.Store.SetPinned(it.ID, !it.Pinned); err != nil {
			f.fail(err)
		}
	}
	if ui.Button(c, i18n.T("clipboard.delete")).Icon(kit.IconActionDelete).Ghost().Small().IconOnly().
		Tooltip(i18n.T("clipboard.delete")).Clicked() {
		if err := f.deps.Store.Delete(it.ID); err != nil {
			f.fail(err)
		}
	}
}

// copyItem 按原始类型回写剪贴板。
func (f *Feature) copyItem(it *Item) {
	var err error
	switch it.Kind {
	case KindImage:
		var pngBytes []byte
		pngBytes, err = os.ReadFile(it.Path)
		if err == nil {
			err = clip.SetClipboardImagePNG(pngBytes)
		}
	case KindFile:
		err = clip.SetClipboardFiles(it.Files)
	default:
		err = clip.SetClipboardText(it.Text)
	}
	if err != nil {
		f.fail(fmt.Errorf("%s: %w", f.deps.I18n.T("clipboard.copyFailed"), err))
		return
	}
	f.err = ""
	f.ownHash, f.ownAt = it.Hash, time.Now()
	f.setStatus(f.deps.I18n.T("clipboard.copied"))
}

// insert 把条目投递给目标工具并切过去。
func (f *Feature) insert(it *Item, targetID string) {
	f.menuFor, f.insertOpen = "", false
	if err := handoff.Send(targetID, handoff.Payload{Kind: "text", Title: it.Preview, Text: it.Text}); err != nil {
		f.fail(err)
		return
	}
	f.err = ""
	handoff.Navigate(targetID)
}

// captureAsync 在后台读一次剪贴板，回窗口线程再写状态。
func (f *Feature) captureAsync() {
	if !f.capturing.CompareAndSwap(false, true) {
		return
	}
	cacheDir := f.deps.CacheDir
	maxText := f.deps.MaxTextBytes
	go func() {
		snap, ok := readSnapshot(cacheDir, maxText)
		f.post(func() {
			f.capturing.Store(false)
			f.apply(snap, ok)
		})
	}()
}

// startPolling 在监听注册失败时定期读剪贴板。
//
// 轮询到程序退出为止：这是降级路径，开机后没有可用的停止时机，
// 暂停/忽略规则仍在 apply 里生效，不会因为轮询就绕过用户设置。
func (f *Feature) startPolling() {
	go func() {
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		for range ticker.C {
			f.captureAsync()
		}
	}()
}

// post 把回调送回窗口线程；没有 Application（测试）时直接执行。
func (f *Feature) post(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	f.app.Post(fn)
}

// apply 把一次快照写进历史。
func (f *Feature) apply(s snapshot, ok bool) {
	if s.Warn != "" {
		f.setStatus(f.deps.I18n.T(s.Warn))
		return
	}
	if !ok {
		return
	}
	// initial 只对第一次成功读取生效；读到空内容时留着，等真正读到再说。
	initial := f.initial
	f.initial = false
	if f.paused {
		return
	}
	// 来源应用被忽略：按 exe 名精确匹配，不区分大小写（D-16）。
	if s.Source != "" && f.ignoreApps[strings.ToLower(s.Source)] {
		return
	}
	// 疑似私钥/令牌：只在用户显式打开时过滤（默认关闭，误杀风险见 sensitive.go）。
	if f.skipSecrets && s.Kind != KindImage && s.Kind != KindFile && looksSecret(s.Text) {
		return
	}
	if s.Hash == f.ownHash && time.Since(f.ownAt) < ownWriteWindow {
		return
	}
	if initial && f.deps.Store.Has(s.Hash) {
		return
	}

	stored, _, err := f.deps.Store.Upsert(Item{
		Kind:      s.Kind,
		Text:      s.Text,
		Preview:   s.Preview,
		Hash:      s.Hash,
		Source:    s.Source,
		Size:      s.Size,
		Truncated: s.Truncated,
		Path:      s.Path,
		Files:     s.Files,
		Width:     s.Width,
		Height:    s.Height,
	})
	if err != nil {
		f.fail(err)
		return
	}
	f.keyFor(stored.ID)
	f.err = ""
	f.invalidate()
}

// clearDialog 是「清空历史」的确认框：置顶条目不会被删。
func (f *Feature) clearDialog(c ui.C) {
	if !f.confirmClear {
		return
	}
	i18n := f.deps.I18n
	open := true
	if ui.AlertDialog(c, &open, ui.AlertDialogSpec{
		Title:         i18n.T("clipboard.clearTitle"),
		Description:   i18n.T("clipboard.clearDesc"),
		ActionLabel:   i18n.T("clipboard.clearAction"),
		CancelLabel:   i18n.T("clipboard.cancel"),
		ActionVariant: ui.ButtonDestructive,
	}) {
		n, err := f.deps.Store.Clear()
		if err != nil {
			f.fail(err)
		} else {
			f.setStatus(i18n.Tf("clipboard.cleared", "n", fmt.Sprintf("%d", n)))
		}
	}
	if !open {
		f.confirmClear = false
	}
}

// insertDialog 是「带入到…」：菜单项来自 handoff 注册表，不硬编码工具列表。
func (f *Feature) insertDialog(c ui.C) {
	if !f.insertOpen || f.menuFor == "" {
		f.insertOpen = false
		return
	}
	it := f.deps.Store.Get(f.menuFor)
	if it == nil {
		f.menuFor, f.insertOpen = "", false
		return
	}
	i18n := f.deps.I18n

	ui.Modal(c, &f.insertOpen, i18n.T("clipboard.insertTitle"), ui.ModalSpec{Width: 420},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, it.Preview).FontSize(11).Muted()
				for idx, target := range handoff.Targets() {
					cc := c.KeyInt(idx)
					label := i18n.Tf("clipboard.insertInto", "target", i18n.T(target.TitleKey))
					if ui.Button(cc, label).Outline().FillWidth().Clicked() {
						f.insert(it, target.ID)
					}
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("clipboard.cancel")).Outline().Clicked() {
				f.insertOpen = false
			}
		})

	if !f.insertOpen {
		f.menuFor = ""
	}
}

// assignKeys 给还没编号的条目分配稳定行 key。
func (f *Feature) assignKeys() {
	for _, it := range f.deps.Store.Items() {
		f.keyFor(it.ID)
	}
}

// keyFor 返回条目的行 key（不存在则分配）。
func (f *Feature) keyFor(id string) int {
	if k, ok := f.keys[id]; ok {
		return k
	}
	f.keySeq++
	f.keys[id] = f.keySeq
	return f.keySeq
}

// rowKey 是 ListState.Key：按当前可见行取条目 ID 对应的稳定序号。
func (f *Feature) rowKey(i int) int {
	if i < 0 || i >= len(f.rows) {
		return 0
	}
	return f.keyFor(f.rows[i].ID)
}

// thumbnail 取缩略图（只解码可见行，缓存 32 张）。
func (f *Feature) thumbnail(it *Item) *gfx.Bitmap {
	if bmp, ok := f.thumbs[it.ID]; ok {
		return bmp
	}
	bmp := loadThumb(it.Path)
	if bmp == nil {
		return nil
	}
	f.thumbSeq++
	bmp.ID = f.thumbSeq
	f.thumbs[it.ID] = bmp
	f.thumbOrder = append(f.thumbOrder, it.ID)
	if len(f.thumbOrder) > thumbCacheLimit {
		oldest := f.thumbOrder[0]
		f.thumbOrder = f.thumbOrder[1:]
		delete(f.thumbs, oldest)
	}
	return bmp
}

// loadThumb 把缓存里的 PNG 解码成缩略图位图。
//
// 位图格式与 gfx.Canvas.DrawBitmap 一致：预乘 BGRA、首行在上。
// 用最近邻缩放（缩小场景足够），只采样目标像素，不分配原图大小的 RGBA。
func loadThumb(path string) *gfx.Bitmap {
	if path == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	img, err := png.Decode(file)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}

	h := thumbHeight
	w := int(float64(b.Dx()) * float64(h) / float64(b.Dy()))
	if w < 1 {
		w = 1
	}
	if w > 112 {
		w = 112
	}

	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		sy := b.Min.Y + y*b.Dy()/h
		for x := 0; x < w; x++ {
			sx := b.Min.X + x*b.Dx()/w
			// RGBA() 返回 alpha 预乘值，正好是 DrawBitmap 要的通道顺序（BGRA）。
			r, g, bl, a := img.At(sx, sy).RGBA()
			i := (y*w + x) * 4
			pix[i+0] = byte(bl >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(r >> 8)
			pix[i+3] = byte(a >> 8)
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: w, Height: h, Stride: w * 4}
}

// setStatus 弹一条操作反馈（Toast 自己会消失，不需要再排定时器）。
func (f *Feature) setStatus(text string) {
	f.toaster.Show(text, "", ui.ToastSuccess)
	f.invalidate()
}

// fail 记录并展示一条错误。
func (f *Feature) fail(err error) {
	if err == nil {
		return
	}
	f.err = err.Error()
	f.invalidate()
}

// Apply 把新的剪贴板偏好热应用：上限立即裁剪，其余三项从下一次收录生效。
func (f *Feature) Apply(cfg core.ClipboardConfig) {
	f.setPrefs(cfg)
	if err := f.deps.Store.SetMax(cfg.WithDefaults().MaxEntries); err != nil {
		f.fail(err)
	}
	f.invalidate()
}

// setPrefs 把配置拍成运行期字段；忽略应用统一小写比较。
func (f *Feature) setPrefs(cfg core.ClipboardConfig) {
	cfg = cfg.WithDefaults()
	f.paused = cfg.Paused
	f.skipSecrets = cfg.SkipSecrets
	f.ignoreApps = make(map[string]bool, len(cfg.IgnoreApps))
	for _, name := range cfg.IgnoreApps {
		f.ignoreApps[strings.ToLower(name)] = true
	}
}

// invalidate 请求重绘。
func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}
