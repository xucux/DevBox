package tools

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/vivaui/viva/ui"
)

// ambiguousChars 是容易被看错的字符，勾选「排除易混」时从所有字符池里剔除。
const ambiguousChars = "0O1lI|"

// passwordClasses 是一次生成使用的字符类。
type passwordClasses struct {
	Upper   bool
	Lower   bool
	Digits  bool
	Symbols bool
	Exclude bool
}

// passwordState 是密码生成器的状态。
type passwordState struct {
	length  int
	count   int
	upper   bool
	lower   bool
	digits  bool
	symbols bool
	exclude bool

	items []string
	err   string
}

// passwordView 是密码生成器。
func (f *Feature) passwordView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.pass.err)

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.pass.length")).FontSize(11).Muted()
		ui.Select(c, &f.pass.length, []int{8, 12, 16, 20, 24, 32, 48, 64}, intLabel)
		ui.Text(c, i18n.T("tools.pass.count")).FontSize(11).Muted()
		ui.Choice(c, &f.pass.count, []int{1, 5}, intLabel)
		if ui.Button(c, i18n.T("tools.pass.generate")).Clicked() {
			f.runPassword()
		}
		if ui.Button(c, i18n.T("tools.copyAll")).Ghost().Small().Clicked() {
			f.copyText(uuidAll(f.pass.items), &f.pass.err)
		}
		ui.Spacer(c)
		ui.Text(c, f.passwordStrengthText()).FontSize(11).Muted()
	})

	ui.Row(c).FillWidth().Gap(14).Items(ui.Center).Children(func() {
		ui.Checkbox(c, &f.pass.upper, i18n.T("tools.pass.upper"))
		ui.Checkbox(c, &f.pass.lower, i18n.T("tools.pass.lower"))
		ui.Checkbox(c, &f.pass.digits, i18n.T("tools.pass.digits"))
		ui.Checkbox(c, &f.pass.symbols, i18n.T("tools.pass.symbols"))
		ui.Checkbox(c, &f.pass.exclude, i18n.T("tools.pass.exclude"))
	})

	if len(f.pass.items) == 0 {
		ui.Text(c, i18n.T("tools.pass.empty")).FontSize(11).Muted()
		return
	}

	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		for i := range f.pass.items {
			cc := c.KeyInt(7000 + i)
			item := f.pass.items[i]
			ui.Row(cc).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(cc, item).Mono().FontSize(13)
				ui.Spacer(cc)
				if ui.Button(cc, i18n.T("tools.copy")).Ghost().Small().Clicked() {
					f.copyText(item, &f.pass.err)
				}
			})
		}
	})
}

// runPassword 按当前选项生成。
func (f *Feature) runPassword() {
	classes := passwordClasses{
		Upper:   f.pass.upper,
		Lower:   f.pass.lower,
		Digits:  f.pass.digits,
		Symbols: f.pass.symbols,
		Exclude: f.pass.exclude,
	}
	items := make([]string, 0, f.pass.count)
	for range f.pass.count {
		item, err := generatePassword(f.pass.length, classes)
		if err != nil {
			f.pass.items = nil
			f.pass.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.pass.failed"), err)
			f.invalidate()
			return
		}
		items = append(items, item)
	}
	f.pass.items = items
	f.pass.err = ""
	f.invalidate()
}

// passwordStrengthText 用池大小与长度估算熵，给出弱/中/强。
func (f *Feature) passwordStrengthText() string {
	size := f.passwordPoolSize()
	if size == 0 {
		return ""
	}
	bits := float64(f.pass.length) * math.Log2(float64(size))
	label := f.deps.I18n.T("tools.pass.weak")
	switch {
	case bits >= 70:
		label = f.deps.I18n.T("tools.pass.strong")
	case bits >= 40:
		label = f.deps.I18n.T("tools.pass.medium")
	}
	return fmt.Sprintf("%s · %.0f bit", label, bits)
}

// passwordPoolSize 返回当前字符池的总大小。
func (f *Feature) passwordPoolSize() int {
	pools := passwordPools(passwordClasses{
		Upper:   f.pass.upper,
		Lower:   f.pass.lower,
		Digits:  f.pass.digits,
		Symbols: f.pass.symbols,
		Exclude: f.pass.exclude,
	})
	size := 0
	for _, pool := range pools {
		size += len(pool)
	}
	return size
}

// passwordPools 返回勾选且非空的字符池。
func passwordPools(classes passwordClasses) []string {
	defs := []struct {
		on   bool
		text string
	}{
		{classes.Upper, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"},
		{classes.Lower, "abcdefghijklmnopqrstuvwxyz"},
		{classes.Digits, "0123456789"},
		{classes.Symbols, "!@#$%^&*()-_=+[]{};:,.?/"},
	}
	var pools []string
	for _, def := range defs {
		if !def.on {
			continue
		}
		pool := def.text
		if classes.Exclude {
			pool = removeChars(pool, ambiguousChars)
		}
		if pool != "" {
			pools = append(pools, pool)
		}
	}
	return pools
}

// removeChars 从 s 里删掉 chars 中出现的字符。
func removeChars(s, chars string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if !stringsContainsRune(chars, r) {
			out = append(out, r)
		}
	}
	return string(out)
}

func stringsContainsRune(s string, want rune) bool {
	for _, r := range s {
		if r == want {
			return true
		}
	}
	return false
}

// generatePassword 生成满足选项的密码：每个字符类至少一个，最后洗牌。
func generatePassword(length int, classes passwordClasses) (string, error) {
	if length < 4 || length > 128 {
		return "", errors.New("长度需在 4~128 之间")
	}
	pools := passwordPools(classes)
	if len(pools) == 0 {
		return "", errors.New("至少选择一种字符类")
	}

	total := ""
	for _, pool := range pools {
		total += pool
	}
	out := make([]byte, 0, length)
	for _, pool := range pools {
		if len(out) >= length {
			break
		}
		index, err := randIndex(len(pool))
		if err != nil {
			return "", err
		}
		out = append(out, pool[index])
	}
	for len(out) < length {
		index, err := randIndex(len(total))
		if err != nil {
			return "", err
		}
		out = append(out, total[index])
	}

	// Fisher-Yates 洗牌，避免「每个字符类一个」出现在固定前缀。
	for i := len(out) - 1; i > 0; i-- {
		j, err := randIndex(i + 1)
		if err != nil {
			return "", err
		}
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}

// randIndex 返回 [0, n) 的密码学随机数。
func randIndex(n int) (int, error) {
	if n <= 0 {
		return 0, errors.New("字符池为空")
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}
