package lanchat

import (
	"strings"
	"testing"
)

func TestIsStandardEmoji(t *testing.T) {
	ok := []rune{'😀', '🎉', '🔥', '❤', '✨', '✅', '⭐', '🚀'}
	for _, r := range ok {
		if !isStandardEmoji(r) {
			t.Fatalf("%q 应算标准 emoji", r)
		}
	}
	no := []rune{'A', '1', '中', '。', ' ', '\uFE0F'}
	for _, r := range no {
		if isStandardEmoji(r) {
			t.Fatalf("%q 不该算标准 emoji", r)
		}
	}
}

func TestSignatureIssue(t *testing.T) {
	if issue := signatureIssue(""); issue != "" {
		t.Fatalf("空签名允许: %q", issue)
	}
	if issue := signatureIssue("😀 今天也在写代码"); issue != "" {
		t.Fatalf("合法签名被拒: %q", issue)
	}
	if issue := signatureIssue("   😀 带空格开头  "); issue != "" {
		t.Fatalf("首尾空白应先去掉: %q", issue)
	}
	if issue := signatureIssue("今天也在写代码"); issue != "lanchat.signature.needEmoji" {
		t.Fatalf("没有 emoji 开头应提示: %q", issue)
	}
	if issue := signatureIssue("😀" + strings.Repeat("字", signatureMaxRunes)); issue != "lanchat.signature.tooLong" {
		t.Fatalf("超长应提示: %q", issue)
	}
}

func TestSignatureLeadAndBody(t *testing.T) {
	cases := []struct{ in, lead, body string }{
		{"😀 你好", "😀", "你好"},
		{"❤️ 热爱", "❤️", "热爱"}, // 变体选择符要一起取
		{"只有表情 😀", "", "只有表情 😀"},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := signatureLead(tc.in); got != tc.lead {
			t.Fatalf("lead(%q) = %q，想要 %q", tc.in, got, tc.lead)
		}
		if got := signatureBody(tc.in); got != tc.body {
			t.Fatalf("body(%q) = %q，想要 %q", tc.in, got, tc.body)
		}
	}
}

func TestApplySignatureEmojiReplacesLead(t *testing.T) {
	i18n := mustI18n(t)
	f, _ := newTestChatFeature(t, i18n)
	f.cfg.Signature = "😀 写代码"
	f.applySignatureEmoji("🔥")
	if f.cfg.Signature != "🔥 写代码" {
		t.Fatalf("换 emoji 后 = %q", f.cfg.Signature)
	}
	// 只有 emoji 没有正文：直接换成新的，不留空格。
	f.cfg.Signature = "😀"
	f.applySignatureEmoji("🎉")
	if f.cfg.Signature != "🎉" {
		t.Fatalf("纯 emoji 签名 = %q", f.cfg.Signature)
	}
	// 空签名：补在最前面。
	f.cfg.Signature = ""
	f.applySignatureEmoji("✨")
	if f.cfg.Signature != "✨" {
		t.Fatalf("空签名补 emoji = %q", f.cfg.Signature)
	}
}

func TestNormalizeSignatureTrimsAndCaps(t *testing.T) {
	if got := normalizeSignature("  😀 hi  "); got != "😀 hi" {
		t.Fatalf("trim 失败: %q", got)
	}
	long := "😀" + strings.Repeat("很", signatureMaxRunes+10)
	got := normalizeSignature(long)
	if runes := []rune(got); len(runes) != signatureMaxRunes {
		t.Fatalf("截断后长度 = %d，想要 %d", len(runes), signatureMaxRunes)
	}
	if !strings.HasPrefix(got, "😀") {
		t.Fatal("截断不能吃掉开头的 emoji")
	}
}

// TestSignatureHiddenWhenAnonymous 守住「匿名模式不泄漏签名」：
// 签名里常写着真名或公司，匿名却在 announce 里带上它就白匿名了。
func TestSignatureHiddenWhenAnonymous(t *testing.T) {
	identity, err := ensureIdentity(t.TempDir(), "sig-machine")
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Signature = "🚀 某公司后端"
	engine := NewEngine(EngineDeps{Identity: identity, Config: cfg})

	engine.mu.Lock()
	normal := engine.discoveryMsgLocked(kindAnnounce)
	engine.mu.Unlock()
	if normal.Signature != "🚀 某公司后端" {
		t.Fatalf("正常模式应广播签名: %+v", normal)
	}

	engine.mu.Lock()
	engine.cfg.Visibility = VisibilityAnonymous
	anonymous := engine.discoveryMsgLocked(kindAnnounce)
	engine.mu.Unlock()
	if anonymous.Signature != "" {
		t.Fatalf("匿名模式不该广播签名: %+v", anonymous)
	}
}

// TestSignatureTenRunes 上限是 10 个字：emoji 与带变体选择符的 emoji 都按一个字算。
func TestSignatureTenRunes(t *testing.T) {
	if signatureMaxRunes != 10 {
		t.Fatalf("上限应为 10，实际 %d", signatureMaxRunes)
	}
	if got := signatureLength("❤️ 热爱"); got != 4 {
		t.Fatalf("❤️ 应算一个字: %q → %d", "❤️ 热爱", got)
	}
	ok := "🚀 一二三四五六七八" // emoji + 空格 + 8 个字 = 10
	if issue := signatureIssue(ok); issue != "" {
		t.Fatalf("正好 10 字应通过: %q → %s", ok, issue)
	}
	over := "🚀 一二三四五六七八九" // 11 个字
	if issue := signatureIssue(over); issue != "lanchat.signature.tooLong" {
		t.Fatalf("11 字应被拒: %q → %q", over, issue)
	}
	// 截断不会把 ❤️ 切成只有 U+2764 的半个字符。
	cut := normalizeSignature("❤️一二三四五六七八九十")
	if !strings.HasPrefix(cut, "❤️") {
		t.Fatalf("截断破坏了变体选择符: %q", cut)
	}
	if strings.ContainsRune(cut, '️') && !strings.HasPrefix(cut[1:], "\uFE0F") && !strings.Contains(cut, "❤️") {
		t.Fatalf("变体选择符脱离了基字符: %q", cut)
	}
	if signatureLength(cut) != signatureMaxRunes {
		t.Fatalf("截断后长度 = %d", signatureLength(cut))
	}
}
