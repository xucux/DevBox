package tools

import (
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/vivaui/viva/ui"
)

// bases36 是 Select 里可选的全部进制（2~36）。
var bases36 = func() []int {
	out := make([]int, 0, 35)
	for b := 2; b <= 36; b++ {
		out = append(out, b)
	}
	return out
}()

// commonBases 是进制转换页固定输出的几档。
var commonBases = []int{2, 8, 10, 16, 36}

// baseState 是进制转换的状态。
type baseState struct {
	input  string
	from   int
	output string
	err    string
}

// baseView 是进制转换：输入值 + 源进制 → 同时给出 2/8/10/16/36。
func (f *Feature) baseView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.base.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.base.from")).FontSize(11).Muted()
		ui.Select(c, &f.base.from, bases36, intLabel)
		ui.TextField(c, &f.base.input, "", i18n.T("tools.base.placeholder")).FillWidth().Grow(1).Mono()
		if ui.Button(c, i18n.T("tools.convert")).Clicked() {
			f.runBase()
		}
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Clicked() {
			f.copyText(f.base.output, &f.base.err)
		}
	})

	ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
	ui.TextArea(c, &f.base.output, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// runBase 换算当前输入。
func (f *Feature) runBase() {
	if strings.TrimSpace(f.base.input) == "" {
		f.base.output, f.base.err = "", ""
		f.invalidate()
		return
	}
	out, err := convertToBases(f.base.input, f.base.from)
	if err != nil {
		f.base.output = ""
		f.base.err = err.Error()
		f.invalidate()
		return
	}
	f.base.output = out
	f.base.err = ""
	f.invalidate()
}

// convertToBases 把一个数按常见进制逐行输出。
func convertToBases(s string, from int) (string, error) {
	if from < 2 || from > 36 {
		return "", errors.New("源进制必须在 2~36 之间")
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "")
	if s == "" {
		return "", errors.New("输入为空")
	}
	n, ok := new(big.Int).SetString(strings.ToUpper(s), from)
	if !ok {
		return "", fmt.Errorf("不是合法的 %d 进制数", from)
	}
	var b strings.Builder
	for _, base := range commonBases {
		fmt.Fprintf(&b, "%2d  %s\n", base, strings.ToUpper(n.Text(base)))
	}
	return b.String(), nil
}
