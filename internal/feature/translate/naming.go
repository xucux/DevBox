package translate

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Purpose 是变量/标识符的用途，决定推荐哪种命名风格。
type Purpose string

const (
	PurposeField    Purpose = "field"
	PurposeMethod   Purpose = "method"
	PurposeClass    Purpose = "class"
	PurposeConstant Purpose = "constant"
	PurposeTable    Purpose = "table"
)

// PurposeLabels 是界面上的用途顺序。
func Purposes() []Purpose {
	return []Purpose{PurposeField, PurposeMethod, PurposeClass, PurposeConstant, PurposeTable}
}

// 五种命名风格（顺序即结果表的顺序）。
const (
	StyleCamel    = "camelCase"
	StylePascal   = "PascalCase"
	StyleSnake    = "snake_case"
	StyleConstant = "CONSTANT_CASE"
	StyleKebab    = "kebab-case"
)

// Severity 是校验结果的级别。
type Severity string

const (
	SeverityWarn  Severity = "warn"
	SeverityError Severity = "error"
)

// NamingIssue 是一条校验结果。Word 是命中的词（关键字名、JDK 类名），供文案占位。
type NamingIssue struct {
	Severity Severity
	Key      string
	Word     string
}

// NamingItem 是一种风格的候选名字。
type NamingItem struct {
	Style       string
	Value       string
	Recommended bool
	Issues      []NamingIssue
}

// NamingResult 是取名页要展示的全部内容。
type NamingResult struct {
	// Phrase 是归一化后的英文短语（分词用）；为空表示没东西可取名。
	Phrase   string
	Words    []string
	Items    []NamingItem
	Warnings []NamingIssue // 与具体名字无关的提示（如方法建议动词开头）
}

// Empty 报告这次没有产出任何候选。
func (r NamingResult) Empty() bool { return len(r.Items) == 0 }

// Recommended 返回推荐项（按用途）。
func (r NamingResult) Recommended() (NamingItem, bool) {
	for _, it := range r.Items {
		if it.Recommended {
			return it, true
		}
	}
	return NamingItem{}, false
}

// BuildNames 把英文短语整理成五种候选标识符。
//
// 纯本地规则：词形与单复数交给引擎，这里只做切分、大小写与校验
// （本地猜词形比不猜更容易出错）。
func BuildNames(phrase string, purpose Purpose, boolean bool) NamingResult {
	words := tokenizePhrase(phrase)
	if len(words) == 0 {
		return NamingResult{}
	}
	// 分词后还可能剩下非 ASCII（引擎没翻干净）：直接告诉用户，别生成乱码标识符。
	for _, w := range words {
		if !isASCIIWord(w) {
			return NamingResult{Words: words, Warnings: []NamingIssue{{
				Severity: SeverityError, Key: "translate.naming.err.notEnglish",
			}}}
		}
	}

	res := NamingResult{Phrase: strings.Join(words, " "), Words: words}
	values := map[string]string{
		StyleCamel:    camel(words),
		StylePascal:   pascal(words),
		StyleSnake:    strings.Join(words, "_"),
		StyleConstant: strings.ToUpper(strings.Join(words, "_")),
		StyleKebab:    strings.Join(words, "-"),
	}
	if boolean {
		values[StyleCamel] = booleanName(words)
	}

	rec := recommendedStyle(purpose)
	styles := []string{StyleCamel, StylePascal, StyleSnake, StyleConstant, StyleKebab}
	for _, style := range styles {
		value := values[style]
		item := NamingItem{Style: style, Value: value, Recommended: style == rec}
		item.Issues = checkIdentifier(value)
		res.Items = append(res.Items, item)
	}

	if purpose == PurposeMethod && !startsVerb(words[0]) {
		res.Warnings = append(res.Warnings, NamingIssue{
			Severity: SeverityWarn, Key: "translate.naming.warn.methodVerb",
		})
	}
	return res
}

// recommendedStyle 返回用途对应的推荐风格。
func recommendedStyle(p Purpose) string {
	switch p {
	case PurposeClass:
		return StylePascal
	case PurposeConstant:
		return StyleConstant
	case PurposeTable:
		return StyleSnake
	default:
		return StyleCamel
	}
}

// tokenizePhrase 把短语切成小写词。
//
// 处理：分隔符（空白、- _ / . , : 等）、驼峰边界、数字边界、去掉停用词。
// 全大写的缩写（HTTP、JSON）保持整体，不当成两个词。
func tokenizePhrase(phrase string) []string {
	var b strings.Builder
	runes := []rune(strings.TrimSpace(phrase))
	for i, r := range runes {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			// 驼峰/数字边界：aB、a1、1a；以及 「JSONParser」里的 N→P（前一个是全大写、后一个是小写）。
			if i > 0 && b.Len() > 0 {
				prev := runes[i-1]
				if boundary(prev, r, nextRune(runes, i)) {
					b.WriteByte(' ')
				}
			}
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}

	fields := strings.Fields(b.String())
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		lower := strings.ToLower(f)
		if isStopWord(lower) && len(fields) > 1 {
			continue
		}
		out = append(out, lower)
	}
	return out
}

// boundary 判断两个字符之间是不是词边界（用于切驼峰与数字）。
func boundary(prev, cur, next rune) bool {
	switch {
	case unicode.IsUpper(cur) && (unicode.IsLower(prev) || unicode.IsDigit(prev)):
		return true
	case unicode.IsUpper(cur) && unicode.IsUpper(prev) && next != 0 && unicode.IsLower(next):
		// HTTPServer → HTTP|Server：大写串后面接小写时，在最后一个大写前切。
		return true
	case unicode.IsDigit(cur) != unicode.IsDigit(prev):
		// a1 → a|1，1a → 1|a
		return true
	}
	return false
}

func nextRune(runes []rune, i int) rune {
	if i+1 < len(runes) {
		return runes[i+1]
	}
	return 0
}

// isStopWord 是会被丢掉的虚词。
func isStopWord(w string) bool {
	switch w {
	case "a", "an", "the", "of", "for", "to", "in", "on", "with", "and", "or":
		return true
	}
	return false
}

// isASCIIWord 判断分词结果是否只含 ASCII 字母数字。
func isASCIIWord(w string) bool {
	for _, r := range w {
		if r > unicode.MaxASCII {
			return false
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

// camel 生成 camelCase。首词全是数字时直接拼接（无法小写）。
func camel(words []string) string {
	if len(words) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(words[0])
	for _, w := range words[1:] {
		b.WriteString(capitalize(w))
	}
	return b.String()
}

// pascal 生成 PascalCase。
func pascal(words []string) string {
	var b strings.Builder
	for _, w := range words {
		b.WriteString(capitalize(w))
	}
	return b.String()
}

// booleanName 生成布尔字段名：不在 is/has/can/should 开头时补 is 前缀。
func booleanName(words []string) string {
	switch words[0] {
	case "is", "has", "can", "should", "was", "did":
		return camel(words)
	}
	return camel(append([]string{"is"}, words...))
}

// capitalize 把词首字母大写，其余保持（词已小写）。
func capitalize(w string) string {
	if w == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(w)
	return string(unicode.ToUpper(r)) + w[size:]
}

// startsVerb 判断首词是不是常用动词（只做提示，不自动补动词）。
func startsVerb(w string) bool {
	switch w {
	case "get", "set", "create", "update", "delete", "remove", "add", "load", "save",
		"find", "list", "build", "parse", "format", "render", "check", "ensure",
		"apply", "handle", "fetch", "send", "open", "close", "start", "stop",
		"run", "exec", "validate", "convert", "resolve", "register", "sync",
		"retry", "submit", "cancel", "clear", "reset", "count", "is", "has", "can":
		return true
	}
	return false
}

// checkIdentifier 校验一个候选名字。
func checkIdentifier(name string) []NamingIssue {
	if name == "" {
		return []NamingIssue{{Severity: SeverityError, Key: "translate.naming.err.empty"}}
	}
	var issues []NamingIssue
	// Java 区分大小写：只有全小写的 class 才是关键字，Class 是合法标识符
	// （它撞的是 java.lang.Class，走下面的同名提示）。
	if javaKeywords[name] {
		issues = append(issues, NamingIssue{Severity: SeverityError, Key: "translate.naming.err.keyword", Word: name})
	}
	if jdkNames[name] {
		issues = append(issues, NamingIssue{Severity: SeverityWarn, Key: "translate.naming.warn.jdk", Word: name})
	}
	if len([]rune(name)) > 32 {
		issues = append(issues, NamingIssue{Severity: SeverityWarn, Key: "translate.naming.warn.long"})
	}
	first, _ := utf8.DecodeRuneInString(name)
	if unicode.IsDigit(first) || first == '-' || first == '_' {
		issues = append(issues, NamingIssue{Severity: SeverityError, Key: "translate.naming.err.invalid"})
	}
	return issues
}

// javaKeywords 是 Java 的关键字与字面量（大小写敏感，但这里按小写比较：
// 「Class」不是关键字，只有全小写的 class 才是，比对时看原样）。
var javaKeywords = func() map[string]bool {
	list := []string{
		"abstract", "assert", "boolean", "break", "byte", "case", "catch", "char",
		"class", "const", "continue", "default", "do", "double", "else", "enum",
		"extends", "final", "finally", "float", "for", "goto", "if", "implements",
		"import", "instanceof", "int", "interface", "long", "native", "new", "package",
		"private", "protected", "public", "return", "short", "static", "strictfp",
		"super", "switch", "synchronized", "this", "throw", "throws", "transient",
		"try", "void", "volatile", "while", "true", "false", "null", "_",
	}
	m := make(map[string]bool, len(list))
	for _, w := range list {
		m[w] = true
	}
	return m
}()

// jdkNames 是 java.lang 里最容易被取成类名的那些（只提示，不拦）。
var jdkNames = func() map[string]bool {
	list := []string{
		"Object", "Class", "String", "System", "Thread", "Runnable", "Runtime",
		"Math", "Number", "Integer", "Long", "Short", "Byte", "Float", "Double",
		"Boolean", "Character", "Void", "Enum", "Record", "Iterable", "Exception",
		"Error", "Throwable", "StringBuilder", "StringBuffer", "ClassLoader",
		"Process", "Package", "Module",
	}
	m := make(map[string]bool, len(list))
	for _, w := range list {
		m[w] = true
	}
	return m
}()

// IsJavaKeyword 暴露给界面做「关键字」提示（大小写敏感：Class 不算关键字）。
func IsJavaKeyword(name string) bool { return javaKeywords[name] }

// hasHan 判断字符串里有没有汉字（决定要不要先调引擎）。
func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// CleanPhrase 清理引擎返回的短语：去掉首尾标点/引号，把换行压成空格。
//
// 引擎偶尔会把句号或引号一起带回来，直接分词会多出一个空词。
func CleanPhrase(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "。．.，,；;：:!?！？\"'“”‘’()（）[]【】")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// phraseWords / phraseChars 给校验行用的两个计数。
func phraseStats(phrase string) (words, chars int) {
	words = len(tokenizePhrase(phrase))
	chars = len([]rune(strings.Join(tokenizePhrase(phrase), "")))
	return words, chars
}
