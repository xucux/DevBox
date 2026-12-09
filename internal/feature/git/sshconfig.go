package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// sshBlock 是一个 Host 块。Raw 保留原文，编辑时只改这个块的对应行。
type sshBlock struct {
	Raw            []string
	Host           string
	HostName       string
	User           string
	Port           string
	IdentityFile   string
	PreferredAuth  string
	AliveInterval  string
	Comment        string
	IdentitiesOnly bool
}

// sshConfig 是 ~/.ssh/config 的保序模型。
type sshConfig struct {
	Path       string
	EOL        string
	TrailingNL bool
	Preamble   []string
	Blocks     []sshBlock
}

// sshDraft 是界面上的 Host 编辑草稿。
type sshDraft struct {
	Host           string
	HostName       string
	User           string
	Port           string
	IdentityFile   string
	PreferredAuth  string
	AliveInterval  string
	Comment        string
	IdentitiesOnly bool
	New            bool
}

// loadSSHConfig 读取并解析 ~/.ssh/config；文件不存在时返回空模型。
func loadSSHConfig(path string) (*sshConfig, error) {
	cfg := &sshConfig{Path: path, EOL: "\n"}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	return parseSSHConfigText(path, string(raw)), nil
}

// parseSSHConfigText 从文本解析配置（原始文本编辑模式也用同一套模型）。
func parseSSHConfigText(path, text string) *sshConfig {
	cfg := &sshConfig{Path: path, EOL: "\n"}
	if strings.Contains(text, "\r\n") {
		cfg.EOL = "\r\n"
	}
	cfg.TrailingNL = strings.HasSuffix(text, "\n")
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.TrimSuffix(normalized, "\n")
	if normalized != "" {
		lines := strings.Split(normalized, "\n")
		start := -1
		for idx, line := range lines {
			if isHostLine(line) {
				if start < 0 {
					cfg.Preamble = append(cfg.Preamble, lines[:idx]...)
					start = idx
				} else {
					cfg.Blocks = append(cfg.Blocks, parseSSHBlock(lines[start:idx]))
					start = idx
				}
			}
		}
		if start >= 0 {
			cfg.Blocks = append(cfg.Blocks, parseSSHBlock(lines[start:]))
		} else {
			cfg.Preamble = append(cfg.Preamble, lines...)
		}
	}
	return cfg
}

// isHostLine 判断是否为 Host 行（不区分大小写）。
func isHostLine(line string) bool {
	fields := strings.Fields(strings.TrimSpace(line))
	return len(fields) > 0 && strings.EqualFold(fields[0], "host")
}

// parseSSHBlock 提取一个 Host 块里的已知字段；未知行原样保留在 Raw。
func parseSSHBlock(raw []string) sshBlock {
	block := sshBlock{Raw: append([]string(nil), raw...)}
	for _, line := range raw {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if block.Comment == "" {
				block.Comment = strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
			}
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		key := strings.ToLower(fields[0])
		value := strings.TrimSpace(trimmed[len(fields[0]):])
		value = strings.Trim(value, `"`)
		if key == "host" {
			block.Host = value
			continue
		}
		switch key {
		case "hostname":
			block.HostName = value
		case "user":
			block.User = value
		case "port":
			block.Port = value
		case "identityfile":
			if block.IdentityFile == "" {
				block.IdentityFile = value
			}
		case "identitiesonly":
			block.IdentitiesOnly = strings.EqualFold(value, "yes") || strings.EqualFold(value, "true")
		case "preferredauthentications":
			block.PreferredAuth = value
		case "serveraliveinterval":
			block.AliveInterval = value
		}
	}
	return block
}

// Render 把模型写回文本。
func (c *sshConfig) Render() string {
	if c == nil {
		return ""
	}
	lines := make([]string, 0, len(c.Preamble)+16)
	lines = append(lines, c.Preamble...)
	for _, block := range c.Blocks {
		lines = append(lines, block.Raw...)
	}
	text := strings.Join(lines, c.EOL)
	if c.TrailingNL && !strings.HasSuffix(text, c.EOL) {
		text += c.EOL
	}
	return text
}

// HasInclude 报告配置里是否用了 Include（此时主文件不是全部内容）。
func (c *sshConfig) HasInclude() bool {
	if c == nil {
		return false
	}
	for _, line := range c.Preamble {
		if isIncludeLine(line) {
			return true
		}
	}
	for _, block := range c.Blocks {
		for _, line := range block.Raw {
			if isIncludeLine(line) {
				return true
			}
		}
	}
	return false
}

func isIncludeLine(line string) bool {
	fields := strings.Fields(strings.TrimSpace(line))
	return len(fields) > 0 && strings.EqualFold(fields[0], "include")
}

// Draft 把块转换成表单草稿。
func (b sshBlock) Draft() sshDraft {
	return sshDraft{
		Host: b.Host, HostName: b.HostName, User: b.User, Port: b.Port,
		IdentityFile: b.IdentityFile, PreferredAuth: b.PreferredAuth,
		AliveInterval: b.AliveInterval, Comment: b.Comment,
		IdentitiesOnly: b.IdentitiesOnly,
	}
}

// ApplyDraft 把草稿写回块原文，保留未知选项与缩进。
func ApplyDraft(raw []string, draft sshDraft) []string {
	lines := append([]string(nil), raw...)
	if len(lines) == 0 {
		return newBlockLines(draft)
	}

	// Host 行：保留缩进，只替换第二个及之后的字段。
	hostIdx := -1
	indent := ""
	for idx, line := range lines {
		if !isHostLine(line) {
			continue
		}
		hostIdx = idx
		indent = leadingSpace(line)
		lines[idx] = indent + "Host " + strings.TrimSpace(draft.Host)
		break
	}
	if hostIdx < 0 {
		return newBlockLines(draft)
	}

	known := []struct {
		key   string
		value string
	}{
		{"hostname", draft.HostName},
		{"user", draft.User},
		{"port", draft.Port},
		{"identityfile", draft.IdentityFile},
		{"preferredauthentications", draft.PreferredAuth},
		{"serveraliveinterval", draft.AliveInterval},
	}
	if draft.IdentitiesOnly {
		known = append(known, struct{ key, value string }{"identitiesonly", "yes"})
	} else {
		known = append(known, struct{ key, value string }{"identitiesonly", ""})
	}

	seen := make(map[string]bool, len(known))
	out := make([]string, 0, len(lines)+len(known))
	for idx, line := range lines {
		if idx == hostIdx {
			out = append(out, line)
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		fields := strings.Fields(trimmed)
		key := strings.ToLower(fields[0])
		matched := false
		for _, item := range known {
			if item.key != key {
				continue
			}
			matched = true
			if seen[key] {
				// 同一个键出现多次（如多个 IdentityFile）时只改第一处，其余原样保留。
				out = append(out, line)
				break
			}
			seen[key] = true
			if item.value != "" {
				out = append(out, leadingSpace(line)+fields[0]+" "+item.value)
			}
			break
		}
		if !matched {
			out = append(out, line) // 未知选项原样保留
		}
	}
	for _, item := range known {
		if item.value == "" || seen[item.key] {
			continue
		}
		out = append(out, "    "+canonicalSSHKey(item.key)+" "+item.value)
	}

	return applyComment(out, draft.Comment)
}

// applyComment 把块内第一条注释当作「备注」：有就更新/删除，没有就插在最前。
func applyComment(lines []string, newComment string) []string {
	newComment = strings.TrimSpace(newComment)
	out := make([]string, 0, len(lines)+1)
	handled := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !handled && strings.HasPrefix(trimmed, "#") {
			handled = true
			if newComment != "" {
				out = append(out, "# "+newComment)
			}
			continue
		}
		out = append(out, line)
	}
	if !handled && newComment != "" {
		out = append([]string{"# " + newComment}, out...)
	}
	return out
}

// newBlockLines 生成一个全新的 Host 块。
func newBlockLines(draft sshDraft) []string {
	var lines []string
	if strings.TrimSpace(draft.Comment) != "" {
		lines = append(lines, "# "+strings.TrimSpace(draft.Comment))
	}
	lines = append(lines, "Host "+strings.TrimSpace(draft.Host))
	appendOption := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			lines = append(lines, "    "+key+" "+strings.TrimSpace(value))
		}
	}
	appendOption("HostName", draft.HostName)
	appendOption("User", draft.User)
	appendOption("Port", draft.Port)
	appendOption("IdentityFile", draft.IdentityFile)
	if draft.IdentitiesOnly {
		lines = append(lines, "    IdentitiesOnly yes")
	}
	appendOption("PreferredAuthentications", draft.PreferredAuth)
	appendOption("ServerAliveInterval", draft.AliveInterval)
	return lines
}

func canonicalSSHKey(key string) string {
	switch key {
	case "hostname":
		return "HostName"
	case "user":
		return "User"
	case "port":
		return "Port"
	case "identityfile":
		return "IdentityFile"
	case "identitiesonly":
		return "IdentitiesOnly"
	case "preferredauthentications":
		return "PreferredAuthentications"
	case "serveraliveinterval":
		return "ServerAliveInterval"
	}
	return key
}

func leadingSpace(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// validateKeyName 已用于密钥；这里补一个 Port 轻校验，空值允许（交给 ssh -G 兜底）。
func validatePort(port string) error {
	port = strings.TrimSpace(port)
	if port == "" {
		return nil
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return fmt.Errorf("端口必须是数字: %s", port)
		}
	}
	return nil
}

// writeSSHConfig 原子写入并收紧权限。
func writeSSHConfig(cfg *sshConfig) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(cfg.Path)); err != nil {
		return err
	}
	text := cfg.Render()
	tmp := cfg.Path + ".devbox-tmp"
	_ = os.Remove(tmp)
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", tmp, err)
	}
	if err := os.Rename(tmp, cfg.Path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换 %s 失败: %w", cfg.Path, err)
	}
	return platform.RestrictPrivateFile(cfg.Path)
}

// runSSHValidate 用 ssh -G 检查配置语法并展开生效值。
func runSSHValidate(ctx context.Context, runner Runner, sshPath, configPath, alias string) (string, bool) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, sshPath, "-F", configPath, "-G", alias)
	if err != nil {
		return err.Error(), false
	}
	output := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	if res.Code == 0 {
		return output, true
	}
	return output, false
}

// runSSHTest 连接测试；GitHub 的「不提供 shell」也算成功。
func runSSHTest(ctx context.Context, runner Runner, sshPath, configPath, alias string) (string, bool) {
	runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, sshPath,
		"-F", configPath, "-T",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=8",
		"-o", "StrictHostKeyChecking=accept-new",
		alias,
	)
	if err != nil {
		return err.Error(), false
	}
	output := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	ok := res.Code == 0 ||
		strings.Contains(output, "successfully authenticated") ||
		strings.Contains(output, "does not provide shell access")
	return output, ok
}
