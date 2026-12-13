package translate

import (
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// 外部字符串 → 内部语种：大小写、连字符、厂商别名都要认。
func TestParseLangCode(t *testing.T) {
	cases := map[string]LangCode{
		"":        LangAuto,
		"auto":    LangAuto,
		"zh-CN":   LangZH,
		"zh":      LangZH,
		"zh-TW":   LangZHTW,
		"zhTW":    LangZHTW,
		"EN-us":   LangEN,
		"jp":      LangJA, // 腾讯云写法
		"kr":      LangKO, // 腾讯云写法
		"ja":      LangJA,
		"pt-BR":   LangPT,
		"  de  ":  LangDE,
		"klingon": LangAuto,
		"Chinese": LangAuto, // 只认码值，不认自然语言名
	}
	for in, want := range cases {
		if got := ParseLangCode(in); got != want {
			t.Fatalf("ParseLangCode(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// 「不支持」必须是显式的：界面据此灰显，绝不退化成空串发出去。
func TestLangSupportedPerEngine(t *testing.T) {
	cases := []struct {
		engine EngineID
		code   LangCode
		want   bool
	}{
		{EngineAliyun, LangAuto, true},
		{EngineAliyun, LangZHTW, true},
		{EngineAliyun, LangHI, true},
		{EngineTencent, LangAuto, true},
		{EngineTencent, LangJA, true},
		{EngineTencent, LangZHTW, false}, // 腾讯 P0 不接繁体
		{EngineTencent, LangHI, false},
		{EngineDeepL, LangAuto, true},
		{EngineDeepL, LangZHTW, false}, // DeepL 的 ZH 不区分简繁
		{EngineDeepL, LangAR, false},
	}
	for _, tc := range cases {
		if got := LangSupported(tc.engine, tc.code); got != tc.want {
			t.Fatalf("LangSupported(%s, %s) = %v，期望 %v", tc.engine, tc.code, got, tc.want)
		}
	}
}

// 三家码表的差异点：腾讯云的日/韩是 jp/kr，DeepL 的自动检测是「不传字段」。
func TestLangCodeForVendorQuirks(t *testing.T) {
	if code, ok := LangCodeFor(EngineTencent, LangJA); !ok || code != "jp" {
		t.Fatalf("腾讯云日语应为 jp，得到 %q / %v", code, ok)
	}
	if code, ok := LangCodeFor(EngineTencent, LangKO); !ok || code != "kr" {
		t.Fatalf("腾讯云韩语应为 kr，得到 %q / %v", code, ok)
	}
	if code, ok := LangCodeFor(EngineDeepL, LangAuto); !ok || code != "" {
		t.Fatalf("DeepL 自动检测应为空码值（省略字段），得到 %q / %v", code, ok)
	}
	if _, ok := LangCodeFor(EngineDeepL, LangZHTW); ok {
		t.Fatal("DeepL 不应声称支持繁体")
	}
	if code, ok := LangCodeFor(EngineAliyun, LangZHTW); !ok || code != "zh-tw" {
		t.Fatalf("阿里云繁体应为 zh-tw，得到 %q / %v", code, ok)
	}
}

// 码表的自洽性：支持项不能有空值；非空码值必须能反解回同一个语种。
//
// 这条能挡住最典型的手抄错误：给 tencentLang 写了 "ja"（服务端只认 jp），
// 或者给 deeplLang 写了 "zh-CN"（服务端只认 ZH）。
func TestLangTablesAreConsistent(t *testing.T) {
	for _, id := range EngineIDs() {
		table := engineLangTable(id)
		for _, code := range LangCodes() {
			value, ok := table[code]
			if !ok {
				if code == LangAuto {
					t.Fatalf("%s 必须支持自动检测", id)
				}
				continue
			}
			if code == LangAuto {
				// 只有 DeepL 用空串表示「省略字段」，其余必须显式发 auto。
				if id != EngineDeepL && value == "" {
					t.Fatalf("%s 的 auto 码值不能为空", id)
				}
				continue
			}
			if value == "" {
				t.Fatalf("%s 的 %s 码值为空", id, code)
			}
			if got := DetectLang(id, value); got != code {
				t.Fatalf("%s 的 %s → %q 反解成了 %q", id, code, value, got)
			}
		}
	}
}

func TestDetectLangEmpty(t *testing.T) {
	for _, id := range EngineIDs() {
		if got := DetectLang(id, "  "); got != LangAuto {
			t.Fatalf("%s 空语种应为 auto，得到 %q", id, got)
		}
	}
	if got := DetectLang(EngineDeepL, "EN"); got != LangEN {
		t.Fatalf("DeepL 大写码未归一化: %q", got)
	}
	if got := DetectLang(EngineAliyun, "zh-tw"); got != LangZHTW {
		t.Fatalf("阿里云繁体码未归一化: %q", got)
	}
}

// 词典完整性：引擎名、每个语种名、每个错误码键在中英两套词典里都要存在。
//
// 漏一个键时界面会直接显示键名（kit.I18n 的契约），在翻译页上非常刺眼。
func TestI18nKeysExist(t *testing.T) {
	errKeys := []string{
		"translate.err.empty", "translate.err.lang", "translate.err.notConfigured",
		"translate.err.timeout", "translate.err.canceled", "translate.err.network",
		"translate.err.http", "translate.err.badResponse", "translate.err.rate",
		"translate.err.aliyun.invalidKey", "translate.err.aliyun.signature",
		"translate.err.aliyun.forbidden", "translate.err.aliyun.unknown",
		"translate.err.tencent.auth", "translate.err.tencent.unregistered",
		"translate.err.tencent.noFreeAmount", "translate.err.tencent.isolated",
		"translate.err.tencent.tooLong", "translate.err.tencent.unknown",
		"translate.err.deepl.key", "translate.err.deepl.quota", "translate.err.deepl.request",
	}
	for _, lang := range kit.Langs() {
		i18n, err := kit.NewI18n(lang)
		if err != nil {
			t.Fatalf("加载词典 %s 失败: %v", lang, err)
		}
		for _, id := range EngineIDs() {
			key := "translate.engine." + string(id)
			if got := i18n.T(key); got == key {
				t.Fatalf("%s 缺少 %s", lang, key)
			}
		}
		for _, code := range LangCodes() {
			key := code.LabelKey()
			if got := i18n.T(key); got == key {
				t.Fatalf("%s 缺少 %s", lang, key)
			}
		}
		for _, key := range errKeys {
			if got := i18n.T(key); got == key {
				t.Fatalf("%s 缺少 %s", lang, key)
			}
		}
	}
}
