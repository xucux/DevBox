package tools

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// bases36 是编码工具箱的源/目标进制下拉可选的全部进制（2~36）。
var bases36 = func() []int {
	out := make([]int, 0, 35)
	for b := 2; b <= 36; b++ {
		out = append(out, b)
	}
	return out
}()

// commonBases 是进制转换页固定输出的几档。
var commonBases = []int{2, 8, 10, 16, 36}

// otherBases 是「其他 3–36」浮层里的进制：3~36 去掉五档常用进制。
var otherBases = func() []int {
	out := make([]int, 0, 30)
	for b := 3; b <= 36; b++ {
		if isCommonBase(b) {
			continue
		}
		out = append(out, b)
	}
	return out
}()

// isCommonBase 判断进制是否已由常用档胶囊提供。
func isCommonBase(b int) bool {
	for _, c := range commonBases {
		if c == b {
			return true
		}
	}
	return false
}

// baseState 是进制转换的状态。
type baseState struct {
	input     string
	from      int
	otherOpen bool
	results   []baseResult
	err       string

	// 实时换算的脏检查快照。
	lastInput string
	lastFrom  int
	synced    bool

	// 行内「已复制」反馈（约 1.2 秒后自动恢复）。
	copiedBase  int
	copiedUntil time.Time
	copiedSeq   int
}

// baseResult 是一档进制的换算结果。
type baseResult struct {
	Base    int    // 进制
	Value   string // 原始值（大写、可带负号；复制用）
	Display string // 展示值（二进制 / 十六进制按 4 位分组）
	Formula string // 小字位权展开式（如 "= 4×10⁴ + …"）
}

// baseInputErrKind 是输入解析的失败类型。
type baseInputErrKind int

const (
	baseInputOK baseInputErrKind = iota
	baseInputEmpty
	baseInputBadBase
	baseInputDigit
)

// baseInputError 描述一次解析失败：出错类型与非法字符。
type baseInputError struct {
	kind  baseInputErrKind
	digit rune
}

const (
	// baseKey* 是循环内控件的稳定键，与工具箱其它页的键段错开。
	baseKeyPill     = 2600
	baseKeyOther    = 2640
	baseKeyOtherOpt = 2700
	baseKeyResult   = 2800
	baseKeyEmptyTag = 2900

	// baseCopiedFlash 是行内「已复制」反馈时长。
	baseCopiedFlash = 1200 * time.Millisecond
)

// baseCopyText 写剪贴板；测试可替换以验证复制与行内反馈。
var baseCopyText = clip.SetClipboardText

// baseView 是进制转换：输入卡（胶囊源进制 + 实时换算 + 就近校验）
// → 五行结果卡（分组数值 + 位权公式 + 复制 / 设为源）→ 底部提示。
func (f *Feature) baseView(c ui.C) {
	if f.base.from < 2 || f.base.from > 36 {
		f.base.from = 10
	}
	f.syncBase()

	ui.Column(c).FillWidth().Grow(1).Gap(10).Children(func() {
		f.baseInputCard(c)
		f.baseResultsSection(c)
		f.baseTip(c)
	})
}

// baseInputCard 是输入卡：源进制胶囊 + 大号等宽输入框 + 就近状态提示。
func (f *Feature) baseInputCard(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	b := &f.base

	ui.Column(c).FillWidth().Shrink(0).Gap(10).Pad(14).Radius(12).
		Background(theme.Card).Border(1, theme.Border).Children(func() {
		// 第一行：源进制胶囊 + 「其他 3–36」浮层。
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, i18n.T("tools.base.from")).FontSize(11).Muted()
			for _, base := range commonBases {
				base := base
				btn := ui.Button(c.KeyInt(baseKeyPill+base), strconv.Itoa(base)).Small().Radius(8)
				if base != b.from {
					btn = btn.Outline()
				}
				if btn.Clicked() {
					f.setBaseFrom(base)
				}
			}

			custom := !isCommonBase(b.from)
			otherLabel := i18n.T("tools.base.other")
			if custom {
				otherLabel = i18n.Tf("tools.base.otherActive", "base", strconv.Itoa(b.from))
			}
			otherBtn := ui.Button(c.KeyInt(baseKeyOther), otherLabel).
				Icon(kit.IconChevronDown).Small().Radius(8)
			if !custom {
				otherBtn = otherBtn.Outline()
			}
			if otherBtn.Clicked() {
				b.otherOpen = !b.otherOpen
			}
			ui.Popover(c, otherBtn, &b.otherOpen, ui.PopoverSpec{Width: 252, Align: ui.Start, Padding: 10}, func() {
				f.baseOtherPanel(c)
			})

			ui.Spacer(c)
			ui.Text(c, i18n.T("tools.base.allBasesHint")).FontSize(11).Muted()
		})

		// 第二行：大号等宽输入框 + 清空动作 + 转换按钮。
		ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			field := ui.TextField(c, &b.input, i18n.T("tools.base.fieldLabel"), i18n.T("tools.base.placeholder")).
				FillWidth().Grow(1).Mono().FontSize(20).Height(50).Radius(10).Invalid(b.err != "")
			if b.input != "" && field.Action(kit.IconActionClose, i18n.T("tools.base.clear")).ActionClicked() {
				b.input = ""
				b.copiedBase = 0
			}
			if field.Submitted() {
				f.syncBase()
			}
			if ui.Button(c, i18n.T("tools.convert")).Width(104).Height(50).Radius(10).Clicked() {
				f.syncBase()
			}
		})

		// 输入绑定写回后立刻同步：胶囊切换 / 输入 / 清空都在这一帧生效。
		f.syncBase()

		// 第三行：就近校验状态 + 操作提示。
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			switch {
			case b.err != "":
				ui.Icon(c, kit.IconInfo).Size(14, 14).Shrink(0).Color(theme.Danger)
				ui.Text(c, b.err).FontSize(12).Color(theme.Danger).Ellipsis().Grow(1)
			case len(b.results) > 0:
				ui.Icon(c, kit.IconActionCheck).Size(14, 14).Shrink(0).Color(theme.Success)
				ui.Text(c, baseName(i18n, b.from)+" · "+i18n.T("tools.base.valid")).
					FontSize(12).Muted().Ellipsis().Grow(1)
			default:
				ui.Text(c, i18n.T("tools.base.waiting")).FontSize(12).Muted().Grow(1)
			}
			ui.Text(c, i18n.T("tools.base.enterHint")).FontSize(11).Muted().Shrink(0)
		})
	})
}

// baseOtherPanel 是「其他 3–36」浮层：网格铺开所有非默认进制。
func (f *Feature) baseOtherPanel(c ui.C) {
	i18n := f.deps.I18n

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, i18n.T("tools.base.otherTitle")).FontSize(11).Muted()
		ui.Grid(c, 34).FillWidth().Gap(4).Children(func() {
			for _, base := range otherBases {
				base := base
				btn := ui.Button(c.KeyInt(baseKeyOtherOpt+base), strconv.Itoa(base)).Small().Radius(6)
				if base != f.base.from {
					btn = btn.Outline()
				}
				if btn.Clicked() {
					f.setBaseFrom(base)
				}
			}
		})
	})
}

// baseResultsSection 是结果区：标题行 + 五张结果卡；无结果时给虚线占位。
func (f *Feature) baseResultsSection(c ui.C) {
	i18n, theme := f.deps.I18n, c.Theme()
	b := &f.base
	hasResults := len(b.results) > 0
	stale := b.err != "" && hasResults

	ui.Row(c).FillWidth().Shrink(0).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.base.resultTitle")).FontSize(13).Bold()
		if hasResults {
			info := f.baseInfoText()
			if stale {
				info += " · " + i18n.T("tools.base.stale")
			}
			ui.Text(c, info).FontSize(11).Muted().Ellipsis().Grow(1)
		} else {
			ui.Spacer(c)
		}
		if ui.Button(c, i18n.T("tools.copyAll")).Icon(kit.IconActionCopy).Outline().Small().
			Disabled(!hasResults).Clicked() {
			f.copyBaseText(baseCopyAllText(b.results), 0)
		}
	})

	if hasResults {
		srcBase := b.from
		ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				for _, r := range b.results {
					r := r
					f.baseResultRow(c.KeyInt(baseKeyResult+r.Base), r, srcBase, stale)
				}
			})
		})
		return
	}

	// 空态 / 仅输入有误（尚无有效结果）：虚线占位提示。
	title, desc := i18n.T("tools.base.emptyTitle"), i18n.T("tools.base.emptyDesc")
	if b.err != "" {
		title, desc = i18n.T("tools.base.fixInput"), ""
	}
	accent := kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary)
	ui.Column(c).FillWidth().Grow(1).Center().Gap(8).Pad(24).Radius(12).
		Border(1, theme.Border).Dashed().Children(func() {
		ui.Icon(c, kit.IconNavNet).Size(24, 24).Color(theme.MutedForeground)
		ui.Text(c, title).FontSize(13).Bold()
		if desc != "" {
			ui.Paragraph(c, desc, 2).FontSize(11).Muted()
			ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
				for _, base := range commonBases {
					base := base
					ui.Row(c.KeyInt(baseKeyEmptyTag + base)).PadX(8).PadY(3).Radius(6).
						Background(theme.Secondary).Children(func() {
						ui.Text(c, strconv.Itoa(base)+" "+baseCode(base)).FontSize(10).Color(accent)
					})
				}
			})
		}
	})
}

// baseResultRow 是一张结果卡：徽标 + 名称与数值 + 位权公式 + 设为源 / 复制。
func (f *Feature) baseResultRow(c ui.C, r baseResult, srcBase int, stale bool) {
	i18n, theme := f.deps.I18n, c.Theme()
	copied := f.baseRowCopied(r.Base)
	accent := kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary)

	row := ui.Row(c).FillWidth().Pad(12).Gap(12).Items(ui.Center).Radius(12).
		Background(theme.Card).Border(1, theme.Border).
		HitWith(ui.ID(c), baseName(i18n, r.Base)+" "+r.Display, gfx.HitOptions{Role: gfx.RoleGroup, SkipFocus: true}).
		Hover(ui.Look{}.Border(theme.Primary).Background(kit.TintSurface(theme.Card, theme.Secondary, 0.4))).
		Transition()
	if stale {
		row = row.Opacity(0.55)
	}

	row.Children(func() {
		ui.Row(c).Size(42, 42).Shrink(0).Radius(10).Background(theme.Secondary).Center().Children(func() {
			ui.Text(c, strconv.Itoa(r.Base)).FontSize(18).Bold().Color(accent)
		})

		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
				if r.Base == srcBase {
					ui.Text(c, i18n.T("tools.base.sourceTag")).FontSize(10).
						Color(theme.PrimaryForeground).Background(theme.Primary).
						PadX(5).PadY(1).Radius(4)
				}
				ui.Text(c, baseName(i18n, r.Base)+" · "+baseCode(r.Base)).FontSize(11).Muted()
			})
			ui.Text(c, r.Display).FontSize(20).Weight(gfx.WeightSemibold).Mono().Ellipsis()
			if r.Formula != "" {
				ui.Text(c, r.Formula).FontSize(11).Muted().Ellipsis()
			}
		})

		if ui.Button(c, i18n.T("tools.base.setSource")).Icon(kit.IconActionSwap).Ghost().Small().Clicked() {
			// 把该行结果回填为新的源进制与输入值：值不变、视角切到该进制（反查）。
			if f.base.input != r.Value || f.base.from != r.Base {
				f.base.input = r.Value
				f.base.from = r.Base
				f.base.otherOpen = false
				f.base.copiedBase = 0
				f.base.copiedSeq++
				f.base.synced = false
			}
		}

		copyLabel, copyIcon := i18n.T("tools.copy"), kit.IconActionCopy
		if copied {
			copyLabel, copyIcon = i18n.T("tools.base.copied"), kit.IconActionCheck
		}
		copyBtn := ui.Button(c, copyLabel).Icon(copyIcon).Small().Radius(8)
		if copied {
			copyBtn = copyBtn.Secondary()
		} else {
			copyBtn = copyBtn.Outline()
		}
		if copyBtn.Clicked() {
			f.copyBaseText(r.Value, r.Base)
		}
	})
}

// baseTip 是页面底部的公式与操作说明条。
func (f *Feature) baseTip(c ui.C) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Shrink(0).Gap(8).Items(ui.Center).Pad(10).Radius(10).
		Background(kit.TintSurface(theme.Card, theme.Secondary, 0.6)).Children(func() {
		ui.Icon(c, kit.IconInfo).Size(14, 14).Shrink(0).Color(theme.Primary)
		ui.Paragraph(c, f.deps.I18n.T("tools.base.tip"), 2).FontSize(12).Muted().Grow(1)
	})
}

// setBaseFrom 切换源进制；下一次 syncBase 会按新进制重算。
func (f *Feature) setBaseFrom(base int) {
	b := &f.base
	if base < 2 || base > 36 || base == b.from {
		b.otherOpen = false
		return
	}
	b.from = base
	b.otherOpen = false
	b.copiedBase = 0
	b.copiedSeq++
}

// syncBase 按当前输入与源进制重算结果；输入有误时保留上次有效 results 并写入 err。
func (f *Feature) syncBase() {
	b := &f.base
	if b.synced && b.lastInput == b.input && b.lastFrom == b.from {
		return
	}
	if b.from < 2 || b.from > 36 {
		b.from = 10
	}
	b.synced = true
	b.lastInput = b.input
	b.lastFrom = b.from

	clean := cleanBaseText(b.input)
	if clean == "" {
		b.results = nil
		b.err = ""
		return
	}
	n, perr := parseBaseInput(clean, b.from)
	if perr.kind != baseInputOK {
		b.err = f.baseInputErrText(perr)
		return
	}
	b.err = ""
	b.results = convertAll(n)
}

// baseInputErrText 把解析错误翻成当前语言的就近提示。
func (f *Feature) baseInputErrText(perr baseInputError) string {
	i18n := f.deps.I18n
	switch perr.kind {
	case baseInputBadBase:
		return i18n.T("tools.base.badBase")
	case baseInputDigit:
		return i18n.Tf("tools.base.invalidDigit",
			"digit", string(perr.digit),
			"base", strconv.Itoa(f.base.from))
	default:
		return i18n.T("tools.base.invalidInput")
	}
}

// baseInfoText 是结果标题右侧的「源值 x · n 位二进制」。
func (f *Feature) baseInfoText() string {
	b := &f.base
	clean := cleanBaseText(b.input)
	bits := 1
	if n, perr := parseBaseInput(clean, b.from); perr.kind == baseInputOK {
		abs := new(big.Int).Abs(n)
		if bl := abs.BitLen(); bl > 0 {
			bits = bl
		}
	} else {
		bits = baseBitsFromResults(b.results)
	}
	return f.deps.I18n.Tf("tools.base.sourceValue", "value", clean, "bits", strconv.Itoa(bits))
}

// baseBitsFromResults 从上次有效结果里的二进制项取位宽（错误态展示用）。
func baseBitsFromResults(results []baseResult) int {
	for _, r := range results {
		if r.Base == 2 {
			if n := len(strings.TrimPrefix(r.Value, "-")); n > 0 {
				return n
			}
		}
	}
	return 1
}

// baseRowCopied 报告某档结果是否正处于「已复制」反馈期。
func (f *Feature) baseRowCopied(base int) bool {
	b := &f.base
	if b.copiedBase != base {
		return false
	}
	if time.Now().Before(b.copiedUntil) {
		return true
	}
	b.copiedBase = 0
	return false
}

// markBaseCopied 记下某行的「已复制」反馈，并在 1.2 秒后失效清掉。
func (f *Feature) markBaseCopied(base int) {
	b := &f.base
	b.copiedBase = base
	b.copiedUntil = time.Now().Add(baseCopiedFlash)
	b.copiedSeq++
	seq := b.copiedSeq
	time.AfterFunc(baseCopiedFlash, func() {
		f.post(func() {
			if f.base.copiedSeq != seq {
				return
			}
			f.base.copiedBase = 0
			f.invalidate()
		})
	})
}

// copyBaseText 写剪贴板：成功弹 Toast（单行另记行内「已复制」），失败弹警告 Toast。
func (f *Feature) copyBaseText(text string, base int) {
	if text == "" {
		return
	}
	i18n := f.deps.I18n
	if err := baseCopyText(text); err != nil {
		f.toaster.Show(fmt.Sprintf("%s: %v", i18n.T("tools.copyFailed"), err), "", ui.ToastWarning)
		return
	}
	if base > 0 {
		f.markBaseCopied(base)
	}
	f.toaster.Show(i18n.T("tools.copied"), "", ui.ToastSuccess)
}

// baseName 返回一档进制的本地化名称。
func baseName(i18n *kit.I18n, base int) string {
	switch base {
	case 2:
		return i18n.T("tools.base.name.bin")
	case 8:
		return i18n.T("tools.base.name.oct")
	case 10:
		return i18n.T("tools.base.name.dec")
	case 16:
		return i18n.T("tools.base.name.hex")
	case 36:
		return i18n.T("tools.base.name.b36")
	default:
		return strconv.Itoa(base)
	}
}

// baseCode 是一档进制的固定英文代码（BIN/OCT/DEC/HEX/BASE36）。
func baseCode(base int) string {
	switch base {
	case 2:
		return "BIN"
	case 8:
		return "OCT"
	case 10:
		return "DEC"
	case 16:
		return "HEX"
	case 36:
		return "BASE36"
	default:
		return strconv.Itoa(base)
	}
}

// cleanBaseText 去掉首尾空白与下划线分组并转大写（复制用原始值也由此而来）。
func cleanBaseText(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), "_", ""))
}

// parseBaseInput 解析输入：支持下划线分组、可选正负号；返回失败类型与出错字符。
func parseBaseInput(input string, from int) (*big.Int, baseInputError) {
	if from < 2 || from > 36 {
		return nil, baseInputError{kind: baseInputBadBase}
	}
	clean := cleanBaseText(input)
	if clean == "" {
		return nil, baseInputError{kind: baseInputEmpty}
	}
	digits := clean
	neg := false
	if digits[0] == '-' || digits[0] == '+' {
		neg = digits[0] == '-'
		digits = digits[1:]
	}
	if digits == "" {
		return nil, baseInputError{kind: baseInputDigit, digit: rune(clean[0])}
	}
	for _, r := range digits {
		v := baseDigitValue(r)
		if v < 0 || v >= from {
			return nil, baseInputError{kind: baseInputDigit, digit: r}
		}
	}
	n, ok := new(big.Int).SetString(digits, from)
	if !ok {
		return nil, baseInputError{kind: baseInputDigit}
	}
	if neg {
		n.Neg(n)
	}
	return n, baseInputError{}
}

// baseDigitValue 把 0–9 / A–Z（大小写）转成数值；非法字符返回 -1。
func baseDigitValue(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0')
	case r >= 'A' && r <= 'Z':
		return int(r-'A') + 10
	case r >= 'a' && r <= 'z':
		return int(r-'a') + 10
	default:
		return -1
	}
}

// convertAll 把整数按五档常用进制逐项输出原始值、分组展示值与位权公式。
func convertAll(n *big.Int) []baseResult {
	abs := new(big.Int).Abs(n)
	neg := n.Sign() < 0
	out := make([]baseResult, 0, len(commonBases))
	for _, base := range commonBases {
		raw := strings.ToUpper(abs.Text(base))
		if neg {
			raw = "-" + raw
		}
		out = append(out, baseResult{
			Base:    base,
			Value:   raw,
			Display: groupBaseValue(raw, base),
			Formula: baseFormula(abs, base, neg),
		})
	}
	return out
}

// groupBaseValue 把二进制 / 十六进制每 4 位分组展示；其它进制原样返回。
func groupBaseValue(raw string, base int) string {
	if base != 2 && base != 16 {
		return raw
	}
	sign, digits := "", raw
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	if len(digits) <= 4 {
		return raw
	}
	var b strings.Builder
	b.WriteString(sign)
	first := len(digits) % 4
	if first == 0 {
		first = 4
	}
	b.WriteString(digits[:first])
	for i := first; i < len(digits); i += 4 {
		b.WriteByte(' ')
		b.WriteString(digits[i : i+4])
	}
	return b.String()
}

// supDigits 是上标数字 0–9，用于位权指数。
var supDigits = []rune("⁰¹²³⁴⁵⁶⁷⁸⁹")

// superscript 返回整数 n 的上标写法（如 15 → ¹⁵）。
func superscript(n int) string {
	if n == 0 {
		return string(supDigits[0])
	}
	var rev []rune
	for n > 0 {
		rev = append(rev, supDigits[n%10])
		n /= 10
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return string(rev)
}

// baseFormula 生成位权展开式；超过 8 位时保留首 4 项 + … + 尾 3 项，避免撑破行宽。
func baseFormula(abs *big.Int, base int, neg bool) string {
	digits := strings.ToUpper(abs.Text(base))
	n := len(digits)
	terms := make([]string, n)
	for i := 0; i < n; i++ {
		terms[i] = fmt.Sprintf("%d×%d%s", baseDigitValue(rune(digits[i])), base, superscript(n-1-i))
	}
	var expansion string
	if n > 8 {
		expansion = strings.Join(terms[:4], " + ") + " + … + " + strings.Join(terms[n-3:], " + ")
	} else {
		expansion = strings.Join(terms, " + ")
	}
	if neg {
		return "= -(" + expansion + ")"
	}
	return "= " + expansion
}

// baseCopyAllText 是「复制全部」的文本：每行 `进制  原始值`（不带分组空格，方便继续使用）。
func baseCopyAllText(results []baseResult) string {
	if len(results) == 0 {
		return ""
	}
	lines := make([]string, 0, len(results))
	for _, r := range results {
		lines = append(lines, strconv.Itoa(r.Base)+"  "+r.Value)
	}
	return strings.Join(lines, "\n")
}
