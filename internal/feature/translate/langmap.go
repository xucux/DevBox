package translate

import "strings"

// LangCode 是本功能内部的语种标识。
//
// 不叫 Lang：kit.Lang 已经是「界面语言」（zh-CN / en-US），两个概念混用会让
// 「切换界面语言」被误当成「切换翻译语种」。
type LangCode string

const (
	LangAuto LangCode = "auto"
	LangZH   LangCode = "zh"
	LangZHTW LangCode = "zhTW"
	LangEN   LangCode = "en"
	LangJA   LangCode = "ja"
	LangKO   LangCode = "ko"
	LangFR   LangCode = "fr"
	LangDE   LangCode = "de"
	LangES   LangCode = "es"
	LangPT   LangCode = "pt"
	LangRU   LangCode = "ru"
	LangIT   LangCode = "it"
	LangAR   LangCode = "ar"
	LangTH   LangCode = "th"
	LangVI   LangCode = "vi"
	LangID   LangCode = "id"
	LangMS   LangCode = "ms"
	LangTR   LangCode = "tr"
	LangNL   LangCode = "nl"
	LangPL   LangCode = "pl"
	LangHI   LangCode = "hi"
)

// langOrder 是界面上语种下拉的顺序：先高频，再按字母。
//
// auto 只该出现在源语言侧（目标语言没有「自动」）；调用方自己按位置过滤。
var langOrder = []LangCode{
	LangAuto, LangZH, LangZHTW, LangEN, LangJA, LangKO,
	LangDE, LangFR, LangES, LangPT, LangRU, LangIT,
	LangNL, LangPL, LangTR, LangAR, LangTH, LangVI, LangID, LangMS, LangHI,
}

// LangCodes 返回语种下拉的展示顺序（含 auto）。
func LangCodes() []LangCode {
	out := make([]LangCode, len(langOrder))
	copy(out, langOrder)
	return out
}

// ParseLangCode 把配置/界面里的字符串归一化成受支持的语种；未知值返回 LangAuto。
func ParseLangCode(raw string) LangCode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "auto", "":
		return LangAuto
	case "zh", "zh-cn", "zh_cn", "zh-hans":
		return LangZH
	case "zhtw", "zh-tw", "zh_tw", "zh-hant":
		return LangZHTW
	case "en", "en-us", "en_us", "en-gb":
		return LangEN
	case "ja", "jp":
		return LangJA
	case "ko", "kr":
		return LangKO
	case "fr":
		return LangFR
	case "de":
		return LangDE
	case "es":
		return LangES
	case "pt", "pt-pt", "pt-br":
		return LangPT
	case "ru":
		return LangRU
	case "it":
		return LangIT
	case "ar":
		return LangAR
	case "th":
		return LangTH
	case "vi":
		return LangVI
	case "id":
		return LangID
	case "ms":
		return LangMS
	case "tr":
		return LangTR
	case "nl":
		return LangNL
	case "pl":
		return LangPL
	case "hi":
		return LangHI
	}
	return LangAuto
}

// LabelKey 返回语种名的词典键（如 translate.lang.zhTW）。
func (c LangCode) LabelKey() string { return "translate.lang." + string(c) }

// 下面三张表是**唯一**的码值来源。表里没有的语种即「该引擎不支持」，
// 界面据此灰显，绝不再退化成空串发给服务端（空串会被当成「自动」，静默翻错）。
//
// 注意三家的差异：
//   - 腾讯云的日/韩是 jp / kr（不是 ja / ko）；
//   - DeepL 没有 "auto" 字面值，自动检测靠**不传 source_lang**，所以 LangAuto 映射成空串；
//   - DeepL 的中文只有 ZH，区分不了简繁。
var aliyunLang = map[LangCode]string{
	LangAuto: "auto",
	LangZH:   "zh",
	LangZHTW: "zh-tw",
	LangEN:   "en",
	LangJA:   "ja",
	LangKO:   "ko",
	LangFR:   "fr",
	LangDE:   "de",
	LangES:   "es",
	LangPT:   "pt",
	LangRU:   "ru",
	LangIT:   "it",
	LangAR:   "ar",
	LangTH:   "th",
	LangVI:   "vi",
	LangID:   "id",
	LangMS:   "ms",
	LangTR:   "tr",
	LangNL:   "nl",
	LangPL:   "pl",
	LangHI:   "hi",
}

var tencentLang = map[LangCode]string{
	LangAuto: "auto",
	LangZH:   "zh",
	LangEN:   "en",
	LangJA:   "jp",
	LangKO:   "kr",
	LangFR:   "fr",
	LangDE:   "de",
	LangES:   "es",
	LangPT:   "pt",
	LangRU:   "ru",
	LangIT:   "it",
	LangTH:   "th",
	LangVI:   "vi",
	LangID:   "id",
	LangMS:   "ms",
	LangTR:   "tr",
}

var deeplLang = map[LangCode]string{
	// 空串 =「协议层不传这个字段」，即 DeepL 的自动检测。
	LangAuto: "",
	LangZH:   "ZH",
	LangEN:   "EN",
	LangJA:   "JA",
	LangKO:   "KO",
	LangFR:   "FR",
	LangDE:   "DE",
	LangES:   "ES",
	LangPT:   "PT",
	LangRU:   "RU",
	LangIT:   "IT",
	LangNL:   "NL",
	LangPL:   "PL",
}

// engineLangTable 返回某个引擎的码表。
func engineLangTable(id EngineID) map[LangCode]string {
	switch id {
	case EngineTencent:
		return tencentLang
	case EngineDeepL:
		return deeplLang
	default:
		return aliyunLang
	}
}

// LangSupported 判断引擎是否支持该语种。
//
// 自动检测三家都支持（DeepL 靠省略字段实现），所以 LangAuto 恒为 true。
func LangSupported(id EngineID, c LangCode) bool {
	if c == LangAuto {
		return true
	}
	_, ok := engineLangTable(id)[c]
	return ok
}

// LangCodeFor 返回该引擎协议里要发的码值。
//
// code == "" 且 ok == true 只有一种情况：DeepL 的 LangAuto——调用方应**不传**该字段。
// ok == false 表示不支持，调用方必须报错或灰显，不能拿空串顶上。
func LangCodeFor(id EngineID, c LangCode) (string, bool) {
	code, ok := engineLangTable(id)[c]
	return code, ok
}

// DetectLang 把引擎回报的源语种换回内部码。
//
// 三家回报的写法各不相同：阿里云小写（zh-tw）、腾讯云 jp/kr、DeepL 大写（EN、ZH）。
// 认不出来的返回 LangAuto，界面就不显示「自动识别为…」。
func DetectLang(_ EngineID, raw string) LangCode {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return LangAuto
	}
	return ParseLangCode(value)
}
