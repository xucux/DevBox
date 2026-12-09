package shell

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// settingsTab 是设置弹窗左侧的分类。取值顺序即展示顺序。
type settingsTab int

const (
	tabAppearance settingsTab = iota // 外观：配色 + 明暗
	tabGeneral                       // 通用：开机自启等
	tabClipboard                     // 剪贴板：记录开关、保留条数、忽略应用、敏感过滤
	tabLanguage                      // 语言
	tabAbout                         // 关于
)

// settingsTabs 是左侧分类列表：标题键 + 图标位置（暂只用文字，保持一致的行高）。
var settingsTabs = []struct {
	Tab      settingsTab
	TitleKey string
}{
	{tabAppearance, "settings.tab.appearance"},
	{tabGeneral, "settings.tab.general"},
	{tabClipboard, "settings.tab.clipboard"},
	{tabLanguage, "settings.tab.language"},
	{tabAbout, "settings.tab.about"},
}

// 组件 Key 号段：导航 0..n、侧栏临时控件 1000、设置入口 2000、弹窗内 3000 起。
// 各段留足空量，新增导航项不会和弹窗里的控件抢名字。
const (
	keySettingsEntry = 2000
	keySettingsTab   = 3000
	keyPaletteRow    = 3100
	keyLangRow       = 3200
	keyClipPaused    = 3300
	keyClipMinus     = 3301
	keyClipPlus      = 3302
	keyClipIgnore    = 3310
	keyClipSecrets   = 3320
	keyAutoStart     = 3400
)

// clipEntriesStep 是保留条数每次增减的步长；范围限制在 200–20000。
const (
	clipEntriesStep = 100
	clipEntriesMin  = 200
	clipEntriesMax  = 20000
)

// settings 声明设置弹窗。关闭方式交给 ui.Modal：Esc、点遮罩、右上角关闭、「完成」都把它置 false。
func (s *Shell) settings(c ui.C) {
	if !s.settingsOpen {
		return
	}
	i18n := s.deps.I18n

	ui.Modal(c, &s.settingsOpen, i18n.T("settings.title"), ui.ModalSpec{Width: 720, Height: 462},
		func() { s.settingsBody(c) },
		func() {
			if ui.Button(c, i18n.T("settings.done")).Clicked() {
				s.CloseSettings()
			}
		},
	)
}

// settingsBody 是弹窗的左右布局：左分类、右参数。
//
// 左侧宽度写死 168：窗口最小 900 宽时弹窗 760，左右仍有遮罩余量；
// 分类文案只有 2~3 个字，不需要随窗口伸缩。
func (s *Shell) settingsBody(c ui.C) {
	theme := c.Theme()

	ui.Row(c).Fill().Gap(0).Children(func() {
		ui.Column(c).Width(168).FillHeight().Pad(8).Gap(2).Children(func() {
			s.settingsNav(c, theme)
		})
		ui.Divider(c)
		// 内容可能比弹窗高（将来的分类会有更多项），右侧自己滚动。
		ui.Scroll(c).Grow(1).FillHeight().Children(func() {
			ui.Column(c).Grow(1).Pad(20).Gap(12).Children(func() {
				switch s.settingsTab {
				case tabGeneral:
					s.generalPane(c)
				case tabClipboard:
					s.clipboardPane(c)
				case tabLanguage:
					s.languagePane(c)
				case tabAbout:
					s.aboutPane(c)
				default:
					s.appearancePane(c)
				}
			})
		})
	})
}

// settingsNav 声明左侧分类。与侧栏导航同一套做法（Row + Hit，见 AGENTS 铁律 10）：
// Button 的文字居中，分类项要左对齐 + 选中高亮。
func (s *Shell) settingsNav(c ui.C, theme *gfx.Theme) {
	i18n := s.deps.I18n
	for idx, tab := range settingsTabs {
		cc := c.KeyInt(keySettingsTab + idx)
		label := i18n.T(tab.TitleKey)
		selected := tab.Tab == s.settingsTab

		row := ui.Row(cc).FillWidth().PadX(10).PadY(8).Radius(6).
			Hit(ui.ID(cc), label).
			Hover(ui.Look{}.Background(theme.Hover))
		if selected {
			row = row.Background(theme.Secondary)
		}
		if row.Clicked() {
			s.settingsTab = tab.Tab
			s.invalidate()
		}
		row.Children(func() {
			text := ui.Text(cc, label).FontSize(13)
			if selected {
				text = text.Bold()
			}
		})
	}
}

// appearancePane 是「外观」分类：配色列表 + 明暗模式。
func (s *Shell) appearancePane(c ui.C) {
	i18n := s.deps.I18n

	ui.Text(c, i18n.T("shell.palette")).FontSize(12)
	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for idx, id := range kit.ThemeIDs() {
			s.paletteRow(c, idx, id)
		}
	})
	ui.Text(c, i18n.T("settings.paletteHint")).FontSize(11).Muted()

	// 明暗与配色是两个维度，放在一行里：左侧名称、右侧分段控件，读起来是「一项设置」。
	choices := make([]string, 0, len(kit.Modes()))
	for _, m := range kit.Modes() {
		choices = append(choices, string(m))
	}
	ui.Row(c).FillWidth().Items(ui.Center).Gap(12).PadTop(6).Children(func() {
		ui.Text(c, i18n.T("settings.mode")).FontSize(12)
		ui.Spacer(c)
		// 分段控件把选中值写回 mode，Changed 只在这一帧为真；写回后立即落盘。
		mode := string(s.mode)
		if ui.Choice(c, &mode, choices, func(v string) string {
			return i18n.T(kit.Mode(v).NameKey())
		}).Width(280).Changed() {
			s.setMode(kit.NormalizeMode(mode))
		}
	})
	ui.Text(c, i18n.T("settings.modeHint")).FontSize(11).Muted()
}

// generalPane 是「通用」分类：开机自启等启动行为。
//
// 状态以系统为准（Windows Run 项 / Linux autostart 文件），不在 config.json 里另存一份；
// 写入失败时回滚开关并保留原因，避免界面显示「已开启」但系统里没有。
func (s *Shell) generalPane(c ui.C) {
	i18n := s.deps.I18n
	theme := c.Theme()

	before := s.autoStart
	cc := c.KeyInt(keyAutoStart)
	var autoStartSwitch ui.Box
	ui.Row(cc).FillWidth().Items(ui.Center).Gap(12).Children(func() {
		ui.Column(cc).Grow(1).Gap(2).Children(func() {
			ui.Text(cc, i18n.T("settings.autostart")).FontSize(13)
			ui.Text(cc, i18n.T("settings.autostartHint")).FontSize(11).Muted()
		})
		autoStartSwitch = ui.Switch(cc, &s.autoStart, "").Hit(ui.ID(cc), i18n.T("settings.autostart"))
	})
	// 与 Checkbox 相同：值要在 Clicked 第一次读取时才写回，先读 Clicked 再比较。
	if autoStartSwitch.Clicked() && s.autoStart != before {
		s.applyAutoStart(before)
	}
	if s.autoStartErr != "" {
		ui.Text(c, i18n.Tf("settings.autostartFailed", "err", s.autoStartErr)).
			FontSize(11).Color(theme.Danger).PadTop(8)
	}
}

// applyAutoStart 把开关写进系统；失败时回滚到 previous 并记下错误。
func (s *Shell) applyAutoStart(previous bool) {
	if s.deps.SetAutoStart == nil {
		s.autoStart = previous
		s.invalidate()
		return
	}
	if err := s.deps.SetAutoStart(s.autoStart); err != nil {
		s.autoStart = previous
		s.autoStartErr = err.Error()
	} else {
		s.autoStartErr = ""
	}
	s.invalidate()
}

// paletteRow 是配色方案的一行：左边一组色块预览，右边名称，选中时行尾一个主色圆点。
//
// 色块取该方案在当前明暗下的背景/卡片/主色/选中态：只看一个主色块看不出表面色染了多少，
// 四个一起看才能判断这套配色在弹窗、选中行、文本选中上是什么效果。
func (s *Shell) paletteRow(c ui.C, idx int, id kit.ThemeID) {
	preview := kit.Build(id, s.Dark())
	leading := func(cc ui.C) {
		ui.Row(cc).Gap(3).Items(ui.Center).Children(func() {
			for _, swatch := range []gfx.Color{preview.Background, preview.Card, preview.Primary, preview.Selection} {
				ui.Row(cc).Size(14, 14).Radius(4).Background(swatch).Border(1, preview.Border)
			}
		})
	}
	s.choiceRow(c, c.KeyInt(keyPaletteRow+idx), s.deps.I18n.T(kit.ThemeNameKey(id)),
		id == s.themeID, leading, func() { s.setTheme(id) })
}

// choiceRow 画一行「单选」：整行可点、悬停有底色、选中是底色 + 行尾主色圆点。
//
// 选中态不用描边：描边看起来像输入框，而黑白方案的主色接近前景色，描边也糊在一起；
// 圆点用主色，任何配色下都读得出「选的是这一项」。可选项的图标由 leading 画在最左。
func (s *Shell) choiceRow(c ui.C, cc ui.C, label string, selected bool, leading func(ui.C), onClick func()) {
	theme := c.Theme()

	row := ui.Row(cc).FillWidth().PadX(10).PadY(7).Radius(7).Gap(10).Items(ui.Center).
		Hit(ui.ID(cc), label).
		Hover(ui.Look{}.Background(theme.Hover))
	if selected {
		row = row.Background(theme.Secondary)
	}
	if row.Clicked() {
		onClick()
	}
	row.Children(func() {
		if leading != nil {
			leading(cc)
		}
		text := ui.Text(cc, label).FontSize(13)
		if selected {
			text = text.Bold()
		}
		ui.Spacer(cc)
		if selected {
			ui.Row(cc).Size(7, 7).Radius(3.5).Background(theme.Primary)
		}
	})
}

// languagePane 是「语言」分类：语言用母语名呈现，切到英文后仍认得出自己的语言。
func (s *Shell) languagePane(c ui.C) {
	i18n := s.deps.I18n

	ui.Text(c, i18n.T("settings.languageUI")).FontSize(12)
	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for idx, lang := range kit.Langs() {
			cc := c.KeyInt(keyLangRow + idx)
			s.choiceRow(c, cc, nativeLangName(lang), lang == i18n.Lang(), nil,
				func() { s.setLang(lang) })
		}
	})
	ui.Text(c, i18n.T("settings.languageHint")).FontSize(11).Muted()
}

// aboutPane 是「关于」分类：版本、平台与能力探测结果，出问题时便于让人一眼报给开发者。
func (s *Shell) aboutPane(c ui.C) {
	i18n := s.deps.I18n
	caps := s.deps.Caps

	ui.Text(c, i18n.T("app.name")).FontSize(18).Bold()
	ui.Text(c, i18n.T("app.tagline")).FontSize(12).Muted()
	ui.Text(c, i18n.T("settings.about.desc")).FontSize(12).PadTop(8)
	ui.Text(c, i18n.Tf("shell.version", "version", s.deps.Version)+" · "+s.deps.OS).FontSize(12).Muted().PadTop(8)
	ui.Text(c, i18n.Tf("shell.caps",
		"multi", s.onOff(caps.MultiWindow),
		"transparent", s.onOff(caps.TransparentWindow),
		"elevated", s.onOff(caps.ElevatedLaunch),
	)).FontSize(11).Muted()
}

// nativeLangName 返回语言的母语名：语言列表不翻译，用户在任何界面语言下都认得出来。
func nativeLangName(lang kit.Lang) string {
	switch lang {
	case kit.LangEN:
		return "English"
	default:
		return "中文（简体）"
	}
}

// clipboardPane 是「剪贴板」分类：暂停记录、保留条数、忽略应用、敏感内容。
//
// 四个控件都是「改完即生效」：开关与步进器没有确认按钮，输入框也没有——
// 这些值都能再改回来，省掉两段式交互更顺。落盘由 OnClipboard 回调完成。
func (s *Shell) clipboardPane(c ui.C) {
	i18n := s.deps.I18n

	// 暂停记录：Switch 没有 Changed，只能比对声明前后的值（点击在本帧内翻好）。
	pausedBefore := s.clip.Paused
	ccPaused := c.KeyInt(keyClipPaused)
	ui.Row(ccPaused).FillWidth().Items(ui.Center).Gap(12).Children(func() {
		ui.Column(ccPaused).Grow(1).Gap(2).Children(func() {
			ui.Text(ccPaused, i18n.T("settings.clipboard.recording")).FontSize(13)
			ui.Text(ccPaused, i18n.T("settings.clipboard.recordingHint")).FontSize(11).Muted()
		})
		ui.Switch(ccPaused, &s.clip.Paused, "").
			Hit(ui.ID(ccPaused), i18n.T("settings.clipboard.recording")).
			Tooltip(i18n.T("settings.clipboard.systemMarkHint"))
	})
	if s.clip.Paused != pausedBefore {
		s.applyClipboard()
	}

	// 保留条数：步进而不是输入框——输入框要处理非法值、粘贴、清空，收益不值。
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).PadTop(10).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, i18n.T("settings.clipboard.maxEntries")).FontSize(13)
			ui.Text(c, i18n.T("settings.clipboard.maxEntriesHint")).FontSize(11).Muted()
		})
		if ui.Button(c.KeyInt(keyClipMinus), "−").Ghost().Small().Clicked() {
			s.nudgeEntries(-clipEntriesStep)
		}
		ui.Text(c, i18n.Tf("settings.clipboard.entriesValue", "n", fmt.Sprintf("%d", s.clip.MaxEntries))).
			FontSize(12).Width(88).Center()
		if ui.Button(c.KeyInt(keyClipPlus), "+").Ghost().Small().Clicked() {
			s.nudgeEntries(clipEntriesStep)
		}
	})

	// 忽略应用：按 exe 名精确匹配，逗号分隔；输入即生效（写配置只有几百字节）。
	ui.Text(c, i18n.T("settings.clipboard.ignoreApps")).FontSize(13).PadTop(10)
	ui.Text(c, i18n.T("settings.clipboard.ignoreAppsHint")).FontSize(11).Muted()
	ignoreBefore := s.ignoreText
	ui.TextField(c.KeyInt(keyClipIgnore), &s.ignoreText, "", i18n.T("settings.clipboard.ignoreAppsPlaceholder")).
		FillWidth().PadTop(4)
	if s.ignoreText != ignoreBefore {
		s.applyIgnoreText()
	}

	// 跳过疑似敏感：默认关；说明里写清楚「误杀」的可能，让用户自己权衡。
	secretsBefore := s.clip.SkipSecrets
	ccSecrets := c.KeyInt(keyClipSecrets)
	ui.Row(ccSecrets).FillWidth().Items(ui.Center).Gap(12).PadTop(10).Children(func() {
		ui.Column(ccSecrets).Grow(1).Gap(2).Children(func() {
			ui.Text(ccSecrets, i18n.T("settings.clipboard.skipSecrets")).FontSize(13)
			ui.Text(ccSecrets, i18n.T("settings.clipboard.skipSecretsHint")).FontSize(11).Muted()
		})
		ui.Switch(ccSecrets, &s.clip.SkipSecrets, "").Hit(ui.ID(ccSecrets), i18n.T("settings.clipboard.skipSecrets"))
	})
	if s.clip.SkipSecrets != secretsBefore {
		s.applyClipboard()
	}

	// 系统级「不要记录」的保证没放进正文：弹窗高度固定（最小窗口 560 时不能更高），
	// 再加一行会把最后一项挤出可视区。改为「记录剪贴板」标题上的 Tooltip，内容不丢。
}

// nudgeEntries 按步长调整保留条数并立即裁剪。
func (s *Shell) nudgeEntries(delta int) {
	next := s.clip.MaxEntries + delta
	if next < clipEntriesMin {
		next = clipEntriesMin
	}
	if next > clipEntriesMax {
		next = clipEntriesMax
	}
	if next == s.clip.MaxEntries {
		return
	}
	s.clip.MaxEntries = next
	s.applyClipboard()
}

// applyIgnoreText 把输入框里的进程名解析成列表；只有列表真的变了才落盘。
func (s *Shell) applyIgnoreText() {
	list := core.NormalizeAppNames(strings.FieldsFunc(s.ignoreText, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == ' ' || r == '\t'
	}))
	if sameAppNames(list, s.clip.IgnoreApps) {
		return
	}
	s.clip.IgnoreApps = list
	s.applyClipboard()
}

// sameAppNames 忽略大小写比较两个进程名列表。
func sameAppNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for idx := range a {
		if !strings.EqualFold(a[idx], b[idx]) {
			return false
		}
	}
	return true
}

// applyClipboard 归一化并交给 app 落盘 + 热应用到剪贴板页。
func (s *Shell) applyClipboard() {
	s.clip = s.clip.WithDefaults()
	if s.deps.OnClipboard != nil {
		s.deps.OnClipboard(s.clip)
	}
	s.invalidate()
}
