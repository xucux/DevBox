package clipboard

import "testing"

func TestLooksSecret(t *testing.T) {
	secrets := map[string]string{
		"pem":    "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n",
		"aws":    "AKIAIOSFODNN7EXAMPLE",
		"github": "ghp_0123456789abcdefghijklmnopqrstuvwxyz",
		"gh pat": "github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz",
		"openai": "sk-proj-abcdefghijklmnopqrstuvwxyz012345",
		"stripe": "sk_live_abcdefghijklmnopqrstuv12",
		"slack":  "xoxb-1234567890-abcdefghij",
		"google": "AIzaSyA1234567890abcdefghijklmnopqrstuv",
		"gitlab": "glpat-abcdefghijklmnopqrst",
	}
	for name, text := range secrets {
		if !looksSecret(text) {
			t.Errorf("%s: 应识别为敏感内容: %q", name, text)
		}
	}

	normal := []string{
		"",
		"这是一段普通说明文字",
		"git commit -m \"fix: sk- short\"",
		"akiaiosfodnn7example",        // 小写，不是合法 key 形态
		"sk-short",                    // 长度不够
		"password = hunter2",          // 宽匹配不做，避免误杀
		"JSON: {\"id\": \"AKIA123\"}", // 长度不够
	}
	for _, text := range normal {
		if looksSecret(text) {
			t.Errorf("不应识别为敏感内容: %q", text)
		}
	}
}
