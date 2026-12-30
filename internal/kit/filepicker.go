package kit

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// ImagePatterns 是图片选择器唯一权威的扩展名集合。
//
// 只收录解码器实际支持的类型（png/jpeg/gif，分别由 image/png、image/jpeg、
// image/gif 注册）：选择器列出来的文件必须能被头像、图片 Base64、图片编辑
// 三处消费方成功解码，不能为了“看起来支持”把 bmp/webp 写进来。
var ImagePatterns = []string{"*.png", "*.jpg", "*.jpeg", "*.gif"}

const (
	// pickerSidebarWidth 是左侧快速访问栏宽度。
	pickerSidebarWidth = 128
)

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
	// AllowDirs 允许选中目录本身（仅单选生效）：单击目录选中、双击进入，
	// 底部另有「选择当前文件夹」直接选中当前目录；Multiple 为真时忽略。
	AllowDirs bool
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

// SaveFilePickerOptions 描述一次保存位置选择（内置保存选择器）。
//
// 复用文件选择器的目录浏览，底部提供文件名输入框与「保存」按钮；
// 目标文件已存在时需要再点一次保存才会覆盖。
type SaveFilePickerOptions struct {
	Title            string
	SuggestedName    string
	InitialDir       string
	DefaultExtension string
	OnSave           func(path string)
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
	// Select / SelectFolder 只在 AllowDirs 模式下使用：确认按钮与「选择当前文件夹」。
	Select       string
	SelectFolder string
	Empty        string
	Loading      string
	Error        string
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

	// 三栏布局与筛选相关文案。
	Back       string
	Forward    string
	Documents  string
	Pictures   string
	Filter     string
	All        string
	Docs       string
	Code       string
	Grid       string
	List       string
	Name       string
	Modified   string
	Size       string
	Type       string
	Details    string
	Dimensions string
	OpenMany   string
	Remove     string
	Count      string

	// 保存模式文案：文件名输入框、保存按钮、覆盖确认与空名校验。
	Save      string
	FileName  string
	Overwrite string
	EmptyName string
}

type pickerEntry struct {
	Name    string
	Path    string
	Dir     bool
	Size    int64
	ModTime time.Time
}

type filePickerState struct {
	mu         sync.Mutex
	open       bool
	title      string
	patterns   []string
	imageOnly  bool
	allowDirs  bool
	onPick     func(string)
	onPickMany func([]string)
	// 保存模式：选择目录并填写文件名，回调 OnSave。
	saveMode      bool
	saveName      string
	saveExt       string
	onSave        func(string)
	overwritePath string
	multiple      bool
	maxCount      int
	dir           string
	lastDir       string
	entries       []pickerEntry
	selected      int
	picked        map[string]bool
	// pickOrder 记录多选的先后顺序：编号徽标、底部芯片与 OnPickMany 都按它排。
	pickOrder  []string
	preview    pickerPreview
	previewSeq int
	notice     string
	err        string
	loading    bool
	list       ui.ListState
	labels     FilePickerLabels
	invalidate func()

	// 导航与筛选：后退/前进历史栈、当前文件夹过滤、类型快筛与网格视图。
	history    []string
	historyIdx int
	filter     string
	typeFilter string
	grid       bool
	gridList   ui.ListState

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
		Select: "选择", SelectFolder: "选择当前文件夹",
		Empty: "没有可选文件", Loading: "读取中…", Error: "读取失败",
		EmptyImages: "没有可选图片", NotImage: "只能选择图片文件",
		Preview: "预览", ClosePreview: "关闭预览", Selected: "已选 {n} 个",
		MaxReached: "最多只能选择 {n} 个文件/图片", PreviewFailed: "无法预览该文件",
		PreviewUnsupported: "该类型不支持预览", PreviewTruncated: "文件较大，仅显示前 {n} KB",
		Thumbnails:       "缩略图",
		ThumbnailsInline: "行内缩略图",
		Back:             "后退",
		Forward:          "前进",
		Documents:        "文档",
		Pictures:         "图片",
		Filter:           "筛选当前文件夹",
		All:              "全部",
		Docs:             "文档",
		Code:             "代码",
		Grid:             "网格",
		List:             "列表",
		Name:             "名称",
		Modified:         "修改时间",
		Size:             "大小",
		Save:             "保存",
		FileName:         "文件名",
		Overwrite:        "同名文件已存在，再点一次保存将覆盖",
		EmptyName:        "请输入文件名",
		Type:             "类型",
		Details:          "详细信息",
		Dimensions:       "尺寸",
		OpenMany:         "打开 {n} 个",
		Remove:           "移除",
		Count:            "{n} 项",
	}
}

// 文件与图片是两个独立的组件实例：各自的开关、目录、选择集与列表状态互不影响。
var (
	filePicker = &filePickerState{
		selected: -1, picked: map[string]bool{}, labels: defaultPickerLabels(),
		rowThumbs: true, typeFilter: "all",
	}
	imagePicker = &filePickerState{
		selected:   -1,
		picked:     map[string]bool{},
		imageOnly:  true,
		rowThumbs:  true,
		grid:       true,
		typeFilter: "all",
		labels: func() FilePickerLabels {
			labels := defaultPickerLabels()
			labels.Title = "选择图片"
			labels.Empty = labels.EmptyImages
			return labels
		}(),
	}
	savePicker = &filePickerState{
		selected: -1, picked: map[string]bool{}, saveMode: true,
		labels: defaultPickerLabels(),
	}
)

// SetFilePickerInvalidator 注入重绘函数，供后台目录读取完成后唤醒窗口。
func SetFilePickerInvalidator(fn func()) {
	filePicker.invalidate = fn
	imagePicker.invalidate = fn
	savePicker.invalidate = fn
}

// SetFilePickerLabels 替换文件选择器文案。
func SetFilePickerLabels(labels FilePickerLabels) {
	filePicker.mu.Lock()
	filePicker.labels = labels
	filePicker.mu.Unlock()
	savePicker.mu.Lock()
	savePicker.labels = labels
	savePicker.mu.Unlock()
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
	openPicker(filePicker, opts.Title, opts.Patterns, opts.InitialDir, opts.Multiple, opts.MaxCount, opts.AllowDirs, opts.OnPick, opts.OnPickMany)
}

// OpenImagePicker 打开独立的图片选择器：只列图片、只允许选图片。
func OpenImagePicker(opts ImagePickerOptions) {
	openPicker(imagePicker, opts.Title, ImagePatterns, opts.InitialDir, opts.Multiple, opts.MaxCount, false, opts.OnPick, opts.OnPickMany)
}

// OpenSavePicker 打开内置保存选择器；回调在窗口线程执行，参数是最终完整路径。
func OpenSavePicker(opts SaveFilePickerOptions) {
	ext := strings.TrimPrefix(strings.TrimSpace(opts.DefaultExtension), ".")
	openSavePicker(opts.Title, opts.SuggestedName, opts.InitialDir, ext, opts.OnSave)
}

func openSavePicker(title, suggestedName, initialDir, ext string, onSave func(string)) {
	p := savePicker
	p.mu.Lock()
	p.open = true
	p.title = title
	p.patterns = nil
	p.onPick = nil
	p.onPickMany = nil
	p.onSave = onSave
	p.multiple = false
	p.maxCount = 0
	p.selected = -1
	p.picked = map[string]bool{}
	p.pickOrder = nil
	p.preview = pickerPreview{}
	p.notice = ""
	p.err = ""
	p.filter = ""
	p.typeFilter = "all"
	p.saveExt = ext
	p.allowDirs = false
	p.saveName = suggestedName
	p.overwritePath = ""
	if p.saveName == "" && ext != "" {
		p.saveName = "export." + ext
	}
	p.history = nil
	p.historyIdx = -1
	dir := initialDir
	if dir == "" {
		dir = p.lastDir
	}
	if dir == "" {
		dir = defaultPickerDir()
	}
	p.dir = dir
	p.history = []string{dir}
	p.historyIdx = 0
	p.loading = true
	p.entries = nil
	p.mu.Unlock()
	go p.load(dir)
}

func openPicker(p *filePickerState, title string, patterns []string, initialDir string, multiple bool, maxCount int, allowDirs bool, onPick func(string), onPickMany func([]string)) {
	p.mu.Lock()
	p.open = true
	p.title = title
	p.patterns = append([]string(nil), patterns...)
	p.allowDirs = allowDirs && !multiple
	p.onPick = onPick
	p.onPickMany = onPickMany
	p.multiple = multiple
	p.maxCount = maxCount
	p.selected = -1
	p.picked = map[string]bool{}
	p.pickOrder = nil
	p.preview = pickerPreview{}
	p.notice = ""
	p.err = ""
	p.filter = ""
	if !p.imageOnly {
		p.typeFilter = "all"
	}
	p.history = nil
	p.historyIdx = -1
	dir := initialDir
	if dir == "" {
		dir = p.lastDir
	}
	if dir == "" {
		dir = defaultPickerDir()
	}
	p.dir = dir
	p.history = []string{dir}
	p.historyIdx = 0
	p.loading = true
	p.entries = nil
	p.mu.Unlock()
	go p.load(dir)
}

// FilePickerModal 由 Shell 在整页最后声明一次；任何页面都能打开它。
func FilePickerModal(c ui.C) { filePickerModal(c, filePicker) }

// ImagePickerModal 是独立的图片选择器弹窗，与文件选择器互斥使用。
func ImagePickerModal(c ui.C) { filePickerModal(c, imagePicker) }

// SaveFilePickerModal 是内置保存选择器弹窗，与文件/图片选择器互斥使用。
func SaveFilePickerModal(c ui.C) { filePickerModal(c, savePicker) }

type pickerView struct {
	idx   int
	entry pickerEntry
}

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
	allowDirs := p.allowDirs && !multiple
	picked := make(map[string]bool, len(p.picked))
	for path, on := range p.picked {
		if on {
			picked[path] = true
		}
	}
	order := make(map[string]int, len(p.pickOrder))
	pickOrder := make([]string, 0, len(p.pickOrder))
	for _, path := range p.pickOrder {
		if picked[path] {
			order[path] = len(pickOrder) + 1
			pickOrder = append(pickOrder, path)
		}
	}
	preview := p.preview
	notice := p.notice
	typeFilter := p.typeFilter
	grid := p.grid
	canBack := p.historyIdx > 0
	canForward := p.historyIdx >= 0 && p.historyIdx+1 < len(p.history)
	saveMode := p.saveMode
	p.mu.Unlock()
	if typeFilter == "" {
		typeFilter = "all"
	}

	ui.Modal(c, &p.open, title, ui.ModalSpec{Width: 860, Height: 540},
		func() {
			ui.Column(c).FillWidth().FillHeight().Gap(8).Children(func() {
				// 工具栏：导航按钮 + 面包屑 + 当前文件夹筛选框。
				ui.Row(c).FillWidth().Items(ui.Center).Gap(4).Children(func() {
					backBtn := ui.Button(c, labels.Back).Icon(IconChevronLeft).
						Ghost().IconOnly().Tooltip(labels.Back).Disabled(!canBack)
					if backBtn.Clicked() {
						p.goHistory(-1)
					}
					fwdBtn := ui.Button(c, labels.Forward).Icon(IconChevronRight).
						Ghost().IconOnly().Tooltip(labels.Forward).Disabled(!canForward)
					if fwdBtn.Clicked() {
						p.goHistory(1)
					}
					upBtn := ui.Button(c, labels.Up).Icon(IconActionUp).
						Ghost().IconOnly().Tooltip(labels.Up)
					if upBtn.Clicked() {
						p.navigateParent()
					}
					p.crumbsView(c, dir, labels)
					ui.Spacer(c)
					ui.TextField(c, &p.filter, labels.Filter, labels.Filter).
						Icon(IconActionSearch).Width(170)
				})

				// 第二行：文件选择器给类型快筛，图片选择器给网格/列表切换。
				items := p.filteredEntries(entries, p.filter, typeFilter)
				ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
					if imageOnly {
						p.viewToggle(c, grid, labels)
						if !grid {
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
					} else if !saveMode {
						for _, option := range []struct{ value, label string }{
							{"all", labels.All}, {"image", labels.Pictures}, {"doc", labels.Docs}, {"code", labels.Code},
						} {
							p.typeChip(c, option.value, option.label, typeFilter == option.value)
						}
					}
					ui.Spacer(c)
					if multiple && len(picked) > 0 {
						ui.Text(c, pickerFormat(labels.Selected, len(picked))).FontSize(11).Muted()
					}
					ui.Text(c, pickerFormat(labels.Count, len(items))).FontSize(11).Muted()
				})

				ui.Row(c).Grow(1).FillWidth().FillHeight().Gap(8).Children(func() {
					p.sidebar(c, dir, labels)
					ui.Divider(c)
					ui.Column(c).Grow(1).FillHeight().Children(func() {
						if loading {
							ui.Text(c, labels.Loading).FontSize(11).Muted()
						}
						if errText != "" {
							ui.Text(c, labels.Error+": "+errText).FontSize(11).Muted()
						}
						if notice != "" && !saveMode {
							ui.Text(c, notice).FontSize(11).Muted()
						}
						if len(items) == 0 && !loading {
							emptyText := labels.Empty
							if imageOnly && strings.TrimSpace(labels.EmptyImages) != "" {
								emptyText = labels.EmptyImages
							}
							ui.Text(c, emptyText).FontSize(11).Muted()
							return
						}
						if imageOnly && grid {
							p.gridView(c, items, selected, picked, order, labels, multiple)
							return
						}
						if imageOnly && p.thumbsOn() {
							ui.Row(c).Grow(1).FillWidth().FillHeight().Children(func() {
								p.thumbRail(c, entries, selected, picked, labels)
								ui.Divider(c)
								p.listView(c, items, selected, picked, labels, multiple, imageOnly, allowDirs)
							})
							return
						}
						p.listView(c, items, selected, picked, labels, multiple, imageOnly, allowDirs)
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
				if saveMode {
					p.saveFooter(c, labels)
					return
				}
				selectedPath := ""
				selectedCount := 0
				p.mu.Lock()
				if p.selected >= 0 && p.selected < len(p.entries) {
					sel := p.entries[p.selected]
					if !sel.Dir || allowDirs {
						selectedPath = sel.Path
					}
				}
				for _, on := range p.picked {
					if on {
						selectedCount++
					}
				}
				p.mu.Unlock()
				if multiple {
					shown := 0
					for _, path := range pickOrder {
						if shown >= 3 {
							break
						}
						shown++
						p.pickChip(c, path, labels)
					}
					if selectedCount > 3 {
						ui.Text(c, "+"+strconv.Itoa(selectedCount-3)).FontSize(11).Muted()
					}
					ui.Text(c, pickerFormat(labels.Selected, selectedCount)).FontSize(10).Muted().Grow(1).Ellipsis()
				} else {
					ui.Text(c, selectedPath).FontSize(10).Muted().Grow(1).Ellipsis()
				}
				canOpen := selectedCount > 0
				if !multiple {
					canOpen = selectedPath != ""
				}
				openLabel := labels.Open
				if multiple && selectedCount > 0 {
					openLabel = pickerFormat(labels.OpenMany, selectedCount)
				}
				if allowDirs {
					openLabel = labels.Select
					if dir != "" {
						if ui.Button(c, labels.SelectFolder).Outline().Clicked() {
							p.confirmDir(dir)
						}
					}
				}
				if ui.Button(c, openLabel).Outline().Disabled(!canOpen).Clicked() {
					p.confirm()
				}
				if ui.Button(c, labels.Cancel).Ghost().Clicked() {
					p.cancel()
				}
			})
		})
}

// saveFooter 是保存选择器的底部：文件名输入框 + 覆盖提示 + 保存 / 取消。
func (p *filePickerState) saveFooter(c ui.C, labels FilePickerLabels) {
	notice := p.notice
	field := ui.TextField(c, &p.saveName, labels.FileName, labels.FileName).
		Icon(IconActionFile).Grow(1).Invalid(notice != "")
	// 改了文件名就撤销「再点一次覆盖」的确认，避免误覆盖。
	if field.Changed() && p.overwritePath != "" {
		p.overwritePath = ""
		p.notice = ""
		notice = ""
	}
	if notice != "" {
		ui.Text(c, notice).FontSize(11).Color(c.Theme().Warning).Shrink(0)
	}
	if ui.Button(c, labels.Save).Outline().Clicked() {
		p.confirm()
	}
	if ui.Button(c, labels.Cancel).Ghost().Clicked() {
		p.cancel()
	}
}

// saveModeOn 报告当前选择器是否为保存模式。
func (p *filePickerState) saveModeOn() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.saveMode
}

// sidebar 是左侧快速访问与磁盘列表。
func (p *filePickerState) sidebar(c ui.C, dir string, labels FilePickerLabels) {
	theme := c.Theme()
	ui.Column(c).Width(pickerSidebarWidth).FillHeight().Gap(2).Pad(4).
		Background(theme.Muted).Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				quick := []struct {
					key, label string
					icon       gfx.Icon
					path       string
				}{
					{"home", labels.Home, IconActionFolderOpen, defaultPickerDir()},
					{"desktop", labels.Desktop, IconActionFolder, homeSub("Desktop")},
					{"downloads", labels.Downloads, IconActionDown, homeSub("Downloads")},
					{"documents", labels.Documents, IconActionFile, homeSub("Documents")},
					{"pictures", labels.Pictures, IconActionImage, homeSub("Pictures")},
				}
				for _, item := range quick {
					p.sideItem(c, item.key, item.label, item.icon, item.path, dir)
				}
				ui.Text(c, labels.Computer).FontSize(10).Muted().PadX(6).PadTop(8).PadBottom(2)
				p.sideItem(c, "computer", labels.Computer, IconActionFolder, "", dir)
				for _, drive := range rootEntries() {
					p.sideItem(c, "drive."+drive.Path, drive.Name, IconActionFolder, drive.Path, dir)
				}
			})
		})
	})
}

func (p *filePickerState) sideItem(c ui.C, key, label string, icon gfx.Icon, target, current string) {
	theme := c.Theme()
	cc := c.Key("picker.side." + key)
	row := ui.Row(cc).FillWidth().PadX(6).PadY(5).Radius(5).Gap(6).Items(ui.Center).
		Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(theme.Hover))
	if current == target {
		row = row.Background(theme.Secondary)
	}
	if row.Clicked() {
		p.navigate(target)
	}
	row.Children(func() {
		ui.Icon(cc, icon).Size(14, 14).Color(theme.MutedForeground)
		ui.Text(cc, label).FontSize(12).Ellipsis().Grow(1)
	})
}

// crumbsView 声明面包屑路径：逐级可点击回跳，末段粗体。
func (p *filePickerState) crumbsView(c ui.C, dir string, labels FilePickerLabels) {
	theme := c.Theme()
	crumbs, truncated := pickerCrumbs(dir, labels)
	ui.Row(c).Grow(1).Gap(2).Items(ui.Center).Children(func() {
		if truncated {
			ui.Text(c, "…").FontSize(12).Muted()
		}
		for idx, crumb := range crumbs {
			if idx > 0 {
				ui.Icon(c, IconChevronRight).Size(12, 12).Color(theme.MutedForeground)
			}
			if crumb.Last {
				ui.Text(c, crumb.Label).FontSize(12).Bold().Ellipsis()
				continue
			}
			cc := c.Key("picker.crumb." + strconv.Itoa(idx))
			btn := ui.Row(cc).PadX(4).PadY(3).Radius(5).
				Hit(ui.ID(cc), crumb.Label).Hover(ui.Look{}.Background(theme.Hover))
			if btn.Clicked() {
				p.navigate(crumb.Path)
			}
			btn.Children(func() {
				ui.Text(cc, crumb.Label).FontSize(12).Muted().Ellipsis()
			})
		}
	})
}

func (p *filePickerState) typeChip(c ui.C, value, label string, active bool) {
	theme := c.Theme()
	cc := c.Key("picker.type." + value)
	chip := ui.Row(cc).PadX(10).PadY(4).Radius(12).Items(ui.Center).
		Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(theme.Hover))
	if active {
		chip = chip.Background(theme.Primary)
	} else {
		chip = chip.Background(theme.Card).Border(1, theme.Border)
	}
	if chip.Clicked() {
		p.mu.Lock()
		p.typeFilter = value
		p.mu.Unlock()
		p.invalidatePicker()
	}
	chip.Children(func() {
		color := theme.Foreground
		if active {
			color = theme.PrimaryForeground
		}
		ui.Text(cc, label).FontSize(11).Color(color)
	})
}

// viewToggle 是图片选择器的「网格 / 列表」分段控件。
func (p *filePickerState) viewToggle(c ui.C, grid bool, labels FilePickerLabels) {
	theme := c.Theme()
	ui.Row(c).Pad(2).Radius(8).Background(theme.Card).Border(1, theme.Border).
		Gap(2).Items(ui.Center).Children(func() {
		for _, option := range []struct {
			key, label string
			on         bool
		}{
			{"grid", labels.Grid, grid},
			{"list", labels.List, !grid},
		} {
			cc := c.Key("picker.view." + option.key)
			chip := ui.Row(cc).PadX(10).PadY(3).Radius(6).Items(ui.Center).
				Hit(ui.ID(cc), option.label).Hover(ui.Look{}.Background(theme.Hover))
			if option.on {
				chip = chip.Background(theme.Primary)
			}
			if chip.Clicked() && !option.on {
				p.setGrid(option.key == "grid")
			}
			chip.Children(func() {
				color := theme.Foreground
				if option.on {
					color = theme.PrimaryForeground
				}
				ui.Text(cc, option.label).FontSize(11).Color(color)
			})
		}
	})
}

// pickChip 是底部已选文件芯片：文件名 + 单个移除按钮。
func (p *filePickerState) pickChip(c ui.C, path string, labels FilePickerLabels) {
	theme := c.Theme()
	name := filepath.Base(path)
	cc := c.Key("picker.chip." + path)
	ui.Row(cc).MaxWidth(150).Gap(4).PadX(8).PadY(3).Radius(10).Items(ui.Center).
		Background(theme.Secondary).Border(1, theme.Border).Children(func() {
		ui.Text(cc, name).FontSize(11).Ellipsis().Shrink(1)
		rm := ui.Row(cc).Size(14, 14).Radius(4).Center().
			Hit(ui.ID(cc), labels.Remove+" "+name).Hover(ui.Look{}.Background(theme.Hover))
		if rm.Clicked() {
			p.removePicked(path)
		}
		rm.Children(func() {
			ui.Icon(cc, IconActionClose).Size(10, 10).Color(theme.MutedForeground)
		})
	})
}

func (p *filePickerState) listView(c ui.C, items []pickerView, selected int, picked map[string]bool, labels FilePickerLabels, multiple, imageOnly, allowDirs bool) {
	theme := c.Theme()
	ui.List(c, &p.list, len(items), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(items) {
			return
		}
		item := items[row.Index]
		entry := item.entry
		row.Element.PadX(4).FillWidth()
		row.Element.Children(func() {
			cc := row.C
			rowBox := ui.Row(cc).FillWidth().PadX(8).PadY(6).Radius(5).Gap(6).Items(ui.Center).
				Hit(ui.ID(cc), entry.Name).Hover(ui.Look{}.Background(theme.Hover))
			if item.idx == selected || picked[entry.Path] {
				rowBox = rowBox.Background(theme.Secondary)
			}
			if rowBox.Clicked() {
				if entry.Dir {
					if allowDirs {
						// 允许选目录时：单击选中该目录，双击才进入。
						p.selectEntry(item.idx)
						if rowBox.DoubleClicked() {
							p.navigate(entry.Path)
						}
						return
					}
					p.navigate(entry.Path)
					return
				}
				if p.saveModeOn() {
					p.pickSaveTarget(entry)
					if rowBox.DoubleClicked() {
						p.confirm()
					}
					return
				}
				if multiple {
					p.toggleEntry(item.idx)
				} else {
					p.selectEntry(item.idx)
					if rowBox.DoubleClicked() {
						p.confirm()
					}
				}
			}
			rowBox.Children(func() {
				if multiple && !entry.Dir {
					pickerCheckbox(cc, picked[entry.Path], theme)
				}
				switch {
				case entry.Dir:
					pickerEntryIcon(cc, true, theme)
				case imageOnly && p.rowThumbsOn() && IsImagePath(entry.Name):
					pickerRowThumb(cc, p.thumbFor(entry.Path), theme)
				default:
					pickerEntryIcon(cc, false, theme)
				}
				name := entry.Name
				ui.Text(cc, name).FontSize(12).Grow(1).Ellipsis()
				if !entry.Dir {
					ui.Text(cc, pickerShortTime(entry.ModTime)).FontSize(10).Muted().Shrink(0)
					ui.Text(cc, humanPickerSize(entry.Size)).FontSize(10).Muted().Shrink(0)
					if ui.Button(cc, labels.Preview).Icon(IconActionPreview).
						Ghost().IconOnly().Tooltip(labels.Preview).Clicked() {
						p.openPreview(entry)
					}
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
}

func (p *filePickerState) navigate(dir string) {
	p.mu.Lock()
	p.dir = dir
	p.selected = -1
	p.entries = nil
	p.err = ""
	p.notice = ""
	p.overwritePath = ""
	p.loading = true
	p.preview = pickerPreview{}
	p.pushHistoryLocked(dir)
	patterns := append([]string(nil), p.patterns...)
	p.mu.Unlock()
	go p.loadWith(dir, patterns)
}

// pushHistoryLocked 把新目录写入历史栈：截断当前位置之后的前向历史。
func (p *filePickerState) pushHistoryLocked(dir string) {
	if p.historyIdx >= 0 && p.historyIdx < len(p.history) && p.history[p.historyIdx] == dir {
		return
	}
	if p.historyIdx+1 < len(p.history) {
		p.history = append([]string(nil), p.history[:p.historyIdx+1]...)
	}
	p.history = append(p.history, dir)
	p.historyIdx = len(p.history) - 1
}

// goHistory 按方向在历史栈里前后移动（delta 为 -1 / +1）。
func (p *filePickerState) goHistory(delta int) {
	p.mu.Lock()
	next := p.historyIdx + delta
	if next < 0 || next >= len(p.history) {
		p.mu.Unlock()
		return
	}
	dir := p.history[next]
	p.historyIdx = next
	p.dir = dir
	p.selected = -1
	p.entries = nil
	p.err = ""
	p.notice = ""
	p.overwritePath = ""
	p.loading = true
	p.preview = pickerPreview{}
	patterns := append([]string(nil), p.patterns...)
	p.mu.Unlock()
	go p.loadWith(dir, patterns)
}

// setGrid 切换图片选择器的网格 / 列表视图（进程内记忆）。
func (p *filePickerState) setGrid(on bool) {
	p.mu.Lock()
	p.grid = on
	p.mu.Unlock()
	p.invalidatePicker()
}

// filteredEntries 按当前文件夹名称过滤与类型快筛过滤目录条目，保留原始下标。
func (p *filePickerState) filteredEntries(entries []pickerEntry, filter, typeFilter string) []pickerView {
	filter = strings.ToLower(strings.TrimSpace(filter))
	out := make([]pickerView, 0, len(entries))
	for idx, entry := range entries {
		if entry.Dir {
			if filter != "" && !strings.Contains(strings.ToLower(entry.Name), filter) {
				continue
			}
			out = append(out, pickerView{idx: idx, entry: entry})
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(entry.Name), filter) {
			continue
		}
		if typeFilter != "" && typeFilter != "all" && !pickerTypeMatch(entry.Name, typeFilter) {
			continue
		}
		out = append(out, pickerView{idx: idx, entry: entry})
	}
	return out
}

// pickerTypeMatch 按扩展名把文件归入图片 / 文档 / 代码三类。
func pickerTypeMatch(name, kind string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch kind {
	case "image":
		return IsImagePath(name)
	case "doc":
		switch ext {
		case ".txt", ".md", ".pdf", ".doc", ".docx", ".rtf", ".csv", ".xls", ".xlsx", ".ppt", ".pptx":
			return true
		}
	case "code":
		switch ext {
		case ".go", ".js", ".ts", ".tsx", ".jsx", ".py", ".java", ".c", ".cpp", ".h", ".hpp",
			".rs", ".json", ".yaml", ".yml", ".toml", ".xml", ".html", ".css", ".scss", ".sh",
			".bat", ".cmd", ".ps1", ".sql", ".vue", ".kt", ".swift", ".php", ".rb":
			return true
		}
	}
	return false
}

// removePicked 从已选集合里移除某个路径。
func (p *filePickerState) removePicked(path string) {
	p.mu.Lock()
	delete(p.picked, path)
	kept := p.pickOrder[:0]
	for _, item := range p.pickOrder {
		if item != path {
			kept = append(kept, item)
		}
	}
	p.pickOrder = kept
	p.notice = ""
	p.mu.Unlock()
	p.invalidatePicker()
}

// pickerCrumbs 把目录拆成可点击的面包屑；层级过多时保留尾部并截断。
type pickerCrumb struct {
	Label string
	Path  string
	Last  bool
}

func pickerCrumbs(dir string, labels FilePickerLabels) ([]pickerCrumb, bool) {
	if dir == "" {
		return []pickerCrumb{{Label: labels.Computer, Path: "", Last: true}}, false
	}
	clean := filepath.Clean(dir)
	volume := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, volume)
	sep := string(filepath.Separator)
	parts := strings.Split(strings.Trim(rest, sep), sep)
	all := make([]pickerCrumb, 0, len(parts)+1)
	if volume != "" {
		all = append(all, pickerCrumb{Label: volume + sep, Path: volume + sep})
	} else if strings.HasPrefix(clean, sep) {
		all = append(all, pickerCrumb{Label: sep, Path: sep})
	}
	built := volume + sep
	if volume == "" && !strings.HasPrefix(clean, sep) {
		built = ""
	}
	for _, part := range parts {
		if part == "" {
			continue
		}
		if built == "" {
			built = part
		} else if strings.HasSuffix(built, sep) {
			built += part
		} else {
			built += sep + part
		}
		all = append(all, pickerCrumb{Label: part, Path: built})
	}
	if len(all) == 0 {
		return []pickerCrumb{{Label: clean, Path: clean, Last: true}}, false
	}
	truncated := false
	if len(all) > 4 {
		all = all[len(all)-3:]
		truncated = true
	}
	for idx := range all {
		all[idx].Last = idx == len(all)-1
	}
	return all, truncated
}

// pickerTime 把修改时间格式化为详细信息里的完整文本；零值返回空串。
func pickerTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}

// pickerShortTime 是列表行用的短时间：同年只显示月日与时分，避免挤掉文件名。
func pickerShortTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.Local()
	if local.Year() == time.Now().Year() {
		return local.Format("01-02 15:04")
	}
	return local.Format("2006-01-02")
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
		kept := p.pickOrder[:0]
		for _, item := range p.pickOrder {
			if item != path {
				kept = append(kept, item)
			}
		}
		p.pickOrder = kept
		p.notice = ""
	} else if p.maxCount > 0 && len(p.picked) >= p.maxCount {
		p.notice = pickerFormat(p.labels.MaxReached, p.maxCount)
		p.mu.Unlock()
		p.invalidatePicker()
		return
	} else {
		p.picked[path] = true
		p.pickOrder = append(p.pickOrder, path)
		p.notice = ""
	}
	p.selected = index
	p.mu.Unlock()
	p.invalidatePicker()
}

func (p *filePickerState) confirm() {
	p.mu.Lock()
	if p.saveMode {
		name := strings.TrimSpace(p.saveName)
		// 文件名里不允许出现路径分隔符：只取最后一段，避免越出当前目录。
		name = filepath.Base(name)
		if name == "" || name == "." || name == string(filepath.Separator) {
			p.notice = p.labels.EmptyName
			p.mu.Unlock()
			p.invalidatePicker()
			return
		}
		if p.saveExt != "" && filepath.Ext(name) == "" {
			name += "." + p.saveExt
		}
		target := name
		if p.dir != "" {
			target = filepath.Join(p.dir, name)
		}
		if _, err := os.Stat(target); err == nil && p.overwritePath != target {
			p.overwritePath = target
			p.notice = p.labels.Overwrite
			p.mu.Unlock()
			p.invalidatePicker()
			return
		}
		callback := p.onSave
		p.open = false
		p.onSave = nil
		p.overwritePath = ""
		p.notice = ""
		p.lastDir = p.dir
		p.mu.Unlock()
		if callback != nil {
			callback(target)
		}
		p.invalidatePicker()
		return
	}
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
		// 按勾选顺序输出：编号徽标、底部芯片与回调顺序一致。
		for _, path := range p.pickOrder {
			if p.picked[path] {
				paths = append(paths, path)
			}
		}
		// 跨目录选择时按已选顺序补上不在当前目录里的项。
		for _, entry := range p.entries {
			if p.picked[entry.Path] && !containsPickerPath(paths, entry.Path) {
				paths = append(paths, entry.Path)
			}
		}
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
		p.pickOrder = nil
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
	if entry.Dir {
		if !p.allowDirs {
			// 未开启选目录：确认目录等同进入它，不关闭选择器。
			p.dir = entry.Path
			p.selected = -1
			p.loading = true
			p.entries = nil
			p.preview = pickerPreview{}
			p.pushHistoryLocked(entry.Path)
			patterns := append([]string(nil), p.patterns...)
			p.mu.Unlock()
			go p.loadWith(entry.Path, patterns)
			return
		}
		// AllowDirs：确认选中的就是这个目录本身，不再进入。
		p.open = false
		p.onPick = nil
		p.lastDir = filepath.Dir(entry.Path)
		p.mu.Unlock()
		if callback != nil {
			callback(entry.Path)
		}
		p.invalidatePicker()
		return
	}
	p.open = false
	p.onPick = nil
	p.lastDir = filepath.Dir(entry.Path)
	p.mu.Unlock()
	if callback != nil {
		callback(entry.Path)
	}
	p.invalidatePicker()
}

// confirmDir 直接选中当前所在目录（AllowDirs 模式的「选择当前文件夹」）。
func (p *filePickerState) confirmDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	p.mu.Lock()
	if !p.open || p.saveMode || p.multiple || !p.allowDirs {
		p.mu.Unlock()
		return
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		p.notice = p.labels.Error
		p.mu.Unlock()
		p.invalidatePicker()
		return
	}
	callback := p.onPick
	p.open = false
	p.onPick = nil
	p.lastDir = dir
	p.notice = ""
	p.mu.Unlock()
	if callback != nil {
		callback(dir)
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
	p.onSave = nil
	p.overwritePath = ""
	p.selected = -1
	p.picked = map[string]bool{}
	p.pickOrder = nil
	p.preview = pickerPreview{}
	p.mu.Unlock()
	p.invalidatePicker()
}

// pickSaveTarget 在保存模式下点某个文件行：把文件名填进底部输入框。
func (p *filePickerState) pickSaveTarget(entry pickerEntry) {
	p.mu.Lock()
	p.selected = -1
	p.saveName = entry.Name
	p.overwritePath = ""
	p.notice = ""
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
	// 换目录就作废上一批缩略图：轨道、行内小图与网格都必须是当前目录的图。
	p.thumbSeq++
	seq := p.thumbSeq
	wantThumbs := p.thumbs || (p.imageOnly && (p.rowThumbs || p.grid))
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
		entry := pickerEntry{Name: item.Name(), Path: filepath.Join(dir, item.Name()), Dir: item.IsDir(), Size: info.Size(), ModTime: info.ModTime()}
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
