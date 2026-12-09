package tools

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/vivaui/viva/ui"
)

// regexMatchLimit 是单次测试最多列出的匹配数。
const regexMatchLimit = 500

// regexMatch 是一条匹配结果。
type regexMatch struct {
	Start, End int
	Text       string
	Groups     []string
}

// regexResult 是一次测试的结果。
type regexResult struct {
	Matches   []regexMatch
	Replaced  string
	Truncated bool
}

// regexFlags 是正则的编译选项。
type regexFlags struct {
	IgnoreCase bool
	Multiline  bool
	DotAll     bool
}

// regexState 是正则测试的状态。
type regexState struct {
	pattern     string
	text        string
	replacement string
	ignoreCase  bool
	multiline   bool
	dotall      bool

	matches   []regexMatch
	replaced  string
	truncated bool
	err       string
}

// regexView 是正则测试页。
func (f *Feature) regexView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.regex.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		field := ui.TextField(c, &f.regex.pattern, "", `(\w+)@(\w+)\.com`).
			FillWidth().Grow(1).Mono()
		if field.Submitted() {
			f.runRegex()
		}
		ui.Checkbox(c, &f.regex.ignoreCase, "i")
		ui.Checkbox(c, &f.regex.multiline, "m")
		ui.Checkbox(c, &f.regex.dotall, "s")
		if ui.Button(c, i18n.T("tools.regex.test")).Clicked() {
			f.runRegex()
		}
	})

	ui.Text(c, i18n.T("tools.regex.hint")).FontSize(10).Muted()

	ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.regex.text")).FontSize(11).Muted()
			ui.TextArea(c, &f.regex.text, "", i18n.T("tools.regex.textPlaceholder")).
				FillWidth().Grow(1).Mono()

			ui.Text(c, i18n.T("tools.regex.replacement")).FontSize(11).Muted()
			ui.TextField(c, &f.regex.replacement, "", "$1").FillWidth().Mono()

			ui.Text(c, i18n.T("tools.regex.replaced")).FontSize(11).Muted()
			ui.TextArea(c, &f.regex.replaced, "", "").FillWidth().Height(110).Mono().ReadOnly(true)
		})

		ui.Column(c).Width(340).FillHeight().Gap(6).Children(func() {
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.regex.matches")).FontSize(11).Muted()
				ui.Text(c, fmt.Sprintf("%d", len(f.regex.matches))).FontSize(10).Muted()
				if f.regex.truncated {
					ui.Text(c, i18n.Tf("tools.regex.truncated", "n", fmt.Sprintf("%d", regexMatchLimit))).
						FontSize(10).Muted()
				}
				ui.Spacer(c)
			})
			if len(f.regex.matches) == 0 {
				ui.Text(c, i18n.T("tools.regex.noMatch")).FontSize(11).Muted()
				return
			}
			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				for i := range f.regex.matches {
					cc := c.KeyInt(8000 + i)
					m := f.regex.matches[i]
					ui.Column(cc).FillWidth().Pad(6).Gap(2).Children(func() {
						ui.Text(cc, fmt.Sprintf("#%d [%d:%d] %q", i+1, m.Start, m.End, m.Text)).
							FontSize(11).Mono()
						for gi, group := range m.Groups {
							ui.Text(cc, fmt.Sprintf("$%d = %q", gi+1, group)).FontSize(10).Muted().Mono()
						}
					})
				}
			})
		})
	})
}

// runRegex 编译并测试当前正则。
func (f *Feature) runRegex() {
	result, err := testRegex(f.regex.pattern, f.regex.text, f.regex.replacement, regexFlags{
		IgnoreCase: f.regex.ignoreCase,
		Multiline:  f.regex.multiline,
		DotAll:     f.regex.dotall,
	})
	if err != nil {
		f.regex.matches, f.regex.replaced, f.regex.truncated = nil, "", false
		f.regex.err = err.Error()
		f.invalidate()
		return
	}
	f.regex.matches = result.Matches
	f.regex.replaced = result.Replaced
	f.regex.truncated = result.Truncated
	f.regex.err = ""
	f.invalidate()
}

// testRegex 用 Go RE2 执行匹配，并给出替换预览。
func testRegex(pattern, text, replacement string, flags regexFlags) (regexResult, error) {
	if strings.TrimSpace(pattern) == "" {
		return regexResult{}, errors.New("请输入正则表达式")
	}
	prefix := ""
	if flags.IgnoreCase {
		prefix += "(?i)"
	}
	if flags.Multiline {
		prefix += "(?m)"
	}
	if flags.DotAll {
		prefix += "(?s)"
	}
	re, err := regexp.Compile(prefix + pattern)
	if err != nil {
		return regexResult{}, fmt.Errorf("正则语法错误: %w", err)
	}

	indexes := re.FindAllStringSubmatchIndex(text, regexMatchLimit+1)
	result := regexResult{Truncated: len(indexes) > regexMatchLimit}
	if result.Truncated {
		indexes = indexes[:regexMatchLimit]
	}
	for _, idx := range indexes {
		m := regexMatch{Start: idx[0], End: idx[1]}
		if idx[0] >= 0 && idx[1] <= len(text) {
			m.Text = text[idx[0]:idx[1]]
		}
		for g := 2; g+1 < len(idx); g += 2 {
			if idx[g] < 0 || idx[g+1] < 0 {
				m.Groups = append(m.Groups, "")
				continue
			}
			m.Groups = append(m.Groups, text[idx[g]:idx[g+1]])
		}
		result.Matches = append(result.Matches, m)
	}
	if replacement != "" {
		result.Replaced = re.ReplaceAllString(text, replacement)
	}
	return result, nil
}
