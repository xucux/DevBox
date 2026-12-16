package lanchat

import (
	"encoding/json"
	"strconv"
	"sync"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/assets"
)

// 表情面板的一级分类。
const (
	emojiTabRecent  = "recent"
	emojiTabChar    = "char"
	emojiTabEmoji   = "emoji"
	emojiTabSticker = "sticker"
)

// 面板尺寸（像素）。
const (
	emojiPanelWidth  = 380
	emojiPanelHeight = 260
	emojiCellSize    = 36
	stickerCellSize  = 84
)

// emoteGroup 是「颜文字」的一个分区：Key 对应 i18n 的 lanchat.emoji.emote.*。
type emoteGroup struct {
	Key   string   `json:"key"`
	Items []string `json:"items"`
}

// charEmoteManifest 是 assets/emoji/kaomoji.json 的根结构；H5 也从同一份文件取。
type charEmoteManifest struct {
	Version int          `json:"version"`
	Groups  []emoteGroup `json:"groups"`
}

var (
	emoteOnce   sync.Once
	emoteGroups []emoteGroup
)

// loadEmotes 只读一次内嵌颜文字库；文件缺失或解析失败时保持空表，面板只是没有条目。
//
// 数据放在 assets/emoji/ 下，是为了让 H5 能从 /emoji/kaomoji.json 直接取到同一份，
// 桌面端与手机端不必各维护一套条目。
func loadEmotes() {
	emoteOnce.Do(func() {
		raw, err := assets.Emoji.ReadFile("emoji/kaomoji.json")
		if err != nil {
			return
		}
		var doc charEmoteManifest
		if json.Unmarshal(raw, &doc) != nil {
			return
		}
		for _, group := range doc.Groups {
			if group.Key == "" || len(group.Items) == 0 {
				continue
			}
			emoteGroups = append(emoteGroups, group)
		}
	})
}

// emoteCategories 返回颜文字分区顺序（二级分类条用）。
func emoteCategories() []string {
	loadEmotes()
	out := make([]string, 0, len(emoteGroups))
	for _, group := range emoteGroups {
		out = append(out, group.Key)
	}
	return out
}

// emotesOf 返回某个分区的条目；未知分区回落到第一个分区，与 emoji/表情包同一套路。
func emotesOf(key string) []string {
	loadEmotes()
	for _, group := range emoteGroups {
		if group.Key == key {
			return group.Items
		}
	}
	if len(emoteGroups) == 0 {
		return nil
	}
	return emoteGroups[0].Items
}

// emojiTabs 返回一级分类 ID（文案走 i18n 的 lanchat.emoji.tab.*）。
func emojiTabs() []string {
	return []string{emojiTabRecent, emojiTabChar, emojiTabEmoji, emojiTabSticker}
}

// emojiPanel 在输入区的表情按钮旁声明表情面板。
//
// 面板必须与锚点按钮在同一次绘制里声明；Popover 自己处理「点锚点只关闭」，
// 所以按钮只需切换 f.emojiOpen。
func (f *Feature) emojiPanel(c ui.C, anchor ui.Box) {
	ui.Popover(c, anchor, &f.emojiOpen, ui.PopoverSpec{Width: emojiPanelWidth, Align: ui.Start}, func() {
		f.emojiPanelBody(c)
	})
}

// emojiPanelBody 是面板内容：分类 + 滚动区。单独拆出来是为了能在视觉测试里脱离弹层单独渲染。
func (f *Feature) emojiPanelBody(c ui.C) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		f.emojiTabRow(c)
		f.emojiSubTabRow(c)
		ui.Scroll(c).Height(emojiPanelHeight).Scrollbars().Children(func() {
			f.emojiBody(c)
		})
	})
}

// emojiTabRow 是面板顶部的一级分类。
//
// 分类条目用「Row + Hit + Hover + Background + Clicked」自绘，而不是 Button：
// 弹层里的 Button 文字会被布局检查报 spill，自绘条目与侧栏导航同一套写法。
func (f *Feature) emojiTabRow(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Row(c).Gap(4).Items(ui.Center).Children(func() {
		for _, tab := range emojiTabs() {
			label := i18n.T("lanchat.emoji.tab." + tab)
			selected := f.emojiTab == tab
			cc := c.Key("lanchat.emojiTab." + tab)
			chip := ui.Row(cc).PadX(10).PadY(5).Radius(6).Items(ui.Center).
				Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(theme.Hover))
			if selected {
				chip = chip.Background(theme.Secondary)
			}
			if chip.Clicked() {
				f.emojiTab = tab
				f.invalidate()
			}
			chip.Children(func() {
				ui.Text(c, label).FontSize(12)
			})
		}
	})
}

// emojiSubTabRow 是二级分类：颜文字按语义分区，emoji 按类别，表情包按分包。
func (f *Feature) emojiSubTabRow(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	var subs []string
	switch f.emojiTab {
	case emojiTabChar:
		subs = emoteCategories()
	case emojiTabEmoji:
		subs = emojiCategories()
	case emojiTabSticker:
		subs = stickerPackIDs()
	default:
		return
	}
	if len(subs) == 0 {
		return
	}
	current := f.emojiSub
	if !containsString(subs, current) {
		current = subs[0]
	}
	ui.Grid(c, 64).Gap(4).Items(ui.Center).Children(func() {
		for _, sub := range subs {
			label := i18n.T("lanchat.emoji.cat." + sub)
			switch f.emojiTab {
			case emojiTabChar:
				label = i18n.T("lanchat.emoji.emote." + sub)
			case emojiTabSticker:
				label = i18n.Tf("lanchat.emoji.pack", "id", sub)
			}
			selected := current == sub
			cc := c.Key("lanchat.emojiSub." + f.emojiTab + "." + sub)
			chip := ui.Row(cc).PadX(8).PadY(3).Radius(6).Items(ui.Center).
				Hit(ui.ID(cc), label).Hover(ui.Look{}.Background(theme.Hover))
			if selected {
				chip = chip.Background(theme.Secondary)
			}
			if chip.Clicked() {
				f.emojiSub = sub
				f.invalidate()
			}
			chip.Children(func() {
				ui.Text(c, label).FontSize(11)
			})
		}
	})
}

// emojiBody 是面板内容区。
func (f *Feature) emojiBody(c ui.C) {
	switch f.emojiTab {
	case emojiTabChar:
		key := f.emojiSub
		if !containsString(emoteCategories(), key) {
			key = firstString(emoteCategories())
		}
		f.charGrid(c, key, emotesOf(key))
	case emojiTabEmoji:
		category := f.emojiSub
		if !containsString(emojiCategories(), category) {
			category = firstString(emojiCategories())
		}
		var list []emojiInfo
		for _, info := range emojiCatalog() {
			if info.Category == category {
				list = append(list, info)
			}
		}
		f.emojiGrid(c, list)
	case emojiTabSticker:
		pack := f.emojiSub
		if !containsString(stickerPackIDs(), pack) {
			pack = firstString(stickerPackIDs())
		}
		f.stickerGrid(c, stickersOfPack(pack))
	default:
		f.recentBody(c)
	}
}

// recentBody 是「最近使用」：先 emoji 后表情包，空态给一句提示。
func (f *Feature) recentBody(c ui.C) {
	var emojis []emojiInfo
	for _, name := range f.cfg.RecentEmoji {
		if info, ok := lookupEmoji(name); ok {
			emojis = append(emojis, info)
		}
	}
	var stickers []stickerInfo
	for _, id := range f.cfg.RecentSticker {
		if info, ok := lookupSticker(id); ok {
			stickers = append(stickers, info)
		}
	}
	if len(emojis) == 0 && len(stickers) == 0 {
		ui.Text(c, f.deps.I18n.T("lanchat.emoji.empty")).FontSize(11).Muted().Pad(8)
		return
	}
	if len(emojis) > 0 {
		f.emojiGrid(c, emojis)
	}
	if len(stickers) > 0 {
		f.stickerGrid(c, stickers)
	}
}

// charGrid 展示一个分区里的颜文字：点一下把文本追加到输入框。
//
// 条目 Key 带上分区名：换分区后同一个下标对应的是另一条内容，Key 不带分区会让
// 焦点与点击落在上一分区的条目上。
func (f *Feature) charGrid(c ui.C, key string, list []string) {
	if len(list) == 0 {
		return
	}
	theme := c.Theme()
	// 颜文字长短差很多（从 `:)` 到 `(￣ε(#￣)☆╰╮o(￣▽￣///)`）：用自动换行的 Flow，
	// 格子按内容宽度排，不用固定宽度网格，长条目也不会被裁掉。
	ui.Flow(c).FillWidth().Gap(4).LineGap(4).Items(ui.Center).Children(func() {
		for i, text := range list {
			cc := c.Key("lanchat.char." + key + "." + strconv.Itoa(i))
			chip := ui.Row(cc).PadX(8).PadY(4).Radius(6).Items(ui.Center).
				Hit(ui.ID(cc), text).Hover(ui.Look{}.Background(theme.Hover))
			if chip.Clicked() {
				f.insertText(text)
			}
			chip.Children(func() {
				ui.Text(c, text).FontSize(13)
			})
		}
	})
}

// emojiGrid 展示 emoji 网格：点一下把标记追加到输入框。
func (f *Feature) emojiGrid(c ui.C, list []emojiInfo) {
	if len(list) == 0 {
		return
	}
	theme := c.Theme()
	ui.Grid(c, emojiCellSize).Gap(2).Children(func() {
		for _, info := range list {
			bitmap := f.emojiBitmap(info.Name, emojiPanelSize)
			if bitmap == nil {
				continue
			}
			cc := c.Key("lanchat.emoji." + info.Name)
			box := ui.Column(cc).Size(emojiCellSize, emojiCellSize).Radius(6).Items(ui.Center).Justify(ui.Center).
				Hit(ui.ID(cc), info.Name).Hover(ui.Look{}.Background(theme.Hover))
			if box.Clicked() {
				f.pickEmoji(info.Name)
			}
			box.Children(func() {
				ui.Image(cc, *bitmap).Size(emojiPanelSize, emojiPanelSize)
			})
		}
	})
}

// stickerGrid 展示表情包网格：点一下直接发送。
func (f *Feature) stickerGrid(c ui.C, list []stickerInfo) {
	if len(list) == 0 {
		return
	}
	theme := c.Theme()
	ui.Grid(c, stickerCellSize).Gap(4).Children(func() {
		for _, info := range list {
			bitmap := f.stickerBitmap(info.ID, stickerPanelSize)
			if bitmap == nil {
				continue
			}
			width, height := fitSize(bitmap.Width, bitmap.Height, stickerPanelSize, stickerPanelSize)
			cc := c.Key("lanchat.sticker." + info.ID)
			box := ui.Column(cc).Size(stickerCellSize, stickerCellSize).Radius(6).Items(ui.Center).Justify(ui.Center).
				Hit(ui.ID(cc), info.ID).Hover(ui.Look{}.Background(theme.Hover))
			if box.Clicked() {
				f.sendSticker(info.ID)
			}
			box.Children(func() {
				ui.Image(cc, *bitmap).Size(width, height)
			})
		}
	})
}

// insertText 把纯文本追加到输入框末尾。
func (f *Feature) insertText(text string) {
	if text == "" {
		return
	}
	f.setInputText(f.inputText() + text)
	f.invalidate()
}

// pickEmoji 把 emoji 标记追加到输入框，并记入「最近使用」。
func (f *Feature) pickEmoji(name string) {
	f.insertText(emojiToken(name))
	f.cfg.RecentEmoji = pushRecent(f.cfg.RecentEmoji, name, recentEmojiLimit)
	f.saveRecent()
	f.invalidate()
}

// sendSticker 直接把表情包标记作为一条消息发出去，并记入「最近使用」。
func (f *Feature) sendSticker(id string) {
	f.cfg.RecentSticker = pushRecent(f.cfg.RecentSticker, id, recentStickerLimit)
	f.saveRecent()
	f.emojiOpen = false
	f.setInputText(stickerToken(id))
	f.sendChat()
}

// saveRecent 只落配置（最近使用），失败时弹 toast，不打断发送。
func (f *Feature) saveRecent() {
	if err := SaveConfig(f.deps.Paths.Root, f.cfg); err != nil {
		f.toastError(err.Error())
	}
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func firstString(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}
