package lanchat

import (
	"strings"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"
)

// 个性签名：必须以一个「标准 Unicode emoji」开头，后面是文字。
//
// 这里的 emoji 是 Unicode 字符（系统彩色字体渲染），与聊天的微信风格表情图片
// （assets/emoji/*.png + `[微笑]` 标记）完全是两套东西：签名会随报文同步给别的节点，
// 发一个图片名字过去毫无意义。
const signatureMaxRunes = 10

// sigEmojiCell 是选择器里一个 emoji 格子的边长。
//
// 取值要盖住 emoji 字形的实际绘制范围：18 号字下多数字体的 emoji 进位接近两倍
// 字号，30 的格子会被撑出去（布局检查会报 spill），44 才能稳稳放下。
const sigEmojiCell = 44

// 变体选择符与零宽连接符不单独占一个字：`❤️` 是 U+2764 + U+FE0F，
// 按 rune 数算会莫名其妙吃掉两格。
const (
	runVariantSelector = 0xFE0F
	runZeroWidthJoiner = 0x200D
)

// signatureLength 按「看起来几个字符」数签名长度：跳过变体选择符与零宽连接符。
func signatureLength(text string) int {
	count := 0
	for _, r := range strings.TrimSpace(text) {
		if r == runVariantSelector || r == runZeroWidthJoiner {
			continue
		}
		count++
	}
	return count
}

// signatureEmojiGroups 是选择器里的标准 emoji，按语义分组（组名走 i18n）。
//
// 收的是 Unicode 常用**单码位** emoji：不用组合序列（ZWJ、肤色、旗帜）——首字符
// 判断只看第一个 rune，组合序列在别的字体里容易被拆开。带变体选择符的（☀️ / ❤️ /
// ✌️）照收，signatureLength 与 signatureLead 都已按「一个字符」处理它们。
var signatureEmojiGroups = []struct {
	Key   string
	Glyph []string
}{
	{"smile", []string{
		"😀", "😃", "😄", "😁", "😆", "😅", "😂", "🤣", "🙂", "🙃",
		"😉", "😊", "😇", "🥰", "😍", "🤩", "😘", "😗", "😚", "😙",
		"😋", "😛", "😜", "🤪", "😝", "🤗", "🤭", "🤫", "🤔", "🤐",
		"😐", "😑", "😶", "😏", "😒", "🙄", "😬", "😌", "😔", "😪",
		"🤤", "😴", "😷", "🤒", "🤕", "🤢", "🤮", "🥵", "🥶", "😵",
		"🤯", "🤠", "🥳", "😎", "🤓", "🧐", "😕", "😟", "🙁", "☹️",
		"😮", "😯", "😲", "😳", "🥺", "😦", "😧", "😨", "😰", "😥",
		"😢", "😭", "😱", "😖", "😣", "😞", "😓", "😩", "😫", "🥱",
		"😤", "😡", "😠", "🤬", "😈", "👿", "💀", "💩", "🤡", "👻",
		"👽", "🤖", "😺", "😸", "😹", "😻", "😼", "😽", "🙀", "😿",
		"😾",
	}},
	{"gesture", []string{
		"👋", "🤚", "🖐️", "✋", "🖖", "👌", "🤌", "🤏", "✌️", "🤞",
		"🤟", "🤘", "🤙", "👈", "👉", "👆", "🖕", "👇", "☝️", "👍",
		"👎", "✊", "👊", "🤛", "🤜", "👏", "🙌", "👐", "🤲", "🤝",
		"🙏", "💪", "🦾", "✍️", "💅", "🤳",
	}},
	{"heart", []string{
		"❤️", "🧡", "💛", "💚", "💙", "💜", "🖤", "🤍", "🤎", "💔",
		"❣️", "💕", "💞", "💓", "💗", "💖", "💘", "💝", "💟", "♥️",
	}},
	{"mark", []string{
		"✨", "🔥", "⚡", "🌟", "⭐", "🌈", "☀️", "⛅", "☁️", "🌧️",
		"❄️", "⛄", "🌊", "🍀", "🎉", "🎊", "🎈", "🎁", "🏆", "🥇",
		"🎯", "🚀", "💡", "📌", "📍", "✅", "☑️", "✔️", "❌", "❎",
		"❗", "❓", "⚠️", "🔔", "🔕", "🎵", "🎶", "💯", "💤", "💬",
	}},
	{"animal", []string{
		"🐶", "🐱", "🐭", "🐹", "🐰", "🦊", "🐻", "🐼", "🐨", "🐯",
		"🦁", "🐮", "🐷", "🐸", "🐵", "🐔", "🐧", "🐦", "🐤", "🦄",
		"🐝", "🦋", "🐢", "🐍", "🐙", "🦀", "🐬", "🐳", "🐠", "🐟",
		"🦉", "🐲", "🌵", "🌲", "🌻", "🌹", "🍁",
	}},
	{"food", []string{
		"🍎", "🍊", "🍋", "🍉", "🍇", "🍓", "🫐", "🍒", "🍑", "🥭",
		"🍍", "🥝", "🍅", "🥑", "🥦", "🌽", "🍞", "🧀", "🍗", "🍔",
		"🍟", "🍕", "🍜", "🍚", "🍣", "🍰", "🎂", "🍭", "🍬", "🍫",
		"☕", "🍵", "🧋", "🍺", "🍻", "🥂",
	}},
	{"activity", []string{
		"⚽", "🏀", "🏈", "⚾", "🎾", "🏐", "🎱", "🏓", "🏸", "🥊",
		"🎮", "🕹️", "🎲", "🎸", "🎹", "🎤", "🎧", "🎬", "📷", "✈️",
		"🏖️", "⛰️", "🌋", "🏕️", "🎢",
	}},
	{"object", []string{
		"⌚", "📱", "💻", "⌨️", "🖱️", "🖥️", "🖨️", "📦", "📫", "📮",
		"📝", "📖", "📚", "✏️", "✒️", "🔧", "🔨", "⚙️", "🔑", "🔒",
		"🔓", "💰", "💳", "🧲", "⚗️", "🧪", "🔬", "🔭", "🛒", "🎁",
	}},
}

// isStandardEmoji 报告一个 rune 是否属于常见的 emoji 区段。
//
// 覆盖：表情与人物（1F300–1FAFF）、杂项符号与装饰符（2600–27BF，含 ❤ ✨ ✅）、
// 技术符号里的钟表/键盘（2300–23FF，⌚ ⌨ 就在这一段）、麻将/扑克/区域指示符
// （1F000–1F0FF、1F1E6–1F1FF）、箭头星形补充（2B00–2BFF）。
// 变体选择符 FE0F 不单独算 emoji：它跟着前一个字符走。
func isStandardEmoji(r rune) bool {
	switch {
	case r >= 0x1F300 && r <= 0x1FAFF:
		return true
	case r >= 0x2600 && r <= 0x27BF:
		return true
	case r >= 0x2300 && r <= 0x23FF:
		return true
	case r >= 0x1F000 && r <= 0x1F0FF:
		return true
	case r >= 0x1F1E6 && r <= 0x1F1FF:
		return true
	case r >= 0x2B00 && r <= 0x2BFF:
		return true
	}
	return false
}

// startsWithStandardEmoji 报告文本的第一个字符是不是标准 emoji。
func startsWithStandardEmoji(text string) bool {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(text))
	return r != utf8.RuneError && isStandardEmoji(r)
}

// normalizeSignature 去掉首尾空白并按上限截断。
//
// 截断按 rune 走但计数跳过变体选择符：`❤️` 这类两 rune 的字符算一个字，
// 不能因为截断把它切成半个（那样会渲染成黑白字形）。
func normalizeSignature(raw string) string {
	text := strings.TrimSpace(raw)
	if signatureLength(text) <= signatureMaxRunes {
		return text
	}
	out := make([]rune, 0, len(text))
	count := 0
	for _, r := range text {
		if count >= signatureMaxRunes && r != runVariantSelector && r != runZeroWidthJoiner {
			break
		}
		out = append(out, r)
		if r != runVariantSelector && r != runZeroWidthJoiner {
			count++
		}
	}
	return strings.TrimSpace(string(out))
}

// signatureIssue 返回签名的问题（i18n 键），空串表示合法。
//
// 空签名是允许的：不写签名的人不该被逼着选一个 emoji。
func signatureIssue(raw string) string {
	text := normalizeSignature(raw)
	if text == "" {
		return ""
	}
	if signatureLength(raw) > signatureMaxRunes {
		return "lanchat.signature.tooLong"
	}
	if !startsWithStandardEmoji(text) {
		return "lanchat.signature.needEmoji"
	}
	return ""
}

// signatureLead 取签名开头的那个 emoji（没有就返回空），界面用它画「当前头像符号」。
func signatureLead(text string) string {
	trimmed := strings.TrimSpace(text)
	if !startsWithStandardEmoji(trimmed) {
		return ""
	}
	r, size := utf8.DecodeRuneInString(trimmed)
	// 后面跟着变体选择符（U+FE0F）就一并取上：☀️ / ❤️ 少了它渲染成黑白字形。
	if rest := trimmed[size:]; strings.HasPrefix(rest, "\uFE0F") {
		return trimmed[:size+len("\uFE0F")]
	}
	return string(r)
}

// signatureBody 返回 emoji 之后的正文（没写 emoji 时返回原文），好友行展示用。
func signatureBody(text string) string {
	trimmed := strings.TrimSpace(text)
	lead := signatureLead(trimmed)
	if lead == "" {
		return trimmed
	}
	return strings.TrimSpace(strings.TrimPrefix(trimmed, lead))
}

// applySignatureEmoji 把签名开头的 emoji 换成选中的那个（没有就补在最前面）。
func (f *Feature) applySignatureEmoji(glyph string) {
	if glyph == "" {
		return
	}
	body := signatureBody(f.cfg.Signature)
	if body == "" {
		f.cfg.Signature = glyph
	} else {
		f.cfg.Signature = glyph + " " + body
	}
	f.cfg.Signature = normalizeSignature(f.cfg.Signature)
	f.sigOpen = false
	f.scheduleProfileSave()
	f.invalidate()
}

// checkSignature 按当前输入刷新校验提示（文本变化时调用，不落盘）。
func (f *Feature) checkSignature() {
	issue := signatureIssue(f.cfg.Signature)
	if issue == "" {
		f.sigErr = ""
		return
	}
	f.sigErr = f.deps.I18n.T(issue)
}

// signatureEmojiPanel 是签名用的标准 emoji 选择器。
//
// 与聊天表情面板无关：这里只有 Unicode 字符，没有贴图与表情包。
func (f *Feature) signatureEmojiPanel(c ui.C, anchor ui.Box) {
	if f.deps.I18n == nil {
		return
	}
	ui.Popover(c, anchor, &f.sigOpen, ui.PopoverSpec{Width: 352, Align: ui.Start, Padding: 8}, func() {
		f.signatureEmojiBody(c)
	})
}

// signatureEmojiBody 是选择器的内容：固定高度的滚动区 + 分组网格。
// 单独拆出来是为了能在视觉测试里脱离弹层单独渲染（弹层在小窗口会被夹到屏幕外）。
func (f *Feature) signatureEmojiBody(c ui.C) {
	theme := c.Theme()
	ui.Scroll(c).Height(320).Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for _, group := range signatureEmojiGroups {
				ui.Text(c, f.deps.I18n.T("lanchat.signature.group."+group.Key)).FontSize(10).Muted()
				// 用 Flow 而不是 Grid：Grid 会把格子拉成等宽，emoji 字形的进位比
				// 格子略宽时会被判为溢出；Flow 里每个格子就是 sigEmojiCell 的固定方块。
				ui.Flow(c).FillWidth().Gap(2).LineGap(2).Items(ui.Center).Children(func() {
					for _, glyph := range group.Glyph {
						cc := c.Key("lanchat.sigEmoji." + glyph)
						box := ui.Column(cc).Size(sigEmojiCell, sigEmojiCell).Radius(6).Items(ui.Center).Justify(ui.Center).
							Hit(ui.ID(cc), glyph).Hover(ui.Look{}.Background(theme.Hover))
						clicked := box.Clicked()
						box.Children(func() {
							ui.Text(cc, glyph).FontSize(18)
						})
						if clicked {
							f.applySignatureEmoji(glyph)
						}
					}
				})
			}
		})
	})
}
