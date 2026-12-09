package clipboard

import "regexp"

// looksSecret 判断文本是否「疑似私钥/令牌」。
//
// 只认高置信特征：PEM 私钥头、带固定前缀且长度足够的云厂商仓库令牌。
// 不做「包含 password=」这类宽匹配——日志里到处都是，误杀会让用户以为剪贴板坏了
// （D-16：默认关闭，开启时才用这套规则）。
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),                // AWS access key id
	regexp.MustCompile(`\bASIA[0-9A-Z]{16}\b`),                // AWS 临时凭据
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36}\b`),       // GitHub token
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}\b`),    // GitHub fine-grained PAT
	regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{32,}\b`), // OpenAI 风格
	regexp.MustCompile(`\bsk_live_[A-Za-z0-9]{24,}\b`),        // Stripe live key
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),    // Slack token
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),           // Google API key
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),        // GitLab PAT
}

// looksSecret 在命中任一特征时返回 true。
func looksSecret(text string) bool {
	if text == "" {
		return false
	}
	for _, pattern := range secretPatterns {
		if pattern.MatchString(text) {
			return true
		}
	}
	return false
}
