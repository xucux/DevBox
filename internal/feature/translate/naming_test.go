package translate

import (
	"strings"
	"testing"
)

func TestTokenizePhrase(t *testing.T) {
	cases := map[string][]string{
		"user login failure count": {"user", "login", "failure", "count"},
		"order-item":               {"order", "item"},
		"HTTP Server":              {"http", "server"},
		"HTTPServer":               {"http", "server"},
		"the number of retries":    {"number", "retries"},
		"parse2Json":               {"parse", "2", "json"},
		"  mixed_Case/value ":      {"mixed", "case", "value"},
		"":                         nil,
		"!!!":                      nil,
	}
	for in, want := range cases {
		got := tokenizePhrase(in)
		if len(got) != len(want) {
			t.Fatalf("tokenize(%q) = %v，期望 %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("tokenize(%q) = %v，期望 %v", in, got, want)
			}
		}
	}
}

// 五种风格都要对，且用途决定推荐项。
func TestBuildNamesStyles(t *testing.T) {
	res := BuildNames("user login failure count", PurposeField, false)
	if len(res.Items) != 5 {
		t.Fatalf("应有 5 种风格，实际 %d", len(res.Items))
	}
	want := map[string]string{
		StyleCamel:    "userLoginFailureCount",
		StylePascal:   "UserLoginFailureCount",
		StyleSnake:    "user_login_failure_count",
		StyleConstant: "USER_LOGIN_FAILURE_COUNT",
		StyleKebab:    "user-login-failure-count",
	}
	for _, it := range res.Items {
		if it.Value != want[it.Style] {
			t.Fatalf("%s = %q，期望 %q", it.Style, it.Value, want[it.Style])
		}
		if it.Recommended != (it.Style == StyleCamel) {
			t.Fatalf("字段应推荐 camelCase，实际推荐 %s", it.Style)
		}
	}

	cases := map[Purpose]string{
		PurposeMethod:   StyleCamel,
		PurposeClass:    StylePascal,
		PurposeConstant: StyleConstant,
		PurposeTable:    StyleSnake,
	}
	for p, style := range cases {
		rec, ok := BuildNames("order item", p, false).Recommended()
		if !ok || rec.Style != style {
			t.Fatalf("%s 应推荐 %s，实际 %s", p, style, rec.Style)
		}
	}
}

// 布尔字段自动加 is；已经有 is/has 开头就不重复加。
func TestBuildNamesBoolean(t *testing.T) {
	res := BuildNames("login failed", PurposeField, true)
	if got := itemValue(res, StyleCamel); got != "isLoginFailed" {
		t.Fatalf("布尔字段应为 isLoginFailed，实际 %q", got)
	}
	res = BuildNames("has permission", PurposeField, true)
	if got := itemValue(res, StyleCamel); got != "hasPermission" {
		t.Fatalf("已有 has 前缀不该重复加: %q", got)
	}
	// 关掉开关要回到普通 camelCase。
	if got := itemValue(BuildNames("login failed", PurposeField, false), StyleCamel); got != "loginFailed" {
		t.Fatalf("非布尔应为 loginFailed，实际 %q", got)
	}
}

// 关键字、JDK 同名、超长、非法首字符各有对应提示，级别不能混。
func TestBuildNamesIssues(t *testing.T) {
	// 全小写 int 是关键字。
	res := BuildNames("int", PurposeField, false)
	if !hasIssue(res, StyleCamel, "translate.naming.err.keyword", SeverityError) {
		t.Fatalf("int 应报关键字: %+v", res.Items)
	}

	// Class 不是关键字（大小写敏感），但撞 java.lang.Class。
	res = BuildNames("class", PurposeClass, false)
	if hasIssue(res, StylePascal, "translate.naming.err.keyword", SeverityError) {
		t.Fatal("Class 不该被当成关键字")
	}
	if !hasIssue(res, StylePascal, "translate.naming.warn.jdk", SeverityWarn) {
		t.Fatalf("Class 应提示与 java.lang 同名: %+v", res.Items)
	}

	// 超过 32 字符。
	long := strings.TrimSpace(strings.Repeat("extraordinarily ", 4) + "verbose name")
	res = BuildNames(long, PurposeField, false)
	if !hasIssue(res, StyleCamel, "translate.naming.warn.long", SeverityWarn) {
		t.Fatalf("超长应提示: %q", itemValue(res, StyleCamel))
	}

	// 数字开头不是合法标识符。
	res = BuildNames("2fa token", PurposeField, false)
	if !hasIssue(res, StyleCamel, "translate.naming.err.invalid", SeverityError) {
		t.Fatalf("数字开头应被拒绝: %+v", res.Items)
	}
}

// 中文没翻干净时直接报错，不生成乱码标识符。
func TestBuildNamesNonEnglish(t *testing.T) {
	res := BuildNames("user 登录", PurposeField, false)
	if !res.Empty() {
		t.Fatalf("不该生成候选: %+v", res.Items)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Key != "translate.naming.err.notEnglish" {
		t.Fatalf("应提示先翻成英文: %+v", res.Warnings)
	}
}

// 方法用途：首选词不是动词时给提示，但不改名字。
func TestBuildNamesMethodVerbHint(t *testing.T) {
	res := BuildNames("user login", PurposeMethod, false)
	if !hasWarning(res, "translate.naming.warn.methodVerb") {
		t.Fatalf("login 不是白名单动词，应提示: %+v", res.Warnings)
	}
	if got := itemValue(res, StyleCamel); got != "userLogin" {
		t.Fatalf("提示不该改名字: %q", got)
	}
	res = BuildNames("get user", PurposeMethod, false)
	if hasWarning(res, "translate.naming.warn.methodVerb") {
		t.Fatal("get 是动词，不该提示")
	}
}

// 空输入不产出候选。
func TestBuildNamesEmpty(t *testing.T) {
	if !BuildNames("   ", PurposeField, false).Empty() {
		t.Fatal("空白输入不该有候选")
	}
	if !BuildNames("!!!", PurposeField, false).Empty() {
		t.Fatal("只有标点不该有候选")
	}
}

// itemValue / hasIssue / hasWarning 是断言辅助。
func itemValue(res NamingResult, style string) string {
	for _, it := range res.Items {
		if it.Style == style {
			return it.Value
		}
	}
	return ""
}

func hasIssue(res NamingResult, style, key string, severity Severity) bool {
	for _, it := range res.Items {
		if it.Style != style {
			continue
		}
		for _, issue := range it.Issues {
			if issue.Key == key && issue.Severity == severity {
				return true
			}
		}
	}
	return false
}

func hasWarning(res NamingResult, key string) bool {
	for _, w := range res.Warnings {
		if w.Key == key {
			return true
		}
	}
	return false
}
