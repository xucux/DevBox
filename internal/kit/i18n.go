package kit

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/xucux/devbox/assets"
)

// Lang 是界面语言标识，取值与 assets/i18n 下的文件名一致。
type Lang string

const (
	LangZH Lang = "zh-CN"
	LangEN Lang = "en-US"
)

// Langs 是支持的语言，顺序即切换顺序。
func Langs() []Lang { return []Lang{LangZH, LangEN} }

// NormalizeLang 把外部输入（配置、系统 locale）归一化成受支持的语言。
func NormalizeLang(raw string) Lang {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "en", "en-us", "en_us":
		return LangEN
	case "zh", "zh-cn", "zh_cn", "zh-hans":
		return LangZH
	}
	return LangZH
}

// I18n 是扁平键词典。查不到的键返回键本身，便于在界面上直接发现漏翻。
//
// 词典在构造时一次性读入内存，切换语言只改当前语言，不影响已渲染的文本。
type I18n struct {
	lang Lang
	dict map[Lang]map[string]string
}

// NewI18n 读取内嵌词典并设定初始语言。
func NewI18n(lang Lang) (*I18n, error) {
	dict := make(map[Lang]map[string]string, len(Langs()))
	for _, l := range Langs() {
		path := fmt.Sprintf("i18n/%s.json", l)
		raw, err := assets.I18n.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取词典 %s 失败: %w", path, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("解析词典 %s 失败: %w", path, err)
		}
		dict[l] = m
	}
	return &I18n{lang: NormalizeLang(string(lang)), dict: dict}, nil
}

// Lang 返回当前语言。
func (i *I18n) Lang() Lang { return i.lang }

// SetLang 切换语言；未知语言回落中文。
func (i *I18n) SetLang(lang Lang) { i.lang = NormalizeLang(string(lang)) }

// Next 返回切换顺序里的下一个语言，供「语言」按钮循环使用。
func (i *I18n) Next() Lang {
	langs := Langs()
	for idx, l := range langs {
		if l == i.lang {
			return langs[(idx+1)%len(langs)]
		}
	}
	return langs[0]
}

// T 取词：当前语言 → 中文兜底 → 键本身。
func (i *I18n) T(key string) string {
	if text, ok := i.dict[i.lang][key]; ok && text != "" {
		return text
	}
	if text, ok := i.dict[LangZH][key]; ok && text != "" {
		return text
	}
	return key
}

// Tf 取词并替换 {name} 占位符：Tf("shell.planned", "stage", "P1")。
func (i *I18n) Tf(key string, pairs ...string) string {
	text := i.T(key)
	for idx := 0; idx+1 < len(pairs); idx += 2 {
		text = strings.ReplaceAll(text, "{"+pairs[idx]+"}", pairs[idx+1])
	}
	return text
}

// Missing 返回某语言相对中文缺失的键，用于 i18n 补键检查（P10）。
func (i *I18n) Missing(lang Lang) []string {
	base := i.dict[LangZH]
	other := i.dict[lang]
	var missing []string
	for key := range base {
		if _, ok := other[key]; !ok {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	return missing
}
