package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core/store"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// hexFileLimit 是 Hex 查看单次展示的上限：再长就没有阅读价值，也避免卡住界面。
const hexFileLimit = 64 * 1024

// hexFullLimit 是「读取全部」的上限：更大的文件仍然只显示前缀，避免一次性占满内存。
const hexFullLimit = 8 * 1024 * 1024

// hexPrefsBucket 是展示偏好的存储桶。
const hexPrefsBucket = "tools.hex"

// hexMode 是 Hex 查看的输入来源。
type hexMode int

const (
	hexModeFile hexMode = iota
	hexModeText
)

// hexPrefs 是 Hex 查看的展示偏好，落盘复用。
type hexPrefs struct {
	Upper       bool `json:"upper"`
	BytesPerRow int  `json:"bytesPerRow"`
	ShowASCII   bool `json:"showAscii"`
}

// defaultHexPrefs 是默认展示偏好：小写、16 字节/行、显示 ASCII 栏。
func defaultHexPrefs() hexPrefs {
	return hexPrefs{BytesPerRow: 16, ShowASCII: true}
}

// normalizeHexPrefs 修正非法偏好值。
func normalizeHexPrefs(p hexPrefs) hexPrefs {
	if p.BytesPerRow != 8 && p.BytesPerRow != 16 {
		p.BytesPerRow = 16
	}
	return p
}

// hexState 是 Hex 查看的状态。
type hexState struct {
	mode hexMode
	text string
	path string
	err  string

	loaded bool
	prefs  hexPrefs

	// 文件来源。
	fileData     []byte
	fileSize     int64
	modTime      time.Time
	truncated    bool
	full         bool
	loading      bool
	lastGoodPath string
	gen          int

	// 文本来源。
	textData      []byte
	textSynced    string
	textTruncated bool

	// 搜索。
	query       string
	searchQuery string
	searchLen   int
	searchDirty bool
	matches     []hexMatch
	matchSet    map[int]bool
	matchIndex  int

	// 交互。
	selectedByte int
	hoverByte    int
	jumpText     string

	list ui.ListState
	drop ui.FileDropState
}

// hexStateZero 返回带默认交互值的 hexState（-1 表示未选中/未悬停/未定位匹配）。
func hexStateZero() hexState {
	return hexState{
		prefs:        defaultHexPrefs(),
		selectedByte: -1,
		hoverByte:    -1,
		matchIndex:   -1,
	}
}

// hexMatch 是一次搜索命中：起始字节偏移与覆盖长度。
type hexMatch struct {
	Offset int
	Length int
}

const (
	// hexKey* 是循环内控件的稳定键，与工具箱其它页的键段错开。
	hexKeyOffset = 3100
	hexKeyGap    = 3110
	hexKeyByte   = 3200
	hexKeyASCII  = 3300

	// 行内固定列宽：表头与字节列按同一组常量对齐。
	hexOffsetW    float32 = 82
	hexByteW      float32 = 22
	hexCharW      float32 = 12
	hexGroupGap   float32 = 8
	hexColGap     float32 = 8
	hexInspectorW float32 = 164
)

// hexCopyText 写剪贴板；测试可替换以验证复制行为。
var hexCopyText = clip.SetClipboardText

// hexView 是 Hex 查看：文件/文本两种来源 → 文件信息、搜索与偏好 → 虚拟化转储 + 字节详情。
func (f *Feature) hexView(c ui.C) {
	theme := c.Theme()
	f.loadHexPrefs()
	if f.hex.mode == hexModeText {
		f.syncHexText()
	}
	f.syncHexSearch()

	root := ui.Column(c).FillWidth().Grow(1).Gap(10).DropFiles(&f.hex.drop)
	if f.hex.drop.Over() {
		root = root.Background(kit.TintSurface(theme.Background, theme.Secondary, 0.35))
	}
	if _, paths := f.hex.drop.Dropped(); len(paths) > 0 {
		f.hex.mode = hexModeFile
		f.hex.path = paths[0]
		f.hex.full = false
		f.readHexFile()
	}

	root.Children(func() {
		f.hexToolbar(c)
		if f.hex.err != "" {
			f.hexErrorRow(c)
		}
		if f.hex.mode == hexModeText {
			f.hexTextInput(c)
		} else if f.hex.path != "" {
			f.hexFileInfo(c)
		}

		data := f.activeData()
		if len(data) > 0 {
			f.hexControls(c)
			f.hexDumpCard(c)
			f.hexStatusBar(c)
			return
		}
		f.hexEmpty(c)
	})
}

// hexToolbar 是顶部工具栏：来源分段切换 + 路径栏 + 选择文件 + 复制结果 + 提示。
func (f *Feature) hexToolbar(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()

	ui.Column(c).FillWidth().Shrink(0).Gap(8).Pad(12).Radius(12).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			mode := int(f.hex.mode)
			if ui.Choice(c, &mode, []int{int(hexModeFile), int(hexModeText)}, func(v int) string {
				if hexMode(v) == hexModeText {
					return i18n.T("tools.hex.modeText")
				}
				return i18n.T("tools.hex.modeFile")
			}).Width(120).Changed() {
				if hexMode(mode) != f.hex.mode {
					f.hex.mode = hexMode(mode)
					f.hex.err = ""
					f.hex.selectedByte = -1
					f.hex.hoverByte = -1
					f.hex.matchIndex = -1
					f.hex.searchDirty = true
					f.hex.list.ScrollTo(0, ui.ListStart)
				}
			}

			if f.hex.mode == hexModeFile {
				pathField := ui.TextField(c, &f.hex.path, i18n.T("tools.hex.path"),
					i18n.T("tools.hex.pathPlaceholder")).
					FillWidth().Grow(1).Mono().Invalid(f.hex.err != "").Icon(kit.IconActionFile)
				if f.hex.path != "" && pathField.Action(kit.IconActionClose, i18n.T("tools.hex.clearPath")).ActionClicked() {
					f.clearHexFile()
				}
				if pathField.Submitted() {
					f.hex.full = false
					f.readHexFile()
				}
				if ui.Button(c, i18n.T("tools.hex.pickFile")).Icon(kit.IconActionFolderOpen).Outline().Clicked() {
					f.pickHexFile(c)
				}
			} else {
				ui.Spacer(c)
			}

			if ui.Button(c, i18n.T("tools.copyResult")).Icon(kit.IconActionCopy).Outline().
				Disabled(len(f.activeData()) == 0).Clicked() {
				f.copyHexText(f.hexDumpText())
			}
		})

		hint := i18n.T("tools.hex.hintFile")
		if f.hex.mode == hexModeText {
			hint = i18n.T("tools.hex.hintText")
		}
		ui.Text(c, hint).FontSize(11).Muted()
	})
}

// hexErrorRow 在工具栏下方就近显示错误，并给「复制详情」。
func (f *Feature) hexErrorRow(c ui.C) {
	theme := c.Theme()
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Shrink(0).Gap(8).Items(ui.Center).Children(func() {
		ui.Icon(c, kit.IconInfo).Size(14, 14).Shrink(0).Color(theme.Danger)
		ui.Text(c, f.hex.err).FontSize(12).Color(theme.Danger).Ellipsis().Grow(1)
		if ui.Button(c, i18n.T("common.copyDetails")).Ghost().Small().Clicked() {
			f.copyHexText(f.hex.err)
		}
	})
}

// hexTextInput 是文本模式的输入区：输入变化当帧重新生成字节。
func (f *Feature) hexTextInput(c ui.C) {
	i18n := f.deps.I18n
	ui.Text(c, i18n.T("tools.hex.textLabel")).FontSize(11).Muted()
	ui.TextArea(c, &f.hex.text, i18n.T("tools.hex.textLabel"), i18n.T("tools.hex.textPlaceholder")).
		FillWidth().Height(110).Mono()
	f.syncHexText()
}

// hexFileInfo 是文件信息条：类型徽标、文件名、大小与修改时间、截断提示。
func (f *Feature) hexFileInfo(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	infoPath := f.hex.path
	if f.hex.err != "" && f.hex.lastGoodPath != "" {
		infoPath = f.hex.lastGoodPath
	}
	if infoPath == "" {
		return
	}
	accent := kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary)

	ui.Row(c).FillWidth().Shrink(0).Pad(12).Gap(12).Items(ui.Center).Radius(12).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		ui.Row(c).Shrink(0).PadX(8).PadY(4).Radius(8).Background(theme.Secondary).Children(func() {
			ui.Text(c, hexFileBadge(infoPath)).FontSize(11).Bold().Color(accent)
		})

		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, filepath.Base(infoPath)).FontSize(13).Bold().Mono().Ellipsis()
			switch {
			case f.hex.loading:
				ui.Text(c, i18n.T("tools.hex.loading")).FontSize(11).Muted()
			case !f.hex.modTime.IsZero():
				ui.Text(c, i18n.Tf("tools.hex.fileMeta",
					"size", humanBytes(f.hex.fileSize),
					"time", f.hex.modTime.Format("2006-01-02 15:04"))).FontSize(11).Muted().Ellipsis()
			}
		})

		if f.hex.truncated {
			ui.Row(c).Shrink(0).PadX(10).PadY(4).Radius(12).
				Background(theme.Card).Border(1, theme.Border).Items(ui.Center).Gap(6).Children(func() {
				ui.Row(c).Size(6, 6).Radius(3).Background(theme.Primary)
				ui.Text(c, i18n.Tf("tools.hex.truncatedTag",
					"shown", humanBytes(int64(len(f.hex.fileData))),
					"total", humanBytes(f.hex.fileSize))).FontSize(11).Muted()
			})
		}
	})
}

// hexControls 是搜索与展示偏好行：搜索框、匹配计数、大小写、每行字节数、ASCII 栏。
func (f *Feature) hexControls(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	prefs := &f.hex.prefs

	ui.Row(c).FillWidth().Shrink(0).Pad(10).Gap(10).Items(ui.Center).Radius(12).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		search := ui.TextField(c, &f.hex.query, i18n.T("tools.hex.search"),
			i18n.T("tools.hex.searchPlaceholder")).Icon(kit.IconActionSearch).Width(280).Mono()
		if f.hex.query != "" && search.Action(kit.IconActionClose, i18n.T("tools.hex.clearSearch")).ActionClicked() {
			f.hex.query = ""
		}
		if search.Submitted() {
			f.hexJumpNextMatch()
		}

		if strings.TrimSpace(f.hex.query) != "" {
			switch {
			case len(f.hex.matches) == 0:
				ui.Text(c, i18n.T("tools.hex.noMatch")).FontSize(11).Color(theme.Danger)
			default:
				label := i18n.Tf("tools.hex.matchCount", "n", strconv.Itoa(len(f.hex.matches)))
				if f.hex.matchIndex >= 0 && f.hex.matchIndex < len(f.hex.matches) {
					off := f.hex.matches[f.hex.matchIndex].Offset
					label = i18n.Tf("tools.hex.matchPos",
						"total", strconv.Itoa(len(f.hex.matches)),
						"i", strconv.Itoa(f.hex.matchIndex+1),
						"off", fmt.Sprintf("%08x", off))
				}
				ui.Text(c, label).FontSize(11).Muted().Ellipsis()
				if ui.Button(c, i18n.T("tools.hex.nextMatch")).Icon(kit.IconActionDown).Ghost().Small().Clicked() {
					f.hexJumpNextMatch()
				}
			}
		}
		ui.Spacer(c)

		beforeUpper := prefs.Upper
		if ui.Checkbox(c, &prefs.Upper, i18n.T("tools.hex.upper")).Clicked() && prefs.Upper != beforeUpper {
			f.saveHexPrefs()
		}

		perRow := prefs.BytesPerRow
		if ui.Choice(c, &perRow, []int{8, 16}, func(v int) string {
			if v == 8 {
				return i18n.T("tools.hex.perRow8")
			}
			return i18n.T("tools.hex.perRow16")
		}).Width(96).Changed() {
			if perRow != prefs.BytesPerRow {
				prefs.BytesPerRow = perRow
				f.saveHexPrefs()
				f.hexScrollToSelected()
			}
		}

		beforeASCII := prefs.ShowASCII
		if ui.Checkbox(c, &prefs.ShowASCII, i18n.T("tools.hex.showAscii")).Clicked() && prefs.ShowASCII != beforeASCII {
			f.saveHexPrefs()
		}
	})

	// 搜索框在本帧写回后立刻重算匹配，高亮不滞后。
	f.syncHexSearch()
}

// hexDumpCard 是转储卡片：左侧表头 + 虚拟化列表，右侧字节详情。
func (f *Feature) hexDumpCard(c ui.C) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Grow(1).Gap(0).Radius(12).Background(theme.Card).
		Border(1, theme.Border).Clip().Children(func() {
		ui.Column(c).Grow(1).FillHeight().Children(func() {
			f.hexTableHeader(c)
			f.hexDumpList(c)
		})
		ui.Row(c).Width(1).FillHeight().Background(theme.Border)
		ui.Column(c).Width(hexInspectorW).FillHeight().Pad(12).Gap(6).Children(func() {
			f.hexByteInspector(c)
		})
	})
}

// hexTableHeader 是转储区的列标题，列宽与行内一致。
func (f *Feature) hexTableHeader(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	per := f.hex.prefs.BytesPerRow
	hexW := float32(per)*hexByteW + hexGroupGap
	if per == 8 {
		hexW = float32(per) * hexByteW
	}
	asciiW := float32(per) * hexCharW

	ui.Column(c).FillWidth().Shrink(0).Children(func() {
		ui.Row(c).FillWidth().PadX(12).PadY(8).Gap(0).Items(ui.Center).
			Background(kit.TintSurface(theme.Card, theme.Secondary, 0.35)).Children(func() {
			ui.Text(c, i18n.T("tools.hex.col.offset")).FontSize(11).Bold().Muted().Width(hexOffsetW)
			ui.Text(c, i18n.T("tools.hex.col.hex")).FontSize(11).Bold().Muted().Width(hexW)
			if f.hex.prefs.ShowASCII {
				ui.Row(c).Width(hexColGap)
				ui.Text(c, i18n.T("tools.hex.col.ascii")).FontSize(11).Bold().Muted().Width(asciiW)
			}
		})
		ui.Row(c).FillWidth().Height(1).Background(theme.Border)
	})
}

// hexDumpList 是虚拟化转储列表：只声明可见行。
func (f *Feature) hexDumpList(c ui.C) {
	data := f.activeData()
	per := f.hex.prefs.BytesPerRow
	rows := (len(data) + per - 1) / per
	newHover := -1
	ui.List(c, &f.hex.list, rows, func(row ui.ListRow) {
		f.hexRow(row, data, per, &newHover)
	}).Grow(1).FillWidth()
	// 悬停字节供下一帧联动高亮：本帧着色用的是上一帧的 hoverByte，两侧互不依赖声明顺序。
	if f.hex.hoverByte != newHover {
		f.hex.hoverByte = newHover
		f.invalidate()
	}
}

// hexRow 声明一行转储：偏移（点击复制）、十六进制字节、ASCII 字符。
func (f *Feature) hexRow(row ui.ListRow, data []byte, per int, newHover *int) {
	theme := row.C.Theme()
	off := row.Index * per
	if off >= len(data) {
		return
	}
	end := min(off+per, len(data))
	row.Element.PadX(12).Height(24).Items(ui.Center)

	row.Element.Children(func() {
		// 偏移：点击复制 0x%08x。
		offLabel := fmt.Sprintf("%08x", off)
		offCC := row.C.KeyInt(hexKeyOffset)
		offBox := ui.Row(offCC).Width(hexOffsetW).Height(20).Items(ui.Center).Radius(4).
			HitWith(ui.ID(offCC), offLabel, gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand, SkipFocus: true}).
			Hover(ui.Look{}.Background(theme.Hover))
		if offBox.Clicked() {
			f.copyHexText("0x" + offLabel)
		}
		offBox.Children(func() {
			ui.Text(offCC, offLabel).FontSize(12).Mono().Color(theme.MutedForeground)
		})

		// 十六进制：每字节一个可点小格，16 字节/行时 8+8 分组。
		for i := 0; i < per; i++ {
			if per == 16 && i == per/2 {
				ui.Row(row.C.KeyInt(hexKeyGap)).Width(hexGroupGap)
			}
			if off+i >= end {
				ui.Row(row.C.KeyInt(hexKeyByte + i)).Width(hexByteW)
				continue
			}
			byteOff := off + i
			b := data[byteOff]
			text := fmt.Sprintf("%02x", b)
			if f.hex.prefs.Upper {
				text = fmt.Sprintf("%02X", b)
			}
			cc := row.C.KeyInt(hexKeyByte + i)
			box := ui.Row(cc).Width(hexByteW).Height(20).Radius(4).Items(ui.Center).
				HitWith(ui.ID(cc), fmt.Sprintf("0x%08x", byteOff),
					gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand, SkipFocus: true})
			if box.Clicked() {
				f.hex.selectedByte = byteOff
			}
			if box.State().Hovered {
				*newHover = byteOff
			}
			bg, fg := f.hexByteColors(theme, byteOff)
			box.Background(bg).Children(func() {
				ui.Text(cc, text).FontSize(12).Mono().Color(fg)
			})
			f.hexByteMenu(cc, box, byteOff, data[byteOff], text)
		}

		// ASCII 栏：与十六进制字节一一联动。
		if f.hex.prefs.ShowASCII {
			ui.Row(row.C.KeyInt(hexKeyASCII - 1)).Width(hexColGap)
			for i := 0; i < per; i++ {
				if off+i >= end {
					ui.Row(row.C.KeyInt(hexKeyASCII + i)).Width(hexCharW)
					continue
				}
				byteOff := off + i
				b := data[byteOff]
				glyph := "."
				if b >= 32 && b < 127 {
					glyph = string(b)
				}
				cc := row.C.KeyInt(hexKeyASCII + i)
				box := ui.Row(cc).Width(hexCharW).Height(20).Radius(4).Items(ui.Center).
					HitWith(ui.ID(cc), fmt.Sprintf("char 0x%08x", byteOff),
						gfx.HitOptions{Role: gfx.RoleButton, Cursor: gfx.PointerCursorHand, SkipFocus: true})
				if box.Clicked() {
					f.hex.selectedByte = byteOff
				}
				if box.State().Hovered {
					*newHover = byteOff
				}
				bg, fg := f.hexByteColors(theme, byteOff)
				box.Background(bg).Children(func() {
					ui.Text(cc, glyph).FontSize(12).Mono().Color(fg)
				})
				f.hexByteMenu(cc, box, byteOff, data[byteOff], fmt.Sprintf("%02x", data[byteOff]))
			}
		}
	})
}

// hexByteMenu 是字节格的右键菜单：复制偏移 / 十六进制 / 字符。
func (f *Feature) hexByteMenu(c ui.C, target ui.Box, byteOff int, b byte, hexText string) {
	i18n := f.deps.I18n
	ui.ContextMenu(c, target, func(menu *ui.MenuItems) {
		if menu.Item(i18n.T("tools.hex.copyOffset")).Icon(kit.IconActionCopy).Clicked() {
			f.copyHexText(fmt.Sprintf("0x%08x", byteOff))
		}
		if menu.Item(i18n.T("tools.hex.copyHex")).Icon(kit.IconActionCopy).Clicked() {
			f.copyHexText(hexText)
		}
		glyph := ""
		if b >= 32 && b < 127 {
			glyph = string(b)
		}
		if menu.Item(i18n.T("tools.hex.copyChar")).Icon(kit.IconActionCopy).
			Disabled(glyph == "").Clicked() && glyph != "" {
			f.copyHexText(glyph)
		}
	})
}

// hexByteColors 按选中 > 悬停 > 搜索命中的优先级给出字节底色与字色。
func (f *Feature) hexByteColors(theme *gfx.Theme, byteOff int) (bg, fg gfx.Color) {
	fg = theme.Foreground
	if f.hex.matchSet[byteOff] {
		bg = kit.TintSurface(theme.Card, theme.WarningColor(), 0.35)
	}
	if f.hex.hoverByte == byteOff && f.hex.selectedByte != byteOff {
		bg = theme.Hover
	}
	if f.hex.selectedByte == byteOff {
		bg = theme.Primary
		fg = theme.PrimaryForeground
	}
	return bg, fg
}

// hexByteInspector 是右侧字节详情栏：显示选中（或悬停预览）字节的信息。
func (f *Feature) hexByteInspector(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	data := f.activeData()

	ui.Text(c, i18n.T("tools.hex.col.inspector")).FontSize(11).Bold().Muted()

	off := f.hex.selectedByte
	label := i18n.T("tools.hex.selected")
	if off < 0 || off >= len(data) {
		off = f.hex.hoverByte
		label = i18n.T("tools.hex.hover")
	}
	if off < 0 || off >= len(data) {
		ui.Paragraph(c, i18n.T("tools.hex.inspectorHint"), 3).FontSize(11).Muted()
		return
	}

	b := data[off]
	hexText := fmt.Sprintf("0x%02x", b)
	if f.hex.prefs.Upper {
		hexText = fmt.Sprintf("0x%02X", b)
	}
	glyph := "·"
	if b >= 32 && b < 127 {
		glyph = string(b)
	}
	accent := kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, hexText).FontSize(15).Bold().Mono()
		ui.Spacer(c)
		ui.Row(c).Size(30, 30).Radius(6).Background(theme.Secondary).Center().Children(func() {
			ui.Text(c, glyph).FontSize(15).Bold().Mono().Color(accent)
		})
	})

	ui.Text(c, label).FontSize(10).Muted()
	ui.Text(c, i18n.Tf("tools.hex.decimalValue", "v", strconv.Itoa(int(b)))).FontSize(11).Muted()

	ui.Text(c, i18n.T("tools.hex.offset")).FontSize(10).Muted()
	ui.Text(c, fmt.Sprintf("0x%08x", off)).FontSize(12).Mono()

	per := f.hex.prefs.BytesPerRow
	line := off / per
	lineStart := line * per
	lineEnd := min(lineStart+per-1, len(data)-1)
	ui.Text(c, i18n.T("tools.hex.lineRange")).FontSize(10).Muted()
	ui.Text(c, fmt.Sprintf("%08x – %08x", lineStart, lineEnd)).FontSize(11).Mono().Muted()
}

// hexStatusBar 是底部状态栏：字节数、截断与「读取全部」、偏移跳转。
func (f *Feature) hexStatusBar(c ui.C) {
	i18n := f.deps.I18n
	data := f.activeData()
	total := f.hex.fileSize
	if f.hex.mode == hexModeText || total < int64(len(data)) {
		total = int64(len(data))
	}
	status := i18n.Tf("tools.hex.statusSize",
		"total", humanBytes(total),
		"shown", humanBytes(int64(len(data))))
	if f.hexTruncated() {
		status += " · " + i18n.T("tools.hex.statusTruncated")
		if f.hex.mode == hexModeFile && f.hex.full {
			status += " · " + i18n.Tf("tools.hex.readAllLimit", "n", humanBytes(hexFullLimit))
		}
	}

	ui.Row(c).FillWidth().Shrink(0).Gap(10).Items(ui.Center).Children(func() {
		ui.Text(c, status).FontSize(11).Muted().Grow(1).Ellipsis()
		if f.hex.mode == hexModeFile && f.hex.truncated && !f.hex.full {
			if ui.Button(c, i18n.T("tools.hex.readAll")).Outline().Small().Clicked() {
				f.hex.full = true
				f.readHexFile()
			}
		}
		ui.Text(c, i18n.T("tools.hex.jumpTo")).FontSize(11).Muted()
		jump := ui.TextField(c, &f.hex.jumpText, i18n.T("tools.hex.jumpTo"),
			i18n.T("tools.hex.jumpPlaceholder")).Mono().Width(132)
		if jump.Submitted() {
			f.jumpHexOffset()
		}
		if ui.Button(c, i18n.T("tools.hex.jump")).Small().Clicked() {
			f.jumpHexOffset()
		}
	})
}

// hexEmpty 是空态/加载态占位。
func (f *Feature) hexEmpty(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	title, desc := i18n.T("tools.hex.emptyTitle"), i18n.T("tools.hex.emptyDesc")
	switch {
	case f.hex.mode == hexModeFile && f.hex.loading:
		title, desc = i18n.T("tools.hex.loading"), ""
	case f.hex.mode == hexModeFile && f.hex.path != "" && f.hex.err == "":
		title, desc = i18n.T("tools.hex.emptyFile"), ""
	}

	ui.Column(c).FillWidth().Grow(1).Center().Gap(8).Pad(24).Radius(12).
		Border(1, theme.Border).Dashed().Children(func() {
		ui.Icon(c, kit.IconToolHex).Size(24, 24).Color(theme.MutedForeground)
		ui.Text(c, title).FontSize(13).Bold()
		if desc != "" {
			ui.Paragraph(c, desc, 2).FontSize(11).Muted()
		}
	})
}

// activeData 返回当前来源的字节数据。
func (f *Feature) activeData() []byte {
	if f.hex.mode == hexModeText {
		return f.hex.textData
	}
	return f.hex.fileData
}

// hexTruncated 报告当前来源是否被截断。
func (f *Feature) hexTruncated() bool {
	if f.hex.mode == hexModeText {
		return f.hex.textTruncated
	}
	return f.hex.truncated
}

// syncHexText 在文本变化时重新解码字节；hex 字节串按字节解析，其余按 UTF-8 文本。
func (f *Feature) syncHexText() {
	if f.hex.textSynced == f.hex.text {
		return
	}
	f.hex.textSynced = f.hex.text
	data, _ := hexDecodeText(f.hex.text)
	truncated := false
	if len(data) > hexFileLimit {
		data = data[:hexFileLimit]
		truncated = true
	}
	f.hex.textData = data
	f.hex.textTruncated = truncated
	f.hex.searchDirty = true
	if f.hex.selectedByte >= len(data) {
		f.hex.selectedByte = -1
	}
	f.hex.hoverByte = -1
	f.hex.matchIndex = -1
}

// hexDecodeText 把文本输入解码成字节：像十六进制字节串时按字节解析，否则按原文。
func hexDecodeText(text string) ([]byte, bool) {
	data, marker, ok := hexParseBytes(text)
	if ok && (marker || hasHexLetter(text)) {
		return data, true
	}
	return []byte(text), false
}

// hasHexLetter 报告文本里是否有 a–f / A–F。
func hasHexLetter(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			return true
		}
	}
	return false
}

// hexParseBytes 解析十六进制字节串（支持空格、逗号、分号、冒号、连字符、下划线与 0x 前缀）。
func hexParseBytes(s string) (data []byte, marker bool, ok bool) {
	var digits []byte
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' || c == ';' || c == ':' || c == '-' || c == '_':
			marker = true
			i++
		case c == '0' && i+1 < len(s) && (s[i+1] == 'x' || s[i+1] == 'X'):
			marker = true
			i += 2
		case isHexDigit(c):
			digits = append(digits, c)
			i++
		default:
			return nil, false, false
		}
	}
	if len(digits) == 0 || len(digits)%2 != 0 {
		return nil, false, false
	}
	out := make([]byte, len(digits)/2)
	for i := range out {
		out[i] = hexVal(digits[2*i])<<4 | hexVal(digits[2*i+1])
	}
	return out, marker, true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func hexVal(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// syncHexSearch 在数据或关键字变化时重算匹配集合。
func (f *Feature) syncHexSearch() {
	data := f.activeData()
	if !f.hex.searchDirty && f.hex.searchQuery == f.hex.query && f.hex.searchLen == len(data) {
		return
	}
	f.hex.searchDirty = false
	f.hex.searchQuery = f.hex.query
	f.hex.searchLen = len(data)
	if strings.TrimSpace(f.hex.query) == "" {
		f.hex.matches = nil
		f.hex.matchSet = nil
		f.hex.matchIndex = -1
		return
	}
	f.hex.matches = hexFindMatches(data, f.hex.query)
	f.hex.matchIndex = -1
	set := make(map[int]bool)
	for _, m := range f.hex.matches {
		for i := 0; i < m.Length; i++ {
			set[m.Offset+i] = true
		}
	}
	f.hex.matchSet = set
}

// hexFindMatches 同时按十六进制字节串与 ASCII（大小写不敏感）搜索。
func hexFindMatches(data []byte, query string) []hexMatch {
	q := strings.TrimSpace(query)
	if q == "" || len(data) == 0 {
		return nil
	}
	const (
		maxMatches  = 2000
		searchLimit = 1 << 20
	)
	scan := data
	if len(scan) > searchLimit {
		scan = scan[:searchLimit]
	}

	var out []hexMatch
	seen := make(map[int]bool)
	add := func(off, length int) {
		if len(out) >= maxMatches || off < 0 || length <= 0 || off+length > len(data) || seen[off] {
			return
		}
		seen[off] = true
		out = append(out, hexMatch{Offset: off, Length: length})
	}

	if needle, _, ok := hexParseBytes(q); ok && len(needle) > 0 {
		start := 0
		for len(out) < maxMatches && start < len(scan) {
			idx := bytes.Index(scan[start:], needle)
			if idx < 0 {
				break
			}
			add(start+idx, len(needle))
			start += idx + 1
		}
	}

	needle := []byte(q)
	start := 0
	for len(out) < maxMatches && start+len(needle) <= len(scan) {
		idx := indexFold(scan, needle, start)
		if idx < 0 {
			break
		}
		add(idx, len(needle))
		start = idx + 1
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Offset < out[j].Offset })
	return out
}

// indexFold 在 data[from:] 里找大小写不敏感的 needle。
func indexFold(data, needle []byte, from int) int {
	n := len(needle)
	if n == 0 {
		return -1
	}
	for i := from; i+n <= len(data); i++ {
		matched := true
		for j := 0; j < n; j++ {
			a, b := data[i+j], needle[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

// hexJumpNextMatch 跳到下一处搜索命中。
func (f *Feature) hexJumpNextMatch() {
	if len(f.hex.matches) == 0 {
		return
	}
	f.hex.matchIndex = (f.hex.matchIndex + 1) % len(f.hex.matches)
	off := f.hex.matches[f.hex.matchIndex].Offset
	f.hex.selectedByte = off
	per := f.hex.prefs.BytesPerRow
	f.hex.list.ScrollTo(off/per, ui.ListStart)
	f.invalidate()
}

// jumpHexOffset 按状态栏输入跳到指定偏移。
func (f *Feature) jumpHexOffset() {
	i18n := f.deps.I18n
	data := f.activeData()
	off, err := parseHexOffset(f.hex.jumpText)
	if err != nil {
		f.hex.err = i18n.T("tools.hex.jumpInvalid")
		f.invalidate()
		return
	}
	if len(data) == 0 || off < 0 || off >= len(data) {
		f.hex.err = i18n.T("tools.hex.jumpOutOfRange")
		f.invalidate()
		return
	}
	f.hex.err = ""
	f.hex.selectedByte = off
	per := f.hex.prefs.BytesPerRow
	f.hex.list.ScrollTo(off/per, ui.ListStart)
	f.invalidate()
}

// parseHexOffset 解析偏移：0x 前缀按十六进制，否则按十进制。
func parseHexOffset(text string) (int, error) {
	s := strings.TrimSpace(strings.ReplaceAll(text, "_", ""))
	if s == "" {
		return 0, fmt.Errorf("empty offset")
	}
	base := 10
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		base = 16
		s = s[2:]
	}
	v, err := strconv.ParseInt(s, base, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("invalid offset %q", text)
	}
	return int(v), nil
}

// hexScrollToSelected 在每行字节数变化后滚到当前选中字节所在行。
func (f *Feature) hexScrollToSelected() {
	if f.hex.selectedByte < 0 {
		return
	}
	per := f.hex.prefs.BytesPerRow
	f.hex.list.ScrollTo(f.hex.selectedByte/per, ui.ListStart)
}

// hexDumpText 按当前展示偏好生成复制用的转储文本。
func (f *Feature) hexDumpText() string {
	return hexDumpWith(f.activeData(), hexDumpOptions{
		BytesPerRow: f.hex.prefs.BytesPerRow,
		Upper:       f.hex.prefs.Upper,
		ShowASCII:   f.hex.prefs.ShowASCII,
	})
}

// loadHexPrefs 首次进入时从库里读展示偏好。
func (f *Feature) loadHexPrefs() {
	if f.hex.loaded {
		return
	}
	f.hex.loaded = true
	if f.hex.prefs.BytesPerRow == 0 {
		f.hex.prefs = defaultHexPrefs()
	}
	if f.deps.DB == nil {
		return
	}
	var prefs hexPrefs
	_ = f.deps.DB.View(func(tx *store.Tx) error {
		raw := tx.Bucket(hexPrefsBucket).Get("prefs")
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &prefs)
		}
		return nil
	})
	if prefs.BytesPerRow != 0 {
		f.hex.prefs = normalizeHexPrefs(prefs)
	}
}

// saveHexPrefs 把展示偏好写回库里。
func (f *Feature) saveHexPrefs() {
	if f.deps.DB == nil {
		return
	}
	raw, err := json.Marshal(f.hex.prefs)
	if err != nil {
		return
	}
	_ = f.deps.DB.Update(func(tx *store.Tx) error {
		bucket, err := tx.CreateBucket(hexPrefsBucket)
		if err != nil {
			return err
		}
		return bucket.Put("prefs", raw)
	})
}

// hexFileBadge 返回文件类型徽标（扩展名大写，最长 4 字符）。
func hexFileBadge(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return "FILE"
	}
	name := strings.ToUpper(strings.TrimPrefix(ext, "."))
	if len(name) > 4 {
		name = name[:4]
	}
	return name
}

// pickHexFile 打开自绘文件选择器，选中后读取文件。
func (f *Feature) pickHexFile(c ui.C) {
	_ = c
	kit.OpenFilePicker(kit.FilePickerOptions{
		Title: f.deps.I18n.T("tools.hex.pickFile"),
		OnPick: func(path string) {
			f.hex.mode = hexModeFile
			f.hex.path = path
			f.hex.full = false
			f.readHexFile()
		},
	})
}

// clearHexFile 清空当前文件与转储内容。
func (f *Feature) clearHexFile() {
	f.hex.path = ""
	f.hex.lastGoodPath = ""
	f.hex.fileData = nil
	f.hex.fileSize = 0
	f.hex.modTime = time.Time{}
	f.hex.truncated = false
	f.hex.full = false
	f.hex.loading = false
	f.hex.err = ""
	f.hex.selectedByte = -1
	f.hex.hoverByte = -1
	f.hex.searchDirty = true
	f.hex.gen++
	f.hex.list.ScrollTo(0, ui.ListStart)
}

// readHexFile 在后台读取文件，避免网络盘或大文件卡住窗口线程。
func (f *Feature) readHexFile() {
	path := f.hex.path
	if path == "" {
		return
	}
	f.hex.gen++
	gen := f.hex.gen
	f.hex.loading = true
	f.hex.err = ""
	f.invalidate()

	limit := int64(hexFileLimit)
	if f.hex.full {
		limit = hexFullLimit
	}
	go func() {
		fail := func(err error) {
			f.post(func() {
				if f.hex.gen != gen {
					return
				}
				f.hex.loading = false
				f.hex.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.hex.readFailed"), err)
				f.invalidate()
			})
		}
		info, err := os.Stat(path)
		if err != nil {
			fail(err)
			return
		}
		file, err := os.Open(path)
		if err != nil {
			fail(err)
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err != nil {
			fail(err)
			return
		}
		f.post(func() {
			if f.hex.gen != gen {
				return
			}
			truncated := int64(len(data)) > limit
			if truncated {
				data = data[:limit]
			}
			f.hex.fileData = data
			f.hex.fileSize = info.Size()
			f.hex.modTime = info.ModTime()
			f.hex.lastGoodPath = path
			f.hex.truncated = truncated || info.Size() > int64(len(data))
			f.hex.loading = false
			f.hex.err = ""
			f.hex.selectedByte = -1
			f.hex.hoverByte = -1
			f.hex.matchIndex = -1
			f.hex.searchDirty = true
			f.hex.list.ScrollTo(0, ui.ListStart)
			f.invalidate()
		})
	}()
}

// copyHexText 写剪贴板并弹 Toast；失败时提示警告。
func (f *Feature) copyHexText(text string) {
	if text == "" {
		return
	}
	i18n := f.deps.I18n
	if err := hexCopyText(text); err != nil {
		f.toaster.Show(fmt.Sprintf("%s: %v", i18n.T("tools.copyFailed"), err), "", ui.ToastWarning)
		return
	}
	f.toaster.Show(i18n.T("tools.copied"), "", ui.ToastSuccess)
	f.invalidate()
}

// hexDumpOptions 是转储文本的展示选项。
type hexDumpOptions struct {
	BytesPerRow int
	Upper       bool
	ShowASCII   bool
}

// hexDump 生成默认格式的十六进制视图：8 位偏移、16 字节、小写、ASCII。
func hexDump(data []byte) string {
	return hexDumpWith(data, hexDumpOptions{BytesPerRow: 16, ShowASCII: true})
}

// hexDumpWith 按选项生成转储文本：8 位偏移、8+8 分组、可选大小写与 ASCII 栏。
func hexDumpWith(data []byte, opt hexDumpOptions) string {
	if len(data) == 0 {
		return ""
	}
	per := opt.BytesPerRow
	if per != 8 && per != 16 {
		per = 16
	}
	var b strings.Builder
	b.Grow(len(data) * 4)
	for off := 0; off < len(data); off += per {
		end := min(off+per, len(data))
		fmt.Fprintf(&b, "%08x  ", off)
		for i := off; i < off+per; i++ {
			if i < end {
				if opt.Upper {
					fmt.Fprintf(&b, "%02X ", data[i])
				} else {
					fmt.Fprintf(&b, "%02x ", data[i])
				}
			} else {
				b.WriteString("   ")
			}
			if per == 16 && i == off+per/2-1 {
				b.WriteByte(' ')
			}
		}
		if opt.ShowASCII {
			b.WriteString(" |")
			for _, ch := range data[off:end] {
				if ch >= 32 && ch < 127 {
					b.WriteByte(ch)
					continue
				}
				b.WriteByte('.')
			}
			b.WriteString("|")
		}
		b.WriteString("\n")
	}
	return b.String()
}
