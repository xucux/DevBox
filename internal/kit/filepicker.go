package kit

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// ImagePatterns 是图片选择器唯一权威的扩展名集合。
//
// 只收录解码器实际支持的类型（png/jpeg/gif，分别由 image/png、image/jpeg、
// image/gif 注册）：选择器列出来的文件必须能被头像、图片 Base64、图片编辑
// 三处消费方成功解码，不能为了“看起来支持”把 bmp/webp 写进来。
var ImagePatterns = []string{"*.png", "*.jpg", "*.jpeg", "*.gif"}

// IsImagePath 报告文件名/路径是否属于受支持的图片类型。
func IsImagePath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

// FilePickerOptions 描述一次文件选择。
type FilePickerOptions struct {
	Title      string
	Patterns   []string // 例如 "*.png;*.jpg"，空表示全部
	InitialDir string
	// Multiple 允许一次选多个文件。
	Multiple bool
	// MaxCount 是多选上限；0 表示不限制。
	MaxCount int
	// OnPick 是单选回调；Multiple 为真时优先用 OnPickMany。
	OnPick func(path string)
	// OnPickMany 是多选回调，参数按选择顺序排列。
	OnPickMany func(paths []string)
}

// ImagePickerOptions 描述一次图片选择。
//
// 与文件选择器是两个独立组件：不接受 Patterns，也不允许选到非图片；
// 列表过滤与确认校验都使用 kit.ImagePatterns。
type ImagePickerOptions struct {
	Title      string
	InitialDir string
	Multiple   bool
	MaxCount   int
	OnPick     func(path string)
	OnPickMany func(paths []string)
}

// FilePickerLabels 是自绘文件选择器的文案，由 app.Boot 注入。
type FilePickerLabels struct {
	Title     string
	Up        string
	Home      string
	Desktop   string
	Downloads string
	Computer  string
	Open      string
	Cancel    string
	Empty     string
	Loading   string
	Error     string
	// EmptyImages / NotImage 只给图片选择器用，由 SetImagePickerLabels 填充。
	EmptyImages string
	NotImage    string
	// Preview 是预览按钮/右键菜单项；其余文案支持 %d 占位。
	Preview            string
	ClosePreview       string
	Selected           string
	MaxReached         string
	PreviewFailed      string
	PreviewUnsupported string
	PreviewTruncated   string
	// Thumbnails 是图片选择器的缩略图轨道开关（只对图片选择器出现）。
	Thumbnails string
	// ThumbnailsInline 是图片选择器「文件名左侧小图」的开关，与轨道互不影响。
	ThumbnailsInline string
}

type pickerEntry struct {
	Name string
	Path string
	Dir  bool
	Size int64
}

type filePickerState struct {
	mu         sync.Mutex
	open       bool
	title      string
	patterns   []string
	imageOnly  bool
	onPick     func(string)
	onPickMany func([]string)
	multiple   bool
	maxCount   int
	dir        string
	lastDir    string
	entries    []pickerEntry
	selected   int
	picked     map[string]bool
	preview    pickerPreview
	previewSeq int
	notice     string
	err        string
	loading    bool
	list       ui.ListState
	labels     FilePickerLabels
	invalidate func()

	// 缩略图轨道：开关、缓存与代次。代次用于丢弃「切目录前发出的后台解码」。
	thumbs    bool
	thumbMu   sync.Mutex
	thumbSet  map[string]*gfx.Bitmap
	thumbSeq  int
	thumbBusy bool
	// rowThumbs 是图片选择器「文件名左侧小图」的开关：默认开，进程内记忆。
	// 与轨道共用同一批解码结果，只是画的位置不同。
	rowThumbs bool
}

func defaultPickerLabels() FilePickerLabels {
	return FilePickerLabels{
		Title: "选择文件", Up: "上一级", Home: "主目录", Desktop: "桌面",
		Downloads: "下载", Computer: "此电脑", Open: "打开", Cancel: "取消",
		Empty: "没有可选文件", Loading: "读取中…", Error: "读取失败",
		EmptyImages: "没有可选图片", NotImage: "只能选择图片文件",
		Preview: "预览", ClosePreview: "关闭预览", Selected: "已选 %d 个",
		MaxReached: "最多只能选择 %d 个文件/图片", PreviewFailed: "无法预览该文件",
		PreviewUnsupported: "该类型不支持预览", PreviewTruncated: "文件较大，仅显示前 %d KB",
		Thumbnails:       "缩略图",
		ThumbnailsInline: "行内缩略图",
	}
}

// 文件与图片是两个独立的组件实例：各自的开关、目录、选择集与列表状态互不影响。
var (
	filePicker = &filePickerState{
		selected: -1, picked: map[string]bool{}, labels: defaultPickerLabels(),
		rowThumbs: true,
	}
	imagePicker = &filePickerState{
		selected:   -1,
		picked:     map[string]bool{},
		imageOnly:  true,
		rowThumbs:  true,
		labels: func() FilePickerLabels {
			labels := defaultPickerLabels()
			labels.Title = "选择图片"
			labels.Empty = labels.EmptyImages
			return labels
		}(),
	}
)

// SetFilePickerInvalidator 注入重绘函数，供后台目录读取完成后唤醒窗口。
func SetFilePickerInvalidator(fn func()) {
	filePicker.invalidate = fn
	imagePicker.invalidate = fn
}

// SetFilePickerLabels 替换文件选择器文案。
func SetFilePickerLabels(labels FilePickerLabels) {
	filePicker.mu.Lock()
	filePicker.labels = labels
	filePicker.mu.Unlock()
}

// SetImagePickerLabels 只覆盖图片选择器的标题/空态/拒绝提示，其余沿用文件选择器文案。
func SetImagePickerLabels(title, empty, notImage string) {
	filePicker.mu.Lock()
	labels := filePicker.labels
	filePicker.mu.Unlock()
	if title != "" {
		labels.Title = title
	}
	if empty != "" {
		labels.Empty = empty
		labels.EmptyImages = empty
	}
	if notImage != "" {
		labels.NotImage = notImage
	}
	imagePicker.mu.Lock()
	imagePicker.labels = labels
	imagePicker.mu.Unlock()
}

// OpenFilePicker 打开展示层文件选择器；回调在窗口线程执行。
func OpenFilePicker(opts FilePickerOptions) {
	openPicker(filePicker, opts.Title, opts.Patterns, opts.InitialDir, opts.Multiple, opts.MaxCount, opts.OnPick, opts.OnPickMany)
}

// OpenImagePicker 打开独立的图片选择器：只列图片、只允许选图片。
func OpenImagePicker(opts ImagePickerOptions) {
	openPicker(imagePicker, opts.Title, ImagePatterns, opts.InitialDir, opts.Multiple, opts.MaxCount, opts.OnPick, opts.OnPickMany)
}

func openPicker(p *filePickerState, title string, patterns []string, initialDir string, multiple bool, maxCount int, onPick func(string), onPickMany func([]string)) {
	p.mu.Lock()
	p.open = true
	p.title = title
	p.patterns = append([]string(nil), patterns...)
	p.onPick = onPick
	p.onPickMany = onPickMany
	p.multiple = multiple
	p.maxCount = maxCount
	p.selected = -1
	p.picked = map[string]bool{}
	p.preview = pickerPreview{}
	p.notice = ""
	p.err = ""
	dir := initialDir
	if dir == "" {
		dir = p.lastDir
	}
	if dir == "" {
		dir = defaultPickerDir()
	}
	p.dir = dir
	p.loading = true
	p.entries = nil
	p.mu.Unlock()
	go p.load(dir)
}

// FilePickerModal 由 Shell 在整页最后声明一次；任何页面都能打开它。
func FilePickerModal(c ui.C) { filePickerModal(c, filePicker) }

// ImagePickerModal 是独立的图片选择器弹窗，与文件选择器互斥使用。
func ImagePickerModal(c ui.C) { filePickerModal(c, imagePicker) }

func filePickerModal(c ui.C, p *filePickerState) {
	if !p.open {
		return
	}
	p.mu.Lock()
	title := p.title
	if strings.TrimSpace(title) == "" {
		title = p.labels.Title
	}
	dir := p.dir
	entries := append([]pickerEntry(nil), p.entries...)
	selected := p.selected
	errText := p.err
	loading := p.loading
	labels := p.labels
	multiple := p.multiple
	imageOnly := p.imageOnly
	picked := make(map[string]bool, len(p.picked))
	for path, on := range p.picked {
		if on {
			picked[path] = true
		}
	}
	preview := p.preview
	notice := p.notice
	p.mu.Unlock()

	ui.Modal(c, &p.open, title, ui.ModalSpec{Width: 860, Height: 540},
		func() {
			ui.Column(c).FillWidth().FillHeight().Gap(8).Children(func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
					if ui.Button(c, labels.Up).Ghost().Small().Clicked() {
						p.navigateParent()
					}
					if ui.Button(c, labels.Home).Ghost().Small().Clicked() {
						p.navigate(defaultPickerDir())
					}
					if ui.Button(c, labels.Desktop).Ghost().Small().Clicked() {
						p.navigate(homeSub("Desktop"))
					}
					if ui.Button(c, labels.Downloads).Ghost().Small().Clicked() {
						p.navigate(homeSub("Downloads"))
					}
					if ui.Button(c, labels.Computer).Ghost().Small().Clicked() {
						p.navigate("")
					}
					ui.Spacer(c)
					// 两个缩略图开关只对图片选择器有意义，且互不影响：
					// 「轨道」是左侧整目录一列，「行内」是每行文件名左边的小图。
					if imageOnly {
						railLabel := labels.Thumbnails
						railBtn := ui.Button(c, railLabel).Icon(IconToolImage).
							Ghost().IconOnly().Tooltip(railLabel)
						if p.thumbsOn() {
							railBtn = railBtn.Secondary()
						}
						if railBtn.Clicked() {
							p.toggleThumbs(entries)
						}
						inlineLabel := labels.ThumbnailsInline
						inlineBtn := ui.Button(c, inlineLabel).Icon(IconActionImage).
							Ghost().IconOnly().Tooltip(inlineLabel)
						if p.rowThumbsOn() {
							inlineBtn = inlineBtn.Secondary()
						}
						if inlineBtn.Clicked() {
							p.toggleRowThumbs(entries)
						}
					}
				})
				ui.Text(c, pickerDirLabel(dir, labels)).FontSize(11).Muted().Ellipsis()
				if multiple && len(picked) > 0 {
					ui.Text(c, pickerFormat(labels.Selected, len(picked))).FontSize(11).Muted()
				}

				ui.Row(c).Grow(1).FillWidth().FillHeight().Children(func() {
					// 左侧缩略图轨道：一眼看清这一目录里都是些什么图，
					// 不用挨个点「预览」；开关在工具栏，默认关（列表模式更省内存）。
					if imageOnly && p.thumbsOn() {
						p.thumbRail(c, entries, selected, picked, labels)
						ui.Divider(c)
					}
					ui.Column(c).Grow(1).FillHeight().Children(func() {
						if loading {
							ui.Text(c, labels.Loading).FontSize(11).Muted()
						}
						if errText != "" {
							ui.Text(c, labels.Error+": "+errText).FontSize(11).Muted()
						}
						if notice != "" {
							ui.Text(c, notice).FontSize(11).Muted()
						}
						if len(entries) == 0 && !loading {
							emptyText := labels.Empty
							if imageOnly && strings.TrimSpace(labels.EmptyImages) != "" {
								emptyText = labels.EmptyImages
							}
							ui.Text(c, emptyText).FontSize(11).Muted()
							return
						}
						ui.List(c, &p.list, len(entries), func(row ui.ListRow) {
							if row.Index < 0 || row.Index >= len(entries) {
								return
							}
							entry := entries[row.Index]
							row.Element.PadX(4).FillWidth()
							row.Element.Children(func() {
								cc := row.C
								rowBox := ui.Row(cc).FillWidth().PadX(8).PadY(6).Radius(5).Gap(6).Items(ui.Center).
									Hit(ui.ID(cc), entry.Name).Hover(ui.Look{}.Background(c.Theme().Hover))
								if row.Index == selected || picked[entry.Path] {
									rowBox = rowBox.Background(c.Theme().Secondary)
								}
								if rowBox.Clicked() {
									if entry.Dir {
										p.navigate(entry.Path)
										return
									}
									if multiple {
										p.toggleEntry(row.Index)
									} else {
										p.selectEntry(row.Index)
									}
								}
							rowBox.Children(func() {
								// 多选才给勾选框：单选模式下它只会误导「还能多选」。
								// 勾选框不单独挂 Hit，点它等于点整行（行为与焦点链都不变）。
								if multiple && !entry.Dir {
									pickerCheckbox(cc, picked[entry.Path], c.Theme())
								}
								// 图片选择器：文件名左侧的小图，未解码完成时先用图标占位。
								if imageOnly && p.rowThumbsOn() && !entry.Dir && IsImagePath(entry.Name) {
									pickerRowThumb(cc, p.thumbFor(entry.Path), c.Theme())
								}
								name := entry.Name
								if entry.Dir {
									name = "📁 " + name
								}
								ui.Text(cc, name).FontSize(12).Grow(1).Ellipsis()
									if !entry.Dir {
										if ui.Button(cc, labels.Preview).Icon(IconActionPreview).
											Ghost().IconOnly().Tooltip(labels.Preview).Clicked() {
											p.openPreview(entry)
										}
										ui.Text(cc, humanPickerSize(entry.Size)).FontSize(10).Muted()
									}
								})
								if !entry.Dir {
									ui.ContextMenu(c, rowBox, func(menu *ui.MenuItems) {
										if menu.Item(labels.Preview).Clicked() {
											p.openPreview(entry)
										}
									})
								}
							})
						}).Grow(1).FillWidth()
					})
					if preview.Open {
						ui.Divider(c)
						p.previewPane(c, preview, labels)
					}
				})
			})
		},
		func() {
			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				selectedPath := ""
				selectedCount := 0
				p.mu.Lock()
				if p.selected >= 0 && p.selected < len(p.entries) && !p.entries[p.selected].Dir {
					selectedPath = p.entries[p.selected].Path
				}
				for _, on := range p.picked {
					if on {
						selectedCount++
					}
				}
				p.mu.Unlock()
				if multiple {
					ui.Text(c, pickerFormat(labels.Selected, selectedCount)).FontSize(10).Muted().Grow(1).Ellipsis()
				} else {
					ui.Text(c, selectedPath).FontSize(10).Muted().Grow(1).Ellipsis()
				}
				canOpen := selectedCount > 0
				if !multiple {
					canOpen = selectedPath != ""
				}
				open := ui.Button(c, labels.Open).Outline().Disabled(!canOpen)
				if open.Clicked() {
					p.confirm()
				}
				if ui.Button(c, labels.Cancel).Ghost().Clicked() {
					p.cancel()
				}
			})
		})
}

func (p *filePickerState) navigate(dir string) {
	p.mu.Lock()
	p.dir = dir
	p.selected = -1
	p.entries = nil
	p.err = ""
	p.notice = ""
	p.loading = true
	p.preview = pickerPreview{}
	patterns := append([]string(nil), p.patterns...)
	p.mu.Unlock()
	go p.loadWith(dir, patterns)
}

func (p *filePickerState) navigateParent() {
	p.mu.Lock()
	dir := p.dir
	p.mu.Unlock()
	if dir == "" {
		return
	}
	parent := filepath.Dir(dir)
	if parent == dir {
		parent = ""
	}
	p.navigate(parent)
}

func (p *filePickerState) selectEntry(index int) {
	p.mu.Lock()
	p.selected = index
	p.mu.Unlock()
	p.invalidatePicker()
}

// toggleEntry 在多选模式下切换一项；超过上限时只提示，不改变选择。
func (p *filePickerState) toggleEntry(index int) {
	p.mu.Lock()
	if index < 0 || index >= len(p.entries) || p.entries[index].Dir {
		p.mu.Unlock()
		return
	}
	path := p.entries[index].Path
	if p.picked[path] {
		delete(p.picked, path)
		p.notice = ""
	} else if p.maxCount > 0 && len(p.picked) >= p.maxCount {
		p.notice = pickerFormat(p.labels.MaxReached, p.maxCount)
		p.mu.Unlock()
		p.invalidatePicker()
		return
	} else {
		p.picked[path] = true
		p.notice = ""
	}
	p.selected = index
	p.mu.Unlock()
	p.invalidatePicker()
}

func (p *filePickerState) confirm() {
	p.mu.Lock()
	if p.imageOnly {
		bad := ""
		if p.multiple {
			for path, on := range p.picked {
				if on && !IsImagePath(path) {
					bad = path
					break
				}
			}
		} else if p.selected >= 0 && p.selected < len(p.entries) {
			entry := p.entries[p.selected]
			if !entry.Dir && !IsImagePath(entry.Path) {
				bad = entry.Path
			}
		}
		if bad != "" {
			p.notice = p.labels.NotImage
			p.mu.Unlock()
			p.invalidatePicker()
			return
		}
	}
	if p.multiple {
		paths := make([]string, 0, len(p.picked))
		for _, entry := range p.entries {
			if p.picked[entry.Path] {
				paths = append(paths, entry.Path)
			}
		}
		// 跨目录选择时按已选顺序补上不在当前目录里的项。
		for path, on := range p.picked {
			if on && !containsPickerPath(paths, path) {
				paths = append(paths, path)
			}
		}
		if len(paths) == 0 {
			p.mu.Unlock()
			return
		}
		callbackMany := p.onPickMany
		callback := p.onPick
		p.open = false
		p.onPick = nil
		p.onPickMany = nil
		p.picked = map[string]bool{}
		p.preview = pickerPreview{}
		p.lastDir = filepath.Dir(paths[0])
		p.mu.Unlock()
		if callbackMany != nil {
			callbackMany(paths)
		} else if callback != nil {
			for _, path := range paths {
				callback(path)
			}
		}
		p.invalidatePicker()
		return
	}
	if p.selected < 0 || p.selected >= len(p.entries) {
		p.mu.Unlock()
		return
	}
	entry := p.entries[p.selected]
	callback := p.onPick
	p.open = false
	p.onPick = nil
	if entry.Dir {
		p.dir = entry.Path
		p.selected = -1
		p.loading = true
		p.entries = nil
		p.preview = pickerPreview{}
		patterns := append([]string(nil), p.patterns...)
		p.mu.Unlock()
		go p.loadWith(entry.Path, patterns)
		return
	}
	p.lastDir = filepath.Dir(entry.Path)
	p.mu.Unlock()
	if callback != nil {
		callback(entry.Path)
	}
	p.invalidatePicker()
}

func containsPickerPath(paths []string, path string) bool {
	for _, existing := range paths {
		if existing == path {
			return true
		}
	}
	return false
}

func (p *filePickerState) cancel() {
	p.mu.Lock()
	p.open = false
	p.onPick = nil
	p.onPickMany = nil
	p.selected = -1
	p.picked = map[string]bool{}
	p.preview = pickerPreview{}
	p.mu.Unlock()
	p.invalidatePicker()
}

func (p *filePickerState) load(dir string) {
	p.mu.Lock()
	patterns := append([]string(nil), p.patterns...)
	p.mu.Unlock()
	p.loadWith(dir, patterns)
}

func (p *filePickerState) loadWith(dir string, patterns []string) {
	entries, err := readPickerEntries(dir, patterns)
	p.mu.Lock()
	p.entries = entries
	p.err = ""
	if err != nil {
		p.err = err.Error()
	}
	p.loading = false
	p.selected = -1
	// 换目录就作废上一批缩略图：轨道与行内小图画都必须是当前目录的图。
	p.thumbSeq++
	seq := p.thumbSeq
	wantThumbs := p.thumbs || (p.imageOnly && p.rowThumbs)
	p.mu.Unlock()
	p.resetThumbs()
	if wantThumbs {
		go p.loadThumbs(entries, seq)
	}
	p.invalidatePicker()
}

func (p *filePickerState) invalidatePicker() {
	if p.invalidate != nil {
		p.invalidate()
	}
}

func readPickerEntries(dir string, patterns []string) ([]pickerEntry, error) {
	if dir == "" {
		return rootEntries(), nil
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	entries := make([]pickerEntry, 0, len(items))
	for _, item := range items {
		if len(entries) >= 2000 {
			break
		}
		info, statErr := item.Info()
		if statErr != nil {
			continue
		}
		entry := pickerEntry{Name: item.Name(), Path: filepath.Join(dir, item.Name()), Dir: item.IsDir(), Size: info.Size()}
		if !entry.Dir && !pickerAllows(entry.Name, patterns) {
			continue
		}
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

func pickerAllows(name string, patterns []string) bool {
	if len(patterns) == 0 {
		return true
	}
	lower := strings.ToLower(name)
	for _, group := range patterns {
		for _, pattern := range strings.Split(group, ";") {
			pattern = strings.ToLower(strings.TrimSpace(pattern))
			if pattern == "" || pattern == "*" || pattern == "*.*" {
				return true
			}
			if strings.HasPrefix(pattern, "*.") {
				if strings.HasSuffix(lower, pattern[1:]) {
					return true
				}
				continue
			}
			if ok, _ := filepath.Match(pattern, lower); ok {
				return true
			}
		}
	}
	return false
}

func rootEntries() []pickerEntry {
	if runtime.GOOS != "windows" {
		return []pickerEntry{{Name: "/", Path: "/", Dir: true}}
	}
	entries := make([]pickerEntry, 0, 26)
	for letter := 'A'; letter <= 'Z'; letter++ {
		path := string(letter) + ":\\"
		if _, err := os.Stat(path); err == nil {
			entries = append(entries, pickerEntry{Name: string(letter) + ":", Path: path, Dir: true})
		}
	}
	return entries
}

func defaultPickerDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return ""
}

func homeSub(name string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	path := filepath.Join(home, name)
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return home
}

func pickerDirLabel(dir string, labels FilePickerLabels) string {
	if dir == "" {
		return labels.Computer
	}
	return dir
}

func humanPickerSize(size int64) string {
	const unit = 1024
	if size < unit {
		return itoaPicker(size) + " B"
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return formatPickerFloat(float64(size)/float64(div)) + " " + string("KMGTPE"[exp]) + "B"
}

func itoaPicker(value int64) string {
	if value == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for value > 0 {
		pos--
		buf[pos] = byte('0' + value%10)
		value /= 10
	}
	return string(buf[pos:])
}

func formatPickerFloat(value float64) string {
	whole := int64(value)
	frac := int64((value - float64(whole)) * 10)
	return itoaPicker(whole) + "." + itoaPicker(frac)
}

// pickerFormat 把 i18n 模板里的 {n} 换成数字；文案本身沿用项目的 {x} 占位约定。
func pickerFormat(template string, n int) string {
	return strings.ReplaceAll(template, "{n}", strconv.Itoa(n))
}
