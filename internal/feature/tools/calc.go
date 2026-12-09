package tools

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"
)

// calcHistoryLimit 是历史环形缓冲的容量。
const calcHistoryLimit = 200

// calcHistory 是一条历史：表达式 + 结果。
type calcHistory struct {
	expr   string
	result string
}

// calcState 是计算器的状态。
//
// 历史用定长数组 + 头指针做环形缓冲：满了之后新条目覆盖最旧的一条。
type calcState struct {
	input  string
	result string
	err    string

	history [calcHistoryLimit]calcHistory
	head    int
	count   int
}

// calcView 是计算器：表达式 + 按键面板 + 历史。
func (f *Feature) calcView(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	f.errorBar(c, &f.calc.err)

	field := ui.TextField(c, &f.calc.input, "", i18n.T("tools.calc.placeholder")).
		FillWidth().Mono()
	if field.Submitted() {
		f.runCalc()
	}

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.calc.compute")).Clicked() {
			f.runCalc()
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Clicked() {
			f.calc.input, f.calc.result, f.calc.err = "", "", ""
		}
		ui.Spacer(c)
	})

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
		ui.TextField(c, &f.calc.result, "", "").
			FillWidth().Grow(1).Mono().FontSize(18).ReadOnly(true)
		if ui.Button(c, i18n.T("tools.copy")).Outline().Small().Clicked() {
			f.copyText(f.calc.result, &f.calc.err)
		}
	})

	ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
		// 左：按键面板。
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			f.calcKeypad(c)
			ui.Text(c, i18n.T("tools.calc.hint")).FontSize(10).Muted()
		})

		// 右：历史（最多 200 条）。
		ui.Column(c).Width(250).FillHeight().Gap(6).Children(func() {
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.calc.history")).FontSize(11).Muted()
				ui.Text(c, fmt.Sprintf("%d", f.calc.count)).FontSize(10).Muted()
				ui.Spacer(c)
				if ui.Button(c, i18n.T("tools.calc.clearHistory")).Ghost().Small().Clicked() {
					f.clearCalcHistory()
				}
			})
			ui.Divider(c)
			if f.calc.count == 0 {
				ui.Text(c, i18n.T("tools.calc.noHistory")).FontSize(11).Muted()
				return
			}
			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				for i := 0; i < f.calc.count; i++ {
					item := f.historyAt(i)
					cc := c.KeyInt(5000 + i)
					row := ui.Column(cc).FillWidth().Pad(6).Radius(6).Gap(2).
						Hit(ui.ID(cc), item.expr).
						Hover(ui.Look{}.Background(theme.Hover))
					clicked := row.Clicked()
					row.Children(func() {
						ui.Text(cc, item.expr).FontSize(10).Muted()
						ui.Text(cc, "= "+item.result).FontSize(12).Bold()
					})
					if clicked {
						f.calc.input, f.calc.result, f.calc.err = item.expr, item.result, ""
					}
				}
			})
		})
	})
}

// calcKeypad 是 5×5 按键面板。
func (f *Feature) calcKeypad(c ui.C) {
	rows := [][]string{
		{"C", "(", ")", "DEL", "÷"},
		{"7", "8", "9", "×", "^"},
		{"4", "5", "6", "−", "%"},
		{"1", "2", "3", "+", "="},
		{"0", ".", "<<", ">>", "~"},
	}
	for _, keys := range rows {
		ui.Row(c).FillWidth().Gap(6).Children(func() {
			for _, key := range keys {
				btn := ui.Button(c, key).Grow(1).Height(34)
				if key != "=" {
					btn = btn.Outline()
				}
				if btn.Clicked() {
					f.pressCalcKey(key)
				}
			}
		})
	}
}

// pressCalcKey 把一个按键映射到表达式编辑。
func (f *Feature) pressCalcKey(key string) {
	switch key {
	case "C":
		f.calc.input, f.calc.result, f.calc.err = "", "", ""
	case "DEL":
		f.calc.input = trimLastRune(f.calc.input)
	case "=":
		f.runCalc()
	case "×":
		f.calc.input += "*"
	case "÷":
		f.calc.input += "/"
	case "−":
		f.calc.input += "-"
	default:
		f.calc.input += key
	}
	f.invalidate()
}

// trimLastRune 删掉最后一个字符（不是字节）。
func trimLastRune(s string) string {
	if s == "" {
		return s
	}
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}

// pushHistory 写入一条历史；连续相同的表达式 + 结果不重复记。
func (f *Feature) pushHistory(expr, result string) {
	if expr == "" || result == "" {
		return
	}
	if f.calc.count > 0 {
		last := f.historyAt(f.calc.count - 1)
		if last.expr == expr && last.result == result {
			return
		}
	}
	f.calc.history[f.calc.head] = calcHistory{expr: expr, result: result}
	f.calc.head = (f.calc.head + 1) % calcHistoryLimit
	if f.calc.count < calcHistoryLimit {
		f.calc.count++
	}
}

// historyAt 按「最旧 → 最新」取第 i 条。
func (f *Feature) historyAt(i int) calcHistory {
	if i < 0 || i >= f.calc.count {
		return calcHistory{}
	}
	start := f.calc.head - f.calc.count
	index := ((start+i)%calcHistoryLimit + calcHistoryLimit) % calcHistoryLimit
	return f.calc.history[index]
}

// clearCalcHistory 清空历史。
func (f *Feature) clearCalcHistory() {
	f.calc.head, f.calc.count = 0, 0
	f.invalidate()
}

// runCalc 求值当前表达式。
func (f *Feature) runCalc() {
	if strings.TrimSpace(f.calc.input) == "" {
		f.calc.result, f.calc.err = "", ""
		f.invalidate()
		return
	}
	v, err := evalExpr(f.calc.input)
	if err != nil {
		f.calc.result = ""
		f.calc.err = err.Error()
		f.invalidate()
		return
	}
	result := formatCalc(v)
	f.calc.result = result
	f.calc.err = ""
	f.pushHistory(strings.TrimSpace(f.calc.input), result)
	f.invalidate()
}

// calcParser 是递归下降求值器；pos 用于把错误定位到字符。
type calcParser struct {
	src string
	pos int
}

// evalExpr 求值：支持 + - * / %、幂 ^、位运算 & | << >> ~，以及 0x/0b/0o 字面量。
func evalExpr(src string) (float64, error) {
	p := &calcParser{src: src}
	v, err := p.parseBitOr()
	if err != nil {
		return 0, err
	}
	p.skipSpace()
	if p.pos < len(p.src) {
		return 0, p.errorf("无法识别的字符 %q", p.src[p.pos])
	}
	return v, nil
}

func (p *calcParser) skipSpace() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

func (p *calcParser) errorf(format string, args ...any) error {
	return fmt.Errorf("位置 %d: %s", p.pos+1, fmt.Sprintf(format, args...))
}

func (p *calcParser) parseBitOr() (float64, error) {
	v, err := p.parseBitAnd()
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpace()
		if p.pos >= len(p.src) || p.src[p.pos] != '|' {
			return v, nil
		}
		if p.pos+1 < len(p.src) && p.src[p.pos+1] == '|' {
			return 0, p.errorf("不支持逻辑或 ||，请用单个 |")
		}
		p.pos++
		rhs, err := p.parseBitAnd()
		if err != nil {
			return 0, err
		}
		v = float64(toInt(v) | toInt(rhs))
	}
}

func (p *calcParser) parseBitAnd() (float64, error) {
	v, err := p.parseShift()
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpace()
		if p.pos >= len(p.src) || p.src[p.pos] != '&' {
			return v, nil
		}
		if p.pos+1 < len(p.src) && p.src[p.pos+1] == '&' {
			return 0, p.errorf("不支持逻辑与 &&，请用单个 &")
		}
		p.pos++
		rhs, err := p.parseShift()
		if err != nil {
			return 0, err
		}
		v = float64(toInt(v) & toInt(rhs))
	}
}

func (p *calcParser) parseShift() (float64, error) {
	v, err := p.parseAdd()
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpace()
		switch {
		case strings.HasPrefix(p.src[p.pos:], "<<"):
			p.pos += 2
			rhs, err := p.parseAdd()
			if err != nil {
				return 0, err
			}
			n := toInt(rhs)
			if n < 0 {
				return 0, p.errorf("移位位数不能为负")
			}
			v = float64(uint64(toInt(v)) << uint(n))
		case strings.HasPrefix(p.src[p.pos:], ">>"):
			p.pos += 2
			rhs, err := p.parseAdd()
			if err != nil {
				return 0, err
			}
			n := toInt(rhs)
			if n < 0 {
				return 0, p.errorf("移位位数不能为负")
			}
			v = float64(toInt(v) >> uint(n))
		default:
			return v, nil
		}
	}
}

func (p *calcParser) parseAdd() (float64, error) {
	v, err := p.parseMul()
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpace()
		if p.pos >= len(p.src) || (p.src[p.pos] != '+' && p.src[p.pos] != '-') {
			return v, nil
		}
		op := p.src[p.pos]
		p.pos++
		rhs, err := p.parseMul()
		if err != nil {
			return 0, err
		}
		if op == '+' {
			v += rhs
		} else {
			v -= rhs
		}
	}
}

func (p *calcParser) parseMul() (float64, error) {
	v, err := p.parsePow()
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpace()
		if p.pos >= len(p.src) || (p.src[p.pos] != '*' && p.src[p.pos] != '/' && p.src[p.pos] != '%') {
			return v, nil
		}
		op := p.src[p.pos]
		opPos := p.pos
		p.pos++
		rhs, err := p.parsePow()
		if err != nil {
			return 0, err
		}
		switch op {
		case '*':
			v *= rhs
		case '/':
			if rhs == 0 {
				p.pos = opPos
				return 0, p.errorf("除数不能为 0")
			}
			v /= rhs
		case '%':
			if rhs == 0 {
				p.pos = opPos
				return 0, p.errorf("取余的除数不能为 0")
			}
			v = math.Mod(v, rhs)
		}
	}
}

func (p *calcParser) parsePow() (float64, error) {
	v, err := p.parseUnary()
	if err != nil {
		return 0, err
	}
	p.skipSpace()
	if p.pos < len(p.src) && p.src[p.pos] == '^' {
		p.pos++
		rhs, err := p.parsePow()
		if err != nil {
			return 0, err
		}
		return math.Pow(v, rhs), nil
	}
	return v, nil
}

func (p *calcParser) parseUnary() (float64, error) {
	p.skipSpace()
	if p.pos < len(p.src) {
		switch p.src[p.pos] {
		case '+':
			p.pos++
			return p.parseUnary()
		case '-':
			p.pos++
			v, err := p.parseUnary()
			return -v, err
		case '~':
			p.pos++
			v, err := p.parseUnary()
			return float64(^toInt(v)), err
		}
	}
	return p.parsePrimary()
}

func (p *calcParser) parsePrimary() (float64, error) {
	p.skipSpace()
	if p.pos >= len(p.src) {
		return 0, p.errorf("表达式不完整")
	}
	if p.src[p.pos] == '(' {
		p.pos++
		v, err := p.parseBitOr()
		if err != nil {
			return 0, err
		}
		p.skipSpace()
		if p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return 0, p.errorf("缺少右括号")
		}
		p.pos++
		return v, nil
	}
	if p.src[p.pos] == ')' {
		return 0, p.errorf("多余的右括号")
	}

	start := p.pos
	for p.pos < len(p.src) && isNumberChar(p.src[p.pos]) {
		p.pos++
	}
	if start == p.pos {
		return 0, p.errorf("需要数字")
	}
	return parseNumber(p.src[start:p.pos], start)
}

func isNumberChar(b byte) bool {
	return b >= '0' && b <= '9' ||
		b >= 'a' && b <= 'z' ||
		b >= 'A' && b <= 'Z' ||
		b == '.' || b == '_'
}

func parseNumber(lit string, pos int) (float64, error) {
	s := strings.ReplaceAll(lit, "_", "")
	lower := strings.ToLower(s)
	base := 0
	switch {
	case strings.HasPrefix(lower, "0x"):
		base, s = 16, lower[2:]
	case strings.HasPrefix(lower, "0b"):
		base, s = 2, lower[2:]
	case strings.HasPrefix(lower, "0o"):
		base, s = 8, lower[2:]
	}
	if base != 0 {
		n, err := strconv.ParseInt(s, base, 64)
		if err != nil {
			return 0, fmt.Errorf("位置 %d: 不是合法的数字 %q", pos+1, lit)
		}
		return float64(n), nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("位置 %d: 不是合法的数字 %q", pos+1, lit)
	}
	return v, nil
}

// toInt 把浮点结果截断成整数用于位运算。
func toInt(v float64) int64 {
	return int64(math.Trunc(v))
}

// formatCalc 让整数结果不带小数点，其余按最短可读形式输出。
func formatCalc(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case v == math.Trunc(v) && math.Abs(v) < 1e15:
		return strconv.FormatInt(int64(v), 10)
	default:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
}
